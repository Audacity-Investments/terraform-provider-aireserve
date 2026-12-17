package provider

import (
	"context"
	"encoding/json"
	"regexp"
	"strings"

	"github.com/hashicorp/terraform-plugin-framework-validators/float64validator"
	"github.com/hashicorp/terraform-plugin-framework-validators/stringvalidator"
	"github.com/hashicorp/terraform-plugin-framework/attr"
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

// destinationRead is get_trace_export_destination's data payload. Config is
// the kind's settings as stored; the secret is never in it.
type destinationRead struct {
	ID                  string          `json:"id"`
	Kind                string          `json:"kind"`
	Name                string          `json:"name"`
	Config              json.RawMessage `json:"config"`
	Enabled             bool            `json:"enabled"`
	SamplingRate        *float64        `json:"samplingRate"`
	AllowedWorkspaceIDs []string        `json:"allowedWorkspaceIds"`
	AllowedTeamIDs      []string        `json:"allowedTeamIds"`
	AllowedAPIKeyIDs    []string        `json:"allowedApiKeyIds"`
	AllowedModels       []string        `json:"allowedModels"`
	HasSecret           bool            `json:"hasSecret"`
	SecretSuffix        *string         `json:"secretSuffix"`
	CreatedAt           string          `json:"createdAt"`
	UpdatedAt           string          `json:"updatedAt"`
}

type destinationConfig struct {
	Endpoint          *string  `json:"endpoint,omitempty"`
	AuthHeader        *string  `json:"authHeader,omitempty"`
	LangfuseProjectID *string  `json:"langfuseProjectId,omitempty"`
	URL               *string  `json:"url,omitempty"`
	Site              *string  `json:"site,omitempty"`
	Service           *string  `json:"service,omitempty"`
	Tags              []string `json:"tags,omitempty"`
	BaseURL           *string  `json:"baseUrl,omitempty"`
	PublicKey         *string  `json:"publicKey,omitempty"`
	Bucket            *string  `json:"bucket,omitempty"`
	Region            *string  `json:"region,omitempty"`
	Prefix            *string  `json:"prefix,omitempty"`
	Project           *string  `json:"project,omitempty"`
}

// destinationKinds is what `kind` takes; each has its own settings below.
var destinationKinds = []string{"otlp", "webhook", "datadog", "langfuse", "s3", "langsmith"}

var destinationFilters = []string{"sampling_rate", "allowed_workspace_ids", "allowed_team_ids", "allowed_api_key_ids", "allowed_models"}

type destinationModel struct {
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
	Secret              types.String  `tfsdk:"secret_wo"`
	SecretVersion       types.String  `tfsdk:"secret_wo_version"`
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

// destinationModelV0 is the 0.1.0 state shape: the write-only pair was named
// `secret` / `secret_version` before the `_wo` convention was adopted.
type destinationModelV0 struct {
	ID            types.String `tfsdk:"id"`
	Kind          types.String `tfsdk:"kind"`
	Name          types.String `tfsdk:"name"`
	Endpoint      types.String `tfsdk:"endpoint"`
	AuthHeader    types.String `tfsdk:"auth_header"`
	URL           types.String `tfsdk:"url"`
	Site          types.String `tfsdk:"site"`
	Service       types.String `tfsdk:"service"`
	Tags          types.List   `tfsdk:"tags"`
	Secret        types.String `tfsdk:"secret"`
	SecretVersion types.String `tfsdk:"secret_version"`
	Enabled       types.Bool   `tfsdk:"enabled"`
	HasSecret     types.Bool   `tfsdk:"has_secret"`
	SecretSuffix  types.String `tfsdk:"secret_suffix"`
	CreatedAt     types.String `tfsdk:"created_at"`
	UpdatedAt     types.String `tfsdk:"updated_at"`
}

// set copies a read onto the model. `secret_wo` is write-only and always null
// in state; `secret_wo_version` is left alone, since the server never returns it.
func (m *destinationModel) set(ctx context.Context, read *destinationRead, diags *diag.Diagnostics) {
	var cfg destinationConfig
	if len(read.Config) > 0 {
		if err := json.Unmarshal(read.Config, &cfg); err != nil {
			diags.AddError("AI Reserve returned an unreadable destination config", err.Error())
			return
		}
	}
	m.ID = types.StringValue(read.ID)
	m.Kind = types.StringValue(read.Kind)
	m.Name = types.StringValue(read.Name)
	m.Secret = types.StringNull()
	m.Endpoint = stringOrNull(cfg.Endpoint)
	m.AuthHeader = stringOrNull(cfg.AuthHeader)
	m.LangfuseProjectID = stringOrNull(cfg.LangfuseProjectID)
	m.URL = stringOrNull(cfg.URL)
	m.Site = stringOrNull(cfg.Site)
	m.Service = stringOrNull(cfg.Service)
	if cfg.Tags == nil {
		m.Tags = types.ListNull(types.StringType)
	} else {
		values := make([]attr.Value, 0, len(cfg.Tags))
		for _, tag := range cfg.Tags {
			values = append(values, types.StringValue(tag))
		}
		list, d := types.ListValue(types.StringType, values)
		diags.Append(d...)
		m.Tags = list
	}
	m.BaseURL = stringOrNull(cfg.BaseURL)
	m.PublicKey = stringOrNull(cfg.PublicKey)
	m.Bucket = stringOrNull(cfg.Bucket)
	m.Region = stringOrNull(cfg.Region)
	m.Prefix = prefixOrPrior(m.Prefix, cfg.Prefix)
	m.Project = stringOrNull(cfg.Project)
	m.Enabled = types.BoolValue(read.Enabled)
	m.SamplingRate = types.Float64Value(1) // null (or absent on older servers) means every matching event
	if read.SamplingRate != nil {
		m.SamplingRate = types.Float64Value(*read.SamplingRate)
	}
	m.AllowedWorkspaceIDs = filterSet(ctx, read.AllowedWorkspaceIDs, diags)
	m.AllowedTeamIDs = filterSet(ctx, read.AllowedTeamIDs, diags)
	m.AllowedAPIKeyIDs = filterSet(ctx, read.AllowedAPIKeyIDs, diags)
	m.AllowedModels = filterSet(ctx, read.AllowedModels, diags)
	m.HasSecret = types.BoolValue(read.HasSecret)
	m.SecretSuffix = stringOrNull(read.SecretSuffix)
	m.CreatedAt = types.StringValue(read.CreatedAt)
	m.UpdatedAt = types.StringValue(read.UpdatedAt)
}

// Filters are independent of the kind-specific config. Updates are patches:
// omit unchanged dimensions and send null only to remove a restriction.
func (m *destinationModel) filters(ctx context.Context, input map[string]any, prior *destinationModel, diags *diag.Diagnostics) {
	if prior == nil {
		prior = &destinationModel{
			AllowedWorkspaceIDs: types.SetNull(types.StringType),
			AllowedTeamIDs:      types.SetNull(types.StringType),
			AllowedAPIKeyIDs:    types.SetNull(types.StringType),
			AllowedModels:       types.SetNull(types.StringType),
		}
	}
	if !m.AllowedWorkspaceIDs.Equal(prior.AllowedWorkspaceIDs) {
		putFilter(ctx, input, "allowedWorkspaceIds", m.AllowedWorkspaceIDs, diags)
	}
	if !m.AllowedTeamIDs.Equal(prior.AllowedTeamIDs) {
		putFilter(ctx, input, "allowedTeamIds", m.AllowedTeamIDs, diags)
	}
	if !m.AllowedAPIKeyIDs.Equal(prior.AllowedAPIKeyIDs) {
		putFilter(ctx, input, "allowedApiKeyIds", m.AllowedAPIKeyIDs, diags)
	}
	if !m.AllowedModels.Equal(prior.AllowedModels) {
		putFilter(ctx, input, "allowedModels", m.AllowedModels, diags)
	}
}

// Use the same wire names when building a patch and recording its effects.
func (m *destinationModel) stringSettings() map[string]*types.String {
	return map[string]*types.String{
		"endpoint": &m.Endpoint, "authHeader": &m.AuthHeader, "url": &m.URL,
		"site": &m.Site, "service": &m.Service, "baseUrl": &m.BaseURL,
		"publicKey": &m.PublicKey, "bucket": &m.Bucket, "region": &m.Region,
		"prefix": &m.Prefix, "project": &m.Project,
	}
}

// settings puts the kind's flat fields on an op input, as the ops take them.
func (m *destinationModel) settings(ctx context.Context, input map[string]any, diags *diag.Diagnostics) {
	for field, value := range m.stringSettings() {
		optionalString(input, field, *value)
	}
	if !m.Tags.IsNull() && !m.Tags.IsUnknown() {
		var tags []string
		diags.Append(m.Tags.ElementsAs(ctx, &tags, false)...)
		input["tags"] = tags
	}
}

type destinationResource struct {
	client *admin.Client
}

var (
	_ resource.Resource                 = (*destinationResource)(nil)
	_ resource.ResourceWithConfigure    = (*destinationResource)(nil)
	_ resource.ResourceWithImportState  = (*destinationResource)(nil)
	_ resource.ResourceWithUpgradeState = (*destinationResource)(nil)
)

func newTraceExportDestinationResource() resource.Resource { return &destinationResource{} }

func (r *destinationResource) Metadata(_ context.Context, req resource.MetadataRequest, resp *resource.MetadataResponse) {
	resp.TypeName = req.ProviderTypeName + "_trace_export_destination"
}

// destinationSchemaVersion is bumped whenever a state written by an earlier
// release needs rewriting; UpgradeState carries each older version forward.
const destinationSchemaVersion = 1

func (r *destinationResource) Schema(_ context.Context, _ resource.SchemaRequest, resp *resource.SchemaResponse) {
	resp.Schema = destinationSchema("secret_wo", "secret_wo_version", destinationSchemaVersion)
}

// UpgradeState rewrites a 0.1.0 state (version 0), whose write-only pair was
// `secret` / `secret_version`, into the current names. The secret itself was
// never in state, so only the version string moves.
func (r *destinationResource) UpgradeState(_ context.Context) map[int64]resource.StateUpgrader {
	priorSchema := destinationSchema("secret", "secret_version", 0)
	return map[int64]resource.StateUpgrader{
		0: {
			PriorSchema: &priorSchema,
			StateUpgrader: func(ctx context.Context, req resource.UpgradeStateRequest, resp *resource.UpgradeStateResponse) {
				var prior destinationModelV0
				resp.Diagnostics.Append(req.State.Get(ctx, &prior)...)
				if resp.Diagnostics.HasError() {
					return
				}
				upgraded := destinationModel{
					ID:                  prior.ID,
					Kind:                prior.Kind,
					Name:                prior.Name,
					Endpoint:            prior.Endpoint,
					AuthHeader:          prior.AuthHeader,
					LangfuseProjectID:   types.StringNull(),
					URL:                 prior.URL,
					Site:                prior.Site,
					Service:             prior.Service,
					Tags:                prior.Tags,
					BaseURL:             types.StringNull(),
					PublicKey:           types.StringNull(),
					Bucket:              types.StringNull(),
					Region:              types.StringNull(),
					Prefix:              types.StringNull(),
					Project:             types.StringNull(),
					Secret:              types.StringNull(),
					SecretVersion:       prior.SecretVersion,
					Enabled:             prior.Enabled,
					SamplingRate:        types.Float64Value(1),
					AllowedWorkspaceIDs: types.SetNull(types.StringType),
					AllowedTeamIDs:      types.SetNull(types.StringType),
					AllowedAPIKeyIDs:    types.SetNull(types.StringType),
					AllowedModels:       types.SetNull(types.StringType),
					HasSecret:           prior.HasSecret,
					SecretSuffix:        prior.SecretSuffix,
					CreatedAt:           prior.CreatedAt,
					UpdatedAt:           prior.UpdatedAt,
				}
				resp.Diagnostics.Append(resp.State.Set(ctx, upgraded)...)
			},
		},
	}
}

// destinationSchema builds the resource schema with the given names for the
// write-only secret and its version trigger, so the current schema and the
// prior one UpgradeState decodes come from one definition.
func destinationSchema(secretAttr, versionAttr string, version int64) schema.Schema {
	built := destinationSchemaAt(secretAttr, versionAttr, version)
	if version == 0 {
		// The 0.1.0 shape predates langfuse, s3, langsmith and trace selection.
		// A prior schema has to match what that release wrote.
		for _, added := range append([]string{"langfuse_project_id", "base_url", "public_key", "bucket", "region", "prefix", "project"}, destinationFilters...) {
			delete(built.Attributes, added)
		}
	}
	return built
}

func destinationSchemaAt(secretAttr, versionAttr string, version int64) schema.Schema {
	return schema.Schema{
		Version: version,
		MarkdownDescription: "A trace export destination (`add_trace_export_destination`, " +
			"`update_trace_export_destination`, `set_trace_export_destination_enabled`, " +
			"`remove_trace_export_destination`): where the gateway sends metadata-only events for selected requests. " +
			"All kinds support sampling and filters. A filter omitted at creation is unrestricted. Importing a " +
			"destination without declaring its sampling rate or filters preserves them. `" + secretAttr + "` is write-only: it is sent " +
			"to the server, stored encrypted there, never read back and not kept in state; to rotate it, " +
			"change `" + versionAttr + "` alongside the new value.",
		Attributes: map[string]schema.Attribute{
			"id": schema.StringAttribute{
				Computed:      true,
				PlanModifiers: []planmodifier.String{stringplanmodifier.UseStateForUnknown()},
			},
			"kind": schema.StringAttribute{
				MarkdownDescription: "`otlp` (an OpenTelemetry collector), `webhook` (signed JSON batches), " +
					"`datadog` (Datadog Logs), `langfuse` (traces and generations), `s3` (hourly NDJSON objects in a " +
					"bucket) or `langsmith` (llm runs in a project). Changing it replaces the destination.",
				Required:      true,
				PlanModifiers: []planmodifier.String{stringplanmodifier.RequiresReplace()},
				Validators:    []validator.String{stringvalidator.OneOf(destinationKinds...)},
			},
			"name": schema.StringAttribute{
				MarkdownDescription: "A label for the portal.",
				Required:            true,
				Validators:          []validator.String{stringvalidator.LengthBetween(1, 100)},
			},
			"endpoint": schema.StringAttribute{
				MarkdownDescription: "otlp: collector base URL (https, public host); the gateway posts to `<endpoint>/v1/traces`. " +
					"langsmith: the API host (default `https://api.smith.langchain.com`; `https://eu.api.smith.langchain.com` " +
					"or a self-hosted one). s3: only for an S3-compatible store outside AWS (`https://host[:port]`, no path); " +
					"omit for Amazon S3.",
				Optional: true,
				Computed: true,
			},
			"auth_header": schema.StringAttribute{
				MarkdownDescription: "otlp: the header the secret is sent in (default `Authorization: Bearer`), e.g. `x-honeycomb-team`.",
				Optional:            true,
				Computed:            true,
			},
			"langfuse_project_id": schema.StringAttribute{
				MarkdownDescription: "Project ID of an imported Langfuse v4 OTLP preset. Set this in the portal. The `langfuse` ingestion API kind uses `public_key` instead.",
				Computed:            true,
			},
			"url": schema.StringAttribute{
				MarkdownDescription: "webhook: HTTPS URL that receives signed JSON batches.",
				Optional:            true,
			},
			"site": schema.StringAttribute{
				MarkdownDescription: "datadog: the Datadog site, e.g. `datadoghq.com`, `datadoghq.eu`, `us5.datadoghq.com`.",
				Optional:            true,
			},
			"service": schema.StringAttribute{
				MarkdownDescription: "datadog: `service` on every log entry (default `aireserve`).",
				Optional:            true,
				Computed:            true,
			},
			"tags": schema.ListAttribute{
				MarkdownDescription: "datadog: extra `key:value` tags.",
				ElementType:         types.StringType,
				Optional:            true,
			},
			"base_url": schema.StringAttribute{
				MarkdownDescription: "langfuse: the host as an https origin, no path or trailing slash (default " +
					"`https://cloud.langfuse.com`; `https://us.cloud.langfuse.com` or a self-hosted instance). The " +
					"gateway posts to `<base_url>/api/public/ingestion`. Changing the host or public key requires the matching secret and a new version.",
				Optional:   true,
				Computed:   true,
				Validators: []validator.String{stringvalidator.RegexMatches(httpsOriginPattern, "must be an https origin with no path or trailing slash, e.g. https://cloud.langfuse.com")},
			},
			"public_key": schema.StringAttribute{
				MarkdownDescription: "langfuse: the project's public key (`pk-lf-…`); the secret key goes in `" + secretAttr + "`.",
				Optional:            true,
			},
			"bucket": schema.StringAttribute{
				MarkdownDescription: "s3: the bucket name, lowercase as AWS shows it.",
				Optional:            true,
			},
			"region": schema.StringAttribute{
				MarkdownDescription: "s3: the bucket's region (`us-east-1`), or an S3-compatible store's signing region (`auto`) when `endpoint` is set.",
				Optional:            true,
			},
			"prefix": schema.StringAttribute{
				MarkdownDescription: "s3: the key prefix the hourly folders go under (default `aireserve-traces/`). The server " +
					"stores it folder-style (no leading slash, one trailing slash); state keeps the value as declared " +
					"while it names the same folder. Objects land at `<prefix>YYYY/MM/DD/HH/<batch_id>.ndjson`.",
				Optional: true,
				Computed: true,
			},
			"project": schema.StringAttribute{
				MarkdownDescription: "langsmith: the tracing project runs are filed under.",
				Optional:            true,
			},
			secretAttr: schema.StringAttribute{
				MarkdownDescription: "The destination's auth secret: the collector token (otlp, optional), the " +
					"webhook signing secret (16+ characters), the Datadog API key, the Langfuse secret key " +
					"(`sk-lf-…`), the S3 credential as one string `ACCESS_KEY_ID:SECRET_ACCESS_KEY`, or the " +
					"LangSmith API key (`lsv2_…`); required for every kind but otlp. " +
					"Write-only (Terraform 1.11.1+): sent on create and whenever `" + versionAttr + "` changes, " +
					"stored encrypted on the server, never read back, and never in plan or state. Supply it " +
					"from an ephemeral variable or an ephemeral resource.",
				Optional:  true,
				Sensitive: true,
				WriteOnly: true,
			},
			versionAttr: schema.StringAttribute{
				MarkdownDescription: "Any string; change it together with `" + secretAttr + "` to have the new value sent. " +
					"A changed `" + secretAttr + "` alone is invisible to the plan, because the value is write-only.",
				Optional: true,
			},
			"enabled": schema.BoolAttribute{
				MarkdownDescription: "`false` creates a paused destination. Disabling pauses delivery before other edits; " +
					"enabling resumes it only after edits succeed. Defaults to `true` at creation. Omit to keep the current setting.",
				Optional:      true,
				Computed:      true,
				PlanModifiers: []planmodifier.Bool{filterPlan{}},
			},
			"sampling_rate": schema.Float64Attribute{
				MarkdownDescription: "Fraction of matching events to export, from `0` (none) to `1` (all). " +
					"Defaults to `1` at creation and when removing a rate previously applied by Terraform.",
				Optional:      true,
				Computed:      true,
				PlanModifiers: []planmodifier.Float64{filterPlan{}},
				Validators:    []validator.Float64{float64validator.Between(0, 1)},
			},
			"allowed_workspace_ids": trafficFilter("Only requests owned by these credential workspaces. Use the default workspace UUID to include keyless requests. All configured filters must match.", credentialWorkspaceIDCheck),
			"allowed_team_ids":      trafficFilter("Match the team recorded on the usage event, not other teams that grant workspace access.", credentialWorkspaceIDCheck),
			"allowed_api_key_ids":   trafficFilter("Export events only for these API key IDs, not their secrets.", credentialWorkspaceIDCheck),
			"allowed_models":        trafficFilter("Export events only for these served model IDs.", filterModelID),
			"has_secret":            schema.BoolAttribute{MarkdownDescription: "Whether the server holds a secret for it.", Computed: true},
			"secret_suffix":         schema.StringAttribute{MarkdownDescription: "The stored secret's last characters, for recognition.", Computed: true},
			"created_at":            schema.StringAttribute{Computed: true},
			"updated_at":            schema.StringAttribute{Computed: true},
		},
	}
}

func (r *destinationResource) Configure(_ context.Context, req resource.ConfigureRequest, resp *resource.ConfigureResponse) {
	r.client = clientFrom(req.ProviderData, &resp.Diagnostics)
}

func (r *destinationResource) Create(ctx context.Context, req resource.CreateRequest, resp *resource.CreateResponse) {
	var plan, config destinationModel
	resp.Diagnostics.Append(req.Plan.Get(ctx, &plan)...)
	resp.Diagnostics.Append(req.Config.Get(ctx, &config)...)
	if resp.Diagnostics.HasError() {
		return
	}
	input := map[string]any{"kind": plan.Kind.ValueString(), "name": plan.Name.ValueString()}
	plan.settings(ctx, input, &resp.Diagnostics)
	plan.filters(ctx, input, nil, &resp.Diagnostics)
	optionalFloat64(input, "samplingRate", config.SamplingRate)
	if !plan.Enabled.ValueBool() {
		input["enabled"] = false
	}
	// A write-only value lives only in the configuration, never in the plan.
	optionalString(input, "secret", config.Secret)
	if resp.Diagnostics.HasError() {
		return
	}
	var created struct {
		ID string `json:"id"`
	}
	if _, ok := call(ctx, r.client, "add_trace_export_destination", input, &created, &resp.Diagnostics); !ok {
		return
	}
	plan.ID = types.StringValue(created.ID)
	resp.Diagnostics.Append(resp.State.Set(ctx, &plan)...)
	rememberFilters(ctx, req.Config, resp.Private, &resp.Diagnostics, destinationFilters...)
	if resp.Diagnostics.HasError() {
		return
	}
	r.finish(ctx, &plan, &resp.Diagnostics, &resp.State)
}

func (r *destinationResource) Read(ctx context.Context, req resource.ReadRequest, resp *resource.ReadResponse) {
	var state destinationModel
	resp.Diagnostics.Append(req.State.Get(ctx, &state)...)
	if resp.Diagnostics.HasError() {
		return
	}
	var read destinationRead
	_, err := r.client.Call(ctx, "get_trace_export_destination", map[string]any{"destinationId": state.ID.ValueString()}, &read)
	if admin.IsNotFound(err) {
		resp.State.RemoveResource(ctx)
		return
	}
	if err != nil {
		resp.Diagnostics.AddError("AI Reserve get_trace_export_destination failed", err.Error())
		return
	}
	state.set(ctx, &read, &resp.Diagnostics)
	resp.Diagnostics.Append(resp.State.Set(ctx, &state)...)
}

func (r *destinationResource) Update(ctx context.Context, req resource.UpdateRequest, resp *resource.UpdateResponse) {
	// An update can commit several independent writes. A retry without refresh
	// must see exactly the writes that succeeded, never the whole pending plan.
	resp.State = req.State
	var plan, state, config destinationModel
	resp.Diagnostics.Append(req.Plan.Get(ctx, &plan)...)
	resp.Diagnostics.Append(req.State.Get(ctx, &state)...)
	resp.Diagnostics.Append(req.Config.Get(ctx, &config)...)
	if resp.Diagnostics.HasError() {
		return
	}
	id := state.ID.ValueString()

	input := map[string]any{"destinationId": id}
	if !plan.Name.Equal(state.Name) {
		input["name"] = plan.Name.ValueString()
	}
	plan.filters(ctx, input, &state, &resp.Diagnostics)
	if known(plan.SamplingRate) && !plan.SamplingRate.Equal(state.SamplingRate) {
		// The effective default is 1, but dropping a configured rate clears
		// the stored override with null. Omitting it would keep the old rate.
		input["samplingRate"] = nil
		optionalFloat64(input, "samplingRate", config.SamplingRate)
	}
	// An unconfigured, computed setting becomes unknown on any change.
	// A filter edit must not also resubmit the destination's connection.
	changed := func(after, before attr.Value) bool { return !after.IsUnknown() && !after.Equal(before) }
	settingsChanged := changed(plan.Endpoint, state.Endpoint) || changed(plan.AuthHeader, state.AuthHeader) ||
		changed(plan.URL, state.URL) || changed(plan.Site, state.Site) || changed(plan.Service, state.Service) ||
		changed(plan.Tags, state.Tags) || changed(plan.BaseURL, state.BaseURL) || changed(plan.PublicKey, state.PublicKey) ||
		changed(plan.Bucket, state.Bucket) || changed(plan.Region, state.Region) || changed(plan.Prefix, state.Prefix) ||
		changed(plan.Project, state.Project)
	if settingsChanged {
		plan.settings(ctx, input, &resp.Diagnostics)
	}
	// The secret is write-only, so only its version says whether a new value
	// should go out: on a version change the configured secret is sent, or,
	// with no secret configured, the stored one is cleared (otlp only).
	if known(plan.SecretVersion) && !plan.SecretVersion.Equal(state.SecretVersion) {
		if config.Secret.IsNull() {
			input["clearSecret"] = true
		} else {
			input["secret"] = config.Secret.ValueString()
		}
	}
	if resp.Diagnostics.HasError() {
		return
	}
	// Keep delivery paused throughout a combined edit and toggle. A failed
	// edit must not resume delivery with the previous selection or secret.
	toggle := !plan.Enabled.Equal(state.Enabled)
	setEnabled := func() bool {
		input := map[string]any{"destinationId": id, "enabled": plan.Enabled.ValueBool()}
		if _, ok := call(ctx, r.client, "set_trace_export_destination_enabled", input, nil, &resp.Diagnostics); !ok {
			return false
		}
		state.Enabled = plan.Enabled
		resp.Diagnostics.Append(resp.State.Set(ctx, &state)...)
		return !resp.Diagnostics.HasError()
	}
	if toggle && !plan.Enabled.ValueBool() && !setEnabled() {
		return
	}
	if len(input) > 1 {
		if _, ok := call(ctx, r.client, "update_trace_export_destination", input, nil, &resp.Diagnostics); !ok {
			return
		}
		state.recordEdit(&plan, input)
		resp.Diagnostics.Append(resp.State.Set(ctx, &state)...)
	}
	// The selection is now committed. Keep ownership even if resuming
	// delivery or reading back the destination subsequently fails.
	rememberFilters(ctx, req.Config, resp.Private, &resp.Diagnostics, destinationFilters...)
	if resp.Diagnostics.HasError() {
		return
	}
	if toggle && plan.Enabled.ValueBool() && !setEnabled() {
		return
	}
	r.finish(ctx, &plan, &resp.Diagnostics, &resp.State)
}

func (r *destinationResource) Delete(ctx context.Context, req resource.DeleteRequest, resp *resource.DeleteResponse) {
	var state destinationModel
	resp.Diagnostics.Append(req.State.Get(ctx, &state)...)
	if resp.Diagnostics.HasError() {
		return
	}
	_, err := r.client.Call(ctx, "remove_trace_export_destination", map[string]any{"destinationId": state.ID.ValueString()}, nil)
	if err != nil && !admin.IsNotFound(err) {
		resp.Diagnostics.AddError("AI Reserve remove_trace_export_destination failed", err.Error())
	}
}

func (r *destinationResource) ImportState(ctx context.Context, req resource.ImportStateRequest, resp *resource.ImportStateResponse) {
	resource.ImportStatePassthroughID(ctx, path.Root("id"), req, resp)
}

// The edit returns no row. Keep the prior computed values for settings not
// sent, including connection defaults that are unknown in an update plan.
func (m *destinationModel) recordEdit(plan *destinationModel, input map[string]any) {
	m.Name = plan.Name
	for field, dest := range m.stringSettings() {
		if value, sent := input[field].(string); sent {
			*dest = types.StringValue(value)
		}
	}
	if _, sent := input["tags"]; sent {
		m.Tags = plan.Tags
	}
	if _, sent := input["samplingRate"]; sent {
		m.SamplingRate = plan.SamplingRate
	}
	// filters sends every changed set, including explicit clears.
	m.AllowedWorkspaceIDs = plan.AllowedWorkspaceIDs
	m.AllowedTeamIDs = plan.AllowedTeamIDs
	m.AllowedAPIKeyIDs = plan.AllowedAPIKeyIDs
	m.AllowedModels = plan.AllowedModels
	if _, sent := input["secret"]; sent || input["clearSecret"] == true {
		m.SecretVersion = plan.SecretVersion
		m.HasSecret = types.BoolValue(sent)
		m.SecretSuffix = types.StringNull() // Only the readback supplies the new suffix.
	}
}

// finish reads the row back and writes it as state, keeping the plan's
// secret and version since the server never returns them.
func (r *destinationResource) finish(ctx context.Context, plan *destinationModel, diags *diag.Diagnostics, state stateSetter) {
	var read destinationRead
	if _, ok := call(ctx, r.client, "get_trace_export_destination", map[string]any{"destinationId": plan.ID.ValueString()}, &read, diags); !ok {
		return
	}
	plan.set(ctx, &read, diags)
	if diags.HasError() {
		return
	}
	diags.Append(state.Set(ctx, plan)...)
}

type stateSetter interface {
	Set(ctx context.Context, val any) diag.Diagnostics
}

// httpsOriginPattern is a URL with a scheme and host only, as the server
// stores a Langfuse base URL; a path or trailing slash would be dropped
// there and show up as a diff here.
var httpsOriginPattern = regexp.MustCompile(`^https://[^/\s]+$`)

// prefixOrPrior maps the stored S3 prefix onto state. The server stores the
// prefix folder-style (no leading slash, one trailing slash), so a declared
// `llm/traces` comes back as `llm/traces/`; the declared form is kept while
// it names the same folder, and a prefix changed elsewhere reads as drift.
func prefixOrPrior(prior types.String, stored *string) types.String {
	if stored == nil {
		return types.StringNull()
	}
	if known(prior) && folderPrefix(prior.ValueString()) == *stored {
		return prior
	}
	return types.StringValue(*stored)
}

const defaultTracePrefix = "aireserve-traces/"

// folderPrefix is the server's rule for an S3 prefix.
func folderPrefix(prefix string) string {
	prefix = strings.Trim(strings.TrimSpace(prefix), "/")
	if prefix == "" {
		return defaultTracePrefix
	}
	return prefix + "/"
}
