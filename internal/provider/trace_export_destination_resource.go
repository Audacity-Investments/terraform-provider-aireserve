package provider

import (
	"context"
	"encoding/json"

	"github.com/hashicorp/terraform-plugin-framework-validators/stringvalidator"
	"github.com/hashicorp/terraform-plugin-framework/attr"
	"github.com/hashicorp/terraform-plugin-framework/diag"
	"github.com/hashicorp/terraform-plugin-framework/path"
	"github.com/hashicorp/terraform-plugin-framework/resource"
	"github.com/hashicorp/terraform-plugin-framework/resource/schema"
	"github.com/hashicorp/terraform-plugin-framework/resource/schema/booldefault"
	"github.com/hashicorp/terraform-plugin-framework/resource/schema/planmodifier"
	"github.com/hashicorp/terraform-plugin-framework/resource/schema/stringplanmodifier"
	"github.com/hashicorp/terraform-plugin-framework/schema/validator"
	"github.com/hashicorp/terraform-plugin-framework/types"

	"github.com/Audacity-Investments/terraform-provider-aireserve/internal/admin"
)

// destinationRead is get_trace_export_destination's data payload. Config is
// the kind's settings as stored; the secret is never in it.
type destinationRead struct {
	ID           string          `json:"id"`
	Kind         string          `json:"kind"`
	Name         string          `json:"name"`
	Config       json.RawMessage `json:"config"`
	Enabled      bool            `json:"enabled"`
	HasSecret    bool            `json:"hasSecret"`
	SecretSuffix *string         `json:"secretSuffix"`
	CreatedAt    string          `json:"createdAt"`
	UpdatedAt    string          `json:"updatedAt"`
}

type destinationConfig struct {
	Endpoint   *string  `json:"endpoint,omitempty"`
	AuthHeader *string  `json:"authHeader,omitempty"`
	URL        *string  `json:"url,omitempty"`
	Site       *string  `json:"site,omitempty"`
	Service    *string  `json:"service,omitempty"`
	Tags       []string `json:"tags,omitempty"`
}

type destinationModel struct {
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

// set copies a read onto the model. `secret` is write-only and always null in
// state; `secret_version` is left alone, since the server never returns it.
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
	m.Enabled = types.BoolValue(read.Enabled)
	m.HasSecret = types.BoolValue(read.HasSecret)
	m.SecretSuffix = stringOrNull(read.SecretSuffix)
	m.CreatedAt = types.StringValue(read.CreatedAt)
	m.UpdatedAt = types.StringValue(read.UpdatedAt)
}

// settings puts the kind's flat fields on an op input, as the ops take them.
func (m *destinationModel) settings(ctx context.Context, input map[string]any, diags *diag.Diagnostics) {
	optionalString(input, "endpoint", m.Endpoint)
	optionalString(input, "authHeader", m.AuthHeader)
	optionalString(input, "url", m.URL)
	optionalString(input, "site", m.Site)
	optionalString(input, "service", m.Service)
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
	_ resource.Resource                = (*destinationResource)(nil)
	_ resource.ResourceWithConfigure   = (*destinationResource)(nil)
	_ resource.ResourceWithImportState = (*destinationResource)(nil)
)

func newTraceExportDestinationResource() resource.Resource { return &destinationResource{} }

func (r *destinationResource) Metadata(_ context.Context, req resource.MetadataRequest, resp *resource.MetadataResponse) {
	resp.TypeName = req.ProviderTypeName + "_trace_export_destination"
}

func (r *destinationResource) Schema(_ context.Context, _ resource.SchemaRequest, resp *resource.SchemaResponse) {
	resp.Schema = schema.Schema{
		MarkdownDescription: "A trace export destination (`add_trace_export_destination`, " +
			"`update_trace_export_destination`, `set_trace_export_destination_enabled`, " +
			"`remove_trace_export_destination`): where the gateway pushes one metadata-only event per settled " +
			"request. One resource, one `kind`, with that kind's settings. `secret` is write-only: it is sent " +
			"to the server, stored encrypted there, never read back and not kept in state; to rotate it, " +
			"change `secret_version` alongside the new value.",
		Attributes: map[string]schema.Attribute{
			"id": schema.StringAttribute{
				Computed:      true,
				PlanModifiers: []planmodifier.String{stringplanmodifier.UseStateForUnknown()},
			},
			"kind": schema.StringAttribute{
				MarkdownDescription: "`otlp` (an OpenTelemetry collector), `webhook` (signed JSON batches) or " +
					"`datadog` (Datadog Logs). Changing it replaces the destination.",
				Required:      true,
				PlanModifiers: []planmodifier.String{stringplanmodifier.RequiresReplace()},
				Validators:    []validator.String{stringvalidator.OneOf("otlp", "webhook", "datadog")},
			},
			"name": schema.StringAttribute{
				MarkdownDescription: "A label for the portal.",
				Required:            true,
				Validators:          []validator.String{stringvalidator.LengthBetween(1, 100)},
			},
			"endpoint": schema.StringAttribute{
				MarkdownDescription: "otlp: collector base URL (https, public host); the gateway posts to `<endpoint>/v1/traces`.",
				Optional:            true,
			},
			"auth_header": schema.StringAttribute{
				MarkdownDescription: "otlp: the header the secret is sent in (default `Authorization: Bearer`), e.g. `x-honeycomb-team`.",
				Optional:            true,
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
			"secret": schema.StringAttribute{
				MarkdownDescription: "The destination's auth secret: the collector token (otlp, optional), the " +
					"webhook signing secret (16+ characters, required) or the Datadog API key (required). " +
					"Write-only (Terraform 1.11+): sent on create and whenever `secret_version` changes, " +
					"stored encrypted on the server, never read back, and never in plan or state.",
				Optional:  true,
				Sensitive: true,
				WriteOnly: true,
			},
			"secret_version": schema.StringAttribute{
				MarkdownDescription: "Any string; change it together with `secret` to have the new value sent. " +
					"A changed `secret` alone is invisible to the plan, because the value is write-only.",
				Optional: true,
			},
			"enabled": schema.BoolAttribute{
				MarkdownDescription: "`false` pauses delivery; settings and secret are kept.",
				Optional:            true,
				Computed:            true,
				Default:             booldefault.StaticBool(true),
			},
			"has_secret":    schema.BoolAttribute{MarkdownDescription: "Whether the server holds a secret for it.", Computed: true},
			"secret_suffix": schema.StringAttribute{MarkdownDescription: "The stored secret's last characters, for recognition.", Computed: true},
			"created_at":    schema.StringAttribute{Computed: true},
			"updated_at":    schema.StringAttribute{Computed: true},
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
	if resp.Diagnostics.HasError() {
		return
	}
	if !plan.Enabled.ValueBool() && !r.setEnabled(ctx, created.ID, false, &resp.Diagnostics) {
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
	settingsChanged := !plan.Endpoint.Equal(state.Endpoint) || !plan.AuthHeader.Equal(state.AuthHeader) ||
		!plan.URL.Equal(state.URL) || !plan.Site.Equal(state.Site) || !plan.Service.Equal(state.Service) ||
		!plan.Tags.Equal(state.Tags)
	if settingsChanged {
		plan.settings(ctx, input, &resp.Diagnostics)
	}
	// The secret is write-only, so only its version says whether a new value
	// should go out: on a version change the configured secret is sent, or,
	// with no secret configured, the stored one is cleared (otlp only).
	if !plan.SecretVersion.Equal(state.SecretVersion) {
		if config.Secret.IsNull() {
			input["clearSecret"] = true
		} else {
			input["secret"] = config.Secret.ValueString()
		}
	}
	if resp.Diagnostics.HasError() {
		return
	}
	if len(input) > 1 {
		if _, ok := call(ctx, r.client, "update_trace_export_destination", input, nil, &resp.Diagnostics); !ok {
			return
		}
	}
	if !plan.Enabled.Equal(state.Enabled) && !r.setEnabled(ctx, id, plan.Enabled.ValueBool(), &resp.Diagnostics) {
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

func (r *destinationResource) setEnabled(ctx context.Context, id string, enabled bool, diags *diag.Diagnostics) bool {
	input := map[string]any{"destinationId": id, "enabled": enabled}
	_, ok := call(ctx, r.client, "set_trace_export_destination_enabled", input, nil, diags)
	return ok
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
