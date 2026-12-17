package provider

import (
	"context"

	"github.com/hashicorp/terraform-plugin-framework/diag"
	"github.com/hashicorp/terraform-plugin-framework/path"
	"github.com/hashicorp/terraform-plugin-framework/resource"
	"github.com/hashicorp/terraform-plugin-framework/resource/schema"
	"github.com/hashicorp/terraform-plugin-framework/resource/schema/planmodifier"
	"github.com/hashicorp/terraform-plugin-framework/resource/schema/stringplanmodifier"
	"github.com/hashicorp/terraform-plugin-framework/types"

	"github.com/Audacity-Investments/terraform-provider-aireserve/internal/admin"
)

// teamRead is get_team's data payload; the budget resource reads it too.
type teamRead struct {
	TeamID            string   `json:"teamId"`
	Name              string   `json:"name"`
	ParentTeamID      *string  `json:"parentTeamId"`
	MemberCount       int64    `json:"memberCount"`
	AllocatedUsd      *float64 `json:"allocatedUsd"`
	OwnUsd            *float64 `json:"ownUsd"`
	TeamKeysBudgetUsd *float64 `json:"teamKeysBudgetUsd"`
	SpendUsd          float64  `json:"spendUsd"`
	OwnSpendUsd       float64  `json:"ownSpendUsd"`
	BudgetPeriod      string   `json:"budgetPeriod"`
	// The team's own rate limits (AIR-1879), on its budget row; absent on an older server.
	rateLimitRead
}

type teamModel struct {
	ID           types.String `tfsdk:"id"`
	Name         types.String `tfsdk:"name"`
	ParentTeamID types.String `tfsdk:"parent_team_id"`
	MemberCount  types.Int64  `tfsdk:"member_count"`
}

func (m *teamModel) set(read *teamRead) {
	m.ID = types.StringValue(read.TeamID)
	m.Name = types.StringValue(read.Name)
	m.ParentTeamID = stringOrNull(read.ParentTeamID)
	m.MemberCount = types.Int64Value(read.MemberCount)
}

type teamResource struct {
	client *admin.Client
}

var (
	_ resource.Resource                = (*teamResource)(nil)
	_ resource.ResourceWithConfigure   = (*teamResource)(nil)
	_ resource.ResourceWithImportState = (*teamResource)(nil)
)

func newTeamResource() resource.Resource { return &teamResource{} }

func (r *teamResource) Metadata(_ context.Context, req resource.MetadataRequest, resp *resource.MetadataResponse) {
	resp.TypeName = req.ProviderTypeName + "_team"
}

func (r *teamResource) Schema(_ context.Context, _ resource.SchemaRequest, resp *resource.SchemaResponse) {
	resp.Schema = schema.Schema{
		MarkdownDescription: "A team in the organization (`create_team`, `rename_team`, `delete_team`). Members are " +
			"assigned in the portal or with `assign_user_to_team`; a team with members cannot be deleted until " +
			"they are moved. Its budget is a separate `aireserve_team_budget`.",
		Attributes: map[string]schema.Attribute{
			"id": schema.StringAttribute{
				MarkdownDescription: "The team id.",
				Computed:            true,
				PlanModifiers:       []planmodifier.String{stringplanmodifier.UseStateForUnknown()},
			},
			"name": schema.StringAttribute{
				MarkdownDescription: "Team name, unique within the organization.",
				Required:            true,
			},
			"parent_team_id": schema.StringAttribute{
				MarkdownDescription: "Parent team id for a sub-team; omit for a top-level team. There is no reparent " +
					"operation, so changing it replaces the team.",
				Optional:      true,
				PlanModifiers: []planmodifier.String{stringplanmodifier.RequiresReplace()},
			},
			"member_count": schema.Int64Attribute{
				MarkdownDescription: "How many members the team has, as of the last read.",
				Computed:            true,
			},
		},
	}
}

func (r *teamResource) Configure(_ context.Context, req resource.ConfigureRequest, resp *resource.ConfigureResponse) {
	r.client = clientFrom(req.ProviderData, &resp.Diagnostics)
}

func (r *teamResource) Create(ctx context.Context, req resource.CreateRequest, resp *resource.CreateResponse) {
	var plan teamModel
	resp.Diagnostics.Append(req.Plan.Get(ctx, &plan)...)
	if resp.Diagnostics.HasError() {
		return
	}
	input := map[string]any{"name": plan.Name.ValueString()}
	optionalString(input, "parentTeamId", plan.ParentTeamID)
	var created struct {
		TeamID string `json:"teamId"`
	}
	if _, ok := call(ctx, r.client, "create_team", input, &created, &resp.Diagnostics); !ok {
		return
	}
	read, ok := readTeam(ctx, r.client, created.TeamID, &resp.Diagnostics)
	if !ok {
		return
	}
	plan.set(read)
	resp.Diagnostics.Append(resp.State.Set(ctx, &plan)...)
}

func (r *teamResource) Read(ctx context.Context, req resource.ReadRequest, resp *resource.ReadResponse) {
	var state teamModel
	resp.Diagnostics.Append(req.State.Get(ctx, &state)...)
	if resp.Diagnostics.HasError() {
		return
	}
	var read teamRead
	_, err := r.client.Call(ctx, "get_team", map[string]any{"teamId": state.ID.ValueString()}, &read)
	if admin.IsNotFound(err) {
		resp.State.RemoveResource(ctx)
		return
	}
	if err != nil {
		resp.Diagnostics.AddError("AI Reserve get_team failed", err.Error())
		return
	}
	state.set(&read)
	resp.Diagnostics.Append(resp.State.Set(ctx, &state)...)
}

func (r *teamResource) Update(ctx context.Context, req resource.UpdateRequest, resp *resource.UpdateResponse) {
	var plan, state teamModel
	resp.Diagnostics.Append(req.Plan.Get(ctx, &plan)...)
	resp.Diagnostics.Append(req.State.Get(ctx, &state)...)
	if resp.Diagnostics.HasError() {
		return
	}
	if !plan.Name.Equal(state.Name) {
		input := map[string]any{"teamId": state.ID.ValueString(), "name": plan.Name.ValueString()}
		if _, ok := call(ctx, r.client, "rename_team", input, nil, &resp.Diagnostics); !ok {
			return
		}
	}
	read, ok := readTeam(ctx, r.client, state.ID.ValueString(), &resp.Diagnostics)
	if !ok {
		return
	}
	plan.set(read)
	resp.Diagnostics.Append(resp.State.Set(ctx, &plan)...)
}

func (r *teamResource) Delete(ctx context.Context, req resource.DeleteRequest, resp *resource.DeleteResponse) {
	var state teamModel
	resp.Diagnostics.Append(req.State.Get(ctx, &state)...)
	if resp.Diagnostics.HasError() {
		return
	}
	teamID := state.ID.ValueString()
	_, err := r.client.Call(ctx, "delete_team", map[string]any{"teamId": teamID}, nil)
	if err == nil || admin.IsNotFound(err) {
		return
	}
	// delete_team resolves its target first and refuses a missing team as
	// invalid input; a team that get_team cannot find is gone, which is what
	// a destroy wanted.
	if _, readErr := r.client.Call(ctx, "get_team", map[string]any{"teamId": teamID}, nil); admin.IsNotFound(readErr) {
		return
	}
	resp.Diagnostics.AddError("AI Reserve delete_team failed", err.Error())
}

func (r *teamResource) ImportState(ctx context.Context, req resource.ImportStateRequest, resp *resource.ImportStateResponse) {
	resource.ImportStatePassthroughID(ctx, path.Root("id"), req, resp)
}

// readTeam is the post-write read: a create or update's state is what the
// server holds, never what the plan hoped. The budget resource shares it.
func readTeam(ctx context.Context, client *admin.Client, teamID string, diags *diag.Diagnostics) (*teamRead, bool) {
	var read teamRead
	if _, ok := call(ctx, client, "get_team", map[string]any{"teamId": teamID}, &read, diags); !ok {
		return nil, false
	}
	return &read, true
}
