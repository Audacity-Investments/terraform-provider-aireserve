package provider

import (
	"context"

	"github.com/hashicorp/terraform-plugin-framework-validators/int64validator"
	"github.com/hashicorp/terraform-plugin-framework-validators/stringvalidator"
	"github.com/hashicorp/terraform-plugin-framework/diag"
	"github.com/hashicorp/terraform-plugin-framework/path"
	"github.com/hashicorp/terraform-plugin-framework/resource"
	"github.com/hashicorp/terraform-plugin-framework/resource/schema"
	"github.com/hashicorp/terraform-plugin-framework/resource/schema/int64planmodifier"
	"github.com/hashicorp/terraform-plugin-framework/resource/schema/planmodifier"
	"github.com/hashicorp/terraform-plugin-framework/resource/schema/stringplanmodifier"
	"github.com/hashicorp/terraform-plugin-framework/schema/validator"
	"github.com/hashicorp/terraform-plugin-framework/types"

	"github.com/Audacity-Investments/terraform-provider-aireserve/internal/admin"
)

// scimOrgRoleMappingRead is one group-to-role mapping as
// list_scim_org_role_mappings and set_scim_org_role_mapping return it.
type scimOrgRoleMappingRead struct {
	ID               string `json:"id"`
	GroupID          string `json:"groupId"`
	GroupDisplayName string `json:"groupDisplayName"`
	GroupActive      bool   `json:"groupActive"`
	Role             string `json:"role"`
	Precedence       int64  `json:"precedence"`
	CreatedAt        string `json:"createdAt"`
	UpdatedAt        string `json:"updatedAt"`
}

type scimOrgRoleMappingsRead struct {
	Mappings           []scimOrgRoleMappingRead `json:"mappings"`
	RoleMappingEnabled bool                     `json:"roleMappingEnabled"`
	TotalCount         int64                    `json:"totalCount"`
}

type scimOrgRoleMappingModel struct {
	ID               types.String `tfsdk:"id"`
	ScimGroupID      types.String `tfsdk:"scim_group_id"`
	Role             types.String `tfsdk:"role"`
	Precedence       types.Int64  `tfsdk:"precedence"`
	GroupDisplayName types.String `tfsdk:"group_display_name"`
	GroupActive      types.Bool   `tfsdk:"group_active"`
	CreatedAt        types.String `tfsdk:"created_at"`
	UpdatedAt        types.String `tfsdk:"updated_at"`
}

func (m *scimOrgRoleMappingModel) set(read *scimOrgRoleMappingRead) {
	m.ID = types.StringValue(read.ID)
	m.ScimGroupID = types.StringValue(read.GroupID)
	m.Role = types.StringValue(read.Role)
	m.Precedence = types.Int64Value(read.Precedence)
	m.GroupDisplayName = types.StringValue(read.GroupDisplayName)
	m.GroupActive = types.BoolValue(read.GroupActive)
	m.CreatedAt = types.StringValue(read.CreatedAt)
	m.UpdatedAt = types.StringValue(read.UpdatedAt)
}

type scimOrgRoleMappingResource struct {
	client *admin.Client
}

var (
	_ resource.Resource                = (*scimOrgRoleMappingResource)(nil)
	_ resource.ResourceWithConfigure   = (*scimOrgRoleMappingResource)(nil)
	_ resource.ResourceWithImportState = (*scimOrgRoleMappingResource)(nil)
)

func newScimOrgRoleMappingResource() resource.Resource { return &scimOrgRoleMappingResource{} }

func (r *scimOrgRoleMappingResource) Metadata(_ context.Context, req resource.MetadataRequest, resp *resource.MetadataResponse) {
	resp.TypeName = req.ProviderTypeName + "_scim_org_role_mapping"
}

func (r *scimOrgRoleMappingResource) Schema(_ context.Context, _ resource.SchemaRequest, resp *resource.SchemaResponse) {
	resp.Schema = schema.Schema{
		MarkdownDescription: "Grants an organization role to the members of a group the identity provider pushed " +
			"through SCIM (`set_scim_org_role_mapping`, `list_scim_org_role_mappings`, " +
			"`remove_scim_org_role_mapping`). One role mapping per group. Role mappings apply while the " +
			"directory's roles-from-groups switch is on (`aireserve_scim_directory.role_mapping_enabled`). " +
			"While it is on, the server checks for another `enterprise_admin` mapping before removing or " +
			"demoting one. This check counts mappings, not active admins. Keep an active, populated group " +
			"in your identity provider mapped to `enterprise_admin` and verify your admin access, including " +
			"group membership and role precedence. To move the role, create the new mapping before destroying " +
			"the old one (`lifecycle { create_before_destroy = true }`). Import by mapping id.",
		Attributes: map[string]schema.Attribute{
			"id": schema.StringAttribute{
				MarkdownDescription: "The mapping id.",
				Computed:            true,
				PlanModifiers:       []planmodifier.String{stringplanmodifier.UseStateForUnknown()},
			},
			"scim_group_id": schema.StringAttribute{
				MarkdownDescription: "The pushed group's id, from `aireserve_scim_groups`. Changing it replaces the mapping.",
				Required:            true,
				PlanModifiers:       []planmodifier.String{stringplanmodifier.RequiresReplace()},
			},
			"role": schema.StringAttribute{
				MarkdownDescription: "`enterprise_admin`, `viewer` or `user`. Updated in place.",
				Required:            true,
				Validators:          []validator.String{stringvalidator.OneOf("enterprise_admin", "viewer", "user")},
			},
			"precedence": schema.Int64Attribute{
				MarkdownDescription: "Lower wins when a person's groups map to several roles; ties go to the older " +
					"mapping. 1 to 10000, default 100. Updated in place.",
				Optional:      true,
				Computed:      true,
				PlanModifiers: []planmodifier.Int64{int64planmodifier.UseStateForUnknown()},
				Validators:    []validator.Int64{int64validator.Between(1, 10_000)},
			},
			"group_display_name": schema.StringAttribute{MarkdownDescription: "The group's name as the identity provider pushed it.", Computed: true},
			"group_active": schema.BoolAttribute{
				MarkdownDescription: "`false` once the identity provider deleted the group; the mapping then grants nothing until the group is pushed again.",
				Computed:            true,
			},
			"created_at": schema.StringAttribute{Computed: true},
			"updated_at": schema.StringAttribute{Computed: true},
		},
	}
}

func (r *scimOrgRoleMappingResource) Configure(_ context.Context, req resource.ConfigureRequest, resp *resource.ConfigureResponse) {
	r.client = clientFrom(req.ProviderData, &resp.Diagnostics)
}

// apply upserts the group's role mapping and returns the row.
func (r *scimOrgRoleMappingResource) apply(ctx context.Context, plan *scimOrgRoleMappingModel, diags *diag.Diagnostics) bool {
	input := map[string]any{"groupId": plan.ScimGroupID.ValueString(), "role": plan.Role.ValueString()}
	if known(plan.Precedence) {
		input["precedence"] = plan.Precedence.ValueInt64()
	}
	var out struct {
		Mapping   scimOrgRoleMappingRead `json:"mapping"`
		Created   bool                   `json:"created"`
		Reconcile scimReconcileRead      `json:"reconcile"`
	}
	if _, ok := call(ctx, r.client, "set_scim_org_role_mapping", input, &out, diags); !ok {
		return false
	}
	plan.set(&out.Mapping)
	return true
}

// readScimOrgRoleMapping finds one mapping by id in the list; nil when gone.
func readScimOrgRoleMapping(ctx context.Context, client *admin.Client, id string) (*scimOrgRoleMappingRead, error) {
	var read scimOrgRoleMappingsRead
	if _, err := client.Call(ctx, "list_scim_org_role_mappings", map[string]any{}, &read); err != nil {
		return nil, err
	}
	for i := range read.Mappings {
		if read.Mappings[i].ID == id {
			return &read.Mappings[i], nil
		}
	}
	return nil, nil
}

func (r *scimOrgRoleMappingResource) Create(ctx context.Context, req resource.CreateRequest, resp *resource.CreateResponse) {
	var plan scimOrgRoleMappingModel
	resp.Diagnostics.Append(req.Plan.Get(ctx, &plan)...)
	if resp.Diagnostics.HasError() {
		return
	}
	if !r.apply(ctx, &plan, &resp.Diagnostics) {
		return
	}
	resp.Diagnostics.Append(resp.State.Set(ctx, &plan)...)
}

func (r *scimOrgRoleMappingResource) Read(ctx context.Context, req resource.ReadRequest, resp *resource.ReadResponse) {
	var state scimOrgRoleMappingModel
	resp.Diagnostics.Append(req.State.Get(ctx, &state)...)
	if resp.Diagnostics.HasError() {
		return
	}
	read, err := readScimOrgRoleMapping(ctx, r.client, state.ID.ValueString())
	if admin.IsNotFound(err) || (err == nil && read == nil) {
		resp.State.RemoveResource(ctx)
		return
	}
	if err != nil {
		resp.Diagnostics.AddError("AI Reserve list_scim_org_role_mappings failed", err.Error())
		return
	}
	state.set(read)
	resp.Diagnostics.Append(resp.State.Set(ctx, &state)...)
}

func (r *scimOrgRoleMappingResource) Update(ctx context.Context, req resource.UpdateRequest, resp *resource.UpdateResponse) {
	var plan, state scimOrgRoleMappingModel
	resp.Diagnostics.Append(req.Plan.Get(ctx, &plan)...)
	resp.Diagnostics.Append(req.State.Get(ctx, &state)...)
	if resp.Diagnostics.HasError() {
		return
	}
	if !known(plan.Precedence) {
		plan.Precedence = state.Precedence
	}
	if !r.apply(ctx, &plan, &resp.Diagnostics) {
		return
	}
	resp.Diagnostics.Append(resp.State.Set(ctx, &plan)...)
}

func (r *scimOrgRoleMappingResource) Delete(ctx context.Context, req resource.DeleteRequest, resp *resource.DeleteResponse) {
	var state scimOrgRoleMappingModel
	resp.Diagnostics.Append(req.State.Get(ctx, &state)...)
	if resp.Diagnostics.HasError() {
		return
	}
	_, err := r.client.Call(ctx, "remove_scim_org_role_mapping", map[string]any{"mappingId": state.ID.ValueString()}, nil)
	if err != nil && !admin.IsNotFound(err) {
		// The last-admin refusal arrives here in the server's own words.
		resp.Diagnostics.AddError("AI Reserve remove_scim_org_role_mapping failed", err.Error())
	}
}

func (r *scimOrgRoleMappingResource) ImportState(ctx context.Context, req resource.ImportStateRequest, resp *resource.ImportStateResponse) {
	resource.ImportStatePassthroughID(ctx, path.Root("id"), req, resp)
}
