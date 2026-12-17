package provider

import (
	"context"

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

// providerKeyProviders is the set set_provider_key takes.
var providerKeyProviders = []string{"openai", "anthropic", "grok", "deepseek", "kimi"}

// providerKeyRead is get_provider_key's data (one row of list_provider_keys' `keys`): never the key.
type providerKeyRead struct {
	Provider         string   `json:"provider"`
	WorkspaceID      *string  `json:"workspaceId"`
	ProviderName     string   `json:"providerName"`
	KeySuffix        string   `json:"keySuffix"`
	UpdatedAt        string   `json:"updatedAt"`
	Enabled          *bool    `json:"enabled"`
	AllowedTeamIDs   []string `json:"allowedTeamIds"`
	AllowedAPIKeyIDs []string `json:"allowedApiKeyIds"`
	AllowedUserIDs   []string `json:"allowedUserIds"`
	AllowedModels    []string `json:"allowedModels"`
}

type providerKeysRead struct {
	Keys []providerKeyRead `json:"keys"`
}

type providerKeyModel struct {
	ID            types.String `tfsdk:"id"`
	WorkspaceID   types.String `tfsdk:"workspace_id"`
	ModelProvider types.String `tfsdk:"model_provider"`
	Key           types.String `tfsdk:"key_wo"`
	KeyVersion    types.String `tfsdk:"key_wo_version"`
	KeySuffix     types.String `tfsdk:"key_suffix"`
	ProviderName  types.String `tfsdk:"provider_name"`
	UpdatedAt     types.String `tfsdk:"updated_at"`
	providerKeyEligibility
}

type providerKeyEligibility struct {
	Enabled          types.Bool `tfsdk:"enabled"`
	AllowedTeamIDs   types.Set  `tfsdk:"allowed_team_ids"`
	AllowedAPIKeyIDs types.Set  `tfsdk:"allowed_api_key_ids"`
	AllowedUserIDs   types.Set  `tfsdk:"allowed_user_ids"`
	AllowedModels    types.Set  `tfsdk:"allowed_models"`
}

var providerKeyFilters = []string{"allowed_team_ids", "allowed_api_key_ids", "allowed_user_ids", "allowed_models"}

const providerKeyTeamFilter = "Matches the member's home team or the team that owns a team key. Additional teams that grant workspace access do not qualify."

// set copies a read onto the model. `key_wo` is write-only and always null in
// state; `key_wo_version` is left alone, since the server never returns it.
func (m *providerKeyModel) set(ctx context.Context, read *providerKeyRead, diags *diag.Diagnostics) {
	m.WorkspaceID = stringOrNull(read.WorkspaceID)
	m.ID = credentialID(m.WorkspaceID, read.Provider)
	m.ModelProvider = types.StringValue(read.Provider)
	m.Key = types.StringNull()
	m.KeySuffix = types.StringValue(read.KeySuffix)
	m.ProviderName = types.StringValue(read.ProviderName)
	m.UpdatedAt = types.StringValue(read.UpdatedAt)
	m.providerKeyEligibility = read.eligibility(ctx, diags)
}

func (read providerKeyRead) eligibility(ctx context.Context, diags *diag.Diagnostics) providerKeyEligibility {
	return providerKeyEligibility{
		Enabled:          types.BoolValue(read.Enabled == nil || *read.Enabled),
		AllowedTeamIDs:   filterSet(ctx, read.AllowedTeamIDs, diags),
		AllowedAPIKeyIDs: filterSet(ctx, read.AllowedAPIKeyIDs, diags),
		AllowedUserIDs:   filterSet(ctx, read.AllowedUserIDs, diags),
		AllowedModels:    filterSet(ctx, read.AllowedModels, diags),
	}
}

type providerKeyResource struct {
	client *admin.Client
}

var (
	_ resource.Resource                = (*providerKeyResource)(nil)
	_ resource.ResourceWithConfigure   = (*providerKeyResource)(nil)
	_ resource.ResourceWithImportState = (*providerKeyResource)(nil)
)

func newProviderKeyResource() resource.Resource { return &providerKeyResource{} }

func (r *providerKeyResource) Metadata(_ context.Context, req resource.MetadataRequest, resp *resource.MetadataResponse) {
	resp.TypeName = req.ProviderTypeName + "_provider_key"
}

func (r *providerKeyResource) Schema(_ context.Context, _ resource.SchemaRequest, resp *resource.SchemaResponse) {
	resp.Schema = schema.Schema{
		MarkdownDescription: "The organization's own API key for one model provider (`set_provider_key`, " +
			"`set_provider_key_policy`, `remove_provider_key`, `get_provider_key`). The provider bills the organization " +
			"directly for traffic using this key. One key per provider per credential workspace. " +
			"New keys are stored with their filters in one write. Filters narrow eligibility within the selected " +
			"workspace; omitting a filter never grants access from another workspace. " +
			"Importing a key without declaring its filters preserves them. Policy edits do not require a secret. " +
			"Creation requires `createOnly`. Rotate in place with `key_wo_version` instead of forcing replacement. " +
			"Rotations and policy edits require `expectedPolicy`: if the stored policy changed since planning, review a new plan. " +
			"Destroying the resource removes the key.",
		Attributes: map[string]schema.Attribute{
			"workspace_id": credentialWorkspaceAttribute(),
			"id": schema.StringAttribute{
				MarkdownDescription: "The provider slug in the default workspace; `<workspace UUID>/<provider>` otherwise. Import by this ID.",
				Computed:            true,
				PlanModifiers:       []planmodifier.String{stringplanmodifier.UseStateForUnknown()},
			},
			"model_provider": schema.StringAttribute{
				MarkdownDescription: "The provider whose models the key covers: `openai`, `anthropic`, `grok`, " +
					"`deepseek` or `kimi`. Immutable. Create or import a different provider at a separate resource " +
					"address before removing the original key. (`provider` is reserved in Terraform.)",
				Required:   true,
				Validators: []validator.String{stringvalidator.OneOf(providerKeyProviders...)},
			},
			"key_wo": schema.StringAttribute{
				MarkdownDescription: "The provider's API key. Write-only (Terraform 1.11.1+): never in plan or state. " +
					"To rotate, change `key_wo_version` together with the new value. Supply it from an ephemeral " +
					"variable or an ephemeral resource. Required on create and rotation; omit it and its version to adopt an existing key without rotating.",
				Optional:  true,
				Sensitive: true,
				WriteOnly: true,
			},
			"key_wo_version": schema.StringAttribute{
				MarkdownDescription: "Any string; change it together with `key_wo` to have the new value sent. A " +
					"changed `key_wo` alone is invisible to the plan, because the value is write-only.",
				Optional: true,
			},
			"enabled": schema.BoolAttribute{
				MarkdownDescription: "Whether this credential can be used. Defaults to `true` for a new key. Omit to preserve an existing key's setting.",
				Optional:            true,
				Computed:            true,
				PlanModifiers:       []planmodifier.Bool{filterPlan{}},
			},
			"allowed_team_ids":    trafficFilter(providerKeyTeamFilter, credentialWorkspaceIDCheck),
			"allowed_api_key_ids": trafficFilter("Restrict use to API key IDs from the same workspace, not their secrets.", credentialWorkspaceIDCheck),
			"allowed_user_ids":    trafficFilter("Restrict use to these member IDs.", credentialWorkspaceIDCheck),
			"allowed_models":      trafficFilter("Restrict use to canonical direct model IDs for this provider, e.g. `gpt-5.4` for `openai`.", filterBYOKModel),
			"key_suffix":          schema.StringAttribute{MarkdownDescription: "The stored key's last four characters, for recognition.", Computed: true},
			"provider_name":       schema.StringAttribute{MarkdownDescription: "The provider's display name.", Computed: true},
			"updated_at":          schema.StringAttribute{Computed: true},
		},
	}
}

func (r *providerKeyResource) Configure(_ context.Context, req resource.ConfigureRequest, resp *resource.ConfigureResponse) {
	r.client = clientFrom(req.ProviderData, &resp.Diagnostics)
}

// Validate the response scope as well as the operation's input schema.
func readProviderKey(ctx context.Context, client *admin.Client, workspace types.String, provider string) (*providerKeyRead, error) {
	var read providerKeyRead
	input := credentialInput(workspace, map[string]any{"provider": provider})
	if _, err := client.Call(ctx, "get_provider_key", input, &read); err != nil {
		return nil, err
	}
	if read.Provider != provider || !workspace.Equal(stringOrNull(read.WorkspaceID)) {
		return nil, errCredentialScope
	}
	return &read, nil
}

func (m *providerKeyModel) policyConfigured() bool {
	return !m.Enabled.IsNull() || !m.AllowedTeamIDs.IsNull() || !m.AllowedAPIKeyIDs.IsNull() ||
		!m.AllowedUserIDs.IsNull() || !m.AllowedModels.IsNull()
}

func (m *providerKeyModel) policyChanged(prior *providerKeyModel) bool {
	return (known(m.Enabled) && !m.Enabled.Equal(prior.Enabled)) || !m.AllowedTeamIDs.Equal(prior.AllowedTeamIDs) ||
		!m.AllowedAPIKeyIDs.Equal(prior.AllowedAPIKeyIDs) || !m.AllowedUserIDs.Equal(prior.AllowedUserIDs) ||
		!m.AllowedModels.Equal(prior.AllowedModels)
}

func (m *providerKeyModel) putPolicy(ctx context.Context, input map[string]any, diags *diag.Diagnostics) {
	if !known(m.Enabled) {
		diags.AddError("Unknown provider key policy", "Refresh the provider key before replacing its policy.")
		return
	}
	input["enabled"] = m.Enabled.ValueBool()
	putFilter(ctx, input, "allowedTeamIds", m.AllowedTeamIDs, diags)
	putFilter(ctx, input, "allowedApiKeyIds", m.AllowedAPIKeyIDs, diags)
	putFilter(ctx, input, "allowedUserIds", m.AllowedUserIDs, diags)
	putFilter(ctx, input, "allowedModels", m.AllowedModels, diags)
}

// A create or rotation can store the policy atomically. Otherwise send only
// the policy, never the write-only key. Either operation takes the entire
// policy or none of it: rotation alone must leave the stored scope untouched.
func (r *providerKeyResource) apply(ctx context.Context, plan, config, prior *providerKeyModel, diags *diag.Diagnostics, state stateSetter) {
	create := prior == nil
	writeKey := create || (known(plan.KeyVersion) && !plan.KeyVersion.Equal(prior.KeyVersion))
	writePolicy := (create && config.policyConfigured()) || (!create && plan.policyChanged(prior))
	input := credentialInput(plan.WorkspaceID, map[string]any{"provider": plan.ModelProvider.ValueString()})
	op := "set_provider_key_policy"
	if writeKey {
		if !known(config.Key) || config.Key.ValueString() == "" {
			diags.AddAttributeError(path.Root("key_wo"), "Missing provider key", "Set key_wo when creating or rotating a provider key. Import the provider name to adopt an existing key instead.")
			return
		}
		op = "set_provider_key"
		input["key"] = config.Key.ValueString()
		if create {
			input["createOnly"] = true
		}
	}
	if writeKey || writePolicy {
		if writePolicy {
			plan.putPolicy(ctx, input, diags)
		}
		if !create {
			// Even a rotation-only plan has known eligibility. Compare the
			// saved snapshot atomically without rewriting unchanged policy.
			expected := map[string]any{}
			prior.putPolicy(ctx, expected, diags)
			input["expectedPolicy"] = expected
		}
		if diags.HasError() {
			return
		}
		var saved struct {
			providerKeyRead
			Replaced *bool `json:"replaced"`
		}
		if _, ok := call(ctx, r.client, op, input, &saved, diags); !ok {
			return
		}
		if saved.Provider != plan.ModelProvider.ValueString() || !plan.WorkspaceID.Equal(stringOrNull(saved.WorkspaceID)) ||
			saved.KeySuffix == "" || saved.UpdatedAt == "" || (create && (saved.Replaced == nil || *saved.Replaced)) {
			diags.AddError("Unexpected provider key result", "AI Reserve did not confirm the requested credential. Check the workspace before retrying.")
			return
		}
		if saved.Enabled != nil && saved.ProviderName != "" {
			// The write returns the stored metadata. An immediate second read
			// could fail and taint a successfully created, non-recoverable key.
			plan.set(ctx, &saved.providerKeyRead, diags)
			diags.Append(state.Set(ctx, plan)...)
			return
		}
		if create {
			// Earlier create-only servers returned just the slot, suffix and
			// timestamp. The accepted plan supplies the policy; Read fills the
			// computed display name on refresh. Never send the key again.
			plan.ID = credentialID(plan.WorkspaceID, saved.Provider)
			plan.Key = types.StringNull()
			plan.KeySuffix = types.StringValue(saved.KeySuffix)
			plan.UpdatedAt = types.StringValue(saved.UpdatedAt)
			plan.ProviderName = types.StringNull()
			diags.Append(state.Set(ctx, plan)...)
			return
		}
	}
	read, err := readProviderKey(ctx, r.client, plan.WorkspaceID, plan.ModelProvider.ValueString())
	if err != nil {
		diags.AddError("AI Reserve get_provider_key failed", err.Error())
		return
	}
	plan.set(ctx, read, diags)
	diags.Append(state.Set(ctx, plan)...)
}

func (r *providerKeyResource) Create(ctx context.Context, req resource.CreateRequest, resp *resource.CreateResponse) {
	var plan, config providerKeyModel
	resp.Diagnostics.Append(req.Plan.Get(ctx, &plan)...)
	resp.Diagnostics.Append(req.Config.Get(ctx, &config)...)
	if resp.Diagnostics.HasError() {
		return
	}
	// set_provider_key is an upsert. A create is not consent to rotate an
	// existing credential in this workspace that is outside this state.
	existing, err := readProviderKey(ctx, r.client, plan.WorkspaceID, plan.ModelProvider.ValueString())
	if err != nil && !admin.IsNotFound(err) {
		resp.Diagnostics.AddError("AI Reserve get_provider_key failed", err.Error())
		return
	}
	if existing != nil {
		resp.Diagnostics.AddError("Provider key already exists", "Import the existing key as "+credentialID(plan.WorkspaceID, existing.Provider).ValueString()+" before rotating it.")
		return
	}
	r.apply(ctx, &plan, &config, nil, &resp.Diagnostics, &resp.State)
	rememberFilters(ctx, req.Config, resp.Private, &resp.Diagnostics, providerKeyFilters...)
}

func (r *providerKeyResource) Read(ctx context.Context, req resource.ReadRequest, resp *resource.ReadResponse) {
	var state providerKeyModel
	resp.Diagnostics.Append(req.State.Get(ctx, &state)...)
	if resp.Diagnostics.HasError() || !checkCredentialID(state.ID, state.WorkspaceID, state.ModelProvider, &resp.Diagnostics) {
		return
	}
	read, err := readProviderKey(ctx, r.client, state.WorkspaceID, state.ModelProvider.ValueString())
	if admin.IsNotFound(err) {
		resp.State.RemoveResource(ctx)
		return
	}
	if err != nil {
		resp.Diagnostics.AddError("AI Reserve get_provider_key failed", err.Error())
		return
	}
	state.set(ctx, read, &resp.Diagnostics)
	resp.Diagnostics.Append(resp.State.Set(ctx, &state)...)
}

func (r *providerKeyResource) Update(ctx context.Context, req resource.UpdateRequest, resp *resource.UpdateResponse) {
	var plan, state, config providerKeyModel
	resp.Diagnostics.Append(req.Plan.Get(ctx, &plan)...)
	resp.Diagnostics.Append(req.State.Get(ctx, &state)...)
	resp.Diagnostics.Append(req.Config.Get(ctx, &config)...)
	if resp.Diagnostics.HasError() || !checkCredentialID(state.ID, plan.WorkspaceID, plan.ModelProvider, &resp.Diagnostics) {
		return
	}
	r.apply(ctx, &plan, &config, &state, &resp.Diagnostics, &resp.State)
	rememberFilters(ctx, req.Config, resp.Private, &resp.Diagnostics, providerKeyFilters...)
}

func (r *providerKeyResource) Delete(ctx context.Context, req resource.DeleteRequest, resp *resource.DeleteResponse) {
	var state providerKeyModel
	resp.Diagnostics.Append(req.State.Get(ctx, &state)...)
	if resp.Diagnostics.HasError() || !checkCredentialID(state.ID, state.WorkspaceID, state.ModelProvider, &resp.Diagnostics) {
		return
	}
	// Today a missing key answers ok with removed:false; a later server
	// answers not_found. Both mean the key is gone, which is what a destroy wanted.
	input := credentialInput(state.WorkspaceID, map[string]any{"provider": state.ModelProvider.ValueString()})
	_, err := r.client.Call(ctx, "remove_provider_key", input, nil)
	if err != nil && !admin.IsNotFound(err) {
		resp.Diagnostics.AddError("AI Reserve remove_provider_key failed", err.Error())
	}
}

func (r *providerKeyResource) ImportState(ctx context.Context, req resource.ImportStateRequest, resp *resource.ImportStateResponse) {
	importCredential(ctx, req, resp, "model_provider", providerKeyProviders)
}
