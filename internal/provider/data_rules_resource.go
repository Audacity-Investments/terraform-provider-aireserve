package provider

import (
	"context"

	"github.com/hashicorp/terraform-plugin-framework-validators/stringvalidator"
	"github.com/hashicorp/terraform-plugin-framework/attr"
	"github.com/hashicorp/terraform-plugin-framework/diag"
	"github.com/hashicorp/terraform-plugin-framework/path"
	"github.com/hashicorp/terraform-plugin-framework/resource"
	"github.com/hashicorp/terraform-plugin-framework/resource/schema"
	"github.com/hashicorp/terraform-plugin-framework/resource/schema/planmodifier"
	"github.com/hashicorp/terraform-plugin-framework/resource/schema/stringdefault"
	"github.com/hashicorp/terraform-plugin-framework/resource/schema/stringplanmodifier"
	"github.com/hashicorp/terraform-plugin-framework/schema/validator"
	"github.com/hashicorp/terraform-plugin-framework/types"

	"github.com/Audacity-Investments/terraform-provider-aireserve/internal/admin"
)

// dataRuleSwitches are the four data rules, in the server's field names.
var dataRuleSwitches = []string{"zeroRetentionOnly", "prcModelsBlocked", "trainingModelsBlocked", "unverifiedRetentionModelsBlocked"}

// dataRulesRead is a get_*_data_rules payload: the level's own choices,
// where each rule reaches it from, and what holds.
type dataRulesRead struct {
	Own     map[string]string `json:"own"`
	Applies map[string]bool   `json:"applies"`
}

type dataRulesModel struct {
	ID                               types.String `tfsdk:"id"`
	ZeroRetentionOnly                types.String `tfsdk:"zero_retention_only"`
	PrcModelsBlocked                 types.String `tfsdk:"prc_models_blocked"`
	TrainingModelsBlocked            types.String `tfsdk:"training_models_blocked"`
	UnverifiedRetentionModelsBlocked types.String `tfsdk:"unverified_retention_models_blocked"`
	Applies                          types.Object `tfsdk:"applies"`
}

type dataRulesApplies struct {
	ZeroRetentionOnly                types.Bool `tfsdk:"zero_retention_only"`
	PrcModelsBlocked                 types.Bool `tfsdk:"prc_models_blocked"`
	TrainingModelsBlocked            types.Bool `tfsdk:"training_models_blocked"`
	UnverifiedRetentionModelsBlocked types.Bool `tfsdk:"unverified_retention_models_blocked"`
}

var dataRulesAppliesTypes = map[string]attr.Type{
	"zero_retention_only":                 types.BoolType,
	"prc_models_blocked":                  types.BoolType,
	"training_models_blocked":             types.BoolType,
	"unverified_retention_models_blocked": types.BoolType,
}

func ownOrInherit(own map[string]string, key string) types.String {
	if v, ok := own[key]; ok && v == "on" {
		return types.StringValue("on")
	}
	return types.StringValue("inherit")
}

func (m *dataRulesModel) set(ctx context.Context, scopeID string, read *dataRulesRead, diags *diag.Diagnostics) {
	m.ID = types.StringValue(scopeID)
	m.ZeroRetentionOnly = ownOrInherit(read.Own, "zeroRetentionOnly")
	m.PrcModelsBlocked = ownOrInherit(read.Own, "prcModelsBlocked")
	m.TrainingModelsBlocked = ownOrInherit(read.Own, "trainingModelsBlocked")
	m.UnverifiedRetentionModelsBlocked = ownOrInherit(read.Own, "unverifiedRetentionModelsBlocked")
	m.Applies = objectOf(ctx, dataRulesAppliesTypes, dataRulesApplies{
		ZeroRetentionOnly:                types.BoolValue(read.Applies["zeroRetentionOnly"]),
		PrcModelsBlocked:                 types.BoolValue(read.Applies["prcModelsBlocked"]),
		TrainingModelsBlocked:            types.BoolValue(read.Applies["trainingModelsBlocked"]),
		UnverifiedRetentionModelsBlocked: types.BoolValue(read.Applies["unverifiedRetentionModelsBlocked"]),
	}, diags)
}

// own puts the four declared values on a set input: every rule is sent, so
// one left at `inherit` is cleared at this level.
func (m *dataRulesModel) own(input map[string]any) {
	input["zeroRetentionOnly"] = m.ZeroRetentionOnly.ValueString()
	input["prcModelsBlocked"] = m.PrcModelsBlocked.ValueString()
	input["trainingModelsBlocked"] = m.TrainingModelsBlocked.ValueString()
	input["unverifiedRetentionModelsBlocked"] = m.UnverifiedRetentionModelsBlocked.ValueString()
}

type dataRulesScope struct {
	suffix, idAttr, idParam, getOp, setOp, description, idHelp string
}

var dataRulesScopes = []dataRulesScope{
	{
		suffix: "team_data_rules", idAttr: "team_id", idParam: "teamId",
		getOp: "get_team_data_rules", setOp: "set_team_data_rules",
		description: "A team's own data rules (`get_team_data_rules`, `set_team_data_rules`), for the team, its " +
			"sub-teams and everyone in them.",
		idHelp: "The team (`aireserve_team.x.id`).",
	},
	{
		suffix: "member_data_rules", idAttr: "user_id", idParam: "userId",
		getOp: "get_member_data_rules", setOp: "set_member_data_rules",
		description: "One member's own data rules (`get_member_data_rules`, `set_member_data_rules`), for their " +
			"chat and their personal API keys; team keys and organization-wide keys are not affected.",
		idHelp: "The member (`aireserve_member.x.id`).",
	},
	{
		suffix: "api_key_data_rules", idAttr: "api_key_id", idParam: "keyId",
		getOp: "get_api_key_data_rules", setOp: "set_api_key_data_rules",
		description: "One API key's own data rules (`get_api_key_data_rules`, `set_api_key_data_rules`), for " +
			"requests made with it.",
		idHelp: "The key (`aireserve_api_key.x.id`).",
	},
}

func newDataRulesResources() []func() resource.Resource {
	out := make([]func() resource.Resource, 0, len(dataRulesScopes))
	for _, scope := range dataRulesScopes {
		scope := scope
		out = append(out, func() resource.Resource { return &dataRulesResource{scope: scope} })
	}
	return out
}

type dataRulesResource struct {
	scope  dataRulesScope
	client *admin.Client
}

var (
	_ resource.Resource                = (*dataRulesResource)(nil)
	_ resource.ResourceWithConfigure   = (*dataRulesResource)(nil)
	_ resource.ResourceWithImportState = (*dataRulesResource)(nil)
)

func (r *dataRulesResource) Metadata(_ context.Context, req resource.MetadataRequest, resp *resource.MetadataResponse) {
	resp.TypeName = req.ProviderTypeName + "_" + r.scope.suffix
}

func (r *dataRulesResource) Schema(_ context.Context, _ resource.SchemaRequest, resp *resource.SchemaResponse) {
	rule := func(description string) schema.StringAttribute {
		return schema.StringAttribute{
			MarkdownDescription: description + " `on` turns the rule on at this level; `inherit` (the default) says nothing, " +
				"so what reaches it from above holds.",
			Optional:   true,
			Computed:   true,
			Default:    stringdefault.StaticString("inherit"),
			Validators: []validator.String{stringvalidator.OneOf("on", "inherit")},
		}
	}
	resp.Schema = schema.Schema{
		MarkdownDescription: r.scope.description + " The four rules are the organization's data switches turned " +
			"on below it: zero-retention providers only, and the blocks on models on PRC servers, on models whose " +
			"provider may train on inputs and on models with unverified retention. A level can only add a rule: " +
			"what reaches it from above cannot be turned off here. Every apply sends all four values. " +
			"Destroying the resource sets all four to `inherit`. One per scope; import by the scope's id.",
		Attributes: map[string]schema.Attribute{
			"id": schema.StringAttribute{
				MarkdownDescription: "The scope's id.",
				Computed:            true,
				PlanModifiers:       []planmodifier.String{stringplanmodifier.UseStateForUnknown()},
			},
			r.scope.idAttr: schema.StringAttribute{
				MarkdownDescription: r.scope.idHelp,
				Required:            true,
				PlanModifiers:       []planmodifier.String{stringplanmodifier.RequiresReplace()},
				Validators:          []validator.String{stringvalidator.LengthAtLeast(1)},
			},
			"zero_retention_only":                 rule("Only providers that retain nothing."),
			"prc_models_blocked":                  rule("Block models on PRC servers."),
			"training_models_blocked":             rule("Block models whose provider may train on inputs."),
			"unverified_retention_models_blocked": rule("Block models with unverified data retention."),
			"applies": schema.SingleNestedAttribute{
				MarkdownDescription: "What holds at this level: `true` when the rule is on here or above.",
				Computed:            true,
				Attributes: map[string]schema.Attribute{
					"zero_retention_only":                 schema.BoolAttribute{Computed: true},
					"prc_models_blocked":                  schema.BoolAttribute{Computed: true},
					"training_models_blocked":             schema.BoolAttribute{Computed: true},
					"unverified_retention_models_blocked": schema.BoolAttribute{Computed: true},
				},
			},
		},
	}
}

func (r *dataRulesResource) Configure(_ context.Context, req resource.ConfigureRequest, resp *resource.ConfigureResponse) {
	r.client = clientFrom(req.ProviderData, &resp.Diagnostics)
}

func (r *dataRulesResource) apply(ctx context.Context, plan *dataRulesModel, scopeID string, diags *diag.Diagnostics) bool {
	input := map[string]any{r.scope.idParam: scopeID}
	plan.own(input)
	var read dataRulesRead
	if _, ok := call(ctx, r.client, r.scope.setOp, input, &read, diags); !ok {
		return false
	}
	plan.set(ctx, scopeID, &read, diags)
	return !diags.HasError()
}

func (r *dataRulesResource) Create(ctx context.Context, req resource.CreateRequest, resp *resource.CreateResponse) {
	var plan dataRulesModel
	scopeID := scopedGet(ctx, req.Plan, r.scope.idAttr, &plan, &resp.Diagnostics)
	if resp.Diagnostics.HasError() {
		return
	}
	if !r.apply(ctx, &plan, scopeID, &resp.Diagnostics) {
		return
	}
	scopedSet(ctx, &resp.State, schemaAttrTypes(ctx, resp.State.Schema), r.scope.idAttr, scopeID, &plan, &resp.Diagnostics)
}

func (r *dataRulesResource) Read(ctx context.Context, req resource.ReadRequest, resp *resource.ReadResponse) {
	var state dataRulesModel
	scopeID := scopedGet(ctx, req.State, r.scope.idAttr, &state, &resp.Diagnostics)
	if resp.Diagnostics.HasError() {
		return
	}
	var read dataRulesRead
	_, err := r.client.Call(ctx, r.scope.getOp, map[string]any{r.scope.idParam: scopeID}, &read)
	if admin.IsNotFound(err) {
		resp.State.RemoveResource(ctx)
		return
	}
	if err != nil {
		resp.Diagnostics.AddError("AI Reserve "+r.scope.getOp+" failed", err.Error())
		return
	}
	state.set(ctx, scopeID, &read, &resp.Diagnostics)
	scopedSet(ctx, &resp.State, schemaAttrTypes(ctx, resp.State.Schema), r.scope.idAttr, scopeID, &state, &resp.Diagnostics)
}

func (r *dataRulesResource) Update(ctx context.Context, req resource.UpdateRequest, resp *resource.UpdateResponse) {
	var plan dataRulesModel
	scopeID := scopedGet(ctx, req.Plan, r.scope.idAttr, &plan, &resp.Diagnostics)
	if resp.Diagnostics.HasError() {
		return
	}
	if !r.apply(ctx, &plan, scopeID, &resp.Diagnostics) {
		return
	}
	scopedSet(ctx, &resp.State, schemaAttrTypes(ctx, resp.State.Schema), r.scope.idAttr, scopeID, &plan, &resp.Diagnostics)
}

// Delete clears every rule at this level: all four `inherit`.
func (r *dataRulesResource) Delete(ctx context.Context, req resource.DeleteRequest, resp *resource.DeleteResponse) {
	var state dataRulesModel
	scopeID := scopedGet(ctx, req.State, r.scope.idAttr, &state, &resp.Diagnostics)
	if resp.Diagnostics.HasError() {
		return
	}
	input := map[string]any{r.scope.idParam: scopeID}
	for _, name := range dataRuleSwitches {
		input[name] = "inherit"
	}
	_, err := r.client.Call(ctx, r.scope.setOp, input, nil)
	if err != nil && !admin.IsNotFound(err) {
		resp.Diagnostics.AddError("AI Reserve "+r.scope.setOp+" failed", err.Error())
	}
}

func (r *dataRulesResource) ImportState(ctx context.Context, req resource.ImportStateRequest, resp *resource.ImportStateResponse) {
	resource.ImportStatePassthroughID(ctx, path.Root("id"), req, resp)
	resp.Diagnostics.Append(resp.State.SetAttribute(ctx, path.Root(r.scope.idAttr), req.ID)...)
}
