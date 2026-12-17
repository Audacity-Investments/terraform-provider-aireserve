package provider

import (
	"context"

	"github.com/hashicorp/terraform-plugin-framework/datasource"
	"github.com/hashicorp/terraform-plugin-framework/datasource/schema"
	"github.com/hashicorp/terraform-plugin-framework/types"

	"github.com/Audacity-Investments/terraform-provider-aireserve/internal/admin"
)

type destinationDataSource struct {
	client *admin.Client
}

type destinationDataModel struct {
	ID                  types.String  `tfsdk:"id"`
	Kind                types.String  `tfsdk:"kind"`
	Name                types.String  `tfsdk:"name"`
	Endpoint            types.String  `tfsdk:"endpoint"`
	AuthHeader          types.String  `tfsdk:"auth_header"`
	LangfuseProjectID   types.String  `tfsdk:"langfuse_project_id"`
	URL                 types.String  `tfsdk:"url"`
	Site                types.String  `tfsdk:"site"`
	Service             types.String  `tfsdk:"service"`
	Tags                types.List    `tfsdk:"tags"`
	BaseURL             types.String  `tfsdk:"base_url"`
	PublicKey           types.String  `tfsdk:"public_key"`
	Bucket              types.String  `tfsdk:"bucket"`
	Region              types.String  `tfsdk:"region"`
	Prefix              types.String  `tfsdk:"prefix"`
	Project             types.String  `tfsdk:"project"`
	Enabled             types.Bool    `tfsdk:"enabled"`
	SamplingRate        types.Float64 `tfsdk:"sampling_rate"`
	AllowedWorkspaceIDs types.Set     `tfsdk:"allowed_workspace_ids"`
	AllowedTeamIDs      types.Set     `tfsdk:"allowed_team_ids"`
	AllowedAPIKeyIDs    types.Set     `tfsdk:"allowed_api_key_ids"`
	AllowedModels       types.Set     `tfsdk:"allowed_models"`
	HasSecret           types.Bool    `tfsdk:"has_secret"`
	SecretSuffix        types.String  `tfsdk:"secret_suffix"`
	CreatedAt           types.String  `tfsdk:"created_at"`
	UpdatedAt           types.String  `tfsdk:"updated_at"`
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
			"settings, sampling rate, filters and enabled state; never the secret.",
		Attributes: map[string]schema.Attribute{
			"id":                    schema.StringAttribute{Required: true},
			"kind":                  schema.StringAttribute{MarkdownDescription: "`otlp`, `webhook`, `datadog`, `langfuse`, `s3` or `langsmith`.", Computed: true},
			"name":                  schema.StringAttribute{Computed: true},
			"endpoint":              cString("Collector URL for OTLP, LangSmith API host or custom S3-compatible endpoint."),
			"auth_header":           schema.StringAttribute{MarkdownDescription: "otlp only.", Computed: true},
			"langfuse_project_id":   cString("Public project ID for the Langfuse v4 OTLP preset."),
			"url":                   schema.StringAttribute{MarkdownDescription: "webhook only.", Computed: true},
			"site":                  schema.StringAttribute{MarkdownDescription: "datadog only.", Computed: true},
			"service":               schema.StringAttribute{MarkdownDescription: "datadog only.", Computed: true},
			"tags":                  schema.ListAttribute{MarkdownDescription: "datadog only.", ElementType: types.StringType, Computed: true},
			"base_url":              cString("Langfuse ingestion API host."),
			"public_key":            cString("Public project key for the Langfuse ingestion API."),
			"bucket":                cString("S3 bucket name."),
			"region":                cString("S3 signing region."),
			"prefix":                cString("S3 object key prefix as stored, including the trailing slash."),
			"project":               cString("LangSmith project name."),
			"enabled":               schema.BoolAttribute{Computed: true},
			"sampling_rate":         cFloat("Fraction of matching events to export, from 0 to 1."),
			"allowed_workspace_ids": schema.SetAttribute{MarkdownDescription: "Credential workspace IDs, or null when unrestricted.", ElementType: types.StringType, Computed: true},
			"allowed_team_ids":      schema.SetAttribute{MarkdownDescription: "Team IDs matched against usage events, or null when unrestricted.", ElementType: types.StringType, Computed: true},
			"allowed_api_key_ids":   schema.SetAttribute{MarkdownDescription: "API key IDs, or null when unrestricted.", ElementType: types.StringType, Computed: true},
			"allowed_models":        schema.SetAttribute{MarkdownDescription: "Model IDs, or null when unrestricted.", ElementType: types.StringType, Computed: true},
			"has_secret":            schema.BoolAttribute{Computed: true},
			"secret_suffix":         schema.StringAttribute{Computed: true},
			"created_at":            schema.StringAttribute{Computed: true},
			"updated_at":            schema.StringAttribute{Computed: true},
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
		LangfuseProjectID: full.LangfuseProjectID, BaseURL: full.BaseURL, PublicKey: full.PublicKey,
		Bucket: full.Bucket, Region: full.Region, Prefix: full.Prefix, Project: full.Project,
		Site: full.Site, Service: full.Service, Tags: full.Tags,
		SamplingRate: full.SamplingRate, AllowedTeamIDs: full.AllowedTeamIDs,
		AllowedWorkspaceIDs: full.AllowedWorkspaceIDs,
		AllowedAPIKeyIDs:    full.AllowedAPIKeyIDs, AllowedModels: full.AllowedModels,
		Enabled: full.Enabled, HasSecret: full.HasSecret, SecretSuffix: full.SecretSuffix,
		CreatedAt: full.CreatedAt, UpdatedAt: full.UpdatedAt,
	}
	resp.Diagnostics.Append(resp.State.Set(ctx, &cfg)...)
}
