package provider

import (
	"context"
	"errors"
	"regexp"
	"slices"
	"strings"

	"github.com/hashicorp/terraform-plugin-framework-validators/stringvalidator"
	dataschema "github.com/hashicorp/terraform-plugin-framework/datasource/schema"
	"github.com/hashicorp/terraform-plugin-framework/diag"
	"github.com/hashicorp/terraform-plugin-framework/path"
	"github.com/hashicorp/terraform-plugin-framework/resource"
	"github.com/hashicorp/terraform-plugin-framework/resource/schema"
	"github.com/hashicorp/terraform-plugin-framework/resource/schema/planmodifier"
	"github.com/hashicorp/terraform-plugin-framework/schema/validator"
	"github.com/hashicorp/terraform-plugin-framework/types"
)

// Match the canonical form returned by the admin API. Terraform must not
// rewrite a configured string to lowercase during apply.
var credentialWorkspaceUUID = regexp.MustCompile(`^[0-9a-f]{8}-[0-9a-f]{4}-[0-9a-f]{4}-[0-9a-f]{4}-[0-9a-f]{12}$`)

func credentialWorkspaceSelector() dataschema.StringAttribute {
	return dataschema.StringAttribute{
		Optional:            true,
		MarkdownDescription: "Custom credential workspace ID (lowercase UUID). For the default workspace omit this argument; do not pass its UUID.",
		Validators:          []validator.String{stringvalidator.RegexMatches(credentialWorkspaceUUID, "must be a lowercase UUID")},
	}
}

func credentialWorkspaceAttribute() schema.StringAttribute {
	selector := credentialWorkspaceSelector()
	return schema.StringAttribute{
		Optional:            true,
		MarkdownDescription: selector.MarkdownDescription + " Immutable. Declare the matching ID when importing a custom workspace credential.",
		Validators:          selector.Validators,
		PlanModifiers:       []planmodifier.String{immutableCredentialWorkspace{}},
	}
}

// RequiresReplace alone would destroy an imported credential when the HCL
// accidentally omits its scope. A different workspace needs its own address.
type immutableCredentialWorkspace struct{}

func (immutableCredentialWorkspace) Description(context.Context) string {
	return "A credential cannot move between workspaces."
}

func (p immutableCredentialWorkspace) MarkdownDescription(ctx context.Context) string {
	return p.Description(ctx)
}

func (immutableCredentialWorkspace) PlanModifyString(_ context.Context, req planmodifier.StringRequest, resp *planmodifier.StringResponse) {
	// Leave a pending reference unknown. Terraform re-plans when it resolves,
	// and each Update also verifies the original identity before writing.
	if req.State.Raw.IsNull() || req.Plan.Raw.IsNull() || req.ConfigValue.IsUnknown() || req.ConfigValue.Equal(req.StateValue) {
		return
	}
	resp.Diagnostics.AddAttributeError(req.Path, "Immutable credential workspace",
		"Keep workspace_id set to the original credential workspace, including on import. Omit it only for the default workspace. Use a separate resource for a different workspace.")
}

func credentialInput(workspace types.String, input map[string]any) map[string]any {
	// Only null selects default. If somehow unresolved at apply, the client
	// rejects the empty selector before issuing the operation.
	if !workspace.IsNull() {
		input["workspaceId"] = workspace.ValueString()
	}
	return input
}

func credentialListID(workspace types.String) types.String {
	if workspace.IsNull() {
		return types.StringValue(organizationID)
	}
	return workspace
}

// Preserve legacy IDs in the default workspace. Custom credentials of the
// same provider or platform in different workspaces must not share an ID.
func credentialID(workspace types.String, slug string) types.String {
	if workspace.IsNull() {
		return types.StringValue(slug)
	}
	return types.StringValue(workspace.ValueString() + "/" + slug)
}

func importCredential(ctx context.Context, req resource.ImportStateRequest, resp *resource.ImportStateResponse, field string, allowed []string) {
	workspace, slug := types.StringNull(), req.ID
	if prefix, suffix, scoped := strings.Cut(req.ID, "/"); scoped {
		workspace, slug = types.StringValue(prefix), suffix
	}
	if (!workspace.IsNull() && !credentialWorkspaceUUID.MatchString(workspace.ValueString())) || !slices.Contains(allowed, slug) {
		resp.Diagnostics.AddError("Invalid credential import ID",
			"Use the "+field+" slug for the default workspace, or <lowercase workspace UUID>/"+field+" for a custom workspace. Supported slugs: "+strings.Join(allowed, ", ")+".")
		return
	}
	resp.Diagnostics.Append(resp.State.SetAttribute(ctx, path.Root("id"), req.ID)...)
	resp.Diagnostics.Append(resp.State.SetAttribute(ctx, path.Root("workspace_id"), workspace)...)
	resp.Diagnostics.Append(resp.State.SetAttribute(ctx, path.Root(field), slug)...)
}

// Check the full identity before using state, especially on destroy where
// there is no configuration. Never reinterpret a scoped ID as a default slug.
func checkCredentialID(id, workspace, slug types.String, diags *diag.Diagnostics) bool {
	if known(id) && known(slug) && !workspace.IsUnknown() && id.Equal(credentialID(workspace, slug.ValueString())) {
		return true
	}
	diags.AddError("Credential ID mismatch", "The stored credential ID does not match the workspace and slug. Verify the resource and its import ID before continuing.")
	return false
}

var errCredentialScope = errors.New("AI Reserve returned a different credential or workspace. Check the requested slug and workspace_id. For the default workspace, omit workspace_id.")

func checkCredentialWorkspace(want types.String, got *string, diags *diag.Diagnostics) bool {
	if want.Equal(stringOrNull(got)) {
		return true
	}
	diags.AddError("Credential workspace mismatch", errCredentialScope.Error())
	return false
}
