package provider

import (
	"context"
	"strings"
	"unicode"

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

// orgTextRead is one of the two organization texts as get_org_settings
// returns it.
type orgTextRead struct {
	Text    *string `json:"text"`
	Enabled bool    `json:"enabled"`
	Active  bool    `json:"active"`
}

// orgSettingsRead is get_org_settings' data payload.
type orgSettingsRead struct {
	Context        orgTextRead `json:"context"`
	Instructions   orgTextRead `json:"instructions"`
	ContentLogging struct {
		Enabled bool `json:"enabled"`
	} `json:"contentLogging"`
	ContentRetentionDays *int64 `json:"contentRetentionDays"`
	DataRules            struct {
		ZeroRetentionOnly                bool `json:"zeroRetentionOnly"`
		PrcModelsBlocked                 bool `json:"prcModelsBlocked"`
		TrainingModelsBlocked            bool `json:"trainingModelsBlocked"`
		UnverifiedRetentionModelsBlocked bool `json:"unverifiedRetentionModelsBlocked"`
	} `json:"dataRules"`
	CompactionDefault bool `json:"compactionDefault"`
}

type orgSettingsModel struct {
	ID                               types.String `tfsdk:"id"`
	Context                          types.String `tfsdk:"context"`
	ContextEnabled                   types.Bool   `tfsdk:"context_enabled"`
	ContextActive                    types.Bool   `tfsdk:"context_active"`
	Instructions                     types.String `tfsdk:"instructions"`
	InstructionsEnabled              types.Bool   `tfsdk:"instructions_enabled"`
	InstructionsActive               types.Bool   `tfsdk:"instructions_active"`
	ContentLoggingEnabled            types.Bool   `tfsdk:"content_logging_enabled"`
	ContentRetentionDays             types.Int64  `tfsdk:"content_retention_days"`
	CompactionDefault                types.Bool   `tfsdk:"compaction_default"`
	ZeroRetentionOnly                types.Bool   `tfsdk:"zero_retention_only"`
	PrcModelsBlocked                 types.Bool   `tfsdk:"prc_models_blocked"`
	TrainingModelsBlocked            types.Bool   `tfsdk:"training_models_blocked"`
	UnverifiedRetentionModelsBlocked types.Bool   `tfsdk:"unverified_retention_models_blocked"`
}

// noRetentionWindow is how a configuration says "keep stored content until it
// is purged by hand": the server stores that as null, which HCL cannot
// declare for an optional attribute.
const noRetentionWindow int64 = 0

// The organization text and title writes trim surrounding whitespace and
// clear a blank value. Only preserve the plan or prior state for that exact
// result, not for lossy read formatting such as an abbreviated title.
func textOrPrior(prior types.String, value *string) types.String {
	if known(prior) {
		// JavaScript trim includes the BOM but not the next-line character.
		trimmed := strings.TrimFunc(prior.ValueString(), func(r rune) bool {
			return r == '\ufeff' || (r != '\u0085' && unicode.IsSpace(r))
		})
		if (trimmed == "" && value == nil) || (trimmed != "" && value != nil && trimmed == *value) {
			return prior
		}
	}
	return stringOrNull(value)
}

func (m *orgSettingsModel) set(read *orgSettingsRead) {
	m.ID = types.StringValue(organizationID)
	m.Context = textOrPrior(m.Context, read.Context.Text)
	m.ContextEnabled = types.BoolValue(read.Context.Enabled)
	m.ContextActive = types.BoolValue(read.Context.Active)
	m.Instructions = textOrPrior(m.Instructions, read.Instructions.Text)
	m.InstructionsEnabled = types.BoolValue(read.Instructions.Enabled)
	m.InstructionsActive = types.BoolValue(read.Instructions.Active)
	m.ContentLoggingEnabled = types.BoolValue(read.ContentLogging.Enabled)
	if read.ContentRetentionDays == nil {
		m.ContentRetentionDays = types.Int64Value(noRetentionWindow)
	} else {
		m.ContentRetentionDays = types.Int64Value(*read.ContentRetentionDays)
	}
	m.CompactionDefault = types.BoolValue(read.CompactionDefault)
	m.ZeroRetentionOnly = types.BoolValue(read.DataRules.ZeroRetentionOnly)
	m.PrcModelsBlocked = types.BoolValue(read.DataRules.PrcModelsBlocked)
	m.TrainingModelsBlocked = types.BoolValue(read.DataRules.TrainingModelsBlocked)
	m.UnverifiedRetentionModelsBlocked = types.BoolValue(read.DataRules.UnverifiedRetentionModelsBlocked)
}

type orgSettingsResource struct {
	client *admin.Client
}

var (
	_ resource.Resource                = (*orgSettingsResource)(nil)
	_ resource.ResourceWithConfigure   = (*orgSettingsResource)(nil)
	_ resource.ResourceWithImportState = (*orgSettingsResource)(nil)
)

func newOrganizationSettingsResource() resource.Resource { return &orgSettingsResource{} }

func (r *orgSettingsResource) Metadata(_ context.Context, req resource.MetadataRequest, resp *resource.MetadataResponse) {
	resp.TypeName = req.ProviderTypeName + "_organization_settings"
}

func (r *orgSettingsResource) Schema(_ context.Context, _ resource.SchemaRequest, resp *resource.SchemaResponse) {
	optionalBool := func(description string) schema.BoolAttribute {
		return schema.BoolAttribute{MarkdownDescription: description, Optional: true, Computed: true}
	}
	resp.Schema = schema.Schema{
		MarkdownDescription: "The organization's own settings (read through `get_org_settings`; written with " +
			"`update_org_context`, `update_org_instructions`, `set_content_logging`, `set_content_retention`, " +
			"`set_compaction_default` and `set_org_data_rules`): the context and instructions every chat " +
			"carries, whether prompt and response text is stored and for how long, the compaction default, " +
			"and the four organization-wide data rules. A singleton, id `organization`; import with that id. " +
			"Every argument is optional and only an argument you declare is managed: one left out keeps " +
			"whatever the portal set and never shows as a change. Destroying the resource forgets it and " +
			"leaves the settings as they are.",
		Attributes: map[string]schema.Attribute{
			"id": schema.StringAttribute{
				MarkdownDescription: "Always `organization`.",
				Computed:            true,
				PlanModifiers:       []planmodifier.String{stringplanmodifier.UseStateForUnknown()},
			},
			"context": schema.StringAttribute{
				MarkdownDescription: "Organization context shared with every chat (who the organization is, what it does). `\"\"` clears it.",
				Optional:            true,
				Computed:            true,
			},
			"context_enabled": optionalBool("Whether the context is applied. It only reaches requests when it is also non-empty."),
			"context_active":  schema.BoolAttribute{MarkdownDescription: "`context_enabled` and the text is non-empty: the context reaches requests.", Computed: true},
			"instructions": schema.StringAttribute{
				MarkdownDescription: "Organization-wide chat instructions. `\"\"` clears them.",
				Optional:            true,
				Computed:            true,
			},
			"instructions_enabled":    optionalBool("Whether the instructions are applied. They only reach requests when they are also non-empty."),
			"instructions_active":     schema.BoolAttribute{MarkdownDescription: "`instructions_enabled` and the text is non-empty: the instructions reach requests.", Computed: true},
			"content_logging_enabled": optionalBool("Whether prompt and response text is stored for the organization. Turning it off stops new storage within about a minute; what is stored stays until purged or until the retention window deletes it."),
			"content_retention_days": schema.Int64Attribute{
				MarkdownDescription: "Days stored chat content is kept before the scheduled purge deletes it, 1 to 3650. `0` keeps content until it is purged by hand.",
				Optional:            true,
				Computed:            true,
				Validators:          []validator.Int64{int64validator.Between(0, 3650)},
			},
			"compaction_default":                  optionalBool("Gateway context compaction for keyless (domain sign-in) traffic; keyed traffic keeps its per-key flag. Needs a server that has `set_compaction_default`."),
			"zero_retention_only":                 optionalBool("Every text request is served by zero-retention providers only."),
			"prc_models_blocked":                  optionalBool("Refuse models served under PRC jurisdiction."),
			"training_models_blocked":             optionalBool("Refuse models whose provider may train on API inputs."),
			"unverified_retention_models_blocked": optionalBool("Refuse models whose provider's data retention cannot be turned off or verified."),
		},
	}
}

func (r *orgSettingsResource) Configure(_ context.Context, req resource.ConfigureRequest, resp *resource.ConfigureResponse) {
	r.client = clientFrom(req.ProviderData, &resp.Diagnostics)
}

func (r *orgSettingsResource) read(ctx context.Context, diags *diag.Diagnostics) (*orgSettingsRead, bool) {
	var read orgSettingsRead
	if _, ok := call(ctx, r.client, "get_org_settings", map[string]any{}, &read, diags); !ok {
		return nil, false
	}
	return &read, true
}

func (r *orgSettingsResource) finish(ctx context.Context, model *orgSettingsModel, diags *diag.Diagnostics, state stateSetter) {
	read, ok := r.read(ctx, diags)
	if !ok {
		return
	}
	model.set(read)
	diags.Append(state.Set(ctx, model)...)
}

// apply sends every declared argument whose value differs from `current`
// (the state on an update, a fresh read on create), one operation per
// setting family, in a fixed order; the first failure stops the rest.
func (r *orgSettingsResource) apply(ctx context.Context, plan, current *orgSettingsModel, diags *diag.Diagnostics) bool {
	text := func(op string, planText, curText types.String, planEnabled, curEnabled types.Bool) bool {
		input := map[string]any{}
		if known(planText) && !planText.Equal(curText) {
			input["text"] = planText.ValueString()
		}
		if known(planEnabled) && !planEnabled.Equal(curEnabled) {
			input["enabled"] = planEnabled.ValueBool()
		}
		if len(input) == 0 {
			return true
		}
		_, ok := call(ctx, r.client, op, input, nil, diags)
		return ok
	}
	if !text("update_org_context", plan.Context, current.Context, plan.ContextEnabled, current.ContextEnabled) {
		return false
	}
	if !text("update_org_instructions", plan.Instructions, current.Instructions, plan.InstructionsEnabled, current.InstructionsEnabled) {
		return false
	}
	if known(plan.ContentLoggingEnabled) && !plan.ContentLoggingEnabled.Equal(current.ContentLoggingEnabled) {
		input := map[string]any{"enabled": plan.ContentLoggingEnabled.ValueBool()}
		if _, ok := call(ctx, r.client, "set_content_logging", input, nil, diags); !ok {
			return false
		}
	}
	if known(plan.ContentRetentionDays) && !plan.ContentRetentionDays.Equal(current.ContentRetentionDays) {
		input := map[string]any{"days": nil}
		if days := plan.ContentRetentionDays.ValueInt64(); days != noRetentionWindow {
			input["days"] = days
		}
		if _, ok := call(ctx, r.client, "set_content_retention", input, nil, diags); !ok {
			return false
		}
	}
	if known(plan.CompactionDefault) && !plan.CompactionDefault.Equal(current.CompactionDefault) {
		input := map[string]any{"enabled": plan.CompactionDefault.ValueBool()}
		if _, ok := call(ctx, r.client, "set_compaction_default", input, nil, diags); !ok {
			return false
		}
	}
	rules := map[string]any{}
	rule := func(key string, planValue, curValue types.Bool) {
		if known(planValue) && !planValue.Equal(curValue) {
			rules[key] = planValue.ValueBool()
		}
	}
	rule("zeroRetentionOnly", plan.ZeroRetentionOnly, current.ZeroRetentionOnly)
	rule("prcModelsBlocked", plan.PrcModelsBlocked, current.PrcModelsBlocked)
	rule("trainingModelsBlocked", plan.TrainingModelsBlocked, current.TrainingModelsBlocked)
	rule("unverifiedRetentionModelsBlocked", plan.UnverifiedRetentionModelsBlocked, current.UnverifiedRetentionModelsBlocked)
	if len(rules) > 0 {
		if _, ok := call(ctx, r.client, "set_org_data_rules", rules, nil, diags); !ok {
			return false
		}
	}
	return true
}

func (r *orgSettingsResource) Create(ctx context.Context, req resource.CreateRequest, resp *resource.CreateResponse) {
	var plan orgSettingsModel
	resp.Diagnostics.Append(req.Plan.Get(ctx, &plan)...)
	if resp.Diagnostics.HasError() {
		return
	}
	// The settings always exist: create adopts them and writes only what the
	// configuration declares differently.
	read, ok := r.read(ctx, &resp.Diagnostics)
	if !ok {
		return
	}
	var current orgSettingsModel
	current.set(read)
	if !r.apply(ctx, &plan, &current, &resp.Diagnostics) {
		return
	}
	r.finish(ctx, &plan, &resp.Diagnostics, &resp.State)
}

func (r *orgSettingsResource) Read(ctx context.Context, req resource.ReadRequest, resp *resource.ReadResponse) {
	var state orgSettingsModel
	resp.Diagnostics.Append(req.State.Get(ctx, &state)...)
	if resp.Diagnostics.HasError() {
		return
	}
	r.finish(ctx, &state, &resp.Diagnostics, &resp.State)
}

func (r *orgSettingsResource) Update(ctx context.Context, req resource.UpdateRequest, resp *resource.UpdateResponse) {
	var plan, state orgSettingsModel
	resp.Diagnostics.Append(req.Plan.Get(ctx, &plan)...)
	resp.Diagnostics.Append(req.State.Get(ctx, &state)...)
	if resp.Diagnostics.HasError() {
		return
	}
	if !r.apply(ctx, &plan, &state, &resp.Diagnostics) {
		return
	}
	r.finish(ctx, &plan, &resp.Diagnostics, &resp.State)
}

// Delete forgets the resource. The settings are the organization's whether
// or not Terraform manages them, and no default is safe to restore (turning
// content logging on, or a data rule off, is a decision, not a cleanup).
func (r *orgSettingsResource) Delete(_ context.Context, _ resource.DeleteRequest, _ *resource.DeleteResponse) {
}

func (r *orgSettingsResource) ImportState(ctx context.Context, req resource.ImportStateRequest, resp *resource.ImportStateResponse) {
	if req.ID != organizationID {
		resp.Diagnostics.AddError("Unexpected import id", "The organization settings are a singleton; import them as `"+organizationID+"`.")
		return
	}
	resp.Diagnostics.Append(resp.State.SetAttribute(ctx, path.Root("id"), organizationID)...)
}
