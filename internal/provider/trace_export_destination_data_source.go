package provider

import (
	"context"
	"encoding/json"

	"github.com/hashicorp/terraform-plugin-framework/datasource"
	"github.com/hashicorp/terraform-plugin-framework/datasource/schema"
	"github.com/hashicorp/terraform-plugin-framework/types"

	"github.com/Audacity-Investments/terraform-provider-aireserve/internal/admin"
)

type destinationDataSource struct {
	client *admin.Client
}

type destinationDataModel struct {
	ID           types.String `tfsdk:"id"`
	Kind         types.String `tfsdk:"kind"`
	Name         types.String `tfsdk:"name"`
	Endpoint     types.String `tfsdk:"endpoint"`
	AuthHeader   types.String `tfsdk:"auth_header"`
	URL          types.String `tfsdk:"url"`
	Site         types.String `tfsdk:"site"`
	Service      types.String `tfsdk:"service"`
	Tags         types.List   `tfsdk:"tags"`
	Enabled      types.Bool   `tfsdk:"enabled"`
	HasSecret    types.Bool   `tfsdk:"has_secret"`
	SecretSuffix types.String `tfsdk:"secret_suffix"`
	CreatedAt    types.String `tfsdk:"created_at"`
	UpdatedAt    types.String `tfsdk:"updated_at"`
}

var (
	_ datasource.DataSource              = (*destinationDataSource)(nil)
	_ datasource.DataSourceWithConfigure = (*destinationDataSource)(nil)
)

func newTraceExportDestinationDataSource() datasource.DataSource { return &destinationDataSource{} }

func (d *destinationDataSource) Metadata(_ context.Context, req datasource.MetadataRequest, resp *datasource.MetadataResponse) {
	resp.TypeName = req.ProviderTypeName + "_trace_export_destination"
}

func (d *destinationDataSource) Schema(_ context.Context, _ datasource.SchemaRequest, resp *datasource.SchemaResponse) {
	resp.Schema = schema.Schema{
		MarkdownDescription: "One trace export destination by id (`get_trace_export_destination`): kind, name, " +
			"settings and enabled state; never the secret.",
		Attributes: map[string]schema.Attribute{
			"id":            schema.StringAttribute{Required: true},
			"kind":          schema.StringAttribute{MarkdownDescription: "`otlp`, `webhook` or `datadog`.", Computed: true},
			"name":          schema.StringAttribute{Computed: true},
			"endpoint":      schema.StringAttribute{MarkdownDescription: "otlp only.", Computed: true},
			"auth_header":   schema.StringAttribute{MarkdownDescription: "otlp only.", Computed: true},
			"url":           schema.StringAttribute{MarkdownDescription: "webhook only.", Computed: true},
			"site":          schema.StringAttribute{MarkdownDescription: "datadog only.", Computed: true},
			"service":       schema.StringAttribute{MarkdownDescription: "datadog only.", Computed: true},
			"tags":          schema.ListAttribute{MarkdownDescription: "datadog only.", ElementType: types.StringType, Computed: true},
			"enabled":       schema.BoolAttribute{Computed: true},
			"has_secret":    schema.BoolAttribute{Computed: true},
			"secret_suffix": schema.StringAttribute{Computed: true},
			"created_at":    schema.StringAttribute{Computed: true},
			"updated_at":    schema.StringAttribute{Computed: true},
		},
	}
}

func (d *destinationDataSource) Configure(_ context.Context, req datasource.ConfigureRequest, resp *datasource.ConfigureResponse) {
	d.client = clientFrom(req.ProviderData, &resp.Diagnostics)
}

func (d *destinationDataSource) Read(ctx context.Context, req datasource.ReadRequest, resp *datasource.ReadResponse) {
	var cfg destinationDataModel
	resp.Diagnostics.Append(req.Config.Get(ctx, &cfg)...)
	if resp.Diagnostics.HasError() {
		return
	}
	var read destinationRead
	input := map[string]any{"destinationId": cfg.ID.ValueString()}
	if _, ok := call(ctx, d.client, "get_trace_export_destination", input, &read, &resp.Diagnostics); !ok {
		return
	}
	var full destinationModel
	full.set(ctx, &read, &resp.Diagnostics)
	if resp.Diagnostics.HasError() {
		return
	}
	cfg = destinationDataModel{
		ID: full.ID, Kind: full.Kind, Name: full.Name,
		Endpoint: full.Endpoint, AuthHeader: full.AuthHeader, URL: full.URL,
		Site: full.Site, Service: full.Service, Tags: full.Tags,
		Enabled: full.Enabled, HasSecret: full.HasSecret, SecretSuffix: full.SecretSuffix,
		CreatedAt: full.CreatedAt, UpdatedAt: full.UpdatedAt,
	}
	resp.Diagnostics.Append(resp.State.Set(ctx, &cfg)...)
}

var _ = json.Marshal
