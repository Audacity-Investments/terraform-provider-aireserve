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

// organizationID is the id of every organization-wide singleton resource.
const organizationID = "organization"

// clientSpendRead is get_client_spend_summary's data payload.
type clientSpendRead struct {
	CapUsd        *float64 `json:"capUsd"`
	SpendUsd      float64  `json:"spendUsd"`
	BudgetPeriod  string   `json:"budgetPeriod"`
	BudgetResetAt *string  `json:"budgetResetAt"`
}

type organizationSpendCapModel struct {
	ID            types.String  `tfsdk:"id"`
	CapUsd        types.Float64 `tfsdk:"cap_usd"`
	SpendUsd      types.Float64 `tfsdk:"spend_usd"`
	BudgetPeriod  types.String  `tfsdk:"budget_period"`
	BudgetResetAt types.String  `tfsdk:"budget_reset_at"`
}

func (m *organizationSpendCapModel) set(read *clientSpendRead) {
	m.ID = types.StringValue(organizationID)
	m.CapUsd = floatOrNull(read.CapUsd)
	m.SpendUsd = types.Float64Value(read.SpendUsd)
	m.BudgetPeriod = types.StringValue(read.BudgetPeriod)
	m.BudgetResetAt = stringOrNull(read.BudgetResetAt)
}

type organizationSpendCapResource struct {
	client *admin.Client
}

var (
	_ resource.Resource                = (*organizationSpendCapResource)(nil)
	_ resource.ResourceWithConfigure   = (*organizationSpendCapResource)(nil)
	_ resource.ResourceWithImportState = (*organizationSpendCapResource)(nil)
)

func newOrganizationSpendCapResource() resource.Resource { return &organizationSpendCapResource{} }

func (r *organizationSpendCapResource) Metadata(_ context.Context, req resource.MetadataRequest, resp *resource.MetadataResponse) {
	resp.TypeName = req.ProviderTypeName + "_organization_spend_cap"
}

func (r *organizationSpendCapResource) Schema(_ context.Context, _ resource.SchemaRequest, resp *resource.SchemaResponse) {
	resp.Schema = schema.Schema{
		MarkdownDescription: "The organization-wide spend cap (`set_client_spend_cap`, read through " +
			"`get_client_spend_summary`): the ceiling all traffic stops at when it is reached, per the " +
			"organization's budget period. A singleton: one per organization, id `organization`; import with " +
			"that id. Destroying it clears the cap (`set_client_spend_cap` with null), which the server refuses " +
			"while team budgets still promise more than the wallet holds.",
		Attributes: map[string]schema.Attribute{
			"id": schema.StringAttribute{
				MarkdownDescription: "Always `organization`.",
				Computed:            true,
				PlanModifiers:       []planmodifier.String{stringplanmodifier.UseStateForUnknown()},
			},
			"cap_usd": schema.Float64Attribute{
				MarkdownDescription: "The cap in USD per period.",
				Required:            true,
			},
			"spend_usd":       schema.Float64Attribute{MarkdownDescription: "Spend this period, as of the last read.", Computed: true},
			"budget_period":   schema.StringAttribute{MarkdownDescription: "`daily`, `monthly` or `total`.", Computed: true},
			"budget_reset_at": schema.StringAttribute{MarkdownDescription: "When the period next resets; null for `total`.", Computed: true},
		},
	}
}

func (r *organizationSpendCapResource) Configure(_ context.Context, req resource.ConfigureRequest, resp *resource.ConfigureResponse) {
	r.client = clientFrom(req.ProviderData, &resp.Diagnostics)
}

func (r *organizationSpendCapResource) apply(ctx context.Context, plan *organizationSpendCapModel, diags *diag.Diagnostics, state stateSetter) {
	if _, ok := call(ctx, r.client, "set_client_spend_cap", map[string]any{"capUsd": plan.CapUsd.ValueFloat64()}, nil, diags); !ok {
		return
	}
	// Keep the acknowledged cap even if refresh fails. The plan's computed
	// fields may still be unknown, so leave them null until the read succeeds.
	diags.Append(state.Set(ctx, organizationSpendCapModel{ID: types.StringValue(organizationID), CapUsd: plan.CapUsd})...)
	if diags.HasError() {
		return
	}
	var read clientSpendRead
	if _, ok := call(ctx, r.client, "get_client_spend_summary", map[string]any{}, &read, diags); !ok {
		return
	}
	plan.set(&read)
	diags.Append(state.Set(ctx, plan)...)
}

func (r *organizationSpendCapResource) Create(ctx context.Context, req resource.CreateRequest, resp *resource.CreateResponse) {
	var plan organizationSpendCapModel
	resp.Diagnostics.Append(req.Plan.Get(ctx, &plan)...)
	if resp.Diagnostics.HasError() {
		return
	}
	r.apply(ctx, &plan, &resp.Diagnostics, &resp.State)
}

func (r *organizationSpendCapResource) Read(ctx context.Context, req resource.ReadRequest, resp *resource.ReadResponse) {
	var state organizationSpendCapModel
	resp.Diagnostics.Append(req.State.Get(ctx, &state)...)
	if resp.Diagnostics.HasError() {
		return
	}
	var read clientSpendRead
	if _, ok := call(ctx, r.client, "get_client_spend_summary", map[string]any{}, &read, &resp.Diagnostics); !ok {
		return
	}
	// No cap stored: the thing this resource manages does not exist.
	if read.CapUsd == nil {
		resp.State.RemoveResource(ctx)
		return
	}
	state.set(&read)
	resp.Diagnostics.Append(resp.State.Set(ctx, &state)...)
}

func (r *organizationSpendCapResource) Update(ctx context.Context, req resource.UpdateRequest, resp *resource.UpdateResponse) {
	var plan organizationSpendCapModel
	resp.Diagnostics.Append(req.Plan.Get(ctx, &plan)...)
	if resp.Diagnostics.HasError() {
		return
	}
	r.apply(ctx, &plan, &resp.Diagnostics, &resp.State)
}

func (r *organizationSpendCapResource) Delete(ctx context.Context, req resource.DeleteRequest, resp *resource.DeleteResponse) {
	if _, err := r.client.Call(ctx, "set_client_spend_cap", map[string]any{"capUsd": nil}, nil); err != nil && !admin.IsNotFound(err) {
		resp.Diagnostics.AddError("AI Reserve set_client_spend_cap failed", err.Error())
	}
}

func (r *organizationSpendCapResource) ImportState(ctx context.Context, req resource.ImportStateRequest, resp *resource.ImportStateResponse) {
	if req.ID != organizationID {
		resp.Diagnostics.AddError("Unexpected import id", "The organization spend cap is a singleton; import it as `"+organizationID+"`.")
		return
	}
	resp.Diagnostics.Append(resp.State.SetAttribute(ctx, path.Root("id"), organizationID)...)
}
