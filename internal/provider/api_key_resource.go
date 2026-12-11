package provider

import (
	"context"

	"github.com/hashicorp/terraform-plugin-framework-validators/stringvalidator"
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

// apiKeyRead is get_client_api_key's data payload: metadata, never the secret.
type apiKeyRead struct {
	KeyID             string  `json:"keyId"`
	Name              *string `json:"name"`
	Category          *string `json:"category"`
	Description       *string `json:"description"`
	Key               string  `json:"key"`
	Scope             string  `json:"scope"`
	UserID            *string `json:"userId"`
	TeamID            *string `json:"teamId"`
	Active            bool    `json:"active"`
	Paused            bool    `json:"paused"`
	CompactionEnabled bool    `json:"compactionEnabled"`
	ComputeAccess     string  `json:"computeAccess"`
	LastUsedAt        *string `json:"lastUsedAt"`
	CreatedAt         string  `json:"createdAt"`
	RevokedAt         *string `json:"revokedAt"`
}

type apiKeyModel struct {
	ID                types.String `tfsdk:"id"`
	Name              types.String `tfsdk:"name"`
	Category          types.String `tfsdk:"category"`
	UserID            types.String `tfsdk:"user_id"`
	TeamID            types.String `tfsdk:"team_id"`
	ComputeAccess     types.String `tfsdk:"compute_access"`
	Paused            types.Bool   `tfsdk:"paused"`
	CompactionEnabled types.Bool   `tfsdk:"compaction_enabled"`
	Key               types.String `tfsdk:"key"`
	MaskedKey         types.String `tfsdk:"masked_key"`
	Scope             types.String `tfsdk:"scope"`
	CreatedAt         types.String `tfsdk:"created_at"`
	LastUsedAt        types.String `tfsdk:"last_used_at"`
}

// set copies a read onto the model. `key` is left alone: the secret exists
// only in the create outcome and is never read back.
func (m *apiKeyModel) set(read *apiKeyRead) {
	m.ID = types.StringValue(read.KeyID)
	m.Name = stringOrNull(read.Name)
	m.Category = stringOrNull(read.Category)
	m.UserID = stringOrNull(read.UserID)
	m.TeamID = stringOrNull(read.TeamID)
	m.ComputeAccess = types.StringValue(read.ComputeAccess)
	m.Paused = types.BoolValue(read.Paused)
	m.CompactionEnabled = types.BoolValue(read.CompactionEnabled)
	m.MaskedKey = types.StringValue(read.Key)
	m.Scope = types.StringValue(read.Scope)
	m.CreatedAt = types.StringValue(read.CreatedAt)
	m.LastUsedAt = stringOrNull(read.LastUsedAt)
}

type apiKeyResource struct {
	client *admin.Client
}

var (
	_ resource.Resource                   = (*apiKeyResource)(nil)
	_ resource.ResourceWithConfigure      = (*apiKeyResource)(nil)
	_ resource.ResourceWithImportState    = (*apiKeyResource)(nil)
	_ resource.ResourceWithValidateConfig = (*apiKeyResource)(nil)
)

func newAPIKeyResource() resource.Resource { return &apiKeyResource{} }

func (r *apiKeyResource) Metadata(_ context.Context, req resource.MetadataRequest, resp *resource.MetadataResponse) {
	resp.TypeName = req.ProviderTypeName + "_api_key"
}

func (r *apiKeyResource) Schema(_ context.Context, _ resource.SchemaRequest, resp *resource.SchemaResponse) {
	fixedAtMint := []planmodifier.String{stringplanmodifier.RequiresReplace()}
	resp.Schema = schema.Schema{
		MarkdownDescription: "An inference API key of the organization (`create_client_api_key`, or " +
			"`create_team_api_key` when `team_id` is set; `set_api_key_paused`; `set_api_key_compaction`; " +
			"`revoke_client_api_key`). The secret is minted once on create and kept in state as `key`, " +
			"sensitive: treat the state file as the secret store it is. A key's name, category, owner and " +
			"compute permission are fixed at mint, so changing one replaces the key (a new secret; the old " +
			"key is revoked once the new one exists). A key revoked outside Terraform is planned for recreation.",
		Attributes: map[string]schema.Attribute{
			"id": schema.StringAttribute{
				MarkdownDescription: "The key id.",
				Computed:            true,
				PlanModifiers:       []planmodifier.String{stringplanmodifier.UseStateForUnknown()},
			},
			"name": schema.StringAttribute{
				MarkdownDescription: "Human-readable key name, unique within the organization.",
				Required:            true,
				PlanModifiers:       fixedAtMint,
				Validators:          []validator.String{stringvalidator.LengthBetween(1, 120)},
			},
			"category": schema.StringAttribute{
				MarkdownDescription: "Grouping label; the managed connect-flow categories are refused.",
				Optional:            true,
				PlanModifiers:       fixedAtMint,
				Validators:          []validator.String{stringvalidator.LengthBetween(1, 80)},
			},
			"user_id": schema.StringAttribute{
				MarkdownDescription: "Bind the key to this member for attribution and their quota; omit for an " +
					"organization key. Exclusive with `team_id`.",
				Optional:      true,
				PlanModifiers: fixedAtMint,
				Validators:    []validator.String{stringvalidator.ConflictsWith(path.MatchRoot("team_id"))},
			},
			"team_id": schema.StringAttribute{
				MarkdownDescription: "Attribute the key to this team (a team key, `create_team_api_key`). Exclusive with `user_id`.",
				Optional:            true,
				PlanModifiers:       fixedAtMint,
			},
			"compute_access": schema.StringAttribute{
				MarkdownDescription: "Compute permission for GPU infrastructure and training: `none`, `read` or " +
					"`manage`. Left out, the key gets the most its shape allows, as the portal pre-ticks it: " +
					"`manage` for an organization key, `read` for a team key, and for a key bound to a member " +
					"what the server grants their role (`manage` for an enterprise admin, `read` for a member), " +
					"known after apply. A team key cannot hold `manage`, and a member's key asking for `manage` " +
					"is minted with `read`.",
				Optional:      true,
				Computed:      true,
				PlanModifiers: append([]planmodifier.String{computeAccessPlan{}}, fixedAtMint...),
				Validators:    []validator.String{stringvalidator.OneOf("none", "read", "manage")},
			},
			"paused": schema.BoolAttribute{
				MarkdownDescription: "`true` refuses traffic on the key until it is set back; budget, attribution " +
					"and history are untouched. Applying a state the key is already in changes nothing.",
				Optional: true,
				Computed: true,
				Default:  booldefault.StaticBool(false),
			},
			"compaction_enabled": schema.BoolAttribute{
				MarkdownDescription: "Compact all traffic on the key at the gateway.",
				Optional:            true,
				Computed:            true,
				Default:             booldefault.StaticBool(false),
			},
			"key": schema.StringAttribute{
				MarkdownDescription: "The full secret, from the create outcome. Null on an imported key: the " +
					"secret was shown once at mint and is stored nowhere.",
				Computed:      true,
				Sensitive:     true,
				PlanModifiers: []planmodifier.String{stringplanmodifier.UseStateForUnknown()},
			},
			"masked_key": schema.StringAttribute{
				MarkdownDescription: "`prefix…suffix`, as the portal shows it.",
				Computed:            true,
			},
			"scope": schema.StringAttribute{
				MarkdownDescription: "`organization`, `user` or `team`.",
				Computed:            true,
			},
			"created_at":   schema.StringAttribute{Computed: true},
			"last_used_at": schema.StringAttribute{MarkdownDescription: "Null until the key is first used.", Computed: true},
		},
	}
}

// ValidateConfig refuses what the server would silently cap: a team key
// holds `read` at most (capComputeAccess), so declaring `manage` on one can
// never converge.
func (r *apiKeyResource) ValidateConfig(ctx context.Context, req resource.ValidateConfigRequest, resp *resource.ValidateConfigResponse) {
	var cfg apiKeyModel
	resp.Diagnostics.Append(req.Config.Get(ctx, &cfg)...)
	if resp.Diagnostics.HasError() {
		return
	}
	if !cfg.TeamID.IsNull() && cfg.ComputeAccess.ValueString() == "manage" {
		resp.Diagnostics.AddAttributeError(path.Root("compute_access"), "A team key cannot hold manage",
			"A team key reads GPU resources at most. Declare `read` or `none`, or leave `compute_access` out for `read`.")
	}
}

// computeAccessPlan plans `compute_access` when the configuration leaves it
// out: the stored value on an existing key, otherwise the most the key's
// shape allows — `manage` for an organization key, `read` for a team key,
// unknown for a member-bound key (the server decides from the owner's role).
type computeAccessPlan struct{}

func (computeAccessPlan) Description(ctx context.Context) string { return "" }
func (computeAccessPlan) MarkdownDescription(ctx context.Context) string {
	return "Defaults to the most the key's shape allows."
}

func (computeAccessPlan) PlanModifyString(ctx context.Context, req planmodifier.StringRequest, resp *planmodifier.StringResponse) {
	if !req.ConfigValue.IsNull() {
		return
	}
	if !req.StateValue.IsNull() && !req.StateValue.IsUnknown() {
		resp.PlanValue = req.StateValue
		return
	}
	var teamID, userID types.String
	resp.Diagnostics.Append(req.Config.GetAttribute(ctx, path.Root("team_id"), &teamID)...)
	resp.Diagnostics.Append(req.Config.GetAttribute(ctx, path.Root("user_id"), &userID)...)
	if resp.Diagnostics.HasError() {
		return
	}
	switch {
	case teamID.IsUnknown() || userID.IsUnknown() || !userID.IsNull():
		resp.PlanValue = types.StringUnknown()
	case !teamID.IsNull():
		resp.PlanValue = types.StringValue("read")
	default:
		resp.PlanValue = types.StringValue("manage")
	}
}

func (r *apiKeyResource) Configure(_ context.Context, req resource.ConfigureRequest, resp *resource.ConfigureResponse) {
	r.client = clientFrom(req.ProviderData, &resp.Diagnostics)
}

func (r *apiKeyResource) Create(ctx context.Context, req resource.CreateRequest, resp *resource.CreateResponse) {
	var plan apiKeyModel
	resp.Diagnostics.Append(req.Plan.Get(ctx, &plan)...)
	if resp.Diagnostics.HasError() {
		return
	}

	input := map[string]any{"name": plan.Name.ValueString()}
	optionalString(input, "category", plan.Category)
	op := "create_client_api_key"
	if !plan.TeamID.IsNull() {
		op = "create_team_api_key"
		input["teamId"] = plan.TeamID.ValueString()
	} else {
		optionalString(input, "userId", plan.UserID)
	}
	// Unknown only for a member-bound key with nothing declared: ask for the
	// most, and take what the server grants the owner's role.
	if plan.ComputeAccess.IsUnknown() {
		input["computeAccess"] = "manage"
	} else {
		input["computeAccess"] = plan.ComputeAccess.ValueString()
	}
	var created struct {
		KeyID string `json:"keyId"`
	}
	outcome, ok := call(ctx, r.client, op, input, &created, &resp.Diagnostics)
	if !ok {
		return
	}
	plan.ID = types.StringValue(created.KeyID)
	plan.Key = types.StringValue(outcome.Secret)

	// The key exists now; write the id before any later step can fail, so a
	// failed toggle leaves a tracked key rather than an orphan with a secret.
	resp.Diagnostics.Append(resp.State.Set(ctx, &plan)...)
	if resp.Diagnostics.HasError() {
		return
	}
	if plan.Paused.ValueBool() && !r.setPaused(ctx, created.KeyID, true, &resp.Diagnostics) {
		return
	}
	if plan.CompactionEnabled.ValueBool() && !r.setCompaction(ctx, created.KeyID, true, &resp.Diagnostics) {
		return
	}
	read, ok := r.readKey(ctx, created.KeyID, &resp.Diagnostics)
	if !ok {
		return
	}
	plan.set(read)
	resp.Diagnostics.Append(resp.State.Set(ctx, &plan)...)
}

func (r *apiKeyResource) Read(ctx context.Context, req resource.ReadRequest, resp *resource.ReadResponse) {
	var state apiKeyModel
	resp.Diagnostics.Append(req.State.Get(ctx, &state)...)
	if resp.Diagnostics.HasError() {
		return
	}
	var read apiKeyRead
	_, err := r.client.Call(ctx, "get_client_api_key", map[string]any{"keyId": state.ID.ValueString()}, &read)
	// A revoked key is permanently dead: plan it for recreation like a missing one.
	if admin.IsNotFound(err) || (err == nil && !read.Active) {
		resp.State.RemoveResource(ctx)
		return
	}
	if err != nil {
		resp.Diagnostics.AddError("AI Reserve get_client_api_key failed", err.Error())
		return
	}
	state.set(&read)
	resp.Diagnostics.Append(resp.State.Set(ctx, &state)...)
}

func (r *apiKeyResource) Update(ctx context.Context, req resource.UpdateRequest, resp *resource.UpdateResponse) {
	var plan, state apiKeyModel
	resp.Diagnostics.Append(req.Plan.Get(ctx, &plan)...)
	resp.Diagnostics.Append(req.State.Get(ctx, &state)...)
	if resp.Diagnostics.HasError() {
		return
	}
	keyID := state.ID.ValueString()
	if !plan.Paused.Equal(state.Paused) && !r.setPaused(ctx, keyID, plan.Paused.ValueBool(), &resp.Diagnostics) {
		return
	}
	if !plan.CompactionEnabled.Equal(state.CompactionEnabled) &&
		!r.setCompaction(ctx, keyID, plan.CompactionEnabled.ValueBool(), &resp.Diagnostics) {
		return
	}
	read, ok := r.readKey(ctx, keyID, &resp.Diagnostics)
	if !ok {
		return
	}
	plan.Key = state.Key
	plan.set(read)
	resp.Diagnostics.Append(resp.State.Set(ctx, &plan)...)
}

func (r *apiKeyResource) Delete(ctx context.Context, req resource.DeleteRequest, resp *resource.DeleteResponse) {
	var state apiKeyModel
	resp.Diagnostics.Append(req.State.Get(ctx, &state)...)
	if resp.Diagnostics.HasError() {
		return
	}
	keyID := state.ID.ValueString()
	_, err := r.client.Call(ctx, "revoke_client_api_key", map[string]any{"keyId": keyID}, nil)
	if err == nil || admin.IsNotFound(err) {
		return
	}
	// A key revoked or deleted outside Terraform is what a destroy wanted.
	var read apiKeyRead
	if _, readErr := r.client.Call(ctx, "get_client_api_key", map[string]any{"keyId": keyID}, &read); admin.IsNotFound(readErr) || (readErr == nil && !read.Active) {
		return
	}
	resp.Diagnostics.AddError("AI Reserve revoke_client_api_key failed", err.Error())
}

func (r *apiKeyResource) ImportState(ctx context.Context, req resource.ImportStateRequest, resp *resource.ImportStateResponse) {
	resource.ImportStatePassthroughID(ctx, path.Root("id"), req, resp)
}

func (r *apiKeyResource) setPaused(ctx context.Context, keyID string, paused bool, diags interface{ AddError(string, string) }) bool {
	_, err := r.client.Call(ctx, "set_api_key_paused", map[string]any{"keyId": keyID, "paused": paused}, nil)
	if err != nil {
		diags.AddError("AI Reserve set_api_key_paused failed", err.Error())
		return false
	}
	return true
}

func (r *apiKeyResource) setCompaction(ctx context.Context, keyID string, enabled bool, diags interface{ AddError(string, string) }) bool {
	_, err := r.client.Call(ctx, "set_api_key_compaction", map[string]any{"keyId": keyID, "enabled": enabled}, nil)
	if err != nil {
		diags.AddError("AI Reserve set_api_key_compaction failed", err.Error())
		return false
	}
	return true
}

func (r *apiKeyResource) readKey(ctx context.Context, keyID string, diags interface{ AddError(string, string) }) (*apiKeyRead, bool) {
	var read apiKeyRead
	if _, err := r.client.Call(ctx, "get_client_api_key", map[string]any{"keyId": keyID}, &read); err != nil {
		diags.AddError("AI Reserve get_client_api_key failed", err.Error())
		return nil, false
	}
	return &read, true
}
