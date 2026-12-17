package provider

import (
	"context"
	"strings"

	"github.com/hashicorp/terraform-plugin-framework-validators/stringvalidator"
	"github.com/hashicorp/terraform-plugin-framework/attr"
	"github.com/hashicorp/terraform-plugin-framework/diag"
	"github.com/hashicorp/terraform-plugin-framework/path"
	"github.com/hashicorp/terraform-plugin-framework/resource"
	"github.com/hashicorp/terraform-plugin-framework/resource/schema"
	"github.com/hashicorp/terraform-plugin-framework/resource/schema/booldefault"
	"github.com/hashicorp/terraform-plugin-framework/resource/schema/planmodifier"
	"github.com/hashicorp/terraform-plugin-framework/resource/schema/stringdefault"
	"github.com/hashicorp/terraform-plugin-framework/resource/schema/stringplanmodifier"
	"github.com/hashicorp/terraform-plugin-framework/schema/validator"
	"github.com/hashicorp/terraform-plugin-framework/tfsdk"
	"github.com/hashicorp/terraform-plugin-framework/types"
	"github.com/hashicorp/terraform-plugin-framework/types/basetypes"

	"github.com/Audacity-Investments/terraform-provider-aireserve/internal/admin"
)

// routingRead is the part of get_routing_overview the resource manages.
type routingRead struct {
	DefaultModel struct {
		Stored *string `json:"stored"`
	} `json:"defaultModel"`
	ModelRouter struct {
		Choice             string        `json:"choice"`
		Tuning             *tuningRead   `json:"tuning"`
		Instructions       *string       `json:"instructions"`
		EnrolledCatalogIDs []string      `json:"enrolledCatalogIds"`
		BlockedCatalogIDs  []string      `json:"blockedCatalogIds"`
		TierSwitching      *tierRead     `json:"tierSwitching"`
		ByoEndpoint        *endpointRead `json:"byoEndpoint"`
	} `json:"modelRouter"`
	ProviderPreference struct {
		Preset                     string           `json:"preset"`
		Weights                    weightsRead      `json:"weights"`
		PinnedProvider             *string          `json:"pinnedProvider"`
		ProviderShares             map[string]int64 `json:"providerShares"`
		ExcludedProviders          []string         `json:"excludedProviders"`
		KeepConversationOnProvider bool             `json:"keepConversationOnProvider"`
	} `json:"providerPreference"`
	SameModelFailover bool `json:"sameModelFailover"`
}

type tuningRead struct {
	Smarter int64 `json:"smarter"`
	Cheaper int64 `json:"cheaper"`
	Faster  int64 `json:"faster"`
}

type weightsRead struct {
	Price       int64 `json:"price"`
	Latency     int64 `json:"latency"`
	Reliability int64 `json:"reliability"`
}

type tierRead struct {
	Enabled          bool    `json:"enabled"`
	EfficientModelID string  `json:"efficientModelId"`
	ReasoningEffort  string  `json:"reasoningEffort"`
	Sensitivity      *string `json:"sensitivity"`
}

type endpointRead struct {
	URL         string  `json:"url"`
	Method      string  `json:"method"`
	TuneWith    string  `json:"tuneWith"`
	ValidatedAt *string `json:"validatedAt"`
}

// The nested blocks as Go values. Each has the attribute types its schema
// declares, so a read can be turned back into a state object.

type weightsModel struct {
	Price       types.Int64 `tfsdk:"price"`
	Latency     types.Int64 `tfsdk:"latency"`
	Reliability types.Int64 `tfsdk:"reliability"`
}

var weightsTypes = map[string]attr.Type{"price": types.Int64Type, "latency": types.Int64Type, "reliability": types.Int64Type}

type providerPreferenceModel struct {
	Preset                     types.String `tfsdk:"preset"`
	Weights                    types.Object `tfsdk:"weights"`
	ExcludedProviders          types.List   `tfsdk:"excluded_providers"`
	KeepConversationOnProvider types.Bool   `tfsdk:"keep_conversation_on_provider"`
	PinnedProvider             types.String `tfsdk:"pinned_provider"`
	ProviderShares             types.Map    `tfsdk:"provider_shares"`
}

var providerPreferenceTypes = map[string]attr.Type{
	"preset":                        types.StringType,
	"weights":                       types.ObjectType{AttrTypes: weightsTypes},
	"excluded_providers":            types.ListType{ElemType: types.StringType},
	"keep_conversation_on_provider": types.BoolType,
	"pinned_provider":               types.StringType,
	"provider_shares":               types.MapType{ElemType: types.Int64Type},
}

type tierSwitchingModel struct {
	Enabled          types.Bool   `tfsdk:"enabled"`
	EfficientModelID types.String `tfsdk:"efficient_model_id"`
	ReasoningEffort  types.String `tfsdk:"reasoning_effort"`
	Sensitivity      types.String `tfsdk:"sensitivity"`
}

var tierSwitchingTypes = map[string]attr.Type{
	"enabled":            types.BoolType,
	"efficient_model_id": types.StringType,
	"reasoning_effort":   types.StringType,
	"sensitivity":        types.StringType,
}

type tuningModel struct {
	Smarter types.Int64 `tfsdk:"smarter"`
	Cheaper types.Int64 `tfsdk:"cheaper"`
	Faster  types.Int64 `tfsdk:"faster"`
}

var tuningTypes = map[string]attr.Type{"smarter": types.Int64Type, "cheaper": types.Int64Type, "faster": types.Int64Type}

type routerModel struct {
	EnrolledCatalogIDs types.List   `tfsdk:"enrolled_catalog_ids"`
	BlockedCatalogIDs  types.List   `tfsdk:"blocked_catalog_ids"`
	Tuning             types.Object `tfsdk:"tuning"`
	Instructions       types.String `tfsdk:"instructions"`
}

var routerTypes = map[string]attr.Type{
	"enrolled_catalog_ids": types.ListType{ElemType: types.StringType},
	"blocked_catalog_ids":  types.ListType{ElemType: types.StringType},
	"tuning":               types.ObjectType{AttrTypes: tuningTypes},
	"instructions":         types.StringType,
}

type byoEndpointModel struct {
	EndpointURL types.String `tfsdk:"endpoint_url"`
	Method      types.String `tfsdk:"method"`
	TuneWith    types.String `tfsdk:"tune_with"`
	ValidatedAt types.String `tfsdk:"validated_at"`
}

var byoEndpointTypes = map[string]attr.Type{
	"endpoint_url": types.StringType,
	"method":       types.StringType,
	"tune_with":    types.StringType,
	"validated_at": types.StringType,
}

type routingModel struct {
	ID                 types.String `tfsdk:"id"`
	DefaultModelID     types.String `tfsdk:"default_model_id"`
	ProviderPreference types.Object `tfsdk:"provider_preference"`
	TierSwitching      types.Object `tfsdk:"tier_switching"`
	Router             types.Object `tfsdk:"router"`
	ByoEndpoint        types.Object `tfsdk:"byo_endpoint"`
}

// as unpacks a nested object into its Go value; false when the object is
// null or unknown (the block is not declared).
func as(ctx context.Context, object types.Object, target any, diags *diag.Diagnostics) bool {
	if !known(object) {
		return false
	}
	diags.Append(object.As(ctx, target, basetypes.ObjectAsOptions{})...)
	return !diags.HasError()
}

// readBack keeps a declared text whose read-back the server shortens: the
// overview returns admin-typed text cut to a length with "…" appended, so a
// read that is the prefix of what was sent is the same value.
func readBack(prior types.String, read string) types.String {
	if known(prior) && strings.HasSuffix(read, "…") && strings.HasPrefix(prior.ValueString(), strings.TrimSuffix(read, "…")) {
		return prior
	}
	return types.StringValue(read)
}

// set copies the overview onto the model. Only what the model declares is
// refreshed: an attribute or block that is null stays null, since the
// resource manages what it is given and nothing else. With all, everything
// is read (an import, or the data source).
func (m *routingModel) set(ctx context.Context, read *routingRead, diags *diag.Diagnostics, all bool) {
	m.ID = types.StringValue(organizationID)
	if all || known(m.DefaultModelID) {
		m.DefaultModelID = stringOrNull(read.DefaultModel.Stored)
	}
	block := func(object *types.Object, attrTypes map[string]attr.Type) {
		if all && !known(*object) {
			values := map[string]attr.Value{}
			for name, t := range attrTypes {
				values[name] = nullOf(t)
			}
			*object = types.ObjectValueMust(attrTypes, values)
		}
	}
	block(&m.ProviderPreference, providerPreferenceTypes)
	block(&m.TierSwitching, tierSwitchingTypes)
	block(&m.Router, routerTypes)
	block(&m.ByoEndpoint, byoEndpointTypes)

	var pp providerPreferenceModel
	if as(ctx, m.ProviderPreference, &pp, diags) {
		p := read.ProviderPreference
		pp.Preset = types.StringValue(p.Preset)
		if all || known(pp.Weights) {
			pp.Weights = objectOf(ctx, weightsTypes, weightsModel{
				Price: types.Int64Value(p.Weights.Price), Latency: types.Int64Value(p.Weights.Latency), Reliability: types.Int64Value(p.Weights.Reliability),
			}, diags)
		}
		// Of the exclusions, only the ones this resource holds: the rest are
		// aireserve_model_governance's or the portal's (provider_block_list.go).
		// The data source, which holds nothing, shows them all (`all`).
		excluded := p.ExcludedProviders
		if !all {
			excluded = stillExcluded(stringsOf(ctx, pp.ExcludedProviders, diags), excluded)
		}
		pp.ExcludedProviders = policyList(pp.ExcludedProviders, excluded)
		pp.KeepConversationOnProvider = types.BoolValue(p.KeepConversationOnProvider)
		pp.PinnedProvider = stringOrNull(p.PinnedProvider)
		if p.ProviderShares == nil {
			pp.ProviderShares = types.MapNull(types.Int64Type)
		} else {
			shares, d := types.MapValueFrom(ctx, types.Int64Type, p.ProviderShares)
			diags.Append(d...)
			pp.ProviderShares = shares
		}
		m.ProviderPreference = objectOf(ctx, providerPreferenceTypes, pp, diags)
	}

	var tier tierSwitchingModel
	if as(ctx, m.TierSwitching, &tier, diags) {
		if read.ModelRouter.TierSwitching == nil {
			m.TierSwitching = types.ObjectNull(tierSwitchingTypes)
		} else {
			t := read.ModelRouter.TierSwitching
			m.TierSwitching = objectOf(ctx, tierSwitchingTypes, tierSwitchingModel{
				Enabled: types.BoolValue(t.Enabled), EfficientModelID: types.StringValue(t.EfficientModelID),
				ReasoningEffort: types.StringValue(t.ReasoningEffort), Sensitivity: stringOrNull(t.Sensitivity),
			}, diags)
		}
	}

	var router routerModel
	if as(ctx, m.Router, &router, diags) {
		router.EnrolledCatalogIDs = policyList(router.EnrolledCatalogIDs, read.ModelRouter.EnrolledCatalogIDs)
		router.BlockedCatalogIDs = policyList(router.BlockedCatalogIDs, read.ModelRouter.BlockedCatalogIDs)
		if all || known(router.Tuning) {
			if read.ModelRouter.Tuning == nil {
				router.Tuning = types.ObjectNull(tuningTypes)
			} else {
				t := read.ModelRouter.Tuning
				router.Tuning = objectOf(ctx, tuningTypes, tuningModel{
					Smarter: types.Int64Value(t.Smarter), Cheaper: types.Int64Value(t.Cheaper), Faster: types.Int64Value(t.Faster),
				}, diags)
			}
		}
		if read.ModelRouter.Instructions == nil {
			router.Instructions = textOrPrior(router.Instructions, nil)
		} else {
			router.Instructions = readBack(router.Instructions, *read.ModelRouter.Instructions)
		}
		m.Router = objectOf(ctx, routerTypes, router, diags)
	}

	var byo byoEndpointModel
	if as(ctx, m.ByoEndpoint, &byo, diags) {
		if read.ModelRouter.ByoEndpoint == nil {
			m.ByoEndpoint = types.ObjectNull(byoEndpointTypes)
		} else {
			e := read.ModelRouter.ByoEndpoint
			m.ByoEndpoint = objectOf(ctx, byoEndpointTypes, byoEndpointModel{
				EndpointURL: readBack(byo.EndpointURL, e.URL), Method: types.StringValue(e.Method),
				TuneWith: types.StringValue(e.TuneWith), ValidatedAt: stringOrNull(e.ValidatedAt),
			}, diags)
		}
	}
}

type routingResource struct {
	client *admin.Client
}

var (
	_ resource.Resource                   = (*routingResource)(nil)
	_ resource.ResourceWithConfigure      = (*routingResource)(nil)
	_ resource.ResourceWithImportState    = (*routingResource)(nil)
	_ resource.ResourceWithValidateConfig = (*routingResource)(nil)
)

func newRoutingResource() resource.Resource { return &routingResource{} }

func (r *routingResource) Metadata(_ context.Context, req resource.MetadataRequest, resp *resource.MetadataResponse) {
	resp.TypeName = req.ProviderTypeName + "_routing"
}

func (r *routingResource) Schema(_ context.Context, _ resource.SchemaRequest, resp *resource.SchemaResponse) {
	resp.Schema = schema.Schema{
		MarkdownDescription: "The organization's routing setup (`set_org_default_model`, " +
			"`update_provider_preference`, `update_tier_routing`, `update_router_selections`, " +
			"`update_router_tuning`, `set_router_endpoint`, `clear_router_endpoint`, read through " +
			"`get_routing_overview`). A singleton, id `organization`; import with that id. Omitted " +
			"`provider_preference`, `tier_switching` and `router` blocks stay unmanaged. Removing " +
			"`byo_endpoint` or `default_model_id` from state-backed settings clears it on the next apply, " +
			"including after import. Declare the current values to keep them. Destroy only forgets this resource; " +
			"it does not change routing. If an apply fails, state retains the writes the server confirmed. " +
			"To clear a saved endpoint or default after a failed create, keep it declared through Terraform's " +
			"replacement of the tainted resource, then remove it and apply again. Text the server reads back " +
			"shortened (`router.instructions` past 500 characters, `byo_endpoint.endpoint_url` past 140) is " +
			"kept as declared when the read is its prefix.",
		Attributes: map[string]schema.Attribute{
			"id": schema.StringAttribute{
				MarkdownDescription: "Always `organization`.",
				Computed:            true,
				PlanModifiers:       []planmodifier.String{stringplanmodifier.UseStateForUnknown()},
			},
			"default_model_id": schema.StringAttribute{
				MarkdownDescription: "The default chat model id, or `auto` for Auto Routing. Managed only when " +
					"declared: removing the attribute sends `set_org_default_model` with null, so the " +
					"organization falls back to the platform default, and a default set by hand is left alone " +
					"while the attribute is out.",
				Optional: true,
			},
			"provider_preference": schema.SingleNestedAttribute{
				MarkdownDescription: "Which serving provider serves open-weight models several providers host " +
					"(`update_provider_preference`). The whole block is replaced on every change.",
				Optional: true,
				Attributes: map[string]schema.Attribute{
					"preset": schema.StringAttribute{
						MarkdownDescription: "`cheapest`, `fastest`, `most_reliable`, `balanced`, `custom` (with `weights`) or `split` (with `provider_shares`).",
						Required:            true,
						Validators:          []validator.String{stringvalidator.OneOf("cheapest", "fastest", "most_reliable", "balanced", "custom", "split")},
					},
					"weights": schema.SingleNestedAttribute{
						MarkdownDescription: "For `custom`: price, latency and reliability percents summing to 100. Read back only when declared.",
						Optional:            true,
						Attributes: map[string]schema.Attribute{
							"price":       schema.Int64Attribute{Required: true},
							"latency":     schema.Int64Attribute{Required: true},
							"reliability": schema.Int64Attribute{Required: true},
						},
					},
					"excluded_providers": schema.ListAttribute{
						MarkdownDescription: "Pooled serving-provider slugs (`same_weights_pool` on `aireserve_providers`) never to serve this organization. " +
							"These are the pooled part of the organization's block list, which `aireserve_model_governance.blocked_providers` " +
							"also writes. This resource adds the providers it declares and removes the ones it stops declaring; one blocked " +
							"elsewhere is left in place and is not reported here, and an import takes over none. Declare each provider in " +
							"one of the two resources.",
						ElementType: types.StringType,
						Optional:    true,
					},
					"keep_conversation_on_provider": schema.BoolAttribute{
						MarkdownDescription: "Keep a conversation on one provider; `false` re-decides every request.",
						Optional:            true,
						Computed:            true,
						Default:             booldefault.StaticBool(true),
					},
					"pinned_provider": schema.StringAttribute{
						MarkdownDescription: "Always serve from this slug where it offers the model. Omit to clear any existing pin. Cannot be used with `split`.",
						Optional:            true,
					},
					"provider_shares": schema.MapAttribute{
						MarkdownDescription: "Required for `split` and only valid with that preset: fixed traffic shares per provider slug, summing to 100.",
						ElementType:         types.Int64Type,
						Optional:            true,
					},
				},
			},
			"tier_switching": schema.SingleNestedAttribute{
				MarkdownDescription: "Per-turn tier switching for coding agents (`update_tier_routing`).",
				Optional:            true,
				Attributes: map[string]schema.Attribute{
					"enabled":            schema.BoolAttribute{Required: true},
					"efficient_model_id": schema.StringAttribute{MarkdownDescription: "Gateway model id served on routine turns.", Required: true},
					"reasoning_effort": schema.StringAttribute{
						MarkdownDescription: "`none`, `low`, `medium` or `high`.",
						Optional:            true,
						Computed:            true,
						Default:             stringdefault.StaticString("none"),
						Validators:          []validator.String{stringvalidator.OneOf("none", "low", "medium", "high")},
					},
					"sensitivity": schema.StringAttribute{
						MarkdownDescription: "`aggressive`, `balanced`, `conservative` or `strict`; omit to match the router balance.",
						Optional:            true,
						Validators:          []validator.String{stringvalidator.OneOf("aggressive", "balanced", "conservative", "strict")},
					},
				},
			},
			"router": schema.SingleNestedAttribute{
				MarkdownDescription: "The Auto router's enrollment, blocklist, balance and instructions " +
					"(`update_router_selections`, `update_router_tuning`). Declaring `router` manages both lists and " +
					"`instructions`, including on first apply and after import. To preserve them, declare their current " +
					"values or omit the entire `router` block.",
				Optional: true,
				Attributes: map[string]schema.Attribute{
					"enrolled_catalog_ids": schema.ListAttribute{
						MarkdownDescription: "Full list of catalog model ids enrolled in the Auto router. Omitting this list within `router` or setting it to `[]` clears all enrollments.",
						ElementType:         types.StringType,
						Optional:            true,
					},
					"blocked_catalog_ids": schema.ListAttribute{
						MarkdownDescription: "Full list of catalog model ids the Auto router never picks. Omitting this list within `router` or setting it to `[]` clears the blocklist.",
						ElementType:         types.StringType,
						Optional:            true,
					},
					"tuning": schema.SingleNestedAttribute{
						MarkdownDescription: "Smarter / cheaper / faster percents summing to 100. Omit to leave the existing balance unmanaged.",
						Optional:            true,
						Attributes: map[string]schema.Attribute{
							"smarter": schema.Int64Attribute{Required: true},
							"cheaper": schema.Int64Attribute{Required: true},
							"faster":  schema.Int64Attribute{Required: true},
						},
					},
					"instructions": schema.StringAttribute{
						MarkdownDescription: "Plain-language routing rules, up to 2000 characters. Within a declared `router`, " +
							"omitting `instructions` or setting it to `\"\"` clears existing rules, including on first apply.",
						Optional: true,
					},
				},
			},
			"byo_endpoint": schema.SingleNestedAttribute{
				MarkdownDescription: "A bring-your-own router endpoint (`set_router_endpoint`, which tests it live " +
					"and saves it only when the test passes; removing the block runs `clear_router_endpoint`).",
				Optional: true,
				Attributes: map[string]schema.Attribute{
					"endpoint_url": schema.StringAttribute{Required: true},
					"method": schema.StringAttribute{
						Required:   true,
						Validators: []validator.String{stringvalidator.OneOf("POST", "GET")},
					},
					"tune_with": schema.StringAttribute{
						MarkdownDescription: "`native` (the organization's own preferences only) or `standard` (also send the AI Reserve dial and instructions).",
						Optional:            true,
						Computed:            true,
						Default:             stringdefault.StaticString("native"),
						Validators:          []validator.String{stringvalidator.OneOf("native", "standard")},
					},
					"validated_at": schema.StringAttribute{MarkdownDescription: "When the live test last passed.", Computed: true},
				},
			},
		},
	}
}

func (r *routingResource) Configure(_ context.Context, req resource.ConfigureRequest, resp *resource.ConfigureResponse) {
	r.client = clientFrom(req.ProviderData, &resp.Diagnostics)
}

func (r *routingResource) ValidateConfig(ctx context.Context, req resource.ValidateConfigRequest, resp *resource.ValidateConfigResponse) {
	var cfg routingModel
	resp.Diagnostics.Append(req.Config.Get(ctx, &cfg)...)
	cfg.validateProviderPreference(ctx, &resp.Diagnostics)
}

// Defer unknown references during planning and recheck before the first write.
func (m *routingModel) validateProviderPreference(ctx context.Context, diags *diag.Diagnostics) {
	var pp providerPreferenceModel
	if !as(ctx, m.ProviderPreference, &pp, diags) || !known(pp.Preset) {
		return
	}
	p := pathRoot("provider_preference")
	if pp.Preset.ValueString() == "split" {
		if known(pp.PinnedProvider) {
			diags.AddAttributeError(p.AtName("pinned_provider"), "Split routing cannot pin a provider",
				"Omit pinned_provider when preset is split, or choose another preset to keep the pin.")
		}
		if pp.ProviderShares.IsNull() {
			diags.AddAttributeError(p.AtName("provider_shares"), "Split routing requires provider_shares",
				"Set provider_shares to the traffic percentages per provider, summing to 100.")
		}
	} else if known(pp.ProviderShares) {
		diags.AddAttributeError(p.AtName("provider_shares"), "provider_shares requires split routing",
			"Omit provider_shares or set preset to split.")
	}
}

func (r *routingResource) setDefaultModel(ctx context.Context, model types.String, diags *diag.Diagnostics) bool {
	var id any
	if known(model) {
		id = model.ValueString()
	}
	_, ok := call(ctx, r.client, "set_org_default_model", map[string]any{"modelId": id}, nil, diags)
	return ok
}

func (r *routingResource) setProviderPreference(ctx context.Context, object, prior types.Object, diags *diag.Diagnostics) bool {
	var pp, held providerPreferenceModel
	if !as(ctx, object, &pp, diags) {
		return !diags.HasError()
	}
	as(ctx, prior, &held, diags)
	// update_provider_preference replaces every exclusion, so the ones this
	// resource did not hold are sent along with the declared ones: a provider
	// blocked through aireserve_model_governance stays blocked.
	blockListMu.Lock()
	defer blockListMu.Unlock()
	current, ok := excludedProviders(ctx, r.client, diags)
	if !ok {
		return false
	}
	preset := pp.Preset.ValueString()
	input := map[string]any{"preset": preset, "keepConversationOnProvider": pp.KeepConversationOnProvider.ValueBool()}
	var w weightsModel
	if as(ctx, pp.Weights, &w, diags) {
		input["weights"] = map[string]any{"price": w.Price.ValueInt64(), "latency": w.Latency.ValueInt64(), "reliability": w.Reliability.ValueInt64()}
	}
	declared := stringsOf(ctx, pp.ExcludedProviders, diags)
	input["excludedProviders"] = pooledWrite(r.client, blockListRouting, declared, current, stringsOf(ctx, held.ExcludedProviders, diags))
	// The pin is declared state: sent as the value or as null, so a pin set by
	// hand is cleared rather than silently kept. A split never carries one.
	if known(pp.PinnedProvider) {
		input["pinnedProvider"] = pp.PinnedProvider.ValueString()
	} else if preset != "split" {
		input["pinnedProvider"] = nil
	}
	if known(pp.ProviderShares) {
		shares := map[string]int64{}
		diags.Append(pp.ProviderShares.ElementsAs(ctx, &shares, false)...)
		input["providerShares"] = shares
	}
	if diags.HasError() {
		return false
	}
	if _, ok = call(ctx, r.client, "update_provider_preference", input, nil, diags); !ok {
		return false
	}
	noteDeclared(r.client, blockListRouting, declared)
	return true
}

func (r *routingResource) setTierSwitching(ctx context.Context, object types.Object, diags *diag.Diagnostics) bool {
	var t tierSwitchingModel
	if !as(ctx, object, &t, diags) {
		return !diags.HasError()
	}
	input := map[string]any{
		"enabled":          t.Enabled.ValueBool(),
		"efficientModelId": t.EfficientModelID.ValueString(),
		"reasoningEffort":  t.ReasoningEffort.ValueString(),
	}
	optionalString(input, "sensitivity", t.Sensitivity)
	_, ok := call(ctx, r.client, "update_tier_routing", input, nil, diags)
	return ok
}

// Selections and tuning are independent writes. Record each before attempting
// the next, leaving the prior tuning and instructions intact if tuning fails.
func (r *routingResource) setRouter(ctx context.Context, object, previous types.Object, diags *diag.Diagnostics, record func(path.Path, attr.Value) bool) bool {
	var router, prior routerModel
	if !as(ctx, object, &router, diags) {
		return !diags.HasError()
	}
	p := pathRoot("router")
	managed := as(ctx, previous, &prior, diags)
	selectionsChanged := !managed || !router.EnrolledCatalogIDs.Equal(prior.EnrolledCatalogIDs) || !router.BlockedCatalogIDs.Equal(prior.BlockedCatalogIDs)
	if selectionsChanged {
		enrolled, blocked := stringsOf(ctx, router.EnrolledCatalogIDs, diags), stringsOf(ctx, router.BlockedCatalogIDs, diags)
		if enrolled == nil {
			enrolled = []string{}
		}
		if blocked == nil {
			blocked = []string{}
		}
		if diags.HasError() {
			return false
		}
		input := map[string]any{"routerModelIds": enrolled, "routerBlockedModelIds": blocked}
		if _, ok := call(ctx, r.client, "update_router_selections", input, nil, diags); !ok {
			return false
		}
		if !record(p.AtName("enrolled_catalog_ids"), router.EnrolledCatalogIDs) ||
			!record(p.AtName("blocked_catalog_ids"), router.BlockedCatalogIDs) {
			return false
		}
	}
	tuningChanged := !managed || !router.Tuning.Equal(prior.Tuning) || !router.Instructions.Equal(prior.Instructions)
	if tuningChanged {
		input := map[string]any{}
		var t tuningModel
		if as(ctx, router.Tuning, &t, diags) {
			input["tuning"] = map[string]any{"smarter": t.Smarter.ValueInt64(), "cheaper": t.Cheaper.ValueInt64(), "faster": t.Faster.ValueInt64()}
		}
		if known(router.Instructions) {
			input["instructions"] = router.Instructions.ValueString()
		} else if !managed || known(prior.Instructions) {
			// The API patches only named fields. Take ownership on create or
			// re-add just as when removing instructions from a managed router.
			input["instructions"] = ""
		}
		if diags.HasError() {
			return false
		}
		if len(input) > 0 {
			if _, ok := call(ctx, r.client, "update_router_tuning", input, nil, diags); !ok {
				return false
			}
			if known(router.Tuning) && !record(p.AtName("tuning"), router.Tuning) {
				return false
			}
			if _, sent := input["instructions"]; sent {
				return record(p.AtName("instructions"), router.Instructions)
			}
		}
	}
	return true
}

func (r *routingResource) setEndpoint(ctx context.Context, object types.Object, diags *diag.Diagnostics) bool {
	var e byoEndpointModel
	if !as(ctx, object, &e, diags) {
		return !diags.HasError()
	}
	input := map[string]any{"endpointUrl": e.EndpointURL.ValueString(), "method": e.Method.ValueString(), "tuneWith": e.TuneWith.ValueString()}
	_, ok := call(ctx, r.client, "set_router_endpoint", input, nil, diags)
	return ok
}

// endpointChanged compares the declared parts of the endpoint block, since
// `validated_at` is computed and unknown in every plan that touches the resource.
func endpointChanged(ctx context.Context, plan, state types.Object, diags *diag.Diagnostics) bool {
	if known(plan) != known(state) {
		return true
	}
	if !known(plan) {
		return false
	}
	var p, s byoEndpointModel
	if !as(ctx, plan, &p, diags) || !as(ctx, state, &s, diags) {
		return false
	}
	return !p.EndpointURL.Equal(s.EndpointURL) || !p.Method.Equal(s.Method) || !p.TuneWith.Equal(s.TuneWith)
}

func (r *routingResource) finish(ctx context.Context, model *routingModel, diags *diag.Diagnostics, state stateSetter) {
	var read routingRead
	if _, ok := call(ctx, r.client, "get_routing_overview", map[string]any{}, &read, diags); !ok {
		return
	}
	model.set(ctx, &read, diags, false)
	if diags.HasError() {
		return
	}
	diags.Append(state.Set(ctx, model)...)
}

func (r *routingResource) Create(ctx context.Context, req resource.CreateRequest, resp *resource.CreateResponse) {
	// Start with a typed null state until the first write succeeds.
	resp.State.RemoveResource(ctx)
	r.apply(ctx, req.Plan, &resp.State, &resp.Diagnostics)
}

func (r *routingResource) Read(ctx context.Context, req resource.ReadRequest, resp *resource.ReadResponse) {
	var state routingModel
	resp.Diagnostics.Append(req.State.Get(ctx, &state)...)
	if resp.Diagnostics.HasError() {
		return
	}
	r.finish(ctx, &state, &resp.Diagnostics, &resp.State)
}

func (r *routingResource) Update(ctx context.Context, req resource.UpdateRequest, resp *resource.UpdateResponse) {
	resp.State = req.State
	r.apply(ctx, req.Plan, &resp.State, &resp.Diagnostics)
}

func (r *routingResource) apply(ctx context.Context, planned tfsdk.Plan, state *tfsdk.State, d *diag.Diagnostics) {
	// In this copy of the plan, resolve the singleton ID and leave a newly
	// saved endpoint's validation time null until the overview supplies it.
	d.Append(planned.SetAttribute(ctx, pathRoot("id"), organizationID)...)
	var endpoint types.Object
	d.Append(planned.GetAttribute(ctx, pathRoot("byo_endpoint"), &endpoint)...)
	if known(endpoint) {
		d.Append(planned.SetAttribute(ctx, pathRoot("byo_endpoint").AtName("validated_at"), types.StringNull())...)
	}
	if !planned.Raw.IsFullyKnown() {
		d.AddError("Unknown routing setting", "All routing inputs must be known before applying changes.")
		return
	}
	var plan, prior routingModel
	d.Append(planned.Get(ctx, &plan)...)
	if !state.Raw.IsNull() {
		d.Append(state.Get(ctx, &prior)...)
	}
	plan.validateProviderPreference(ctx, d)
	if d.HasError() {
		return
	}

	// Start from prior state (null on create). Only acknowledged writes should
	// survive a later failure, including failure of the final overview read.
	record := func(p path.Path, value attr.Value) bool {
		if state.Raw.IsNull() {
			d.Append(state.SetAttribute(ctx, pathRoot("id"), plan.ID)...)
		}
		d.Append(state.SetAttribute(ctx, p, value)...)
		return !d.HasError()
	}
	if !plan.DefaultModelID.Equal(prior.DefaultModelID) {
		if !r.setDefaultModel(ctx, plan.DefaultModelID, d) || !record(pathRoot("default_model_id"), plan.DefaultModelID) {
			return
		}
	}
	if known(plan.ProviderPreference) && !plan.ProviderPreference.Equal(prior.ProviderPreference) {
		if !r.setProviderPreference(ctx, plan.ProviderPreference, prior.ProviderPreference, d) || !record(pathRoot("provider_preference"), plan.ProviderPreference) {
			return
		}
	}
	if known(plan.TierSwitching) && !plan.TierSwitching.Equal(prior.TierSwitching) {
		if !r.setTierSwitching(ctx, plan.TierSwitching, d) || !record(pathRoot("tier_switching"), plan.TierSwitching) {
			return
		}
	}
	if !plan.Router.Equal(prior.Router) && !r.setRouter(ctx, plan.Router, prior.Router, d, record) {
		return
	}
	if endpointChanged(ctx, plan.ByoEndpoint, prior.ByoEndpoint, d) {
		if known(plan.ByoEndpoint) {
			if !r.setEndpoint(ctx, plan.ByoEndpoint, d) {
				return
			}
		} else if _, ok := call(ctx, r.client, "clear_router_endpoint", map[string]any{}, nil, d); !ok {
			return
		}
		if !record(pathRoot("byo_endpoint"), plan.ByoEndpoint) {
			return
		}
	}
	r.finish(ctx, &plan, d, state)
}

// Delete forgets the resource and changes nothing: there is no neutral
// routing to return the organization to.
func (r *routingResource) Delete(_ context.Context, _ resource.DeleteRequest, _ *resource.DeleteResponse) {
}

// ImportState reads the whole setup, so the imported state shows every
// block; the configuration then decides which of them stay managed.
func (r *routingResource) ImportState(ctx context.Context, req resource.ImportStateRequest, resp *resource.ImportStateResponse) {
	if req.ID != organizationID {
		resp.Diagnostics.AddError("Unexpected import id", "The routing setup is a singleton; import it as `"+organizationID+"`.")
		return
	}
	var read routingRead
	if _, ok := call(ctx, r.client, "get_routing_overview", map[string]any{}, &read, &resp.Diagnostics); !ok {
		return
	}
	model := routingModel{
		ProviderPreference: types.ObjectNull(providerPreferenceTypes), TierSwitching: types.ObjectNull(tierSwitchingTypes),
		Router: types.ObjectNull(routerTypes), ByoEndpoint: types.ObjectNull(byoEndpointTypes),
	}
	model.set(ctx, &read, &resp.Diagnostics, true)
	// An import takes over none of the exclusions: they may be
	// aireserve_model_governance's, and the apply after it must remove none.
	var pp providerPreferenceModel
	if as(ctx, model.ProviderPreference, &pp, &resp.Diagnostics) {
		pp.ExcludedProviders = types.ListNull(types.StringType)
		model.ProviderPreference = objectOf(ctx, providerPreferenceTypes, pp, &resp.Diagnostics)
	}
	if resp.Diagnostics.HasError() {
		return
	}
	resp.Diagnostics.Append(resp.State.Set(ctx, &model)...)
}
