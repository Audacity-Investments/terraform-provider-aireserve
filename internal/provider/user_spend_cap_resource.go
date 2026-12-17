package provider

import (
	"context"

	"github.com/hashicorp/terraform-plugin-framework-validators/int64validator"
	"github.com/hashicorp/terraform-plugin-framework/diag"
	"github.com/hashicorp/terraform-plugin-framework/path"
	"github.com/hashicorp/terraform-plugin-framework/resource"
	"github.com/hashicorp/terraform-plugin-framework/resource/schema"
	"github.com/hashicorp/terraform-plugin-framework/resource/schema/planmodifier"
	"github.com/hashicorp/terraform-plugin-framework/resource/schema/stringplanmodifier"
	"github.com/hashicorp/terraform-plugin-framework/schema/validator"
	"github.com/hashicorp/terraform-plugin-framework/types"

	"github.com/Audacity-Investments/terraform-provider-aireserve/internal/admin"
)

// userSpendCapRead is get_user_spend_cap's data (one row of list_user_spend_caps' `caps`).
type userSpendCapRead struct {
	UserID   string   `json:"userId"`
	CapUsd   *float64 `json:"capUsd"`
	SpendUsd float64  `json:"spendUsd"`
	rateLimitRead
}

type userSpendCapsRead struct {
	Caps []userSpendCapRead `json:"caps"`
}

type userSpendCapModel struct {
	ID                types.String  `tfsdk:"id"`
	UserID            types.String  `tfsdk:"user_id"`
	CapUsd            types.Float64 `tfsdk:"cap_usd"`
	RequestsPerMinute types.Int64   `tfsdk:"requests_per_minute"`
	RequestsPerDay    types.Int64   `tfsdk:"requests_per_day"`
	RateLimit         types.Object  `tfsdk:"rate_limit"`
	SpendUsd          types.Float64 `tfsdk:"spend_usd"`
}

// set copies a read onto the model. The two request windows have two homes,
// the legacy top-level arguments and `rate_limit`: each stored window lands
// where the configuration (the prior value) declares it, so either spelling
// plans nothing while it matches, and the token windows live in `rate_limit`.
func (m *userSpendCapModel) set(ctx context.Context, read *userSpendCapRead, diags *diag.Diagnostics) {
	m.ID = types.StringValue(read.UserID)
	m.UserID = types.StringValue(read.UserID)
	m.CapUsd = floatOrNull(read.CapUsd)
	m.SpendUsd = types.Float64Value(read.SpendUsd)
	nested := read.rateLimitRead
	if known(m.RequestsPerMinute) {
		m.RequestsPerMinute = int64OrNull(read.RequestsPerMinute)
		nested.RequestsPerMinute = nil
	} else {
		m.RequestsPerMinute = types.Int64Null()
	}
	if known(m.RequestsPerDay) {
		m.RequestsPerDay = int64OrNull(read.RequestsPerDay)
		nested.RequestsPerDay = nil
	} else {
		m.RequestsPerDay = types.Int64Null()
	}
	m.RateLimit = rateLimitOf(ctx, m.RateLimit, nested, diags)
}

type userSpendCapResource struct {
	client *admin.Client
}

var (
	_ resource.Resource                = (*userSpendCapResource)(nil)
	_ resource.ResourceWithConfigure   = (*userSpendCapResource)(nil)
	_ resource.ResourceWithImportState = (*userSpendCapResource)(nil)
)

func newUserSpendCapResource() resource.Resource { return &userSpendCapResource{} }

func (r *userSpendCapResource) Metadata(_ context.Context, req resource.MetadataRequest, resp *resource.MetadataResponse) {
	resp.TypeName = req.ProviderTypeName + "_user_spend_cap"
}

func (r *userSpendCapResource) Schema(_ context.Context, _ resource.SchemaRequest, resp *resource.SchemaResponse) {
	resp.Schema = schema.Schema{
		MarkdownDescription: "A member's personal spend cap (`set_user_spend_cap`, `remove_user_spend_cap`, read through " +
			"`get_user_spend_cap`): a lifetime USD limit, optionally with rate limits. Above $0 the cap " +
			"comes out of the member's team budget (or the Unassigned pool's), which has to exist first. One cap " +
			"per member; import by user id. A cap removed outside Terraform is planned for recreation.",
		Attributes: map[string]schema.Attribute{
			"id": schema.StringAttribute{
				MarkdownDescription: "The user id (a member has one cap).",
				Computed:            true,
				PlanModifiers:       []planmodifier.String{stringplanmodifier.UseStateForUnknown()},
			},
			"user_id": schema.StringAttribute{
				MarkdownDescription: "The member the cap belongs to (`aireserve_member.x.id`, or from `aireserve_org_users`).",
				Required:            true,
				PlanModifiers:       []planmodifier.String{stringplanmodifier.RequiresReplace()},
			},
			"cap_usd": schema.Float64Attribute{
				MarkdownDescription: "Lifetime spend cap in USD.",
				Required:            true,
			},
			"requests_per_minute": schema.Int64Attribute{
				MarkdownDescription: "Request-per-minute limit; omit for none. The legacy spelling of " +
					"`rate_limit.requests_per_minute`; declare one or the other.",
				Optional:           true,
				DeprecationMessage: "Declare it as rate_limit.requests_per_minute.",
				Validators: []validator.Int64{
					int64validator.Between(0, rateLimitMax),
					int64validator.ConflictsWith(path.MatchRoot("rate_limit").AtName("requests_per_minute")),
				},
			},
			"requests_per_day": schema.Int64Attribute{
				MarkdownDescription: "Request-per-day limit; omit for none. The legacy spelling of " +
					"`rate_limit.requests_per_day`; declare one or the other.",
				Optional:           true,
				DeprecationMessage: "Declare it as rate_limit.requests_per_day.",
				Validators: []validator.Int64{
					int64validator.Between(0, rateLimitMax),
					int64validator.ConflictsWith(path.MatchRoot("rate_limit").AtName("requests_per_day")),
				},
			},
			"rate_limit": rateLimitAttribute("The member's rate limits, for their chat and their personal keys."),
			"spend_usd": schema.Float64Attribute{
				MarkdownDescription: "The member's lifetime spend, as of the last read.",
				Computed:            true,
			},
		},
	}
}

func (r *userSpendCapResource) Configure(_ context.Context, req resource.ConfigureRequest, resp *resource.ConfigureResponse) {
	r.client = clientFrom(req.ProviderData, &resp.Diagnostics)
}

// apply writes the plan with set_user_spend_cap, which takes the cap and
// the rate limits in one step and replaces the row: a window not declared
// (in either home) is sent as null and cleared.
func (r *userSpendCapResource) apply(ctx context.Context, plan *userSpendCapModel, diags *diag.Diagnostics) bool {
	input := map[string]any{
		"userId":         plan.UserID.ValueString(),
		"budgetLimitUsd": plan.CapUsd.ValueFloat64(),
	}
	rateLimitInput(ctx, input, plan.RateLimit, diags)
	if known(plan.RequestsPerMinute) {
		input["requestsPerMinute"] = plan.RequestsPerMinute.ValueInt64()
	}
	if known(plan.RequestsPerDay) {
		input["requestsPerDay"] = plan.RequestsPerDay.ValueInt64()
	}
	if diags.HasError() {
		return false
	}
	_, ok := call(ctx, r.client, "set_user_spend_cap", input, nil, diags)
	return ok
}

// readUserSpendCap reads the member's cap (get_user_spend_cap); nil when the
// member has no cap, which the server answers as not_found.
func readUserSpendCap(ctx context.Context, client *admin.Client, userID string) (*userSpendCapRead, error) {
	var read userSpendCapRead
	_, err := client.Call(ctx, "get_user_spend_cap", map[string]any{"userId": userID}, &read)
	if admin.IsNotFound(err) {
		return nil, nil
	}
	if err != nil {
		return nil, err
	}
	return &read, nil
}

func (r *userSpendCapResource) finish(ctx context.Context, plan *userSpendCapModel, diags *diag.Diagnostics, state stateSetter) {
	read, err := readUserSpendCap(ctx, r.client, plan.UserID.ValueString())
	if err != nil {
		diags.AddError("AI Reserve get_user_spend_cap failed", err.Error())
		return
	}
	if read == nil {
		diags.AddError("AI Reserve set_user_spend_cap left no cap", "The cap was set but get_user_spend_cap does not find it.")
		return
	}
	plan.set(ctx, read, diags)
	diags.Append(state.Set(ctx, plan)...)
}

func (r *userSpendCapResource) Create(ctx context.Context, req resource.CreateRequest, resp *resource.CreateResponse) {
	var plan userSpendCapModel
	resp.Diagnostics.Append(req.Plan.Get(ctx, &plan)...)
	if resp.Diagnostics.HasError() {
		return
	}
	if !r.apply(ctx, &plan, &resp.Diagnostics) {
		return
	}
	plan.ID = plan.UserID
	resp.Diagnostics.Append(resp.State.Set(ctx, &plan)...)
	if resp.Diagnostics.HasError() {
		return
	}
	r.finish(ctx, &plan, &resp.Diagnostics, &resp.State)
}

func (r *userSpendCapResource) Read(ctx context.Context, req resource.ReadRequest, resp *resource.ReadResponse) {
	var state userSpendCapModel
	resp.Diagnostics.Append(req.State.Get(ctx, &state)...)
	if resp.Diagnostics.HasError() {
		return
	}
	read, err := readUserSpendCap(ctx, r.client, state.ID.ValueString())
	if admin.IsNotFound(err) || (err == nil && read == nil) {
		resp.State.RemoveResource(ctx)
		return
	}
	if err != nil {
		resp.Diagnostics.AddError("AI Reserve get_user_spend_cap failed", err.Error())
		return
	}
	state.set(ctx, read, &resp.Diagnostics)
	resp.Diagnostics.Append(resp.State.Set(ctx, &state)...)
}

func (r *userSpendCapResource) Update(ctx context.Context, req resource.UpdateRequest, resp *resource.UpdateResponse) {
	var plan userSpendCapModel
	resp.Diagnostics.Append(req.Plan.Get(ctx, &plan)...)
	if resp.Diagnostics.HasError() {
		return
	}
	if !r.apply(ctx, &plan, &resp.Diagnostics) {
		return
	}
	r.finish(ctx, &plan, &resp.Diagnostics, &resp.State)
}

func (r *userSpendCapResource) Delete(ctx context.Context, req resource.DeleteRequest, resp *resource.DeleteResponse) {
	var state userSpendCapModel
	resp.Diagnostics.Append(req.State.Get(ctx, &state)...)
	if resp.Diagnostics.HasError() {
		return
	}
	_, err := r.client.Call(ctx, "remove_user_spend_cap", map[string]any{"userId": state.UserID.ValueString()}, nil)
	if err != nil && !admin.IsNotFound(err) {
		resp.Diagnostics.AddError("AI Reserve remove_user_spend_cap failed", err.Error())
	}
}

func (r *userSpendCapResource) ImportState(ctx context.Context, req resource.ImportStateRequest, resp *resource.ImportStateResponse) {
	resource.ImportStatePassthroughID(ctx, path.Root("id"), req, resp)
	resp.Diagnostics.Append(resp.State.SetAttribute(ctx, path.Root("user_id"), req.ID)...)
}
