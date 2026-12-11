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
	ID                types.String `tfsdk:"id"`
	Name              types.String `tfsdk:"name"`
	Category          types.String `tfsdk:"category"`
	UserID            types.String `tfsdk:"user_id"`
	TeamID            types.String `tfsdk:"team_id"`
	ComputeAccess     types.String `tfsdk:"compute_access"`
	Paused            types.Bool   `tfsdk:"paused"`
	Active            types.Bool   `tfsdk:"active"`
	CompactionEnabled types.Bool   `tfsdk:"compaction_enabled"`
	MaskedKey         types.String `tfsdk:"masked_key"`
	Scope             types.String `tfsdk:"scope"`
	CreatedAt         types.String `tfsdk:"created_at"`
	LastUsedAt        types.String `tfsdk:"last_used_at"`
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
		MarkdownDescription: "One API key by id (`get_client_api_key`): its metadata and masked prefix, never the secret.",
		Attributes: map[string]schema.Attribute{
			"id":                 schema.StringAttribute{MarkdownDescription: "The key id.", Required: true},
			"name":               schema.StringAttribute{Computed: true},
			"category":           schema.StringAttribute{Computed: true},
			"user_id":            schema.StringAttribute{MarkdownDescription: "The bound member; null for organization and team keys.", Computed: true},
			"team_id":            schema.StringAttribute{MarkdownDescription: "The owning team; null for organization and member keys.", Computed: true},
			"compute_access":     schema.StringAttribute{MarkdownDescription: "`none`, `read` or `manage`.", Computed: true},
			"paused":             schema.BoolAttribute{Computed: true},
			"active":             schema.BoolAttribute{MarkdownDescription: "False once revoked.", Computed: true},
			"compaction_enabled": schema.BoolAttribute{Computed: true},
			"masked_key":         schema.StringAttribute{MarkdownDescription: "`prefix…suffix`.", Computed: true},
			"scope":              schema.StringAttribute{MarkdownDescription: "`organization`, `user` or `team`.", Computed: true},
			"created_at":         schema.StringAttribute{Computed: true},
			"last_used_at":       schema.StringAttribute{Computed: true},
		},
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
	cfg.Name = stringOrNull(read.Name)
	cfg.Category = stringOrNull(read.Category)
	cfg.UserID = stringOrNull(read.UserID)
	cfg.TeamID = stringOrNull(read.TeamID)
	cfg.ComputeAccess = types.StringValue(read.ComputeAccess)
	cfg.Paused = types.BoolValue(read.Paused)
	cfg.Active = types.BoolValue(read.Active)
	cfg.CompactionEnabled = types.BoolValue(read.CompactionEnabled)
	cfg.MaskedKey = types.StringValue(read.Key)
	cfg.Scope = types.StringValue(read.Scope)
	cfg.CreatedAt = types.StringValue(read.CreatedAt)
	cfg.LastUsedAt = stringOrNull(read.LastUsedAt)
	resp.Diagnostics.Append(resp.State.Set(ctx, &cfg)...)
}
