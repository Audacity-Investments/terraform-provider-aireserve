package provider

import (
	"context"
	"errors"
	"regexp"
	"strings"
	"unicode/utf16"

	"github.com/hashicorp/terraform-plugin-framework-validators/stringvalidator"
	"github.com/hashicorp/terraform-plugin-framework/diag"
	"github.com/hashicorp/terraform-plugin-framework/resource"
	"github.com/hashicorp/terraform-plugin-framework/resource/schema"
	"github.com/hashicorp/terraform-plugin-framework/resource/schema/planmodifier"
	"github.com/hashicorp/terraform-plugin-framework/resource/schema/stringplanmodifier"
	"github.com/hashicorp/terraform-plugin-framework/types"

	"github.com/Audacity-Investments/terraform-provider-aireserve/internal/admin"
)

var (
	credentialWorkspaceIDCheck = stringvalidator.RegexMatches(credentialWorkspaceUUID, "Use a full lowercase UUID.")
	workspaceNameControl       = regexp.MustCompile(`[\p{Cc}\p{Cf}]`)
)

type credentialWorkspaceSummary struct {
	ID        string `json:"id" tfsdk:"id"`
	Name      string `json:"name" tfsdk:"name"`
	IsDefault *bool  `json:"isDefault" tfsdk:"is_default"`
}

type credentialWorkspaceRead struct {
	credentialWorkspaceSummary
	UserIDs []string `json:"userIds"`
	TeamIDs []string `json:"teamIds"`
}

type credentialWorkspaceReceipt struct {
	ID string `json:"id"`
}

func getCredentialWorkspace(ctx context.Context, client *admin.Client, id string) (*credentialWorkspaceRead, error) {
	if !credentialWorkspaceUUID.MatchString(id) {
		return nil, errors.New("use the full lowercase credential workspace UUID")
	}
	var read credentialWorkspaceRead
	_, err := client.Call(ctx, "get_credential_workspace", map[string]any{"workspaceId": id}, &read)
	if err != nil {
		return nil, err
	}
	// Never interpret a missing flag as a custom workspace, or missing grant
	// arrays as permission to take over an existing grant.
	if id != read.ID || read.Name == "" || read.IsDefault == nil || read.UserIDs == nil || read.TeamIDs == nil {
		return nil, errors.New("AI Reserve did not return the requested workspace and its direct grants")
	}
	for _, ids := range [][]string{read.UserIDs, read.TeamIDs} {
		for _, subject := range ids {
			if !credentialWorkspaceUUID.MatchString(subject) {
				return nil, errors.New("AI Reserve returned an invalid credential workspace grant ID")
			}
		}
	}
	return &read, nil
}

// Both managed resources must check the live workspace, even on a destroy
// without refresh. Only a typed not_found can mean the workspace is gone.
func customCredentialWorkspace(ctx context.Context, client *admin.Client, id string, missingOK bool, diags *diag.Diagnostics) *credentialWorkspaceRead {
	read, err := getCredentialWorkspace(ctx, client, id)
	switch {
	case missingOK && admin.IsNotFound(err):
		return nil
	case err != nil:
		diags.AddError("AI Reserve get_credential_workspace failed", err.Error())
	case *read.IsDefault || strings.EqualFold(read.Name, "default"):
		diags.AddError("Default credential workspace is read-only",
			"Access to default is implicit. Use the aireserve_credential_workspace data source to read it; manage only custom workspaces and their direct grants.")
	default:
		return read
	}
	return nil
}

// Grants have their own lifecycle. Reading them into the managed workspace
// would give its state a different meaning before and after their creation.
type credentialWorkspaceModel struct {
	ID   types.String `tfsdk:"id"`
	Name types.String `tfsdk:"name"`
}

func (w *credentialWorkspaceRead) model() credentialWorkspaceModel {
	return credentialWorkspaceModel{ID: types.StringValue(w.ID), Name: types.StringValue(w.Name)}
}

type credentialWorkspaceResource struct{ client *admin.Client }

func newCredentialWorkspaceResource() resource.Resource { return &credentialWorkspaceResource{} }

func (r *credentialWorkspaceResource) Metadata(_ context.Context, req resource.MetadataRequest, resp *resource.MetadataResponse) {
	resp.TypeName = req.ProviderTypeName + "_credential_workspace"
}

const workspaceDeletionNotice = "AI Reserve refuses deletion while a workspace owns credentials or retains API key history, " +
	"even after revocation. Destroy does not delete or move credentials. Remove direct grants explicitly before deleting the workspace."

func (r *credentialWorkspaceResource) Schema(_ context.Context, _ resource.SchemaRequest, resp *resource.SchemaResponse) {
	resp.Schema = schema.Schema{
		MarkdownDescription: "A custom workspace for gateway API keys, provider keys and connected accounts, separate from compute workspaces. " +
			"Import by workspace UUID. The organization's `default` workspace is read-only. Manage direct access separately with " +
			"`aireserve_credential_workspace_grant`.\n\n**Important:** " + workspaceDeletionNotice,
		Attributes: map[string]schema.Attribute{
			"id": schema.StringAttribute{
				MarkdownDescription: "Workspace UUID. A rename keeps the same ID.",
				Computed:            true,
				PlanModifiers:       []planmodifier.String{stringplanmodifier.UseStateForUnknown()},
			},
			"name": schema.StringAttribute{
				MarkdownDescription: "Unique organization-wide, 1–80 characters. Use single spaces between words. No control characters or reserved markup. `default` is reserved in any case.",
				Required:            true,
			},
		},
	}
}

func (r *credentialWorkspaceResource) Configure(_ context.Context, req resource.ConfigureRequest, resp *resource.ConfigureResponse) {
	r.client = clientFrom(req.ProviderData, &resp.Diagnostics)
}

func (r *credentialWorkspaceResource) ValidateConfig(ctx context.Context, req resource.ValidateConfigRequest, resp *resource.ValidateConfigResponse) {
	var cfg credentialWorkspaceModel
	resp.Diagnostics.Append(req.Config.Get(ctx, &cfg)...)
	if resp.Diagnostics.HasError() || !known(cfg.Name) {
		return
	}
	name := cfg.Name.ValueString()
	// Mirror the admin API's display normalization and UTF-16 length limit
	// so a successful create can be read back without changing the name.
	if name == "" || name != strings.Join(strings.Fields(name), " ") || len(utf16.Encode([]rune(name))) > 80 ||
		strings.Contains(name, "[approval-report]") ||
		workspaceNameControl.MatchString(name) || strings.EqualFold(name, "default") {
		resp.Diagnostics.AddAttributeError(pathRoot("name"), "Invalid credential workspace name",
			"Use 1–80 characters with single spaces between words and no control characters or reserved markup. The name default is reserved in any case.")
	}
}

func (r *credentialWorkspaceResource) ModifyPlan(_ context.Context, req resource.ModifyPlanRequest, resp *resource.ModifyPlanResponse) {
	if req.State.Raw.IsNull() || req.Plan.Raw.IsNull() {
		resp.Diagnostics.AddWarning("Credential workspace deletion restrictions", workspaceDeletionNotice)
	}
}

func (r *credentialWorkspaceResource) Create(ctx context.Context, req resource.CreateRequest, resp *resource.CreateResponse) {
	var plan credentialWorkspaceModel
	resp.Diagnostics.Append(req.Plan.Get(ctx, &plan)...)
	if resp.Diagnostics.HasError() {
		return
	}
	if !known(plan.Name) {
		resp.Diagnostics.AddAttributeError(pathRoot("name"), "Unknown credential workspace name", "The workspace name must be known before creation.")
		return
	}
	// Catalog support is a prerequisite for refresh, not proof of permission
	// to read a particular workspace.
	if err := r.client.RequireInputs(ctx, "get_credential_workspace", []string{"workspaceId"}); err != nil {
		resp.Diagnostics.AddError("Cannot verify credential workspace read support in the admin catalog", err.Error())
		return
	}
	var created credentialWorkspaceReceipt
	if _, ok := call(ctx, r.client, "create_credential_workspace", map[string]any{"name": plan.Name.ValueString()}, &created, &resp.Diagnostics); !ok {
		return
	}
	if !credentialWorkspaceUUID.MatchString(created.ID) {
		resp.Diagnostics.AddError("Missing credential workspace ID", "Check the workspace inventory before retrying creation.")
		return
	}
	// The acknowledged ID and validated name are the entire managed state.
	// A read error during Create would taint the new workspace for replacement.
	plan.ID = types.StringValue(created.ID)
	resp.Diagnostics.Append(resp.State.Set(ctx, plan)...)
}

func (r *credentialWorkspaceResource) Read(ctx context.Context, req resource.ReadRequest, resp *resource.ReadResponse) {
	var state credentialWorkspaceModel
	resp.Diagnostics.Append(req.State.Get(ctx, &state)...)
	if resp.Diagnostics.HasError() {
		return
	}
	read := customCredentialWorkspace(ctx, r.client, state.ID.ValueString(), true, &resp.Diagnostics)
	if resp.Diagnostics.HasError() {
		return
	}
	if read == nil {
		resp.State.RemoveResource(ctx)
		return
	}
	resp.Diagnostics.Append(resp.State.Set(ctx, read.model())...)
}

func (r *credentialWorkspaceResource) Update(ctx context.Context, req resource.UpdateRequest, resp *resource.UpdateResponse) {
	var plan, state credentialWorkspaceModel
	resp.Diagnostics.Append(req.Plan.Get(ctx, &plan)...)
	resp.Diagnostics.Append(req.State.Get(ctx, &state)...)
	if resp.Diagnostics.HasError() {
		return
	}
	read := customCredentialWorkspace(ctx, r.client, state.ID.ValueString(), false, &resp.Diagnostics)
	if read == nil {
		return
	}
	if read.Name != plan.Name.ValueString() {
		input := map[string]any{"workspaceId": read.ID, "name": plan.Name.ValueString()}
		var renamed credentialWorkspaceReceipt
		if _, ok := call(ctx, r.client, "rename_credential_workspace", input, &renamed, &resp.Diagnostics); !ok {
			return
		}
		if renamed.ID != read.ID {
			resp.Diagnostics.AddError("Unexpected credential workspace ID", "AI Reserve did not confirm the requested workspace. Refresh before retrying the rename.")
			return
		}
	}
	// Rename confirms the ID only. Keep the validated name without making
	// the committed change depend on a second read.
	plan.ID = state.ID
	resp.Diagnostics.Append(resp.State.Set(ctx, plan)...)
}

func (r *credentialWorkspaceResource) Delete(ctx context.Context, req resource.DeleteRequest, resp *resource.DeleteResponse) {
	var state credentialWorkspaceModel
	resp.Diagnostics.Append(req.State.Get(ctx, &state)...)
	if resp.Diagnostics.HasError() {
		return
	}
	read := customCredentialWorkspace(ctx, r.client, state.ID.ValueString(), true, &resp.Diagnostics)
	if read == nil {
		return
	}
	// The database would cascade grants, including ones Terraform never owned.
	if len(read.UserIDs) != 0 || len(read.TeamIDs) != 0 {
		resp.Diagnostics.AddError("Credential workspace still has direct grants", "Remove the user and team grants explicitly before deleting the workspace.")
		return
	}
	_, err := r.client.Call(ctx, "delete_credential_workspace", map[string]any{"workspaceId": read.ID}, nil)
	if err != nil && !admin.IsNotFound(err) {
		resp.Diagnostics.AddError("AI Reserve delete_credential_workspace failed", err.Error()+"\n\n"+workspaceDeletionNotice)
	}
}

func (r *credentialWorkspaceResource) ImportState(ctx context.Context, req resource.ImportStateRequest, resp *resource.ImportStateResponse) {
	if read := customCredentialWorkspace(ctx, r.client, strings.ToLower(req.ID), false, &resp.Diagnostics); read != nil {
		resp.Diagnostics.Append(resp.State.Set(ctx, read.model())...)
	}
}
