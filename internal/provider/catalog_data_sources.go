package provider

import (
	"context"

	"github.com/hashicorp/terraform-plugin-framework/attr"
	"github.com/hashicorp/terraform-plugin-framework/datasource"
	"github.com/hashicorp/terraform-plugin-framework/datasource/schema"
	"github.com/hashicorp/terraform-plugin-framework/diag"
	"github.com/hashicorp/terraform-plugin-framework/types"

	"github.com/Audacity-Investments/terraform-provider-aireserve/internal/admin"
)

// The catalog data sources (AIR-1888): the models the organization may name
// in a policy and the serving providers behind them, read through
// `list_models` and `list_serving_providers`. They exist so a configuration
// never copies an id from the docs by hand: the maker labels and provider
// slugs here are exactly the vocabulary the policy resources accept.

// --- models ----------------------------------------------------------------

type catalogPricingRead struct {
	InputPer1mTokens  float64 `json:"inputPer1mTokens"`
	OutputPer1mTokens float64 `json:"outputPer1mTokens"`
}

type catalogServingOptionRead struct {
	Provider string `json:"provider"`
	ModelID  string `json:"modelId"`
}

type catalogServingOptionsRead struct {
	Family         string                     `json:"family"`
	AutoModelID    string                     `json:"autoModelId"`
	CatalogModelID *string                    `json:"catalogModelId"`
	Providers      []catalogServingOptionRead `json:"providers"`
}

type catalogModelRead struct {
	ID              string                     `json:"id"`
	Name            string                     `json:"name"`
	Maker           string                     `json:"maker"`
	ServingProvider *string                    `json:"servingProvider"`
	ComputeProvider *string                    `json:"computeProvider"`
	Blocked         bool                       `json:"blocked"`
	Pricing         *catalogPricingRead        `json:"pricing"`
	CatalogID       *string                    `json:"catalogId"`
	ServingOptions  *catalogServingOptionsRead `json:"servingOptions"`
}

type catalogModelsRead struct {
	Models            []catalogModelRead `json:"models"`
	OrgDefaultModelID *string            `json:"orgDefaultModelId"`
	SelectionLocked   bool               `json:"selectionLocked"`
	TotalCount        int64              `json:"totalCount"`
}

type catalogPricingRow struct {
	InputPer1mTokens  types.Float64 `tfsdk:"input_per_1m_tokens"`
	OutputPer1mTokens types.Float64 `tfsdk:"output_per_1m_tokens"`
}

var catalogPricingTypes = map[string]attr.Type{
	"input_per_1m_tokens": types.Float64Type, "output_per_1m_tokens": types.Float64Type,
}

type catalogServingOptionRow struct {
	Provider types.String `tfsdk:"provider"`
	ModelID  types.String `tfsdk:"model_id"`
}

var catalogServingOptionTypes = map[string]attr.Type{"provider": types.StringType, "model_id": types.StringType}

type catalogServingOptionsRow struct {
	Family         types.String `tfsdk:"family"`
	AutoModelID    types.String `tfsdk:"auto_model_id"`
	CatalogModelID types.String `tfsdk:"catalog_model_id"`
	Providers      types.List   `tfsdk:"providers"`
}

var catalogServingOptionsTypes = map[string]attr.Type{
	"family": types.StringType, "auto_model_id": types.StringType, "catalog_model_id": types.StringType,
	"providers": types.ListType{ElemType: types.ObjectType{AttrTypes: catalogServingOptionTypes}},
}

type catalogModelRow struct {
	ID              types.String `tfsdk:"id"`
	Name            types.String `tfsdk:"name"`
	Maker           types.String `tfsdk:"maker"`
	ServingProvider types.String `tfsdk:"serving_provider"`
	ComputeProvider types.String `tfsdk:"compute_provider"`
	Blocked         types.Bool   `tfsdk:"blocked"`
	Pricing         types.Object `tfsdk:"pricing"`
	CatalogID       types.String `tfsdk:"catalog_id"`
	ServingOptions  types.Object `tfsdk:"serving_options"`
}

var catalogModelTypes = map[string]attr.Type{
	"id": types.StringType, "name": types.StringType, "maker": types.StringType,
	"serving_provider": types.StringType, "compute_provider": types.StringType, "blocked": types.BoolType,
	"pricing":         types.ObjectType{AttrTypes: catalogPricingTypes},
	"catalog_id":      types.StringType,
	"serving_options": types.ObjectType{AttrTypes: catalogServingOptionsTypes},
}

func catalogModelRowOf(ctx context.Context, m *catalogModelRead, diags *diag.Diagnostics) catalogModelRow {
	row := catalogModelRow{
		ID:              types.StringValue(m.ID),
		Name:            types.StringValue(m.Name),
		Maker:           types.StringValue(m.Maker),
		ServingProvider: stringOrNull(m.ServingProvider),
		ComputeProvider: stringOrNull(m.ComputeProvider),
		Blocked:         types.BoolValue(m.Blocked),
		CatalogID:       stringOrNull(m.CatalogID),
		Pricing:         types.ObjectNull(catalogPricingTypes),
		ServingOptions:  types.ObjectNull(catalogServingOptionsTypes),
	}
	if m.Pricing != nil {
		row.Pricing = objectOf(ctx, catalogPricingTypes, catalogPricingRow{
			InputPer1mTokens:  types.Float64Value(m.Pricing.InputPer1mTokens),
			OutputPer1mTokens: types.Float64Value(m.Pricing.OutputPer1mTokens),
		}, diags)
	}
	if m.ServingOptions != nil {
		providers := make([]catalogServingOptionRow, 0, len(m.ServingOptions.Providers))
		for _, p := range m.ServingOptions.Providers {
			providers = append(providers, catalogServingOptionRow{Provider: types.StringValue(p.Provider), ModelID: types.StringValue(p.ModelID)})
		}
		row.ServingOptions = objectOf(ctx, catalogServingOptionsTypes, catalogServingOptionsRow{
			Family:         types.StringValue(m.ServingOptions.Family),
			AutoModelID:    types.StringValue(m.ServingOptions.AutoModelID),
			CatalogModelID: stringOrNull(m.ServingOptions.CatalogModelID),
			Providers:      listOf(ctx, catalogServingOptionTypes, providers, diags),
		}, diags)
	}
	return row
}

// catalogModelAttributes is the shape of one model, shared by the list and
// the single read.
func catalogModelAttributes() map[string]schema.Attribute {
	return map[string]schema.Attribute{
		"id":               cString("The model id requests send and `allowed_models` / `blocked_models` take."),
		"name":             cString("Display name."),
		"maker":            cString("The maker as `allowed_makers` / `blocked_makers` take it (`Anthropic`, `OpenAI`, `Alibaba`, ...)."),
		"serving_provider": cString("The serving-provider slug `allowed_providers` / `blocked_providers` take; null when the gateway cannot name one."),
		"compute_provider": cString("Display name of the provider hosting the weights when it is not the maker; null otherwise."),
		"blocked":          cBool("Whether the organization's governance blocks this model."),
		"pricing": schema.SingleNestedAttribute{
			MarkdownDescription: "Live rates in USD per million tokens; null when no price is known.",
			Computed:            true,
			Attributes: map[string]schema.Attribute{
				"input_per_1m_tokens":  cFloat(""),
				"output_per_1m_tokens": cFloat(""),
			},
		},
		"catalog_id": cString("The public catalog id (`author/slug`) this model serves; null for gateway-only ids."),
		"serving_options": schema.SingleNestedAttribute{
			MarkdownDescription: "Where else the same weights are served, when more than one provider serves them; null for a model one provider serves.",
			Computed:            true,
			Attributes: map[string]schema.Attribute{
				"family":           cString("The same-weights family name."),
				"auto_model_id":    cString("The family's `:auto` id, which lets the provider preference pick a serving provider per request."),
				"catalog_model_id": cString("The family's public catalog id, or null."),
				"providers": cRows("", map[string]schema.Attribute{
					"provider": cString("Serving-provider slug."),
					"model_id": cString("The model id that provider serves."),
				}),
			},
		},
	}
}

type catalogModelsModel struct {
	ID                types.String `tfsdk:"id"`
	Maker             types.String `tfsdk:"maker"`
	ServingProvider   types.String `tfsdk:"serving_provider"`
	Query             types.String `tfsdk:"query"`
	IncludeBlocked    types.Bool   `tfsdk:"include_blocked"`
	Models            types.List   `tfsdk:"models"`
	OrgDefaultModelID types.String `tfsdk:"org_default_model_id"`
	SelectionLocked   types.Bool   `tfsdk:"selection_locked"`
	TotalCount        types.Int64  `tfsdk:"total_count"`
}

type catalogModelsDataSource struct {
	client *admin.Client
}

var (
	_ datasource.DataSource              = (*catalogModelsDataSource)(nil)
	_ datasource.DataSourceWithConfigure = (*catalogModelsDataSource)(nil)
)

func newModelsDataSource() datasource.DataSource { return &catalogModelsDataSource{} }

func (d *catalogModelsDataSource) Metadata(_ context.Context, req datasource.MetadataRequest, resp *datasource.MetadataResponse) {
	resp.TypeName = req.ProviderTypeName + "_models"
}

func (d *catalogModelsDataSource) Schema(_ context.Context, _ datasource.SchemaRequest, resp *datasource.SchemaResponse) {
	resp.Schema = schema.Schema{
		MarkdownDescription: "The organization's chat model catalog (`list_models`): every model's id, name, maker, " +
			"serving provider, live pricing and whether the organization's governance blocks it, as the " +
			"organization sees it (no team or person narrowing), with the default model and the selection lock. " +
			"The maker labels and provider slugs are exactly what `aireserve_model_governance` and the model " +
			"policy resources accept. Filter by maker, serving provider or a text match.",
		Attributes: map[string]schema.Attribute{
			"id": schema.StringAttribute{MarkdownDescription: "Always `" + organizationID + "`.", Computed: true},
			"maker": schema.StringAttribute{
				MarkdownDescription: "Keep only models by this maker, an exact label as `aireserve_providers` and the maker lists spell it (`Anthropic`). A label the registry does not know is refused.",
				Optional:            true,
			},
			"serving_provider": schema.StringAttribute{
				MarkdownDescription: "Keep only models served by this serving-provider slug (`anthropic`, `bedrock`, ...). An unknown slug is refused. (Named `serving_provider` because `provider` is reserved in Terraform.)",
				Optional:            true,
			},
			"query": schema.StringAttribute{
				MarkdownDescription: "Keep only models whose id or name contains this text, case-insensitively.",
				Optional:            true,
			},
			"include_blocked": schema.BoolAttribute{
				MarkdownDescription: "Keep models the organization's governance blocks, flagged `blocked = true`. Default `true`; `false` lists only what members may use.",
				Optional:            true,
			},
			"models":               cRows("", catalogModelAttributes()),
			"org_default_model_id": cString("The organization's stored default model id; null when the platform default applies."),
			"selection_locked":     cBool("Members are kept on the organization's default model in chat."),
			"total_count":          cInt("Models listed after the filters."),
		},
	}
}

func (d *catalogModelsDataSource) Configure(_ context.Context, req datasource.ConfigureRequest, resp *datasource.ConfigureResponse) {
	d.client = clientFrom(req.ProviderData, &resp.Diagnostics)
}

func (d *catalogModelsDataSource) Read(ctx context.Context, req datasource.ReadRequest, resp *datasource.ReadResponse) {
	var cfg catalogModelsModel
	resp.Diagnostics.Append(req.Config.Get(ctx, &cfg)...)
	if resp.Diagnostics.HasError() {
		return
	}
	input := map[string]any{}
	optionalString(input, "maker", cfg.Maker)
	optionalString(input, "provider", cfg.ServingProvider)
	optionalString(input, "q", cfg.Query)
	optionalBool(input, "includeBlocked", cfg.IncludeBlocked)
	var read catalogModelsRead
	if _, ok := call(ctx, d.client, "list_models", input, &read, &resp.Diagnostics); !ok {
		return
	}
	rows := make([]catalogModelRow, 0, len(read.Models))
	for i := range read.Models {
		rows = append(rows, catalogModelRowOf(ctx, &read.Models[i], &resp.Diagnostics))
	}
	cfg.ID = types.StringValue(organizationID)
	cfg.Models = listOf(ctx, catalogModelTypes, rows, &resp.Diagnostics)
	cfg.OrgDefaultModelID = stringOrNull(read.OrgDefaultModelID)
	cfg.SelectionLocked = types.BoolValue(read.SelectionLocked)
	cfg.TotalCount = types.Int64Value(read.TotalCount)
	resp.Diagnostics.Append(resp.State.Set(ctx, &cfg)...)
}

// --- one model -------------------------------------------------------------

type catalogModelModel struct {
	ID              types.String `tfsdk:"id"`
	Name            types.String `tfsdk:"name"`
	Maker           types.String `tfsdk:"maker"`
	ServingProvider types.String `tfsdk:"serving_provider"`
	ComputeProvider types.String `tfsdk:"compute_provider"`
	Blocked         types.Bool   `tfsdk:"blocked"`
	Pricing         types.Object `tfsdk:"pricing"`
	CatalogID       types.String `tfsdk:"catalog_id"`
	ServingOptions  types.Object `tfsdk:"serving_options"`
}

type catalogModelDataSource struct {
	client *admin.Client
}

var (
	_ datasource.DataSource              = (*catalogModelDataSource)(nil)
	_ datasource.DataSourceWithConfigure = (*catalogModelDataSource)(nil)
)

func newModelDataSource() datasource.DataSource { return &catalogModelDataSource{} }

func (d *catalogModelDataSource) Metadata(_ context.Context, req datasource.MetadataRequest, resp *datasource.MetadataResponse) {
	resp.TypeName = req.ProviderTypeName + "_model"
}

func (d *catalogModelDataSource) Schema(_ context.Context, _ datasource.SchemaRequest, resp *datasource.SchemaResponse) {
	attributes := catalogModelAttributes()
	attributes["id"] = schema.StringAttribute{
		MarkdownDescription: "The model id, as requests send it (`claude-opus-4`, `gpt-5`). A model the organization's catalog does not list is an error.",
		Required:            true,
	}
	resp.Schema = schema.Schema{
		MarkdownDescription: "One model of the organization's catalog by id (`list_models`): its maker, serving " +
			"provider, pricing and whether the organization's governance blocks it, with the other providers " +
			"serving the same weights. Reading a model that the catalog does not list fails the plan, which is " +
			"how a configuration catches a retired id before it reaches a policy.",
		Attributes: attributes,
	}
}

func (d *catalogModelDataSource) Configure(_ context.Context, req datasource.ConfigureRequest, resp *datasource.ConfigureResponse) {
	d.client = clientFrom(req.ProviderData, &resp.Diagnostics)
}

func (d *catalogModelDataSource) Read(ctx context.Context, req datasource.ReadRequest, resp *datasource.ReadResponse) {
	var cfg catalogModelModel
	resp.Diagnostics.Append(req.Config.Get(ctx, &cfg)...)
	if resp.Diagnostics.HasError() {
		return
	}
	id := cfg.ID.ValueString()
	// The op has no by-id read; the text filter narrows the list to the
	// candidates and the exact id is picked out of them.
	var read catalogModelsRead
	if _, ok := call(ctx, d.client, "list_models", map[string]any{"q": id, "includeBlocked": true}, &read, &resp.Diagnostics); !ok {
		return
	}
	for i := range read.Models {
		if read.Models[i].ID != id {
			continue
		}
		row := catalogModelRowOf(ctx, &read.Models[i], &resp.Diagnostics)
		state := catalogModelModel{
			ID: row.ID, Name: row.Name, Maker: row.Maker, ServingProvider: row.ServingProvider,
			ComputeProvider: row.ComputeProvider, Blocked: row.Blocked, Pricing: row.Pricing,
			CatalogID: row.CatalogID, ServingOptions: row.ServingOptions,
		}
		resp.Diagnostics.Append(resp.State.Set(ctx, &state)...)
		return
	}
	resp.Diagnostics.AddAttributeError(pathRoot("id"), "Unknown model",
		"The organization's catalog lists no model with the id `"+id+"`. `aireserve_models` lists every id it knows; a retired id is gone from both.")
}

// --- serving providers ------------------------------------------------------

type servingProviderRead struct {
	Slug            string `json:"slug"`
	Label           string `json:"label"`
	SameWeightsPool bool   `json:"sameWeightsPool"`
}

type servingProvidersRead struct {
	Providers  []servingProviderRead `json:"providers"`
	TotalCount int64                 `json:"totalCount"`
}

type servingProviderRow struct {
	Slug            types.String `tfsdk:"slug"`
	Label           types.String `tfsdk:"label"`
	SameWeightsPool types.Bool   `tfsdk:"same_weights_pool"`
}

var servingProviderTypes = map[string]attr.Type{
	"slug": types.StringType, "label": types.StringType, "same_weights_pool": types.BoolType,
}

type servingProvidersModel struct {
	ID         types.String `tfsdk:"id"`
	Providers  types.List   `tfsdk:"providers"`
	TotalCount types.Int64  `tfsdk:"total_count"`
}

var providersDataSource = &listDataSource{
	suffix: "providers",
	description: "The serving providers the gateway routes to (`list_serving_providers`), by slug: the vocabulary " +
		"`allowed_providers` / `blocked_providers` on `aireserve_model_governance` and the model policy " +
		"resources, and `excluded_providers` on `aireserve_routing`, accept. Sorted by label.",
	attributes: map[string]schema.Attribute{
		"providers": cRows("", map[string]schema.Attribute{
			"slug":              cString("The slug the provider lists take."),
			"label":             cString("Display name."),
			"same_weights_pool": cBool("Whether the provider serves open weights that other providers also serve, so the provider preference can pick among them."),
		}),
		"total_count": cInt(""),
	},
	read: func(ctx context.Context, client *admin.Client, diags *diag.Diagnostics) any {
		var read servingProvidersRead
		if _, ok := call(ctx, client, "list_serving_providers", map[string]any{}, &read, diags); !ok {
			return nil
		}
		rows := make([]servingProviderRow, 0, len(read.Providers))
		for _, p := range read.Providers {
			rows = append(rows, servingProviderRow{Slug: types.StringValue(p.Slug), Label: types.StringValue(p.Label), SameWeightsPool: types.BoolValue(p.SameWeightsPool)})
		}
		return &servingProvidersModel{
			ID:         types.StringValue(organizationID),
			Providers:  listOf(ctx, servingProviderTypes, rows, diags),
			TotalCount: types.Int64Value(read.TotalCount),
		}
	},
}
