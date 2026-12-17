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

type teamBudgetModel struct {
	ID                types.String  `tfsdk:"id"`
	TeamID            types.String  `tfsdk:"team_id"`
	AllocationUsd     types.Float64 `tfsdk:"allocation_usd"`
	TeamKeysBudgetUsd types.Float64 `tfsdk:"team_keys_budget_usd"`
	RateLimit         types.Object  `tfsdk:"rate_limit"`
	BudgetPeriod      types.String  `tfsdk:"budget_period"`
	SpendUsd          types.Float64 `tfsdk:"spend_usd"`
}

func (m *teamBudgetModel) set(ctx context.Context, read *teamRead, diags *diag.Diagnostics) {
	m.ID = types.StringValue(read.TeamID)
	m.TeamID = types.StringValue(read.TeamID)
	m.AllocationUsd = floatOrNull(read.AllocatedUsd)
	m.TeamKeysBudgetUsd = floatOrNull(read.TeamKeysBudgetUsd)
	m.RateLimit = rateLimitOf(ctx, m.RateLimit, read.rateLimitRead, diags)
	m.BudgetPeriod = types.StringValue(read.BudgetPeriod)
	m.SpendUsd = types.Float64Value(read.SpendUsd)
}

type teamBudgetResource struct {
	client *admin.Client
}

var (
	_ resource.Resource                = (*teamBudgetResource)(nil)
	_ resource.ResourceWithConfigure   = (*teamBudgetResource)(nil)
	_ resource.ResourceWithImportState = (*teamBudgetResource)(nil)
)

func newTeamBudgetResource() resource.Resource { return &teamBudgetResource{} }

func (r *teamBudgetResource) Metadata(_ context.Context, req resource.MetadataRequest, resp *resource.MetadataResponse) {
	resp.TypeName = req.ProviderTypeName + "_team_budget"
}

func (r *teamBudgetResource) Schema(_ context.Context, _ resource.SchemaRequest, resp *resource.SchemaResponse) {
	resp.Schema = schema.Schema{
		MarkdownDescription: "A team's budget allocation (`set_team_cap`, `set_team_keys_budget`, `remove_team_cap`): " +
			"the total its subtree may spend per period and, optionally, what the team's own shared keys may " +
			"spend of it and the team's rate limits. The period (daily, monthly, total) is the organization's. " +
			"Destroying the resource lifts the allocation, the team keys budget and the rate limits together, and " +
			"is refused while a member of the team still holds a personal spend cap. One budget per team; import " +
			"by team id.",
		Attributes: map[string]schema.Attribute{
			"id": schema.StringAttribute{
				MarkdownDescription: "The team id (a team has one budget).",
				Computed:            true,
				PlanModifiers:       []planmodifier.String{stringplanmodifier.UseStateForUnknown()},
			},
			"team_id": schema.StringAttribute{
				MarkdownDescription: "The team the budget belongs to.",
				Required:            true,
				PlanModifiers:       []planmodifier.String{stringplanmodifier.RequiresReplace()},
			},
			"allocation_usd": schema.Float64Attribute{
				MarkdownDescription: "Total allocation for the team's subtree, in USD per period.",
				Required:            true,
			},
			"team_keys_budget_usd": schema.Float64Attribute{
				MarkdownDescription: "What the team's own API keys may spend of the allocation, in USD. Omit for no " +
					"separate budget (the keys share the team's headroom with its people).",
				Optional: true,
			},
			"rate_limit": rateLimitAttribute("The team's rate limits, for every request under it; they ride on the " +
				"budget row, so they go with it. If the team already has limits, import its budget before omitting " +
				"`rate_limit` so the plan shows which limits will be removed."),
			"budget_period": schema.StringAttribute{
				MarkdownDescription: "`daily`, `monthly` or `total`: the organization's period, read back.",
				Computed:            true,
			},
			"spend_usd": schema.Float64Attribute{
				MarkdownDescription: "Spend across the subtree this period, as of the last read.",
				Computed:            true,
			},
		},
	}
}

func (r *teamBudgetResource) Configure(_ context.Context, req resource.ConfigureRequest, resp *resource.ConfigureResponse) {
	r.client = clientFrom(req.ProviderData, &resp.Diagnostics)
}

// apply writes the plan with set_team_cap, which takes the allocation, the
// team keys budget and the rate limits in one step (null removes the keys
// budget or clears a window; a window left out is kept, so all four go
// whenever the configuration or the state has any).
func (r *teamBudgetResource) apply(ctx context.Context, plan *teamBudgetModel, priorRateLimit types.Object, diags *diag.Diagnostics) bool {
	input := map[string]any{
		"teamId":         plan.TeamID.ValueString(),
		"budgetLimitUsd": plan.AllocationUsd.ValueFloat64(),
	}
	if plan.TeamKeysBudgetUsd.IsNull() {
		input["teamKeysBudgetUsd"] = nil
	} else {
		input["teamKeysBudgetUsd"] = plan.TeamKeysBudgetUsd.ValueFloat64()
	}
	if known(plan.RateLimit) || known(priorRateLimit) {
		rateLimitInput(ctx, input, plan.RateLimit, diags)
	}
	if diags.HasError() {
		return false
	}
	if _, err := r.client.Call(ctx, "set_team_cap", input, nil); err != nil {
		diags.AddError("AI Reserve set_team_cap failed", err.Error())
		return false
	}
	return true
}

func (r *teamBudgetResource) Create(ctx context.Context, req resource.CreateRequest, resp *resource.CreateResponse) {
	var plan teamBudgetModel
	resp.Diagnostics.Append(req.Plan.Get(ctx, &plan)...)
	if resp.Diagnostics.HasError() {
		return
	}
	if plan.RateLimit.IsNull() {
		// set_team_cap preserves omitted windows, but a null plan cannot
		// adopt them. Never clear a live restriction absent from the plan.
		team, ok := readTeam(ctx, r.client, plan.TeamID.ValueString(), &resp.Diagnostics)
		if !ok {
			return
		}
		if team.rateLimitRead.any() {
			resp.Diagnostics.AddError("Team rate limits already exist",
				"Import the budget using team ID "+team.TeamID+" to review removal of the existing limits, or declare rate_limit to replace all four windows.")
			return
		}
	}
	if !r.apply(ctx, &plan, types.ObjectNull(rateLimitTypes), &resp.Diagnostics) {
		return
	}
	read, ok := readTeam(ctx, r.client, plan.TeamID.ValueString(), &resp.Diagnostics)
	if !ok {
		return
	}
	plan.set(ctx, read, &resp.Diagnostics)
	resp.Diagnostics.Append(resp.State.Set(ctx, &plan)...)
}

func (r *teamBudgetResource) Read(ctx context.Context, req resource.ReadRequest, resp *resource.ReadResponse) {
	var state teamBudgetModel
	resp.Diagnostics.Append(req.State.Get(ctx, &state)...)
	if resp.Diagnostics.HasError() {
		return
	}
	var read teamRead
	_, err := r.client.Call(ctx, "get_team", map[string]any{"teamId": state.ID.ValueString()}, &read)
	// The team is gone, or it has no allocation any more: either way the
	// budget this resource manages does not exist.
	if admin.IsNotFound(err) || (err == nil && read.AllocatedUsd == nil) {
		resp.State.RemoveResource(ctx)
		return
	}
	if err != nil {
		resp.Diagnostics.AddError("AI Reserve get_team failed", err.Error())
		return
	}
	state.set(ctx, &read, &resp.Diagnostics)
	resp.Diagnostics.Append(resp.State.Set(ctx, &state)...)
}

func (r *teamBudgetResource) Update(ctx context.Context, req resource.UpdateRequest, resp *resource.UpdateResponse) {
	var plan, state teamBudgetModel
	resp.Diagnostics.Append(req.Plan.Get(ctx, &plan)...)
	resp.Diagnostics.Append(req.State.Get(ctx, &state)...)
	if resp.Diagnostics.HasError() {
		return
	}
	if !r.apply(ctx, &plan, state.RateLimit, &resp.Diagnostics) {
		return
	}
	read, ok := readTeam(ctx, r.client, plan.TeamID.ValueString(), &resp.Diagnostics)
	if !ok {
		return
	}
	plan.set(ctx, read, &resp.Diagnostics)
	resp.Diagnostics.Append(resp.State.Set(ctx, &plan)...)
}

func (r *teamBudgetResource) Delete(ctx context.Context, req resource.DeleteRequest, resp *resource.DeleteResponse) {
	var state teamBudgetModel
	resp.Diagnostics.Append(req.State.Get(ctx, &state)...)
	if resp.Diagnostics.HasError() {
		return
	}
	_, err := r.client.Call(ctx, "remove_team_cap", map[string]any{"teamId": state.TeamID.ValueString()}, nil)
	if err != nil && !admin.IsNotFound(err) {
		resp.Diagnostics.AddError("AI Reserve remove_team_cap failed", err.Error())
	}
}

func (r *teamBudgetResource) ImportState(ctx context.Context, req resource.ImportStateRequest, resp *resource.ImportStateResponse) {
	resource.ImportStatePassthroughID(ctx, path.Root("id"), req, resp)
	resp.Diagnostics.Append(resp.State.SetAttribute(ctx, path.Root("team_id"), req.ID)...)
}
