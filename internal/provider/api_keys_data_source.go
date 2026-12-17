package provider

import (
	"context"

	"github.com/hashicorp/terraform-plugin-framework/attr"
	"github.com/hashicorp/terraform-plugin-framework/datasource"
	"github.com/hashicorp/terraform-plugin-framework/datasource/schema"
	"github.com/hashicorp/terraform-plugin-framework/types"

	"github.com/Audacity-Investments/terraform-provider-aireserve/internal/admin"
)

// --- api keys ---------------------------------------------------------------

type apiKeysRow struct {
	KeyID             types.String  `tfsdk:"key_id"`
	WorkspaceID       types.String  `tfsdk:"workspace_id"`
	BYOKMode          types.String  `tfsdk:"byok_mode"`
	Name              types.String  `tfsdk:"name"`
	Category          types.String  `tfsdk:"category"`
	MaskedKey         types.String  `tfsdk:"masked_key"`
	BoundTo           types.String  `tfsdk:"bound_to"`
	Active            types.Bool    `tfsdk:"active"`
	Paused            types.Bool    `tfsdk:"paused"`
	CompactionEnabled types.Bool    `tfsdk:"compaction_enabled"`
	ComputeAccess     types.String  `tfsdk:"compute_access"`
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
	LastUsedAt        types.String  `tfsdk:"last_used_at"`
	CreatedAt         types.String  `tfsdk:"created_at"`
}

var apiKeysRowTypes = map[string]attr.Type{
	"workspace_id": types.StringType,
	"byok_mode":    types.StringType,
	"key_id":       types.StringType, "name": types.StringType, "category": types.StringType, "masked_key": types.StringType,
	"bound_to": types.StringType, "active": types.BoolType, "paused": types.BoolType, "compaction_enabled": types.BoolType,
	"compute_access": types.StringType, "limit_usd": types.Float64Type, "limit_reset": types.StringType,
	"limit_remaining_usd": types.Float64Type, "window_usage_usd": types.Float64Type, "window_started_at": types.StringType,
	"expires_at": types.StringType, "expired": types.BoolType,
	"tags":            types.ListType{ElemType: types.ObjectType{AttrTypes: apiKeyTagTypes}},
	"rate_limit":      rateLimitObjectType,
	"end_customer_id": types.StringType, "last_used_at": types.StringType, "created_at": types.StringType,
}

type apiKeysModel struct {
	ID             types.String `tfsdk:"id"`
	WorkspaceID    types.String `tfsdk:"workspace_id"`
	TeamID         types.String `tfsdk:"team_id"`
	UserID         types.String `tfsdk:"user_id"`
	Tag            types.String `tfsdk:"tag"`
	IncludeRevoked types.Bool   `tfsdk:"include_revoked"`
	IncludeExpired types.Bool   `tfsdk:"include_expired"`
	Keys           types.List   `tfsdk:"keys"`
	TotalCount     types.Int64  `tfsdk:"total_count"`
	ActiveCount    types.Int64  `tfsdk:"active_count"`
	Truncated      types.Bool   `tfsdk:"truncated"`
}

// apiKeysDataSource takes filters, so it is its own type rather than a
// listDataSource (whose reads take nothing from the configuration).
type apiKeysDataSource struct {
	client *admin.Client
}

var (
	_ datasource.DataSource              = (*apiKeysDataSource)(nil)
	_ datasource.DataSourceWithConfigure = (*apiKeysDataSource)(nil)
)

func newAPIKeysDataSource() datasource.DataSource { return &apiKeysDataSource{} }

func (d *apiKeysDataSource) Metadata(_ context.Context, req datasource.MetadataRequest, resp *datasource.MetadataResponse) {
	resp.TypeName = req.ProviderTypeName + "_api_keys"
}

func (d *apiKeysDataSource) Schema(_ context.Context, _ datasource.SchemaRequest, resp *datasource.SchemaResponse) {
	row := map[string]schema.Attribute{
		"byok_mode": cString("The inference key's billing mode: `inherit`, `preferred`, `disabled` or `required`."),
		"key_id":    cString(""), "name": cString(""), "category": cString(""), "masked_key": cString("`prefix…suffix`."),
		"bound_to": cString("`organization`, `user <email>` or `team <name>`."), "active": cBool("False once revoked."),
		"paused": cBool(""), "compaction_enabled": cBool(""), "compute_access": cString("`none`, `read` or `manage`."),
		"last_used_at": cString(""), "created_at": cString(""),
	}
	for name, attribute := range keyControlAttributes() {
		row[name] = attribute
	}
	resp.Schema = schema.Schema{
		MarkdownDescription: "One credential workspace's API keys (`list_client_api_keys`): ids, masked key, scope, status, " +
			"the per-key limit, expiry and tags; never a secret. Revoked and expired keys are left out unless asked " +
			"for. The read returns at most 25 keys; `truncated` says when there are more, so narrow with the filters.",
		Attributes: map[string]schema.Attribute{
			"id":           cString("The selected workspace UUID or `" + organizationID + "` for the default workspace."),
			"workspace_id": credentialWorkspaceSelector(),
			"team_id":      schema.StringAttribute{MarkdownDescription: "Keep only this team's keys.", Optional: true},
			"user_id":      schema.StringAttribute{MarkdownDescription: "Keep only the keys bound to this member.", Optional: true},
			"tag": schema.StringAttribute{
				MarkdownDescription: "Keep only keys carrying this tag: `team` matches the key with any value, `team:billing` that exact value, case-insensitively.",
				Optional:            true,
			},
			"include_revoked": schema.BoolAttribute{MarkdownDescription: "Also list revoked keys. Default `false`.", Optional: true},
			"include_expired": schema.BoolAttribute{MarkdownDescription: "Also list keys past their `expires_at`. Default `false`.", Optional: true},
			"keys":            cRows("", row),
			"total_count":     cInt("Keys matching the filters."),
			"active_count":    cInt(""),
			"truncated":       cBool(""),
		},
	}
}

func (d *apiKeysDataSource) Configure(_ context.Context, req datasource.ConfigureRequest, resp *datasource.ConfigureResponse) {
	d.client = clientFrom(req.ProviderData, &resp.Diagnostics)
}

type apiKeysListRead struct {
	Keys []struct {
		apiKeyRead
		BoundTo string `json:"boundTo"`
	} `json:"keys"`
	TotalCount  int64 `json:"totalCount"`
	ActiveCount int64 `json:"activeCount"`
	Truncated   bool  `json:"truncated"`
}

func (d *apiKeysDataSource) Read(ctx context.Context, req datasource.ReadRequest, resp *datasource.ReadResponse) {
	var cfg apiKeysModel
	resp.Diagnostics.Append(req.Config.Get(ctx, &cfg)...)
	if resp.Diagnostics.HasError() {
		return
	}
	input := credentialInput(cfg.WorkspaceID, map[string]any{})
	optionalString(input, "teamId", cfg.TeamID)
	optionalString(input, "userId", cfg.UserID)
	optionalString(input, "tag", cfg.Tag)
	optionalBool(input, "includeRevoked", cfg.IncludeRevoked)
	optionalBool(input, "includeExpired", cfg.IncludeExpired)
	var read apiKeysListRead
	if _, ok := call(ctx, d.client, "list_client_api_keys", input, &read, &resp.Diagnostics); !ok {
		return
	}
	rows := make([]apiKeysRow, 0, len(read.Keys))
	for i := range read.Keys {
		k := &read.Keys[i]
		if !checkCredentialWorkspace(cfg.WorkspaceID, k.WorkspaceID, &resp.Diagnostics) {
			return
		}
		row := apiKeysRow{
			WorkspaceID: stringOrNull(k.WorkspaceID),
			BYOKMode:    k.byokMode(),
			KeyID:       types.StringValue(k.KeyID), Name: stringOrNull(k.Name), Category: stringOrNull(k.Category),
			MaskedKey: types.StringValue(k.Key), BoundTo: types.StringValue(k.BoundTo), Active: types.BoolValue(k.Active),
			Paused: types.BoolValue(k.Paused), CompactionEnabled: types.BoolValue(k.CompactionEnabled),
			ComputeAccess: types.StringValue(k.ComputeAccess), LastUsedAt: stringOrNull(k.LastUsedAt), CreatedAt: types.StringValue(k.CreatedAt),
			LimitUsd: floatOrNull(k.LimitUsd), LimitReset: stringOrNull(k.LimitReset), LimitRemainingUsd: floatOrNull(k.LimitRemainingUsd),
			WindowUsageUsd: types.Float64Value(0), WindowStartedAt: stringOrNull(k.WindowStartedAt),
			ExpiresAt: stringOrNull(k.ExpiresAt), Expired: types.BoolValue(k.Expired), EndCustomerID: stringOrNull(k.EndCustomerID),
		}
		if k.WindowUsageUsd != nil {
			row.WindowUsageUsd = types.Float64Value(*k.WindowUsageUsd)
		}
		tags := make([]apiKeyTagModel, 0, len(k.Tags))
		for _, t := range k.Tags {
			tags = append(tags, apiKeyTagModel{Key: types.StringValue(t.Key), Value: stringOrNull(t.Value)})
		}
		row.Tags = listOf(ctx, apiKeyTagTypes, tags, &resp.Diagnostics)
		row.RateLimit = rateLimitObjectOrNull(ctx, k.rateLimitRead, &resp.Diagnostics)
		rows = append(rows, row)
	}
	cfg.ID = credentialListID(cfg.WorkspaceID)
	cfg.Keys = listOf(ctx, apiKeysRowTypes, rows, &resp.Diagnostics)
	cfg.TotalCount = types.Int64Value(read.TotalCount)
	cfg.ActiveCount = types.Int64Value(read.ActiveCount)
	cfg.Truncated = types.BoolValue(read.Truncated)
	resp.Diagnostics.Append(resp.State.Set(ctx, &cfg)...)
}
