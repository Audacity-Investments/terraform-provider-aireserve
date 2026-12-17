package provider

import (
	"context"

	"github.com/hashicorp/terraform-plugin-framework-validators/int64validator"
	"github.com/hashicorp/terraform-plugin-framework/diag"
	"github.com/hashicorp/terraform-plugin-framework/path"
	"github.com/hashicorp/terraform-plugin-framework/resource"
	"github.com/hashicorp/terraform-plugin-framework/resource/schema"
	"github.com/hashicorp/terraform-plugin-framework/resource/schema/booldefault"
	"github.com/hashicorp/terraform-plugin-framework/resource/schema/int64planmodifier"
	"github.com/hashicorp/terraform-plugin-framework/resource/schema/planmodifier"
	"github.com/hashicorp/terraform-plugin-framework/resource/schema/stringplanmodifier"
	"github.com/hashicorp/terraform-plugin-framework/schema/validator"
	"github.com/hashicorp/terraform-plugin-framework/types"

	"github.com/Audacity-Investments/terraform-provider-aireserve/internal/admin"
)

// scimGroupMappingRead is one group-to-team mapping as get_scim_group_mapping,
// list_scim_group_mappings and set_scim_group_mapping return it.
type scimGroupMappingRead struct {
	ID               string `json:"id"`
	GroupID          string `json:"groupId"`
	GroupDisplayName string `json:"groupDisplayName"`
	GroupActive      bool   `json:"groupActive"`
	TeamID           string `json:"teamId"`
	TeamName         string `json:"teamName"`
	Precedence       int64  `json:"precedence"`
	PlacedCount      int64  `json:"placedCount"`
	CreatedAt        string `json:"createdAt"`
	UpdatedAt        string `json:"updatedAt"`
}

const (
	scimHomePrecedence = "Lower numbers win for home team placement only. Ties favor the older mapping."
	scimPlacedCount    = "People whose home team this mapping selected. A mapping with zero placements can still grant workspace access."
)

// scimReconcileRead is the `reconcile` every mapping write returns: what the
// server did to the people the change touched.
type scimReconcileRead struct {
	UsersConsidered int64 `json:"usersConsidered"`
	TeamMoves       int64 `json:"teamMoves"`
	RoleChanges     int64 `json:"roleChanges"`
	Issues          []struct {
		UserID string `json:"userId"`
		Kind   string `json:"kind"`
		Detail string `json:"detail"`
	} `json:"issues"`
}

type scimGroupMappingModel struct {
	ID               types.String `tfsdk:"id"`
	ScimGroupID      types.String `tfsdk:"scim_group_id"`
	TeamID           types.String `tfsdk:"team_id"`
	Precedence       types.Int64  `tfsdk:"precedence"`
	KeepMembers      types.Bool   `tfsdk:"keep_members"`
	GroupDisplayName types.String `tfsdk:"group_display_name"`
	GroupActive      types.Bool   `tfsdk:"group_active"`
	TeamName         types.String `tfsdk:"team_name"`
	PlacedCount      types.Int64  `tfsdk:"placed_count"`
	CreatedAt        types.String `tfsdk:"created_at"`
	UpdatedAt        types.String `tfsdk:"updated_at"`
}

// set copies a read onto the model. `keep_members` is the configuration's
// alone: the server holds nothing for it.
func (m *scimGroupMappingModel) set(read *scimGroupMappingRead) {
	m.ID = types.StringValue(read.ID)
	m.ScimGroupID = types.StringValue(read.GroupID)
	m.TeamID = types.StringValue(read.TeamID)
	m.Precedence = types.Int64Value(read.Precedence)
	m.GroupDisplayName = types.StringValue(read.GroupDisplayName)
	m.GroupActive = types.BoolValue(read.GroupActive)
	m.TeamName = types.StringValue(read.TeamName)
	m.PlacedCount = types.Int64Value(read.PlacedCount)
	m.CreatedAt = types.StringValue(read.CreatedAt)
	m.UpdatedAt = types.StringValue(read.UpdatedAt)
}

type scimGroupMappingResource struct {
	client *admin.Client
}

var (
	_ resource.Resource                = (*scimGroupMappingResource)(nil)
	_ resource.ResourceWithConfigure   = (*scimGroupMappingResource)(nil)
	_ resource.ResourceWithImportState = (*scimGroupMappingResource)(nil)
)

func newScimGroupMappingResource() resource.Resource { return &scimGroupMappingResource{} }

func (r *scimGroupMappingResource) Metadata(_ context.Context, req resource.MetadataRequest, resp *resource.MetadataResponse) {
	resp.TypeName = req.ProviderTypeName + "_scim_group_mapping"
}

func (r *scimGroupMappingResource) Schema(_ context.Context, _ resource.SchemaRequest, resp *resource.SchemaResponse) {
	resp.Schema = schema.Schema{
		MarkdownDescription: "Maps a group pushed by the identity provider to a team " +
			"(`set_scim_group_mapping`, `get_scim_group_mapping`, `remove_scim_group_mapping`). " +
			"Declare one resource per group and team pair. While the directory is enabled, members inherit " +
			"workspace grants from every active mapping. `precedence` selects one home team for billing, " +
			"reporting and policy. The identity provider manages the roster. Import by mapping id.",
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
			"team_id": schema.StringAttribute{
				MarkdownDescription: "The team whose workspace grants the group inherits. Changing it replaces the mapping.",
				Required:            true,
				PlanModifiers:       []planmodifier.String{stringplanmodifier.RequiresReplace()},
			},
			"precedence": schema.Int64Attribute{
				MarkdownDescription: scimHomePrecedence + " 1 to 10000, default 100. Updated in place.",
				Optional:            true,
				Computed:            true,
				PlanModifiers:       []planmodifier.Int64{int64planmodifier.UseStateForUnknown()},
				Validators:          []validator.Int64{int64validator.Between(1, 10_000)},
			},
			"keep_members": schema.BoolAttribute{
				MarkdownDescription: "Destroying or replacing the mapping always removes this access path. If no other " +
					"mapping selects a home, `true` (default) keeps the current home for people placed by this mapping; " +
					"`false` requests a move to Unassigned.",
				Optional: true,
				Computed: true,
				Default:  booldefault.StaticBool(true),
			},
			"group_display_name": schema.StringAttribute{MarkdownDescription: "The group's name as the identity provider pushed it.", Computed: true},
			"group_active": schema.BoolAttribute{
				MarkdownDescription: "`false` once the identity provider deleted the group; the mapping then grants nothing until the group is pushed again.",
				Computed:            true,
			},
			"team_name":    schema.StringAttribute{MarkdownDescription: "The team's name.", Computed: true},
			"placed_count": schema.Int64Attribute{MarkdownDescription: scimPlacedCount, Computed: true},
			"created_at":   schema.StringAttribute{Computed: true},
			"updated_at":   schema.StringAttribute{Computed: true},
		},
	}
}

func (r *scimGroupMappingResource) Configure(_ context.Context, req resource.ConfigureRequest, resp *resource.ConfigureResponse) {
	r.client = clientFrom(req.ProviderData, &resp.Diagnostics)
}

// apply upserts the mapping: the server keys it on group and team, so the
// same pair with a new precedence is an update, and returns the row.
func (r *scimGroupMappingResource) apply(ctx context.Context, plan *scimGroupMappingModel, diags *diag.Diagnostics) bool {
	input := map[string]any{"groupId": plan.ScimGroupID.ValueString(), "teamId": plan.TeamID.ValueString()}
	if known(plan.Precedence) {
		input["precedence"] = plan.Precedence.ValueInt64()
	}
	var out struct {
		Mapping   scimGroupMappingRead `json:"mapping"`
		Created   bool                 `json:"created"`
		Reconcile scimReconcileRead    `json:"reconcile"`
	}
	if _, ok := call(ctx, r.client, "set_scim_group_mapping", input, &out, diags); !ok {
		return false
	}
	plan.set(&out.Mapping)
	return true
}

func (r *scimGroupMappingResource) Create(ctx context.Context, req resource.CreateRequest, resp *resource.CreateResponse) {
	var plan scimGroupMappingModel
	resp.Diagnostics.Append(req.Plan.Get(ctx, &plan)...)
	if resp.Diagnostics.HasError() {
		return
	}
	if !r.apply(ctx, &plan, &resp.Diagnostics) {
		return
	}
	resp.Diagnostics.Append(resp.State.Set(ctx, &plan)...)
}

func (r *scimGroupMappingResource) Read(ctx context.Context, req resource.ReadRequest, resp *resource.ReadResponse) {
	var state scimGroupMappingModel
	resp.Diagnostics.Append(req.State.Get(ctx, &state)...)
	if resp.Diagnostics.HasError() {
		return
	}
	var read scimGroupMappingRead
	_, err := r.client.Call(ctx, "get_scim_group_mapping", map[string]any{"mappingId": state.ID.ValueString()}, &read)
	if admin.IsNotFound(err) {
		resp.State.RemoveResource(ctx)
		return
	}
	if err != nil {
		resp.Diagnostics.AddError("AI Reserve get_scim_group_mapping failed", err.Error())
		return
	}
	state.set(&read)
	// An imported mapping has no configured keep_members yet; the default holds.
	if !known(state.KeepMembers) {
		state.KeepMembers = types.BoolValue(true)
	}
	resp.Diagnostics.Append(resp.State.Set(ctx, &state)...)
}

func (r *scimGroupMappingResource) Update(ctx context.Context, req resource.UpdateRequest, resp *resource.UpdateResponse) {
	var plan, state scimGroupMappingModel
	resp.Diagnostics.Append(req.Plan.Get(ctx, &plan)...)
	resp.Diagnostics.Append(req.State.Get(ctx, &state)...)
	if resp.Diagnostics.HasError() {
		return
	}
	// Group and team replace; only precedence (and keep_members, which the
	// server never sees) can change in place.
	if !plan.Precedence.Equal(state.Precedence) && known(plan.Precedence) {
		if !r.apply(ctx, &plan, &resp.Diagnostics) {
			return
		}
	} else {
		plan.ID = state.ID
		plan.Precedence = state.Precedence
		plan.GroupDisplayName, plan.GroupActive = state.GroupDisplayName, state.GroupActive
		plan.TeamName, plan.PlacedCount = state.TeamName, state.PlacedCount
		plan.CreatedAt, plan.UpdatedAt = state.CreatedAt, state.UpdatedAt
	}
	resp.Diagnostics.Append(resp.State.Set(ctx, &plan)...)
}

func (r *scimGroupMappingResource) Delete(ctx context.Context, req resource.DeleteRequest, resp *resource.DeleteResponse) {
	var state scimGroupMappingModel
	resp.Diagnostics.Append(req.State.Get(ctx, &state)...)
	if resp.Diagnostics.HasError() {
		return
	}
	// The server insists on an explicit answer; the provider's default is the
	// conservative one, as the attribute documents.
	keep := true
	if known(state.KeepMembers) {
		keep = state.KeepMembers.ValueBool()
	}
	input := map[string]any{"mappingId": state.ID.ValueString(), "keepMembers": keep}
	_, err := r.client.Call(ctx, "remove_scim_group_mapping", input, nil)
	if err != nil && !admin.IsNotFound(err) {
		resp.Diagnostics.AddError("AI Reserve remove_scim_group_mapping failed", err.Error())
	}
}

func (r *scimGroupMappingResource) ImportState(ctx context.Context, req resource.ImportStateRequest, resp *resource.ImportStateResponse) {
	resource.ImportStatePassthroughID(ctx, path.Root("id"), req, resp)
}
