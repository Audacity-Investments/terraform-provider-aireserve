package provider

import (
	"context"

	"github.com/hashicorp/terraform-plugin-framework/datasource"
	"github.com/hashicorp/terraform-plugin-framework/datasource/schema"
	"github.com/hashicorp/terraform-plugin-framework/types"

	"github.com/Audacity-Investments/terraform-provider-aireserve/internal/admin"
)

type apiKeyDataSource struct {
	client *admin.Client
}

type apiKeyDataModel struct {
	ID                types.String  `tfsdk:"id"`
	WorkspaceID       types.String  `tfsdk:"workspace_id"`
	Name              types.String  `tfsdk:"name"`
	Category          types.String  `tfsdk:"category"`
	UserID            types.String  `tfsdk:"user_id"`
	TeamID            types.String  `tfsdk:"team_id"`
	ComputeAccess     types.String  `tfsdk:"compute_access"`
	BYOKMode          types.String  `tfsdk:"byok_mode"`
	Paused            types.Bool    `tfsdk:"paused"`
	Active            types.Bool    `tfsdk:"active"`
	CompactionEnabled types.Bool    `tfsdk:"compaction_enabled"`
	MaskedKey         types.String  `tfsdk:"masked_key"`
	Scope             types.String  `tfsdk:"scope"`
	LimitUsd          types.Float64 `tfsdk:"limit_usd"`
	LimitReset        types.String  `tfsdk:"limit_reset"`
	LimitRemainingUsd types.Float64 `tfsdk:"limit_remaining_usd"`
	WindowUsageUsd    types.Float64 `tfsdk:"window_usage_usd"`
	WindowStartedAt   types.String  `tfsdk:"window_started_at"`
	ExpiresAt         types.String  `tfsdk:"expires_at"`
	Expired           types.Bool    `tfsdk:"expired"`
	Tags              types.List    `tfsdk:"tags"`
	RateLimit         types.Object  `tfsdk:"rate_limit"`
	EndCustomerID     types.String  `tfsdk:"end_customer_id"`
	IPAllowlist       types.Set     `tfsdk:"ip_allowlist"`
	AllowedCountries  types.Set     `tfsdk:"allowed_countries"`
	CreatedAt         types.String  `tfsdk:"created_at"`
	LastUsedAt        types.String  `tfsdk:"last_used_at"`
}

// keyControlAttributes are the per-key controls as every key read exposes
// them (December 2026 server; null or zero on an older one).
func keyControlAttributes() map[string]schema.Attribute {
	return map[string]schema.Attribute{
		"workspace_id":        cString("The owning credential workspace UUID; null for the default workspace."),
		"limit_usd":           schema.Float64Attribute{MarkdownDescription: "The key's own spend ceiling; null without one.", Computed: true},
		"limit_reset":         schema.StringAttribute{MarkdownDescription: "`daily`, `weekly`, `monthly`, or null when the limit never resets.", Computed: true},
		"limit_remaining_usd": schema.Float64Attribute{MarkdownDescription: "What the key may still spend in the current window; null without a limit.", Computed: true},
		"window_usage_usd":    schema.Float64Attribute{MarkdownDescription: "What the key spent in the current window; 0 without a limit.", Computed: true},
		"window_started_at":   schema.StringAttribute{MarkdownDescription: "Start of the current window; null when the limit never resets or there is none.", Computed: true},
		"expires_at":          schema.StringAttribute{MarkdownDescription: "When the key stops working; null when it does not expire.", Computed: true},
		"expired":             schema.BoolAttribute{MarkdownDescription: "`true` once `expires_at` has passed.", Computed: true},
		"tags": schema.ListNestedAttribute{
			MarkdownDescription: "The key's labels.",
			Computed:            true,
			NestedObject: schema.NestedAttributeObject{Attributes: map[string]schema.Attribute{
				"key": schema.StringAttribute{Computed: true}, "value": schema.StringAttribute{Computed: true},
			}},
		},
		"rate_limit":      rateLimitReadOnly("The key's own rate limits."),
		"end_customer_id": schema.StringAttribute{MarkdownDescription: "The end customer a customer key reports under; null otherwise.", Computed: true},
	}
}

var (
	_ datasource.DataSource              = (*apiKeyDataSource)(nil)
	_ datasource.DataSourceWithConfigure = (*apiKeyDataSource)(nil)
)

func newAPIKeyDataSource() datasource.DataSource { return &apiKeyDataSource{} }

func (d *apiKeyDataSource) Metadata(_ context.Context, req datasource.MetadataRequest, resp *datasource.MetadataResponse) {
	resp.TypeName = req.ProviderTypeName + "_api_key"
}

func (d *apiKeyDataSource) Schema(_ context.Context, _ datasource.SchemaRequest, resp *datasource.SchemaResponse) {
	resp.Schema = schema.Schema{
		MarkdownDescription: "One API key by UUID across credential workspaces (`get_client_api_key`): its workspace, metadata and masked prefix, never the secret.",
		Attributes: map[string]schema.Attribute{
			"id":                 schema.StringAttribute{MarkdownDescription: "The key id.", Required: true},
			"name":               schema.StringAttribute{Computed: true},
			"category":           schema.StringAttribute{Computed: true},
			"user_id":            schema.StringAttribute{MarkdownDescription: "The bound member; null for organization and team keys.", Computed: true},
			"team_id":            schema.StringAttribute{MarkdownDescription: "The owning team; null for organization and member keys.", Computed: true},
			"compute_access":     schema.StringAttribute{MarkdownDescription: "`none`, `read` or `manage`.", Computed: true},
			"byok_mode":          schema.StringAttribute{MarkdownDescription: "The key's BYOK mode: `inherit`, `disabled`, `preferred` or `required`.", Computed: true},
			"paused":             schema.BoolAttribute{Computed: true},
			"active":             schema.BoolAttribute{MarkdownDescription: "False once revoked.", Computed: true},
			"compaction_enabled": schema.BoolAttribute{Computed: true},
			"masked_key":         schema.StringAttribute{MarkdownDescription: "`prefix…suffix`.", Computed: true},
			"scope":              schema.StringAttribute{MarkdownDescription: "`organization`, `user` or `team`.", Computed: true},
			"ip_allowlist":       schema.SetAttribute{MarkdownDescription: "Stored source CIDRs; empty when unrestricted.", ElementType: types.StringType, Computed: true},
			"allowed_countries":  schema.SetAttribute{MarkdownDescription: "Allowed country codes; empty when only organization rules apply.", ElementType: types.StringType, Computed: true},
			"created_at":         schema.StringAttribute{Computed: true},
			"last_used_at":       schema.StringAttribute{Computed: true},
		},
	}
	for name, attribute := range keyControlAttributes() {
		resp.Schema.Attributes[name] = attribute
	}
}

func (d *apiKeyDataSource) Configure(_ context.Context, req datasource.ConfigureRequest, resp *datasource.ConfigureResponse) {
	d.client = clientFrom(req.ProviderData, &resp.Diagnostics)
}

func (d *apiKeyDataSource) Read(ctx context.Context, req datasource.ReadRequest, resp *datasource.ReadResponse) {
	var cfg apiKeyDataModel
	resp.Diagnostics.Append(req.Config.Get(ctx, &cfg)...)
	if resp.Diagnostics.HasError() {
		return
	}
	var read apiKeyRead
	if _, ok := call(ctx, d.client, "get_client_api_key", map[string]any{"keyId": cfg.ID.ValueString()}, &read, &resp.Diagnostics); !ok {
		return
	}
	cfg.ID = types.StringValue(read.KeyID)
	cfg.WorkspaceID = stringOrNull(read.WorkspaceID)
	cfg.Name = stringOrNull(read.Name)
	cfg.Category = stringOrNull(read.Category)
	cfg.UserID = stringOrNull(read.UserID)
	cfg.TeamID = stringOrNull(read.TeamID)
	cfg.ComputeAccess = types.StringValue(read.ComputeAccess)
	cfg.BYOKMode = read.byokMode()
	cfg.Paused = types.BoolValue(read.Paused)
	cfg.Active = types.BoolValue(read.Active)
	cfg.CompactionEnabled = types.BoolValue(read.CompactionEnabled)
	cfg.MaskedKey = types.StringValue(read.Key)
	cfg.Scope = types.StringValue(read.Scope)
	cfg.CreatedAt = types.StringValue(read.CreatedAt)
	cfg.LastUsedAt = stringOrNull(read.LastUsedAt)
	cfg.LimitUsd = floatOrNull(read.LimitUsd)
	cfg.LimitReset = stringOrNull(read.LimitReset)
	cfg.LimitRemainingUsd = floatOrNull(read.LimitRemainingUsd)
	cfg.WindowUsageUsd = types.Float64Value(0)
	if read.WindowUsageUsd != nil {
		cfg.WindowUsageUsd = types.Float64Value(*read.WindowUsageUsd)
	}
	cfg.WindowStartedAt = stringOrNull(read.WindowStartedAt)
	cfg.ExpiresAt = stringOrNull(read.ExpiresAt)
	cfg.Expired = types.BoolValue(read.Expired)
	cfg.Tags = tagsOf(ctx, types.ListNull(types.ObjectType{AttrTypes: apiKeyTagTypes}), read.Tags, &resp.Diagnostics)
	if read.Tags != nil && len(read.Tags) == 0 {
		cfg.Tags = listOf(ctx, apiKeyTagTypes, []apiKeyTagModel{}, &resp.Diagnostics)
	}
	cfg.RateLimit = rateLimitObjectOrNull(ctx, read.rateLimitRead, &resp.Diagnostics)
	cfg.EndCustomerID = stringOrNull(read.EndCustomerID)
	cfg.IPAllowlist = stringSet(read.IPAllowlist)
	cfg.AllowedCountries = stringSet(read.AllowedCountries)
	resp.Diagnostics.Append(resp.State.Set(ctx, &cfg)...)
}
