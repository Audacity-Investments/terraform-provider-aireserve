package provider

import (
	"context"
	"regexp"
	"strings"

	"github.com/hashicorp/terraform-plugin-framework-validators/listvalidator"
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

// Request guardrails (AIR-1880): the organization's policy on secrets,
// personal data and prompt injection in request bodies, and the same three
// tightened for one team (and everything under it), one member or one API
// key. Each category has a mode: off, audit (count only), redact (rewrite
// the match before the provider sees it) or block (refuse the request with
// 400 GUARDRAIL_BLOCKED); prompt injection has no redact. Settings flow
// down: the organization, each team from the top of the tree to the
// caller's, the member, the key. A level can only tighten.

var (
	guardrailModes          = []string{"off", "audit", "redact", "block"}
	guardrailInjectionModes = []string{"off", "audit", "block"}
)

const (
	guardrailAllowlistMaxPhrases      = 50
	guardrailAllowlistMaxPhraseLength = 200
)

// guardrailPhrasePattern refuses a phrase the server would trim: what is
// declared is then what is stored.
var guardrailPhrasePattern = regexp.MustCompile(`^\S(.*\S)?$`)

// guardrailsRead is a get_*_guardrails or set_*_guardrails payload.
type guardrailsRead struct {
	Scope    string `json:"scope"`
	Declared struct {
		Secrets            *string  `json:"secrets"`
		Pii                *string  `json:"pii"`
		Injection          *string  `json:"injection"`
		InjectionAllowlist []string `json:"injectionAllowlist"`
	} `json:"declared"`
	Effective struct {
		Secrets            string   `json:"secrets"`
		Pii                string   `json:"pii"`
		Injection          string   `json:"injection"`
		InjectionAllowlist []string `json:"injectionAllowlist"`
	} `json:"effective"`
	EffectiveFrom struct {
		Secrets   string `json:"secrets"`
		Pii       string `json:"pii"`
		Injection string `json:"injection"`
	} `json:"effectiveFrom"`
	Inherits bool `json:"inherits"`
}

// saysNothing reports a level that declares no category and no phrases:
// the server keeps no row for it.
func (r *guardrailsRead) saysNothing() bool {
	d := r.Declared
	return d.Secrets == nil && d.Pii == nil && d.Injection == nil && len(d.InjectionAllowlist) == 0
}

type guardrailsEffective struct {
	Secrets            types.String `tfsdk:"secrets"`
	Pii                types.String `tfsdk:"pii"`
	Injection          types.String `tfsdk:"injection"`
	InjectionAllowlist types.List   `tfsdk:"injection_allowlist"`
}

var guardrailsEffectiveTypes = map[string]attr.Type{
	"secrets": types.StringType, "pii": types.StringType, "injection": types.StringType,
	"injection_allowlist": types.ListType{ElemType: types.StringType},
}

type guardrailsEffectiveFrom struct {
	Secrets   types.String `tfsdk:"secrets"`
	Pii       types.String `tfsdk:"pii"`
	Injection types.String `tfsdk:"injection"`
}

var guardrailsEffectiveFromTypes = map[string]attr.Type{
	"secrets": types.StringType, "pii": types.StringType, "injection": types.StringType,
}

// guardrailsModel is a scoped level: what it declares (null = inherits)
// and what holds there.
type guardrailsModel struct {
	ID                 types.String `tfsdk:"id"`
	Secrets            types.String `tfsdk:"secrets"`
	Pii                types.String `tfsdk:"pii"`
	Injection          types.String `tfsdk:"injection"`
	InjectionAllowlist types.List   `tfsdk:"injection_allowlist"`
	Effective          types.Object `tfsdk:"effective"`
	EffectiveFrom      types.Object `tfsdk:"effective_from"`
}

func (m *guardrailsModel) set(ctx context.Context, scopeID string, read *guardrailsRead, diags *diag.Diagnostics) {
	m.ID = types.StringValue(scopeID)
	m.Secrets = stringOrNull(read.Declared.Secrets)
	m.Pii = stringOrNull(read.Declared.Pii)
	m.Injection = stringOrNull(read.Declared.Injection)
	m.InjectionAllowlist = allowlistOrPrior(ctx, m.InjectionAllowlist, read.Declared.InjectionAllowlist, diags)
	m.Effective = effectiveOf(ctx, read, diags)
	m.EffectiveFrom = effectiveFromOf(ctx, read, diags)
}

func effectiveOf(ctx context.Context, read *guardrailsRead, diags *diag.Diagnostics) types.Object {
	phrases := read.Effective.InjectionAllowlist
	if phrases == nil {
		phrases = []string{}
	}
	return objectOf(ctx, guardrailsEffectiveTypes, guardrailsEffective{
		Secrets:            types.StringValue(read.Effective.Secrets),
		Pii:                types.StringValue(read.Effective.Pii),
		Injection:          types.StringValue(read.Effective.Injection),
		InjectionAllowlist: stringList(phrases),
	}, diags)
}

func effectiveFromOf(ctx context.Context, read *guardrailsRead, diags *diag.Diagnostics) types.Object {
	return objectOf(ctx, guardrailsEffectiveFromTypes, guardrailsEffectiveFrom{
		Secrets:   types.StringValue(read.EffectiveFrom.Secrets),
		Pii:       types.StringValue(read.EffectiveFrom.Pii),
		Injection: types.StringValue(read.EffectiveFrom.Injection),
	}, diags)
}

// declaration puts the four declared values on a set input, each the value
// or JSON null (inherit; for the organization, off or no phrases): the
// level then declares exactly what the configuration says.
func (m *guardrailsModel) declaration(ctx context.Context, input map[string]any, diags *diag.Diagnostics) {
	guardrailDeclaration(ctx, input, m.Secrets, m.Pii, m.Injection, m.InjectionAllowlist, diags)
}

func guardrailDeclaration(ctx context.Context, input map[string]any, secrets, pii, injection types.String, allowlist types.List, diags *diag.Diagnostics) {
	for key, value := range map[string]types.String{"secrets": secrets, "pii": pii, "injection": injection} {
		if known(value) {
			input[key] = value.ValueString()
		} else {
			input[key] = nil
		}
	}
	phrases := stringsOf(ctx, allowlist, diags)
	if len(phrases) == 0 {
		input["injectionAllowlist"] = nil
	} else {
		input["injectionAllowlist"] = phrases
	}
}

// normalizeAllowlist mirrors server normalization for phrases within the
// provider's byte limit: trim, drop empty phrases and case-insensitive
// duplicates, and keep at most fifty.
func normalizeAllowlist(phrases []string) []string {
	seen := map[string]bool{}
	out := []string{}
	for _, raw := range phrases {
		phrase := strings.TrimSpace(raw)
		if phrase == "" || len(phrase) > guardrailAllowlistMaxPhraseLength {
			continue
		}
		key := strings.ToLower(phrase)
		if seen[key] {
			continue
		}
		seen[key] = true
		out = append(out, phrase)
		if len(out) >= guardrailAllowlistMaxPhrases {
			break
		}
	}
	return out
}

// allowlistOrPrior keeps the declared phrases while the server stores their
// normalized form (a phrase repeated with other casing is stored once), so
// a list declared that way plans nothing; otherwise the stored list, null
// when the level adds no phrases.
func allowlistOrPrior(ctx context.Context, prior types.List, stored []string, diags *diag.Diagnostics) types.List {
	if len(stored) == 0 {
		return types.ListNull(types.StringType)
	}
	if known(prior) {
		declared := stringsOf(ctx, prior, diags)
		if sameStringSlice(normalizeAllowlist(declared), stored) {
			return prior
		}
	}
	return stringList(stored)
}

func sameStringSlice(a, b []string) bool {
	if len(a) != len(b) {
		return false
	}
	for i := range a {
		if a[i] != b[i] {
			return false
		}
	}
	return true
}

// guardrailAttributes are the four declarations, as a scoped level or the
// organization declares them.
func guardrailAttributes(inheritWord string, extra ...validator.String) map[string]schema.Attribute {
	mode := func(description string, modes []string) schema.StringAttribute {
		return schema.StringAttribute{
			MarkdownDescription: description + " One of `" + strings.Join(modes, "`, `") + "`. " + inheritWord,
			Optional:            true,
			Validators:          []validator.String{stringvalidator.OneOf(modes...)},
		}
	}
	secrets := mode("Secrets (API keys, tokens, private keys) in request bodies.", guardrailModes)
	secrets.Validators = append(secrets.Validators, extra...)
	return map[string]schema.Attribute{
		"secrets":   secrets,
		"pii":       mode("Personal data (emails, phone numbers, card and national id numbers).", guardrailModes),
		"injection": mode("Prompt injection (instruction overrides, prompt extraction).", guardrailInjectionModes),
		"injection_allowlist": schema.ListAttribute{
			MarkdownDescription: "Phrases this level adds to the inherited prompt injection allowlist. The provider accepts " +
				"up to 50 phrases of at most 200 UTF-8 bytes each. A phrase repeated with other casing is stored once. " +
				"Left out: no phrases of its own.",
			Optional:    true,
			ElementType: types.StringType,
			Validators: []validator.List{
				listvalidator.SizeBetween(1, guardrailAllowlistMaxPhrases),
				listvalidator.ValueStringsAre(
					stringvalidator.LengthBetween(1, guardrailAllowlistMaxPhraseLength),
					stringvalidator.RegexMatches(guardrailPhrasePattern, "must not start or end with whitespace"),
				),
			},
		},
	}
}

func effectiveAttributes() map[string]schema.Attribute {
	return map[string]schema.Attribute{
		"effective": schema.SingleNestedAttribute{
			MarkdownDescription: "What holds for a request at this level: the organization's policy with each level " +
				"above and this one tightening it, and every allowlist phrase, inherited ones first.",
			Computed: true,
			Attributes: map[string]schema.Attribute{
				"secrets":             schema.StringAttribute{Computed: true},
				"pii":                 schema.StringAttribute{Computed: true},
				"injection":           schema.StringAttribute{Computed: true},
				"injection_allowlist": schema.ListAttribute{Computed: true, ElementType: types.StringType},
			},
		},
		"effective_from": schema.SingleNestedAttribute{
			MarkdownDescription: "For each category, the level whose declaration set the mode that holds: " +
				"`organization`, `team`, `member` or `key`.",
			Computed: true,
			Attributes: map[string]schema.Attribute{
				"secrets":   schema.StringAttribute{Computed: true},
				"pii":       schema.StringAttribute{Computed: true},
				"injection": schema.StringAttribute{Computed: true},
			},
		},
	}
}

type guardrailsScope struct {
	suffix, idAttr, idParam, getOp, setOp, description, idHelp string
}

var guardrailsScopes = []guardrailsScope{
	{
		suffix: "team_guardrails", idAttr: "team_id", idParam: "teamId",
		getOp: "get_team_guardrails", setOp: "set_team_guardrails",
		description: "A team's own request guardrails (`get_team_guardrails`, `set_team_guardrails`), for the " +
			"team, its sub-teams and everyone in them.",
		idHelp: "The team (`aireserve_team.x.id`).",
	},
	{
		suffix: "member_guardrails", idAttr: "user_id", idParam: "userId",
		getOp: "get_member_guardrails", setOp: "set_member_guardrails",
		description: "One member's own request guardrails (`get_member_guardrails`, `set_member_guardrails`), " +
			"for their chat and their personal API keys.",
		idHelp: "The member (`aireserve_member.x.id`).",
	},
	{
		suffix: "api_key_guardrails", idAttr: "api_key_id", idParam: "keyId",
		getOp: "get_api_key_guardrails", setOp: "set_api_key_guardrails",
		description: "One API key's own request guardrails (`get_api_key_guardrails`, `set_api_key_guardrails`), " +
			"for requests made with it.",
		idHelp: "The key (`aireserve_api_key.x.id`).",
	},
}

func newGuardrailsResources() []func() resource.Resource {
	out := make([]func() resource.Resource, 0, len(guardrailsScopes))
	for _, scope := range guardrailsScopes {
		scope := scope
		out = append(out, func() resource.Resource { return &guardrailsResource{scope: scope} })
	}
	return out
}

type guardrailsResource struct {
	scope  guardrailsScope
	client *admin.Client
}

var (
	_ resource.Resource                = (*guardrailsResource)(nil)
	_ resource.ResourceWithConfigure   = (*guardrailsResource)(nil)
	_ resource.ResourceWithImportState = (*guardrailsResource)(nil)
)

func (r *guardrailsResource) Metadata(_ context.Context, req resource.MetadataRequest, resp *resource.MetadataResponse) {
	resp.TypeName = req.ProviderTypeName + "_" + r.scope.suffix
}

func (r *guardrailsResource) Schema(_ context.Context, _ resource.SchemaRequest, resp *resource.SchemaResponse) {
	attributes := map[string]schema.Attribute{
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
	}
	for name, attribute := range guardrailAttributes(
		"Left out, the level inherits the category from the level above.",
		stringvalidator.AtLeastOneOf(path.MatchRoot("secrets"), path.MatchRoot("pii"), path.MatchRoot("injection"), path.MatchRoot("injection_allowlist")),
	) {
		attributes[name] = attribute
	}
	for name, attribute := range effectiveAttributes() {
		attributes[name] = attribute
	}
	resp.Schema = schema.Schema{
		MarkdownDescription: r.scope.description + " Each category (secrets, personal data, prompt injection) has " +
			"a mode: `off`, `audit` (count only), `redact` (rewrite the match before the provider sees it) or `block` " +
			"(refuse the request with `400 GUARDRAIL_BLOCKED`); prompt injection has no `redact`. Settings flow down " +
			"from the organization through the team chain to the member and the key, and a level can only tighten: " +
			"a looser mode than what reaches it is kept as declared and ignored (`effective` and `effective_from` " +
			"say what holds and where it comes from). Declare at least one category or the allowlist. Every apply " +
			"sends all four; destroying the resource sets them back to inherit. One per scope; import by the " +
			"scope's id. Needs a server with the `guardrails` operations (December 2026).",
		Attributes: attributes,
	}
}

func (r *guardrailsResource) Configure(_ context.Context, req resource.ConfigureRequest, resp *resource.ConfigureResponse) {
	r.client = clientFrom(req.ProviderData, &resp.Diagnostics)
}

func (r *guardrailsResource) apply(ctx context.Context, plan *guardrailsModel, scopeID string, diags *diag.Diagnostics) bool {
	input := map[string]any{r.scope.idParam: scopeID}
	plan.declaration(ctx, input, diags)
	if diags.HasError() {
		return false
	}
	var read guardrailsRead
	if _, ok := call(ctx, r.client, r.scope.setOp, input, &read, diags); !ok {
		return false
	}
	plan.set(ctx, scopeID, &read, diags)
	return !diags.HasError()
}

func (r *guardrailsResource) Create(ctx context.Context, req resource.CreateRequest, resp *resource.CreateResponse) {
	var plan guardrailsModel
	scopeID := scopedGet(ctx, req.Plan, r.scope.idAttr, &plan, &resp.Diagnostics)
	if resp.Diagnostics.HasError() {
		return
	}
	if !r.apply(ctx, &plan, scopeID, &resp.Diagnostics) {
		return
	}
	scopedSet(ctx, &resp.State, schemaAttrTypes(ctx, resp.State.Schema), r.scope.idAttr, scopeID, &plan, &resp.Diagnostics)
}

func (r *guardrailsResource) Read(ctx context.Context, req resource.ReadRequest, resp *resource.ReadResponse) {
	var state guardrailsModel
	scopeID := scopedGet(ctx, req.State, r.scope.idAttr, &state, &resp.Diagnostics)
	if resp.Diagnostics.HasError() {
		return
	}
	var read guardrailsRead
	_, err := r.client.Call(ctx, r.scope.getOp, map[string]any{r.scope.idParam: scopeID}, &read)
	// The scope is gone, or the level was set back to inherit everything
	// outside Terraform: either way the declaration this resource manages
	// does not exist.
	if admin.IsNotFound(err) || (err == nil && read.saysNothing()) {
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

func (r *guardrailsResource) Update(ctx context.Context, req resource.UpdateRequest, resp *resource.UpdateResponse) {
	var plan guardrailsModel
	scopeID := scopedGet(ctx, req.Plan, r.scope.idAttr, &plan, &resp.Diagnostics)
	if resp.Diagnostics.HasError() {
		return
	}
	if !r.apply(ctx, &plan, scopeID, &resp.Diagnostics) {
		return
	}
	scopedSet(ctx, &resp.State, schemaAttrTypes(ctx, resp.State.Schema), r.scope.idAttr, scopeID, &plan, &resp.Diagnostics)
}

// Delete sets every category back to inherit and drops the level's phrases.
func (r *guardrailsResource) Delete(ctx context.Context, req resource.DeleteRequest, resp *resource.DeleteResponse) {
	var state guardrailsModel
	scopeID := scopedGet(ctx, req.State, r.scope.idAttr, &state, &resp.Diagnostics)
	if resp.Diagnostics.HasError() {
		return
	}
	input := map[string]any{r.scope.idParam: scopeID, "secrets": nil, "pii": nil, "injection": nil, "injectionAllowlist": nil}
	_, err := r.client.Call(ctx, r.scope.setOp, input, nil)
	if err != nil && !admin.IsNotFound(err) {
		resp.Diagnostics.AddError("AI Reserve "+r.scope.setOp+" failed", err.Error())
	}
}

func (r *guardrailsResource) ImportState(ctx context.Context, req resource.ImportStateRequest, resp *resource.ImportStateResponse) {
	resource.ImportStatePassthroughID(ctx, path.Root("id"), req, resp)
	resp.Diagnostics.Append(resp.State.SetAttribute(ctx, path.Root(r.scope.idAttr), req.ID)...)
}
