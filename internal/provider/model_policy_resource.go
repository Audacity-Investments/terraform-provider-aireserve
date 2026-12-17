package provider

import (
	"context"
	"errors"
	"net/http"
	"strings"

	"github.com/hashicorp/terraform-plugin-framework-validators/stringvalidator"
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

// policyRead is the `policy` object every model policy read and set returns.
// A missing allow list is null; the maker lists are present only when the
// policy has a maker rule.
type policyRead struct {
	AllowedModels    []string `json:"allowedModels"`
	BlockedModels    []string `json:"blockedModels"`
	AllowedProviders []string `json:"allowedProviders"`
	BlockedProviders []string `json:"blockedProviders"`
	AllowedMakers    []string `json:"allowedMakers"`
	BlockedMakers    []string `json:"blockedMakers"`
}

type policyEnvelope struct {
	Inherits bool       `json:"inherits"`
	Policy   policyRead `json:"policy"`
}

type modelPolicyModel struct {
	ID               types.String `tfsdk:"id"`
	AllowedModels    types.List   `tfsdk:"allowed_models"`
	BlockedModels    types.List   `tfsdk:"blocked_models"`
	AllowedProviders types.List   `tfsdk:"allowed_providers"`
	BlockedProviders types.List   `tfsdk:"blocked_providers"`
	AllowedMakers    types.List   `tfsdk:"allowed_makers"`
	BlockedMakers    types.List   `tfsdk:"blocked_makers"`
	Inherits         types.Bool   `tfsdk:"inherits"`
}

// policyList maps a server list onto state. The server stores "none" as null
// or [], and a configuration says it by leaving the list out, so an empty
// list reads as null unless the configuration declared `[]` (prior).
func policyList(prior types.List, values []string) types.List {
	if len(values) == 0 && !prior.IsNull() && !prior.IsUnknown() && len(prior.Elements()) == 0 {
		return prior
	}
	return stringListOrNull(values)
}

func (m *modelPolicyModel) set(scopeID string, inherits bool, read *policyRead) {
	m.ID = types.StringValue(scopeID)
	m.AllowedModels = policyList(m.AllowedModels, read.AllowedModels)
	m.BlockedModels = policyList(m.BlockedModels, read.BlockedModels)
	m.AllowedProviders = policyList(m.AllowedProviders, read.AllowedProviders)
	m.BlockedProviders = policyList(m.BlockedProviders, read.BlockedProviders)
	m.AllowedMakers = policyList(m.AllowedMakers, read.AllowedMakers)
	m.BlockedMakers = policyList(m.BlockedMakers, read.BlockedMakers)
	m.Inherits = types.BoolValue(inherits)
}

// lists puts the declared lists on a set input; a list left out is none.
func (m *modelPolicyModel) lists(ctx context.Context, input map[string]any, diags *diag.Diagnostics) {
	optionalStrings(ctx, input, "allowedModels", m.AllowedModels, diags)
	optionalStrings(ctx, input, "blockedModels", m.BlockedModels, diags)
	optionalStrings(ctx, input, "allowedProviders", m.AllowedProviders, diags)
	optionalStrings(ctx, input, "blockedProviders", m.BlockedProviders, diags)
	optionalStrings(ctx, input, "allowedMakers", m.AllowedMakers, diags)
	optionalStrings(ctx, input, "blockedMakers", m.BlockedMakers, diags)
}

// policyScope is one level a model policy is set at: which operations, and
// the name of the id the operations and the schema take.
type policyScope struct {
	suffix      string // the type name after the provider prefix
	idAttr      string // the schema attribute naming the scope
	idParam     string // the operation input naming the scope
	getOp       string
	setOp       string
	parentOp    string // empty for a customer id, which has no separate parent row
	description string
	idHelp      string
}

var policyScopes = []policyScope{
	{
		suffix: "team_model_policy", idAttr: "team_id", idParam: "teamId",
		getOp: "get_team_model_policy", setOp: "set_team_model_policy", parentOp: "get_team",
		description: "A team's own model access policy (`get_team_model_policy`, `set_team_model_policy`): " +
			"allow-only and block lists for models, model makers and serving providers, for the team and every " +
			"sub-team beneath it, narrowing what the organization and the parent teams already allow.",
		idHelp: "The team (`aireserve_team.x.id`).",
	},
	{
		suffix: "user_model_policy", idAttr: "user_id", idParam: "userId",
		getOp: "get_user_model_policy", setOp: "set_user_model_policy", parentOp: "get_org_user",
		description: "One member's own model access policy (`get_user_model_policy`, `set_user_model_policy`): " +
			"allow-only and block lists for that person's requests in chat, in coding tools and on their " +
			"personal API keys, narrowing what the organization and their team already allow.",
		idHelp: "The member (`aireserve_member.x.id`).",
	},
	{
		suffix: "api_key_model_policy", idAttr: "api_key_id", idParam: "keyId",
		getOp: "get_api_key_model_policy", setOp: "set_api_key_model_policy", parentOp: "get_client_api_key",
		description: "One API key's own model access policy (`get_api_key_model_policy`, " +
			"`set_api_key_model_policy`): allow-only and block lists for requests made with that key, on top of " +
			"what its organization, team, owner and customer already allow.",
		idHelp: "The key (`aireserve_api_key.x.id`).",
	},
	{
		suffix: "customer_model_policy", idAttr: "end_customer_id", idParam: "endCustomerId",
		getOp: "get_customer_model_policy", setOp: "set_customer_model_policy",
		description: "An end customer's model access policy (`get_customer_model_policy`, " +
			"`set_customer_model_policy`): allow-only and block lists for that customer's keys and tagged requests.",
		idHelp: "The customer id your customer keys or requests carry.",
	},
}

func newModelPolicyResources() []func() resource.Resource {
	out := make([]func() resource.Resource, 0, len(policyScopes))
	for _, scope := range policyScopes {
		scope := scope
		out = append(out, func() resource.Resource { return &modelPolicyResource{scope: scope} })
	}
	return out
}

type modelPolicyResource struct {
	scope  policyScope
	client *admin.Client
}

var (
	_ resource.Resource                = (*modelPolicyResource)(nil)
	_ resource.ResourceWithConfigure   = (*modelPolicyResource)(nil)
	_ resource.ResourceWithImportState = (*modelPolicyResource)(nil)
)

func (r *modelPolicyResource) Metadata(_ context.Context, req resource.MetadataRequest, resp *resource.MetadataResponse) {
	resp.TypeName = req.ProviderTypeName + "_" + r.scope.suffix
}

func (r *modelPolicyResource) Schema(_ context.Context, _ resource.SchemaRequest, resp *resource.SchemaResponse) {
	list := func(description string) schema.ListAttribute {
		return schema.ListAttribute{MarkdownDescription: description, ElementType: types.StringType, Optional: true}
	}
	resp.Schema = schema.Schema{
		MarkdownDescription: r.scope.description + " Every apply replaces the whole policy with the declared " +
			"lists; a list left out is none. A policy with no lists at all is the same as none: the scope " +
			"inherits again (`inherits = true`), which is also what destroying the resource does. A policy " +
			"cleared outside Terraform is planned for re-application. One policy per scope; import by the scope's id.",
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
			"allowed_models":    list("Allow only these model ids; intersects with what applies from above."),
			"blocked_models":    list("Refuse these model ids, on top of anything blocked above."),
			"allowed_providers": list("Allow only these serving providers, for every model."),
			"blocked_providers": list("Block these serving providers, on top of any blocked above."),
			"allowed_makers":    list("Allow only chat and text models from these makers, including models they add later. Maker names as the catalog spells them: `Anthropic`, `OpenAI`, `Google`, `xAI`, `Meta`, `Mistral`, `DeepSeek`; the server refuses any other spelling."),
			"blocked_makers":    list("Refuse every chat and text model from these makers, spelled as the catalog spells them."),
			"inherits": schema.BoolAttribute{
				MarkdownDescription: "`true` when the scope adds nothing of its own (no lists).",
				Computed:            true,
			},
		},
	}
}

func (r *modelPolicyResource) Configure(_ context.Context, req resource.ConfigureRequest, resp *resource.ConfigureResponse) {
	r.client = clientFrom(req.ProviderData, &resp.Diagnostics)
}

// A team or member can fail resolution (invalid_input); a key, or a
// parent that vanished after resolution, can fail execution (422). Neither
// proves absence. Only the parent lookup can confirm it for these scopes.
func (r *modelPolicyResource) targetMissing(ctx context.Context, scopeID string, cause error) bool {
	if r.scope.parentOp == "" {
		return admin.IsNotFound(cause)
	}
	var failure *admin.Error
	if !errors.As(cause, &failure) {
		return false
	}
	unresolved := failure.HTTPStatus == http.StatusBadRequest && failure.Status == "refused" && failure.Code == "invalid_input"
	failed := failure.HTTPStatus == http.StatusUnprocessableEntity && failure.Status == "executed"
	if !unresolved && !failed && !admin.IsNotFound(cause) {
		return false
	}

	var parent struct {
		ID      string `json:"id"`
		Deleted bool   `json:"deleted"`
		KeyID   string `json:"keyId"`
		Active  *bool  `json:"active"` // an absent field is not a revoked key
	}
	_, err := r.client.Call(ctx, r.scope.parentOp, map[string]any{r.scope.idParam: scopeID}, &parent)
	if err != nil {
		return admin.IsNotFound(err)
	}
	switch r.scope.parentOp {
	case "get_org_user":
		return parent.Deleted && strings.EqualFold(parent.ID, scopeID)
	case "get_client_api_key":
		return parent.Active != nil && !*parent.Active && strings.EqualFold(parent.KeyID, scopeID)
	default:
		return false
	}
}

func (r *modelPolicyResource) apply(ctx context.Context, plan *modelPolicyModel, scopeID string, diags *diag.Diagnostics) bool {
	input := map[string]any{r.scope.idParam: scopeID}
	plan.lists(ctx, input, diags)
	if diags.HasError() {
		return false
	}
	var read policyEnvelope
	if _, ok := call(ctx, r.client, r.scope.setOp, input, &read, diags); !ok {
		return false
	}
	plan.set(scopeID, read.Inherits, &read.Policy)
	return true
}

func (r *modelPolicyResource) Create(ctx context.Context, req resource.CreateRequest, resp *resource.CreateResponse) {
	var plan modelPolicyModel
	scopeID := scopedGet(ctx, req.Plan, r.scope.idAttr, &plan, &resp.Diagnostics)
	if resp.Diagnostics.HasError() {
		return
	}
	if !r.apply(ctx, &plan, scopeID, &resp.Diagnostics) {
		return
	}
	scopedSet(ctx, &resp.State, schemaAttrTypes(ctx, resp.State.Schema), r.scope.idAttr, scopeID, &plan, &resp.Diagnostics)
}

func (r *modelPolicyResource) Read(ctx context.Context, req resource.ReadRequest, resp *resource.ReadResponse) {
	var state modelPolicyModel
	scopeID := scopedGet(ctx, req.State, r.scope.idAttr, &state, &resp.Diagnostics)
	if resp.Diagnostics.HasError() {
		return
	}
	var read policyEnvelope
	_, err := r.client.Call(ctx, r.scope.getOp, map[string]any{r.scope.idParam: scopeID}, &read)
	if err != nil {
		if !r.targetMissing(ctx, scopeID, err) {
			resp.Diagnostics.AddError("AI Reserve "+r.scope.getOp+" failed", err.Error())
			return
		}
		if r.scope.parentOp != "" {
			resp.State.RemoveResource(ctx)
			return
		}
		// A customer without a policy row inherits the organization.
		read.Inherits = true
	}
	state.set(scopeID, read.Inherits, &read.Policy)
	scopedSet(ctx, &resp.State, schemaAttrTypes(ctx, resp.State.Schema), r.scope.idAttr, scopeID, &state, &resp.Diagnostics)
}

func (r *modelPolicyResource) Update(ctx context.Context, req resource.UpdateRequest, resp *resource.UpdateResponse) {
	var plan modelPolicyModel
	scopeID := scopedGet(ctx, req.Plan, r.scope.idAttr, &plan, &resp.Diagnostics)
	if resp.Diagnostics.HasError() {
		return
	}
	if !r.apply(ctx, &plan, scopeID, &resp.Diagnostics) {
		return
	}
	scopedSet(ctx, &resp.State, schemaAttrTypes(ctx, resp.State.Schema), r.scope.idAttr, scopeID, &plan, &resp.Diagnostics)
}

// Delete sets the policy with no lists, so the scope inherits again.
func (r *modelPolicyResource) Delete(ctx context.Context, req resource.DeleteRequest, resp *resource.DeleteResponse) {
	var state modelPolicyModel
	scopeID := scopedGet(ctx, req.State, r.scope.idAttr, &state, &resp.Diagnostics)
	if resp.Diagnostics.HasError() {
		return
	}
	_, err := r.client.Call(ctx, r.scope.setOp, map[string]any{r.scope.idParam: scopeID}, nil)
	if err != nil && !r.targetMissing(ctx, scopeID, err) {
		resp.Diagnostics.AddError("AI Reserve "+r.scope.setOp+" failed", err.Error())
	}
}

func (r *modelPolicyResource) ImportState(ctx context.Context, req resource.ImportStateRequest, resp *resource.ImportStateResponse) {
	resource.ImportStatePassthroughID(ctx, path.Root("id"), req, resp)
	resp.Diagnostics.Append(resp.State.SetAttribute(ctx, path.Root(r.scope.idAttr), req.ID)...)
}
