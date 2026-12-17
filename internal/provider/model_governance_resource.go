package provider

import (
	"context"

	"github.com/hashicorp/terraform-plugin-framework-validators/listvalidator"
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

// governanceRead is get_model_governance's data payload: the organization's
// own model rules as stored. A null allow list is "no allow list"; an empty
// block list is "none".
type governanceRead struct {
	SelectionLocked    bool     `json:"selectionLocked"`
	AllowedModelIds    []string `json:"allowedModelIds"`
	BlockedModelIds    []string `json:"blockedModelIds"`
	AllowedModelMakers []string `json:"allowedModelMakers"`
	BlockedModelMakers []string `json:"blockedModelMakers"`
	AllowedProviders   []string `json:"allowedProviders"`
	BlockedProviders   []string `json:"blockedProviders"`
	DefaultModelID     *string  `json:"defaultModelId"`
}

type governanceModel struct {
	ID               types.String `tfsdk:"id"`
	SelectionLocked  types.Bool   `tfsdk:"selection_locked"`
	AllowedModels    types.List   `tfsdk:"allowed_models"`
	BlockedModels    types.List   `tfsdk:"blocked_models"`
	AllowedMakers    types.List   `tfsdk:"allowed_makers"`
	BlockedMakers    types.List   `tfsdk:"blocked_makers"`
	AllowedProviders types.List   `tfsdk:"allowed_providers"`
	BlockedProviders types.List   `tfsdk:"blocked_providers"`
	DefaultModelID   types.String `tfsdk:"default_model_id"`
}

func (m *governanceModel) set(ctx context.Context, read *governanceRead, diags *diag.Diagnostics) {
	// The API cares about membership, but Terraform requires the planned
	// list order on apply and the same order on subsequent refreshes.
	list := func(prior types.List, stored []string) types.List {
		if known(prior) && sameStrings(stringsOf(ctx, prior, diags), stored) {
			return prior
		}
		return stringListOrNull(stored)
	}
	m.ID = types.StringValue(organizationID)
	m.SelectionLocked = types.BoolValue(read.SelectionLocked)
	m.AllowedModels = list(m.AllowedModels, read.AllowedModelIds)
	m.BlockedModels = list(m.BlockedModels, read.BlockedModelIds)
	m.AllowedMakers = list(m.AllowedMakers, read.AllowedModelMakers)
	m.BlockedMakers = list(m.BlockedMakers, read.BlockedModelMakers)
	m.AllowedProviders = list(m.AllowedProviders, read.AllowedProviders)
	m.BlockedProviders = list(m.BlockedProviders, read.BlockedProviders)
	m.DefaultModelID = stringOrNull(read.DefaultModelID)
}

type governanceResource struct {
	client *admin.Client
}

var (
	_ resource.Resource                = (*governanceResource)(nil)
	_ resource.ResourceWithConfigure   = (*governanceResource)(nil)
	_ resource.ResourceWithImportState = (*governanceResource)(nil)
)

func newModelGovernanceResource() resource.Resource { return &governanceResource{} }

func (r *governanceResource) Metadata(_ context.Context, req resource.MetadataRequest, resp *resource.MetadataResponse) {
	resp.TypeName = req.ProviderTypeName + "_model_governance"
}

func (r *governanceResource) Schema(_ context.Context, _ resource.SchemaRequest, resp *resource.SchemaResponse) {
	list := func(description string, max int) schema.ListAttribute {
		return schema.ListAttribute{
			MarkdownDescription: description,
			ElementType:         types.StringType,
			Optional:            true,
			Validators:          []validator.List{listvalidator.SizeAtMost(max), listvalidator.UniqueValues()},
		}
	}
	resp.Schema = schema.Schema{
		MarkdownDescription: "The organization's model governance (`get_model_governance`, `set_model_governance`, " +
			"`set_allowed_providers`, `set_blocked_providers`): whether members may pick models themselves, " +
			"and the allow-only and block lists of models, makers and serving providers that every team, " +
			"person and key inherits and may only narrow. The resource declares the whole governance: a list " +
			"left out is none, and `selection_locked` defaults to `false`. A singleton, id `organization`; " +
			"import with that id. Destroying the resource leaves governance in place. To lift all rules managed " +
			"here, set `selection_locked = false`, clear all six lists and apply before destroying the resource. " +
			"`blocked_providers` shares its pooled providers with `aireserve_routing`; see that attribute. " +
			"The organization's default model is `aireserve_routing.default_model_id`.",
		Attributes: map[string]schema.Attribute{
			"id": schema.StringAttribute{
				MarkdownDescription: "Always `organization`.",
				Computed:            true,
				PlanModifiers:       []planmodifier.String{stringplanmodifier.UseStateForUnknown()},
			},
			"selection_locked": schema.BoolAttribute{
				MarkdownDescription: "`true` keeps members on the organization's default model in chat: the model picker is read-only.",
				Optional:            true,
				Computed:            true,
				Default:             booldefault.StaticBool(false),
			},
			"allowed_models":    list("Allow **only** these model ids organization-wide, up to 100. Left out: no allow list.", 100),
			"blocked_models":    list("Refuse these model ids organization-wide, up to 100.", 100),
			"allowed_makers":    list("Allow **only** chat and text models from these makers, including models they add later. Maker names as the catalog spells them: `Anthropic`, `OpenAI`, `Google`, `xAI`, `Meta`, `Mistral`, `DeepSeek`.", 50),
			"blocked_makers":    list("Refuse every chat and text model from these makers, spelled as the catalog spells them.", 50),
			"allowed_providers": list("Allow **only** these serving providers, by slug as `aireserve_providers` lists them (`anthropic`, `openai`, `bedrock`, `vertex`, `azure`, `fireworks`, `together`, `deepinfra`, ...). Left out: any provider.", 50),
			"blocked_providers": list("Block these serving providers, by slug. A blocked provider that was pinned in routing is unpinned. "+
				"A pooled provider (`same_weights_pool` on `aireserve_providers`, for example `deepinfra`) is stored as one of the "+
				"provider preference's exclusions, the list `aireserve_routing` writes as `excluded_providers`. This resource adds the "+
				"pooled providers it declares and removes the ones it stops declaring; one excluded elsewhere is left in place and is "+
				"not reported here, and an import takes over none. `data.aireserve_model_governance` lists every blocked provider.", 50),
			"default_model_id": schema.StringAttribute{
				MarkdownDescription: "The organization's default chat model, read only here; manage it with `aireserve_routing`.",
				Computed:            true,
			},
		},
	}
}

func (r *governanceResource) Configure(_ context.Context, req resource.ConfigureRequest, resp *resource.ConfigureResponse) {
	r.client = clientFrom(req.ProviderData, &resp.Diagnostics)
}

// read is the governance as this resource holds it. get_model_governance
// answers blockedProviders without the pooled providers (they are stored as
// the provider preference's exclusions), so the ones `held` names are looked
// up there and reported while they are still excluded. See
// provider_block_list.go.
func (r *governanceResource) read(ctx context.Context, held []string, diags *diag.Diagnostics) (*governanceRead, bool) {
	var read governanceRead
	if _, ok := call(ctx, r.client, "get_model_governance", map[string]any{}, &read, diags); !ok {
		return nil, false
	}
	var pooled []string
	for _, slug := range held {
		if !containsString(read.BlockedProviders, slug) {
			pooled = append(pooled, slug)
		}
	}
	if len(pooled) > 0 {
		excluded, ok := excludedProviders(ctx, r.client, diags)
		if !ok {
			return nil, false
		}
		read.BlockedProviders = append(read.BlockedProviders, stillExcluded(pooled, excluded)...)
	}
	return &read, true
}

func (r *governanceResource) finish(ctx context.Context, model *governanceModel, diags *diag.Diagnostics, state stateSetter) {
	read, ok := r.read(ctx, stringsOf(ctx, model.BlockedProviders, diags), diags)
	if !ok {
		return
	}
	model.set(ctx, read, diags)
	diags.Append(state.Set(ctx, model)...)
}

// nullableList adds key to input as the declared list, or as JSON null when
// the attribute is left out, for the allow lists whose null is "no list".
func nullableList(ctx context.Context, input map[string]any, key string, list types.List, diags *diag.Diagnostics) {
	values := stringsOf(ctx, list, diags)
	if values == nil {
		input[key] = nil
		return
	}
	input[key] = values
}

// listOrEmpty adds key to input as the declared list, or as [] when the
// attribute is left out, for the block lists whose "none" is [].
func listOrEmpty(ctx context.Context, input map[string]any, key string, list types.List, diags *diag.Diagnostics) {
	values := stringsOf(ctx, list, diags)
	if values == nil {
		values = []string{}
	}
	input[key] = values
}

// apply sends what differs between the plan and `current`: the model and
// maker rules through set_model_governance, the provider lists through
// their own operations. Lists compare as declared (null and [] are the same
// "none"), so an unchanged rule is never re-sent.
func (r *governanceResource) apply(ctx context.Context, plan, current *governanceModel, diags *diag.Diagnostics) bool {
	same := func(a, b types.List) bool {
		return sameStrings(stringsOf(ctx, a, diags), stringsOf(ctx, b, diags))
	}
	governance := map[string]any{}
	if !plan.SelectionLocked.Equal(current.SelectionLocked) {
		governance["modelSelectionLocked"] = plan.SelectionLocked.ValueBool()
	}
	if !same(plan.AllowedModels, current.AllowedModels) {
		nullableList(ctx, governance, "allowedModelIds", plan.AllowedModels, diags)
	}
	if !same(plan.BlockedModels, current.BlockedModels) {
		listOrEmpty(ctx, governance, "blockedModelIds", plan.BlockedModels, diags)
	}
	if !same(plan.AllowedMakers, current.AllowedMakers) {
		nullableList(ctx, governance, "allowedModelMakers", plan.AllowedMakers, diags)
	}
	if !same(plan.BlockedMakers, current.BlockedMakers) {
		listOrEmpty(ctx, governance, "blockedModelMakers", plan.BlockedMakers, diags)
	}
	if diags.HasError() {
		return false
	}
	if len(governance) > 0 {
		if _, ok := call(ctx, r.client, "set_model_governance", governance, nil, diags); !ok {
			return false
		}
	}
	if !same(plan.AllowedProviders, current.AllowedProviders) {
		input := map[string]any{}
		listOrEmpty(ctx, input, "providers", plan.AllowedProviders, diags)
		if _, ok := call(ctx, r.client, "set_allowed_providers", input, nil, diags); !ok {
			return false
		}
	}
	if !same(plan.BlockedProviders, current.BlockedProviders) {
		if !r.setBlockedProviders(ctx, plan.BlockedProviders, current.BlockedProviders, diags) {
			return false
		}
	}
	return true
}

// setBlockedProviders sends the declared block list. set_blocked_providers
// replaces the whole list, pooled providers included, so the pooled
// providers excluded now that this resource did not hold are sent along:
// they are aireserve_routing's, or the Router page's, to remove.
func (r *governanceResource) setBlockedProviders(ctx context.Context, plan, held types.List, diags *diag.Diagnostics) bool {
	blockListMu.Lock()
	defer blockListMu.Unlock()
	excluded, ok := excludedProviders(ctx, r.client, diags)
	if !ok {
		return false
	}
	declared := stringsOf(ctx, plan, diags)
	providers := pooledWrite(r.client, blockListGovernance, declared, excluded, stringsOf(ctx, held, diags))
	if diags.HasError() {
		return false
	}
	if _, ok = call(ctx, r.client, "set_blocked_providers", map[string]any{"providers": providers}, nil, diags); !ok {
		return false
	}
	noteDeclared(r.client, blockListGovernance, declared)
	return true
}

// sameStrings compares two lists as sets of declared values, with nil and
// empty both meaning "none".
func sameStrings(a, b []string) bool {
	if len(a) != len(b) {
		return false
	}
	seen := make(map[string]int, len(a))
	for _, v := range a {
		seen[v]++
	}
	for _, v := range b {
		if seen[v] == 0 {
			return false
		}
		seen[v]--
	}
	return true
}

func (r *governanceResource) Create(ctx context.Context, req resource.CreateRequest, resp *resource.CreateResponse) {
	var plan governanceModel
	resp.Diagnostics.Append(req.Plan.Get(ctx, &plan)...)
	if resp.Diagnostics.HasError() {
		return
	}
	// The governance always exists: create adopts it and sends what the
	// configuration declares differently.
	read, ok := r.read(ctx, nil, &resp.Diagnostics)
	if !ok {
		return
	}
	var current governanceModel
	current.set(ctx, read, &resp.Diagnostics)
	if !r.apply(ctx, &plan, &current, &resp.Diagnostics) {
		return
	}
	// Every write was acknowledged: record what was sent before the read
	// back, so a failed read does not leave state without the providers this
	// resource now holds (it could then never remove them).
	plan.ID = types.StringValue(organizationID)
	plan.DefaultModelID = current.DefaultModelID
	resp.Diagnostics.Append(resp.State.Set(ctx, &plan)...)
	if resp.Diagnostics.HasError() {
		return
	}
	r.finish(ctx, &plan, &resp.Diagnostics, &resp.State)
}

func (r *governanceResource) Read(ctx context.Context, req resource.ReadRequest, resp *resource.ReadResponse) {
	var state governanceModel
	resp.Diagnostics.Append(req.State.Get(ctx, &state)...)
	if resp.Diagnostics.HasError() {
		return
	}
	r.finish(ctx, &state, &resp.Diagnostics, &resp.State)
}

func (r *governanceResource) Update(ctx context.Context, req resource.UpdateRequest, resp *resource.UpdateResponse) {
	var plan, state governanceModel
	resp.Diagnostics.Append(req.Plan.Get(ctx, &plan)...)
	resp.Diagnostics.Append(req.State.Get(ctx, &state)...)
	if resp.Diagnostics.HasError() {
		return
	}
	if !r.apply(ctx, &plan, &state, &resp.Diagnostics) {
		return
	}
	// As in Create: the acknowledged writes go to state before the read back.
	plan.ID = types.StringValue(organizationID)
	plan.DefaultModelID = state.DefaultModelID
	resp.Diagnostics.Append(resp.State.Set(ctx, &plan)...)
	if resp.Diagnostics.HasError() {
		return
	}
	r.finish(ctx, &plan, &resp.Diagnostics, &resp.State)
}

// Delete forgets the resource and leaves the governance as it is: lifting
// every model rule for the whole organization is a decision to declare,
// not a side effect of removing a block.
func (r *governanceResource) Delete(_ context.Context, _ resource.DeleteRequest, _ *resource.DeleteResponse) {
}

func (r *governanceResource) ImportState(ctx context.Context, req resource.ImportStateRequest, resp *resource.ImportStateResponse) {
	if req.ID != organizationID {
		resp.Diagnostics.AddError("Unexpected import id", "The model governance is a singleton; import it as `"+organizationID+"`.")
		return
	}
	resp.Diagnostics.Append(resp.State.SetAttribute(ctx, path.Root("id"), organizationID)...)
}
