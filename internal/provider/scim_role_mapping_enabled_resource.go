package provider

import (
	"context"

	"github.com/hashicorp/terraform-plugin-framework/diag"
	"github.com/hashicorp/terraform-plugin-framework/path"
	"github.com/hashicorp/terraform-plugin-framework/resource"
	"github.com/hashicorp/terraform-plugin-framework/resource/schema"
	"github.com/hashicorp/terraform-plugin-framework/resource/schema/planmodifier"
	"github.com/hashicorp/terraform-plugin-framework/resource/schema/stringplanmodifier"
	"github.com/hashicorp/terraform-plugin-framework/tfsdk"
	"github.com/hashicorp/terraform-plugin-framework/types"

	"github.com/Audacity-Investments/terraform-provider-aireserve/internal/admin"
)

type scimRoleMappingEnabledResource struct{ client *admin.Client }

type scimRoleMappingEnabledModel struct {
	ID          types.String `tfsdk:"id"`
	DirectoryID types.String `tfsdk:"directory_id"`
	Enabled     types.Bool   `tfsdk:"enabled"`
}

func newScimRoleMappingEnabledResource() resource.Resource { return &scimRoleMappingEnabledResource{} }

func (r *scimRoleMappingEnabledResource) Metadata(_ context.Context, req resource.MetadataRequest, resp *resource.MetadataResponse) {
	resp.TypeName = req.ProviderTypeName + "_scim_role_mapping_enabled"
}

func (r *scimRoleMappingEnabledResource) Schema(_ context.Context, _ resource.SchemaRequest, resp *resource.SchemaResponse) {
	stable := []planmodifier.String{stringplanmodifier.UseStateForUnknown()}
	resp.Schema = schema.Schema{
		MarkdownDescription: "Controls whether an existing SCIM directory applies organization role mappings " +
			"(`get_scim_directory`, `set_scim_role_mapping_enabled`). Enabling reconciles every managed user " +
			"immediately. Verify you will keep admin access, including group precedence: Terraform checks for " +
			"an active, populated `enterprise_admin` group but cannot verify your membership. Import as " +
			"`organization`. Destroy only removes this switch from state; apply `enabled = false` first to " +
			"turn role sync off. Team-based workspace access does not depend on this switch. " +
			"Provisioning, tokens and mappings are never managed by this resource.",
		Attributes: map[string]schema.Attribute{
			"id":           schema.StringAttribute{Computed: true, PlanModifiers: stable, MarkdownDescription: "Always `organization`."},
			"directory_id": schema.StringAttribute{Computed: true, PlanModifiers: stable, MarkdownDescription: "The existing SCIM directory."},
			"enabled": schema.BoolAttribute{Required: true, MarkdownDescription: "When true, identity provider groups set roles. " +
				"Managed users without a matching group become ordinary members."},
		},
	}
}

func (r *scimRoleMappingEnabledResource) Configure(_ context.Context, req resource.ConfigureRequest, resp *resource.ConfigureResponse) {
	r.client = clientFrom(req.ProviderData, &resp.Diagnostics)
}

// The server requires an admin mapping. An empty or deactivated group can
// still have a mapping, but it cannot grant anybody access.
func (r *scimRoleMappingEnabledResource) checkAdmins(ctx context.Context, diags *diag.Diagnostics) bool {
	var mappings scimOrgRoleMappingsRead
	var groups scimGroupsRead
	if _, ok := call(ctx, r.client, "list_scim_org_role_mappings", map[string]any{}, &mappings, diags); !ok {
		return false
	}
	if _, ok := call(ctx, r.client, "list_scim_groups", map[string]any{}, &groups, diags); !ok {
		return false
	}
	adminGroups := map[string]bool{}
	for _, m := range mappings.Mappings {
		if m.Role == "enterprise_admin" && m.GroupActive {
			adminGroups[m.GroupID] = true
		}
	}
	for _, g := range groups.Groups {
		if adminGroups[g.ID] && g.Active && g.MemberCount > 0 {
			return true
		}
	}
	diags.AddError("No active SCIM admin group with members",
		"Map a populated group to `enterprise_admin` and verify your access before enabling role mapping.")
	return false
}

func (r *scimRoleMappingEnabledResource) apply(ctx context.Context, plan tfsdk.Plan, state *tfsdk.State, diags *diag.Diagnostics) {
	var model scimRoleMappingEnabledModel
	diags.Append(plan.Get(ctx, &model)...)
	if diags.HasError() {
		return
	}
	var directory scimDirectoryRead
	if _, ok := call(ctx, r.client, "get_scim_directory", map[string]any{}, &directory, diags); !ok {
		return
	}
	if !directory.Enabled || directory.ID == nil {
		diags.AddError("SCIM provisioning is not enabled", "Connect the identity provider before managing role mapping.")
		return
	}
	if known(model.DirectoryID) && model.DirectoryID.ValueString() != *directory.ID {
		diags.AddError("SCIM directory changed", "Review the new directory and its admin mappings before applying a new plan.")
		return
	}
	model.ID = types.StringValue(organizationID)
	model.DirectoryID = types.StringValue(*directory.ID)
	want := model.Enabled.ValueBool()
	if want != directory.RoleMappingEnabled {
		if want && !r.checkAdmins(ctx, diags) {
			return
		}
		var result struct {
			Enabled   *bool             `json:"enabled"`
			Reconcile scimReconcileRead `json:"reconcile"`
		}
		if _, ok := call(ctx, r.client, "set_scim_role_mapping_enabled", map[string]any{"enabled": want}, &result, diags); !ok {
			return
		}
		if result.Enabled == nil || *result.Enabled != want {
			diags.AddError("SCIM role mapping change not confirmed", "Check the directory before reapplying.")
			return
		}
		if len(result.Reconcile.Issues) > 0 {
			diags.AddWarning("SCIM reported sync issues", "Review `aireserve_scim_sync_issues` to see which users need attention.")
		}
	}
	diags.Append(state.Set(ctx, &model)...)
}

func (r *scimRoleMappingEnabledResource) Create(ctx context.Context, req resource.CreateRequest, resp *resource.CreateResponse) {
	r.apply(ctx, req.Plan, &resp.State, &resp.Diagnostics)
}

func (r *scimRoleMappingEnabledResource) Update(ctx context.Context, req resource.UpdateRequest, resp *resource.UpdateResponse) {
	r.apply(ctx, req.Plan, &resp.State, &resp.Diagnostics)
}

func (r *scimRoleMappingEnabledResource) Read(ctx context.Context, _ resource.ReadRequest, resp *resource.ReadResponse) {
	var directory scimDirectoryRead
	if _, ok := call(ctx, r.client, "get_scim_directory", map[string]any{}, &directory, &resp.Diagnostics); !ok {
		return
	}
	if directory.ID == nil {
		resp.State.RemoveResource(ctx)
		return
	}
	resp.Diagnostics.Append(resp.State.Set(ctx, &scimRoleMappingEnabledModel{
		ID: types.StringValue(organizationID), DirectoryID: types.StringValue(*directory.ID), Enabled: types.BoolValue(directory.RoleMappingEnabled),
	})...)
}

// Removing the resource must never change a user's role or disable SCIM.
func (r *scimRoleMappingEnabledResource) Delete(_ context.Context, _ resource.DeleteRequest, _ *resource.DeleteResponse) {
}

func (r *scimRoleMappingEnabledResource) ImportState(ctx context.Context, req resource.ImportStateRequest, resp *resource.ImportStateResponse) {
	if req.ID != organizationID {
		resp.Diagnostics.AddError("Unexpected import id", "Import the SCIM role mapping switch as `organization`.")
		return
	}
	resource.ImportStatePassthroughID(ctx, path.Root("id"), req, resp)
}
