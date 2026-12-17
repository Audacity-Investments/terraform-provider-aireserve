package provider

import (
	"context"

	"github.com/hashicorp/terraform-plugin-framework/datasource"
	"github.com/hashicorp/terraform-plugin-framework/datasource/schema"
	"github.com/hashicorp/terraform-plugin-framework/types"

	"github.com/Audacity-Investments/terraform-provider-aireserve/internal/admin"
)

type teamDataSource struct {
	client *admin.Client
}

type teamDataModel struct {
	ID                types.String  `tfsdk:"id"`
	Name              types.String  `tfsdk:"name"`
	ParentTeamID      types.String  `tfsdk:"parent_team_id"`
	MemberCount       types.Int64   `tfsdk:"member_count"`
	AllocationUsd     types.Float64 `tfsdk:"allocation_usd"`
	TeamKeysBudgetUsd types.Float64 `tfsdk:"team_keys_budget_usd"`
	RateLimit         types.Object  `tfsdk:"rate_limit"`
	SpendUsd          types.Float64 `tfsdk:"spend_usd"`
	BudgetPeriod      types.String  `tfsdk:"budget_period"`
}

var (
	_ datasource.DataSource              = (*teamDataSource)(nil)
	_ datasource.DataSourceWithConfigure = (*teamDataSource)(nil)
)

func newTeamDataSource() datasource.DataSource { return &teamDataSource{} }

func (d *teamDataSource) Metadata(_ context.Context, req datasource.MetadataRequest, resp *datasource.MetadataResponse) {
	resp.TypeName = req.ProviderTypeName + "_team"
}

func (d *teamDataSource) Schema(_ context.Context, _ datasource.SchemaRequest, resp *datasource.SchemaResponse) {
	resp.Schema = schema.Schema{
		MarkdownDescription: "One team by id (`get_team`), with its budget figures as of the read.",
		Attributes: map[string]schema.Attribute{
			"id":                   schema.StringAttribute{MarkdownDescription: "The team id.", Required: true},
			"name":                 schema.StringAttribute{Computed: true},
			"parent_team_id":       schema.StringAttribute{MarkdownDescription: "Null for a top-level team.", Computed: true},
			"member_count":         schema.Int64Attribute{Computed: true},
			"allocation_usd":       schema.Float64Attribute{MarkdownDescription: "The subtree's total allocation this period; null when none is set.", Computed: true},
			"team_keys_budget_usd": schema.Float64Attribute{MarkdownDescription: "What the team's own keys may spend of it; null when none is set.", Computed: true},
			"rate_limit":           rateLimitReadOnly("The team's rate limits."),
			"spend_usd":            schema.Float64Attribute{MarkdownDescription: "Spend across the subtree this period.", Computed: true},
			"budget_period":        schema.StringAttribute{MarkdownDescription: "`daily`, `monthly` or `total`: the organization's period.", Computed: true},
		},
	}
}

func (d *teamDataSource) Configure(_ context.Context, req datasource.ConfigureRequest, resp *datasource.ConfigureResponse) {
	d.client = clientFrom(req.ProviderData, &resp.Diagnostics)
}

func (d *teamDataSource) Read(ctx context.Context, req datasource.ReadRequest, resp *datasource.ReadResponse) {
	var cfg teamDataModel
	resp.Diagnostics.Append(req.Config.Get(ctx, &cfg)...)
	if resp.Diagnostics.HasError() {
		return
	}
	var read teamRead
	if _, ok := call(ctx, d.client, "get_team", map[string]any{"teamId": cfg.ID.ValueString()}, &read, &resp.Diagnostics); !ok {
		return
	}
	cfg.ID = types.StringValue(read.TeamID)
	cfg.Name = types.StringValue(read.Name)
	cfg.ParentTeamID = stringOrNull(read.ParentTeamID)
	cfg.MemberCount = types.Int64Value(read.MemberCount)
	cfg.AllocationUsd = floatOrNull(read.AllocatedUsd)
	cfg.TeamKeysBudgetUsd = floatOrNull(read.TeamKeysBudgetUsd)
	cfg.RateLimit = rateLimitObjectOrNull(ctx, read.rateLimitRead, &resp.Diagnostics)
	cfg.SpendUsd = types.Float64Value(read.SpendUsd)
	cfg.BudgetPeriod = types.StringValue(read.BudgetPeriod)
	resp.Diagnostics.Append(resp.State.Set(ctx, &cfg)...)
}
