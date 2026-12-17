package provider

import (
	"context"

	"github.com/hashicorp/terraform-plugin-framework-validators/stringvalidator"
	"github.com/hashicorp/terraform-plugin-framework/diag"
	"github.com/hashicorp/terraform-plugin-framework/path"
	"github.com/hashicorp/terraform-plugin-framework/resource"
	"github.com/hashicorp/terraform-plugin-framework/resource/schema"
	"github.com/hashicorp/terraform-plugin-framework/resource/schema/planmodifier"
	"github.com/hashicorp/terraform-plugin-framework/resource/schema/stringplanmodifier"
	"github.com/hashicorp/terraform-plugin-framework/schema/validator"
	"github.com/hashicorp/terraform-plugin-framework/tfsdk"
	"github.com/hashicorp/terraform-plugin-framework/types"

	"github.com/Audacity-Investments/terraform-provider-aireserve/internal/admin"
)

// customerBudgetRead is one budget as get_customer_budget and
// set_customer_budget return it.
type customerBudgetRead struct {
	EndCustomerID   string  `json:"endCustomerId"`
	AmountUsd       float64 `json:"amountUsd"`
	Period          string  `json:"period"`
	HardStop        bool    `json:"hardStop"`
	AlertThresholds []int64 `json:"alertThresholds"`
	SpentUsd        float64 `json:"spentUsd"`
	RemainingUsd    float64 `json:"remainingUsd"`
	PercentUsed     float64 `json:"percentUsed"`
	PeriodStart     *string `json:"periodStart"`
	UpdatedAt       string  `json:"updatedAt"`
}

type customerBudgetsRead struct {
	Budgets []customerBudgetRead `json:"budgets"`
}

type customerBudgetModel struct {
	ID              types.String  `tfsdk:"id"`
	EndCustomerID   types.String  `tfsdk:"end_customer_id"`
	AmountUsd       types.Float64 `tfsdk:"amount_usd"`
	Period          types.String  `tfsdk:"period"`
	HardStop        types.Bool    `tfsdk:"hard_stop"`
	AlertThresholds types.List    `tfsdk:"alert_thresholds"`
	StartsAt        types.String  `tfsdk:"starts_at"`
	SpentUsd        types.Float64 `tfsdk:"spent_usd"`
	RemainingUsd    types.Float64 `tfsdk:"remaining_usd"`
	PercentUsed     types.Float64 `tfsdk:"percent_used"`
	PeriodStart     types.String  `tfsdk:"period_start"`
	UpdatedAt       types.String  `tfsdk:"updated_at"`
}

// set copies a read onto the model. `starts_at` is left alone: the server
// returns the resulting period start as `period_start`, not the input.
func (m *customerBudgetModel) set(read *customerBudgetRead) {
	m.ID = types.StringValue(read.EndCustomerID)
	m.EndCustomerID = types.StringValue(read.EndCustomerID)
	m.AmountUsd = types.Float64Value(read.AmountUsd)
	m.Period = types.StringValue(read.Period)
	m.HardStop = types.BoolValue(read.HardStop)
	m.AlertThresholds = int64List(read.AlertThresholds)
	m.SpentUsd = types.Float64Value(read.SpentUsd)
	m.RemainingUsd = types.Float64Value(read.RemainingUsd)
	m.PercentUsed = types.Float64Value(read.PercentUsed)
	m.PeriodStart = stringOrNull(read.PeriodStart)
	m.UpdatedAt = types.StringValue(read.UpdatedAt)
}

type customerBudgetResource struct {
	client *admin.Client
}

var (
	_ resource.Resource                = (*customerBudgetResource)(nil)
	_ resource.ResourceWithConfigure   = (*customerBudgetResource)(nil)
	_ resource.ResourceWithImportState = (*customerBudgetResource)(nil)
)

func newCustomerBudgetResource() resource.Resource { return &customerBudgetResource{} }

func (r *customerBudgetResource) Metadata(_ context.Context, req resource.MetadataRequest, resp *resource.MetadataResponse) {
	resp.TypeName = req.ProviderTypeName + "_customer_budget"
}

func (r *customerBudgetResource) Schema(_ context.Context, _ resource.SchemaRequest, resp *resource.SchemaResponse) {
	resp.Schema = schema.Schema{
		MarkdownDescription: "An end customer's budget (`set_customer_budget`, `remove_customer_budget`, read through " +
			"`get_customer_budget`): what one of the organization's own customers may spend per calendar month " +
			"or over a whole project, with email alerts to admins at the thresholds and, with `hard_stop`, the " +
			"gateway refusing that customer's requests once the amount is used up. One budget per customer id; " +
			"import by customer id. If you omit `hard_stop` or `alert_thresholds`, Terraform checks each omitted " +
			"setting against the last read before updating. If it changed, refresh and review a new plan. " +
			"If an omitted setting changes between this check and the write, Terraform keeps the new value " +
			"and records it in state. Explicitly configured values can overwrite another admin's changes.",
		Attributes: map[string]schema.Attribute{
			"id": schema.StringAttribute{
				MarkdownDescription: "The customer id (a customer has one budget).",
				Computed:            true,
				PlanModifiers:       []planmodifier.String{stringplanmodifier.UseStateForUnknown()},
			},
			"end_customer_id": schema.StringAttribute{
				MarkdownDescription: "The customer id your customer keys or requests carry (`x-aireserve-customer`).",
				Required:            true,
				PlanModifiers:       []planmodifier.String{stringplanmodifier.RequiresReplace()},
				Validators:          []validator.String{stringvalidator.LengthBetween(1, 120)},
			},
			"amount_usd": schema.Float64Attribute{
				MarkdownDescription: "The budget in USD, whole cents, from 0.01 to 99,999,999.",
				Required:            true,
			},
			"period": schema.StringAttribute{
				MarkdownDescription: "`monthly` starts again on the 1st of every month (UTC); `total` is one amount " +
					"for a whole project, never reset.",
				Required:   true,
				Validators: []validator.String{stringvalidator.OneOf("monthly", "total")},
			},
			"hard_stop": schema.BoolAttribute{
				MarkdownDescription: "`true` refuses the customer's requests once the budget is used up; `false` " +
					"only emails admins. Omitted, the stored setting is kept (`false` for a new budget).",
				Optional: true,
				Computed: true,
			},
			"alert_thresholds": schema.ListAttribute{
				MarkdownDescription: "Percents of the budget at which admins are emailed, up to five. Omitted, the " +
					"stored thresholds are kept (50, 80 and 100 for a new budget).",
				ElementType: types.Int64Type,
				Optional:    true,
				Computed:    true,
			},
			"starts_at": schema.StringAttribute{
				MarkdownDescription: "`total` budgets only: where spend starts counting, a UTC date (`YYYY-MM-DD`) or " +
					"an RFC 3339 timestamp. Omitted, a project budget keeps its start (a new one starts now). " +
					"Not read back: the resulting start is `period_start`.",
				Optional: true,
			},
			"spent_usd":     schema.Float64Attribute{MarkdownDescription: "Spend this period, as of the last read.", Computed: true},
			"remaining_usd": schema.Float64Attribute{Computed: true},
			"percent_used":  schema.Float64Attribute{Computed: true},
			"period_start":  schema.StringAttribute{MarkdownDescription: "When the current period began.", Computed: true},
			"updated_at":    schema.StringAttribute{Computed: true},
		},
	}
}

func (r *customerBudgetResource) Configure(_ context.Context, req resource.ConfigureRequest, resp *resource.ConfigureResponse) {
	r.client = clientFrom(req.ProviderData, &resp.Diagnostics)
}

// A saved plan skips refresh. Check its prior state, but don't pin mutable
// settings in the plan: the upsert can still observe a newer value.
func (r *customerBudgetResource) checkOmitted(ctx context.Context, prior, config *customerBudgetModel, diags *diag.Diagnostics) bool {
	checkStop := !known(config.HardStop) && known(prior.HardStop)
	checkThresholds := !known(config.AlertThresholds) && known(prior.AlertThresholds)
	if !checkStop && !checkThresholds {
		return true
	}

	id := prior.EndCustomerID.ValueString()
	var read struct {
		Budgets []struct {
			EndCustomerID   string  `json:"endCustomerId"`
			HardStop        *bool   `json:"hardStop"` // missing is not false
			AlertThresholds []int64 `json:"alertThresholds"`
		} `json:"budgets"`
	}
	_, err := r.client.Call(ctx, "get_customer_budget", map[string]any{"endCustomerId": id}, &read)
	if err != nil && !admin.IsNotFound(err) {
		diags.AddError("AI Reserve get_customer_budget failed", err.Error())
		return false
	}
	var reason string
	switch {
	case len(read.Budgets) != 1 || read.Budgets[0].EndCustomerID != id:
		reason = "AI Reserve did not return the planned budget."
	case checkStop && !prior.HardStop.Equal(boolOrNull(read.Budgets[0].HardStop)):
		reason = "The stored hard_stop setting no longer matches the plan."
	case checkThresholds && !prior.AlertThresholds.Equal(int64List(read.Budgets[0].AlertThresholds)):
		reason = "The stored alert_thresholds no longer match the plan."
	default:
		return true
	}
	diags.AddError("Customer budget changed since planning", reason+" Refresh and review a new plan before applying.")
	return false
}

func (r *customerBudgetResource) apply(ctx context.Context, planned tfsdk.Plan, cfg tfsdk.Config, prior *customerBudgetModel, state *tfsdk.State, diags *diag.Diagnostics) {
	var plan, config customerBudgetModel
	diags.Append(planned.Get(ctx, &plan)...)
	diags.Append(cfg.Get(ctx, &config)...)
	if diags.HasError() {
		return
	}
	input := map[string]any{
		"endCustomerId": plan.EndCustomerID.ValueString(),
		"amountUsd":     plan.AmountUsd.ValueFloat64(),
		"period":        plan.Period.ValueString(),
	}
	// Only configuration opts into a write. The server preserves omitted
	// settings in the upsert, even if they change after the check.
	if known(config.HardStop) {
		optionalBool(input, "hardStop", plan.HardStop)
	}
	if known(config.AlertThresholds) && known(plan.AlertThresholds) {
		var thresholds []int64
		diags.Append(plan.AlertThresholds.ElementsAs(ctx, &thresholds, false)...)
		input["alertThresholds"] = thresholds
	}
	optionalString(input, "startsAt", plan.StartsAt)
	if diags.HasError() || (prior != nil && !r.checkOmitted(ctx, prior, &config, diags)) {
		return
	}
	var read customerBudgetRead
	if _, ok := call(ctx, r.client, "set_customer_budget", input, &read, diags); !ok {
		return
	}
	plan.set(&read)
	diags.Append(state.Set(ctx, &plan)...)
}

func (r *customerBudgetResource) Create(ctx context.Context, req resource.CreateRequest, resp *resource.CreateResponse) {
	r.apply(ctx, req.Plan, req.Config, nil, &resp.State, &resp.Diagnostics)
}

func (r *customerBudgetResource) Read(ctx context.Context, req resource.ReadRequest, resp *resource.ReadResponse) {
	var state customerBudgetModel
	resp.Diagnostics.Append(req.State.Get(ctx, &state)...)
	if resp.Diagnostics.HasError() {
		return
	}
	var read customerBudgetsRead
	_, err := r.client.Call(ctx, "get_customer_budget", map[string]any{"endCustomerId": state.ID.ValueString()}, &read)
	if admin.IsNotFound(err) || (err == nil && len(read.Budgets) == 0) {
		resp.State.RemoveResource(ctx)
		return
	}
	if err != nil {
		resp.Diagnostics.AddError("AI Reserve get_customer_budget failed", err.Error())
		return
	}
	state.set(&read.Budgets[0])
	resp.Diagnostics.Append(resp.State.Set(ctx, &state)...)
}

func (r *customerBudgetResource) Update(ctx context.Context, req resource.UpdateRequest, resp *resource.UpdateResponse) {
	var prior customerBudgetModel
	resp.Diagnostics.Append(req.State.Get(ctx, &prior)...)
	if resp.Diagnostics.HasError() {
		return
	}
	r.apply(ctx, req.Plan, req.Config, &prior, &resp.State, &resp.Diagnostics)
}

func (r *customerBudgetResource) Delete(ctx context.Context, req resource.DeleteRequest, resp *resource.DeleteResponse) {
	var state customerBudgetModel
	resp.Diagnostics.Append(req.State.Get(ctx, &state)...)
	if resp.Diagnostics.HasError() {
		return
	}
	_, err := r.client.Call(ctx, "remove_customer_budget", map[string]any{"endCustomerId": state.EndCustomerID.ValueString()}, nil)
	if err != nil && !admin.IsNotFound(err) {
		resp.Diagnostics.AddError("AI Reserve remove_customer_budget failed", err.Error())
	}
}

func (r *customerBudgetResource) ImportState(ctx context.Context, req resource.ImportStateRequest, resp *resource.ImportStateResponse) {
	resource.ImportStatePassthroughID(ctx, path.Root("id"), req, resp)
	resp.Diagnostics.Append(resp.State.SetAttribute(ctx, path.Root("end_customer_id"), req.ID)...)
}
