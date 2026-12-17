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

const unassignedPoolID = "unassigned"

// allocationsRead is the part of get_team_allocations the provider reads:
// the Unassigned pool for the pool cap resource, and the team rows and
// organization figures for the teams data source.
type allocationsRead struct {
	ClientCapUsd       *float64 `json:"clientCapUsd"`
	ClientSpendUsd     float64  `json:"clientSpendUsd"`
	BudgetPeriod       string   `json:"budgetPeriod"`
	TotalAllocatedUsd  float64  `json:"totalAllocatedUsd"`
	UnallocatedPoolUsd *float64 `json:"unallocatedPoolUsd"`
	UnassignedPool     struct {
		CapUsd      *float64 `json:"capUsd"`
		MemberCount int64    `json:"memberCount"`
		SpendUsd    float64  `json:"spendUsd"`
	} `json:"unassignedPool"`
	Teams []struct {
		TeamID            string   `json:"teamId"`
		Name              string   `json:"name"`
		Depth             int64    `json:"depth"`
		MemberCount       int64    `json:"memberCount"`
		AllocatedUsd      *float64 `json:"allocatedUsd"`
		SpendUsd          float64  `json:"spendUsd"`
		OwnUsd            *float64 `json:"ownUsd"`
		TeamKeysBudgetUsd *float64 `json:"teamKeysBudgetUsd"`
		MemberBudgetsUsd  float64  `json:"memberBudgetsUsd"`
		OwnSpendUsd       float64  `json:"ownSpendUsd"`
		TeamKeySpendUsd   float64  `json:"teamKeySpendUsd"`
	} `json:"teams"`
	Truncated  bool  `json:"truncated"`
	TotalCount int64 `json:"totalCount"`
}

type unassignedPoolCapModel struct {
	ID          types.String  `tfsdk:"id"`
	CapUsd      types.Float64 `tfsdk:"cap_usd"`
	MemberCount types.Int64   `tfsdk:"member_count"`
	SpendUsd    types.Float64 `tfsdk:"spend_usd"`
}

func (m *unassignedPoolCapModel) set(read *allocationsRead) {
	m.ID = types.StringValue(unassignedPoolID)
	m.CapUsd = floatOrNull(read.UnassignedPool.CapUsd)
	m.MemberCount = types.Int64Value(read.UnassignedPool.MemberCount)
	m.SpendUsd = types.Float64Value(read.UnassignedPool.SpendUsd)
}

type unassignedPoolCapResource struct {
	client *admin.Client
}

var (
	_ resource.Resource                = (*unassignedPoolCapResource)(nil)
	_ resource.ResourceWithConfigure   = (*unassignedPoolCapResource)(nil)
	_ resource.ResourceWithImportState = (*unassignedPoolCapResource)(nil)
)

func newUnassignedPoolCapResource() resource.Resource { return &unassignedPoolCapResource{} }

func (r *unassignedPoolCapResource) Metadata(_ context.Context, req resource.MetadataRequest, resp *resource.MetadataResponse) {
	resp.TypeName = req.ProviderTypeName + "_unassigned_pool_cap"
}

func (r *unassignedPoolCapResource) Schema(_ context.Context, _ resource.SchemaRequest, resp *resource.SchemaResponse) {
	resp.Schema = schema.Schema{
		MarkdownDescription: "The budget cap of the Unassigned pool (`set_unassigned_pool_cap`, " +
			"`remove_unassigned_pool_cap`, read through `get_team_allocations`): what members without a team may " +
			"spend together per period. A singleton, id `unassigned`; import with that id. Destroying it removes " +
			"the cap, which the server refuses while a member without a team holds a personal spend cap above $0.",
		Attributes: map[string]schema.Attribute{
			"id": schema.StringAttribute{
				MarkdownDescription: "Always `unassigned`.",
				Computed:            true,
				PlanModifiers:       []planmodifier.String{stringplanmodifier.UseStateForUnknown()},
			},
			"cap_usd": schema.Float64Attribute{
				MarkdownDescription: "Allocation for the Unassigned pool, in USD per period.",
				Required:            true,
			},
			"member_count": schema.Int64Attribute{MarkdownDescription: "Members without a team.", Computed: true},
			"spend_usd":    schema.Float64Attribute{MarkdownDescription: "What they have spent this period, as of the last read.", Computed: true},
		},
	}
}

func (r *unassignedPoolCapResource) Configure(_ context.Context, req resource.ConfigureRequest, resp *resource.ConfigureResponse) {
	r.client = clientFrom(req.ProviderData, &resp.Diagnostics)
}

func readAllocations(ctx context.Context, client *admin.Client, diags *diag.Diagnostics) (*allocationsRead, bool) {
	var read allocationsRead
	if _, ok := call(ctx, client, "get_team_allocations", map[string]any{}, &read, diags); !ok {
		return nil, false
	}
	return &read, true
}

func (r *unassignedPoolCapResource) apply(ctx context.Context, plan *unassignedPoolCapModel, diags *diag.Diagnostics, state stateSetter) {
	if _, ok := call(ctx, r.client, "set_unassigned_pool_cap", map[string]any{"budgetLimitUsd": plan.CapUsd.ValueFloat64()}, nil, diags); !ok {
		return
	}
	// A failed refresh must not orphan the cap. Only its ID and amount are
	// known until get_team_allocations returns the pool's counts and spend.
	diags.Append(state.Set(ctx, unassignedPoolCapModel{ID: types.StringValue(unassignedPoolID), CapUsd: plan.CapUsd})...)
	if diags.HasError() {
		return
	}
	read, ok := readAllocations(ctx, r.client, diags)
	if !ok {
		return
	}
	plan.set(read)
	diags.Append(state.Set(ctx, plan)...)
}

func (r *unassignedPoolCapResource) Create(ctx context.Context, req resource.CreateRequest, resp *resource.CreateResponse) {
	var plan unassignedPoolCapModel
	resp.Diagnostics.Append(req.Plan.Get(ctx, &plan)...)
	if resp.Diagnostics.HasError() {
		return
	}
	r.apply(ctx, &plan, &resp.Diagnostics, &resp.State)
}

func (r *unassignedPoolCapResource) Read(ctx context.Context, req resource.ReadRequest, resp *resource.ReadResponse) {
	var state unassignedPoolCapModel
	resp.Diagnostics.Append(req.State.Get(ctx, &state)...)
	if resp.Diagnostics.HasError() {
		return
	}
	read, ok := readAllocations(ctx, r.client, &resp.Diagnostics)
	if !ok {
		return
	}
	if read.UnassignedPool.CapUsd == nil {
		resp.State.RemoveResource(ctx)
		return
	}
	state.set(read)
	resp.Diagnostics.Append(resp.State.Set(ctx, &state)...)
}

func (r *unassignedPoolCapResource) Update(ctx context.Context, req resource.UpdateRequest, resp *resource.UpdateResponse) {
	var plan unassignedPoolCapModel
	resp.Diagnostics.Append(req.Plan.Get(ctx, &plan)...)
	if resp.Diagnostics.HasError() {
		return
	}
	r.apply(ctx, &plan, &resp.Diagnostics, &resp.State)
}

func (r *unassignedPoolCapResource) Delete(ctx context.Context, req resource.DeleteRequest, resp *resource.DeleteResponse) {
	if _, err := r.client.Call(ctx, "remove_unassigned_pool_cap", map[string]any{}, nil); err != nil && !admin.IsNotFound(err) {
		resp.Diagnostics.AddError("AI Reserve remove_unassigned_pool_cap failed", err.Error())
	}
}

func (r *unassignedPoolCapResource) ImportState(ctx context.Context, req resource.ImportStateRequest, resp *resource.ImportStateResponse) {
	if req.ID != unassignedPoolID {
		resp.Diagnostics.AddError("Unexpected import id", "The Unassigned pool cap is a singleton; import it as `"+unassignedPoolID+"`.")
		return
	}
	resp.Diagnostics.Append(resp.State.SetAttribute(ctx, path.Root("id"), unassignedPoolID)...)
}
