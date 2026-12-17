package provider

import (
	"context"
	"math"
	"regexp"
	"time"

	"github.com/hashicorp/terraform-plugin-framework-validators/float64validator"
	"github.com/hashicorp/terraform-plugin-framework-validators/listvalidator"
	"github.com/hashicorp/terraform-plugin-framework-validators/setvalidator"
	"github.com/hashicorp/terraform-plugin-framework-validators/stringvalidator"
	"github.com/hashicorp/terraform-plugin-framework/attr"
	"github.com/hashicorp/terraform-plugin-framework/diag"
	"github.com/hashicorp/terraform-plugin-framework/path"
	"github.com/hashicorp/terraform-plugin-framework/resource"
	"github.com/hashicorp/terraform-plugin-framework/resource/schema"
	"github.com/hashicorp/terraform-plugin-framework/resource/schema/booldefault"
	"github.com/hashicorp/terraform-plugin-framework/resource/schema/boolplanmodifier"
	"github.com/hashicorp/terraform-plugin-framework/resource/schema/planmodifier"
	"github.com/hashicorp/terraform-plugin-framework/resource/schema/stringplanmodifier"
	"github.com/hashicorp/terraform-plugin-framework/schema/validator"
	"github.com/hashicorp/terraform-plugin-framework/tfsdk"
	"github.com/hashicorp/terraform-plugin-framework/types"

	"github.com/Audacity-Investments/terraform-provider-aireserve/internal/admin"
)

// apiKeyRead is get_client_api_key's data payload: metadata, never the secret.
type apiKeyRead struct {
	KeyID             string  `json:"keyId"`
	WorkspaceID       *string `json:"workspaceId"`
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
	BYOKMode          string  `json:"byokMode"`
	LastUsedAt        *string `json:"lastUsedAt"`
	CreatedAt         string  `json:"createdAt"`
	RevokedAt         *string `json:"revokedAt"`
	// The per-key controls (December 2026): absent on an older server, which
	// reads as no limit, no expiry and no tags.
	LimitUsd          *float64    `json:"limitUsd"`
	LimitReset        *string     `json:"limitReset"`
	LimitRemainingUsd *float64    `json:"limitRemainingUsd"`
	WindowUsageUsd    *float64    `json:"windowUsageUsd"`
	WindowStartedAt   *string     `json:"windowStartedAt"`
	ExpiresAt         *string     `json:"expiresAt"`
	Expired           bool        `json:"expired"`
	Tags              []apiKeyTag `json:"tags"`
	EndCustomerID     *string     `json:"endCustomerId"`
	IPAllowlist       []string    `json:"ipAllowlist"`
	AllowedCountries  []string    `json:"allowedCountries"`
	// The key's own rate limits (AIR-1879): absent on an older server.
	rateLimitRead
}

// Older servers have no per-key override.
func (r *apiKeyRead) byokMode() types.String {
	if r.BYOKMode == "" {
		return types.StringValue("inherit")
	}
	return types.StringValue(r.BYOKMode)
}

// apiKeyTag is one of a key's up to five labels.
type apiKeyTag struct {
	Key   string  `json:"key"`
	Value *string `json:"value"`
}

type apiKeyTagModel struct {
	Key   types.String `tfsdk:"key"`
	Value types.String `tfsdk:"value"`
}

var apiKeyTagTypes = map[string]attr.Type{"key": types.StringType, "value": types.StringType}

// limitResets is what `limit_reset` takes; left out, the limit never resets.
var limitResets = []string{"daily", "weekly", "monthly"}

type apiKeyModel struct {
	ID                types.String  `tfsdk:"id"`
	WorkspaceID       types.String  `tfsdk:"workspace_id"`
	Name              types.String  `tfsdk:"name"`
	Category          types.String  `tfsdk:"category"`
	UserID            types.String  `tfsdk:"user_id"`
	TeamID            types.String  `tfsdk:"team_id"`
	ComputeAccess     types.String  `tfsdk:"compute_access"`
	BYOKMode          types.String  `tfsdk:"byok_mode"`
	Paused            types.Bool    `tfsdk:"paused"`
	CompactionEnabled types.Bool    `tfsdk:"compaction_enabled"`
	LimitUsd          types.Float64 `tfsdk:"limit_usd"`
	LimitReset        types.String  `tfsdk:"limit_reset"`
	ExpiresAt         types.String  `tfsdk:"expires_at"`
	Tags              types.List    `tfsdk:"tags"`
	RateLimit         types.Object  `tfsdk:"rate_limit"`
	EndCustomerID     types.String  `tfsdk:"end_customer_id"`
	IPAllowlist       types.Set     `tfsdk:"ip_allowlist"`
	AllowedCountries  types.Set     `tfsdk:"allowed_countries"`
	Key               types.String  `tfsdk:"key"`
	MaskedKey         types.String  `tfsdk:"masked_key"`
	Scope             types.String  `tfsdk:"scope"`
	LimitRemainingUsd types.Float64 `tfsdk:"limit_remaining_usd"`
	WindowUsageUsd    types.Float64 `tfsdk:"window_usage_usd"`
	WindowStartedAt   types.String  `tfsdk:"window_started_at"`
	Expired           types.Bool    `tfsdk:"expired"`
	CreatedAt         types.String  `tfsdk:"created_at"`
	LastUsedAt        types.String  `tfsdk:"last_used_at"`
}

// set copies a read onto the model. `key` is left alone: the secret exists
// only in the create outcome and is never read back.
func (m *apiKeyModel) set(ctx context.Context, read *apiKeyRead, private privateWriter, diags *diag.Diagnostics) {
	// Import starts with only the key UUID. Once hydrated, a read must never
	// silently rebind that key to another workspace.
	if (known(m.WorkspaceID) || known(m.Name)) && !checkCredentialWorkspace(m.WorkspaceID, read.WorkspaceID, diags) {
		return
	}
	m.ID = types.StringValue(read.KeyID)
	m.WorkspaceID = stringOrNull(read.WorkspaceID)
	m.LimitUsd = floatOrNull(read.LimitUsd)
	m.LimitReset = stringOrNull(read.LimitReset)
	if stored := stringOrNull(read.ExpiresAt); !sameExpiry(m.ExpiresAt, stored) {
		m.ExpiresAt = stored
	}
	m.Tags = tagsOf(ctx, m.Tags, read.Tags, diags)
	m.RateLimit = rateLimitOf(ctx, m.RateLimit, read.rateLimitRead, diags)
	m.EndCustomerID = stringOrNull(read.EndCustomerID)
	m.IPAllowlist = networkSet(m.IPAllowlist, read.IPAllowlist, canonicalIP)
	m.AllowedCountries = networkSet(m.AllowedCountries, read.AllowedCountries, canonicalCountry)
	m.rememberReplacementGuards(ctx, private, diags)
	m.LimitRemainingUsd = floatOrNull(read.LimitRemainingUsd)
	if read.WindowUsageUsd == nil {
		m.WindowUsageUsd = types.Float64Value(0)
	} else {
		m.WindowUsageUsd = types.Float64Value(*read.WindowUsageUsd)
	}
	m.WindowStartedAt = stringOrNull(read.WindowStartedAt)
	m.Expired = types.BoolValue(read.Expired)
	m.Name = stringOrNull(read.Name)
	m.Category = stringOrNull(read.Category)
	m.UserID = stringOrNull(read.UserID)
	m.TeamID = stringOrNull(read.TeamID)
	m.ComputeAccess = types.StringValue(read.ComputeAccess)
	m.BYOKMode = read.byokMode()
	m.Paused = types.BoolValue(read.Paused)
	m.CompactionEnabled = types.BoolValue(read.CompactionEnabled)
	m.MaskedKey = types.StringValue(read.Key)
	m.Scope = types.StringValue(read.Scope)
	m.CreatedAt = types.StringValue(read.CreatedAt)
	m.LastUsedAt = stringOrNull(read.LastUsedAt)
}

// Check the original fraction: time.Parse silently truncates after nine
// digits, but the API stores only three. Extra trailing zeros are lossless.
var subMillisecondExpiry = regexp.MustCompile(`[.,]\d{3}\d*[1-9]`)

func parseKeyExpiry(raw string) (time.Time, bool) {
	instant, err := time.Parse(time.RFC3339Nano, raw)
	return instant, err == nil && !subMillisecondExpiry.MatchString(raw)
}

// The server returns UTC with milliseconds. Preserve the configured spelling
// on read and avoid writing the same instant, even after the key has expired.
func sameExpiry(a, b types.String) bool {
	if a.Equal(b) {
		return true
	}
	if !known(a) || !known(b) {
		return false
	}
	left, leftOK := parseKeyExpiry(a.ValueString())
	right, rightOK := parseKeyExpiry(b.ValueString())
	return leftOK && rightOK && left.Equal(right)
}

// Unlike an in-place update, a replacement must mint with the planned
// expiry even when it represents the same instant as the old key's.
func requireReplacementExpiry(ctx context.Context, plan tfsdk.Plan, diags *diag.Diagnostics) {
	var expiry types.String
	diags.Append(plan.GetAttribute(ctx, path.Root("expires_at"), &expiry)...)
	if expiry.IsUnknown() {
		diags.AddAttributeError(path.Root("expires_at"), "Replacement API key expiry must be known",
			"Resolve `expires_at` before replacing this key. Apply the dependency change separately or declare a new key at a different resource address.")
		return
	}
	if expiry.IsNull() {
		return
	}
	if instant, ok := parseKeyExpiry(expiry.ValueString()); ok && !instant.After(time.Now()) {
		diags.AddAttributeError(path.Root("expires_at"), "Replacement API key expiry must be in the future",
			"Set `expires_at` to a future instant or omit it before replacing this key. A new key cannot be issued with an expired timestamp.")
	}
}

// tagsOf maps the stored tags onto state: null when the key has none and
// the configuration declares none, so an undeclared `tags` plans nothing.
func tagsOf(ctx context.Context, prior types.List, tags []apiKeyTag, diags *diag.Diagnostics) types.List {
	if len(tags) == 0 && (prior.IsNull() || prior.IsUnknown()) {
		return types.ListNull(types.ObjectType{AttrTypes: apiKeyTagTypes})
	}
	rows := make([]apiKeyTagModel, 0, len(tags))
	for _, t := range tags {
		rows = append(rows, apiKeyTagModel{Key: types.StringValue(t.Key), Value: stringOrNull(t.Value)})
	}
	return listOf(ctx, apiKeyTagTypes, rows, diags)
}

// tagsInput is the `tags` argument as set_api_key_tags and the create ops take it.
func tagsInput(ctx context.Context, list types.List, diags *diag.Diagnostics) []map[string]any {
	var rows []apiKeyTagModel
	diags.Append(list.ElementsAs(ctx, &rows, false)...)
	out := make([]map[string]any, 0, len(rows))
	for _, r := range rows {
		tag := map[string]any{"key": r.Key.ValueString()}
		if known(r.Value) {
			tag["value"] = r.Value.ValueString()
		}
		out = append(out, tag)
	}
	return out
}

type apiKeyResource struct {
	client *admin.Client
}

var (
	_ resource.Resource                   = (*apiKeyResource)(nil)
	_ resource.ResourceWithConfigure      = (*apiKeyResource)(nil)
	_ resource.ResourceWithImportState    = (*apiKeyResource)(nil)
	_ resource.ResourceWithModifyPlan     = (*apiKeyResource)(nil)
	_ resource.ResourceWithValidateConfig = (*apiKeyResource)(nil)
)

func newAPIKeyResource() resource.Resource { return &apiKeyResource{} }

func (r *apiKeyResource) Metadata(_ context.Context, req resource.MetadataRequest, resp *resource.MetadataResponse) {
	resp.TypeName = req.ProviderTypeName + "_api_key"
}

func (r *apiKeyResource) Schema(_ context.Context, _ resource.SchemaRequest, resp *resource.SchemaResponse) {
	fixedAtMint := []planmodifier.String{stringplanmodifier.RequiresReplaceIf(replaceAPIKey, "Fixed at mint.", "Fixed at mint.")}
	resp.Schema = schema.Schema{
		MarkdownDescription: "An inference API key of the organization (`create_client_api_key`, or " +
			"`create_team_api_key` when `team_id` is set; `set_api_key_paused`; `set_api_key_compaction`; " +
			"`set_api_key_byok_mode`; `revoke_client_api_key`). The secret is minted once on create and kept in state as `key`, " +
			"sensitive: treat the state file as the secret store it is. A key's name, category, owner and " +
			"compute permission are fixed at mint, so changing one replaces the key (a new secret; the old " +
			"key is revoked on destroy). A key revoked outside Terraform is planned for recreation. Network rules " +
			"and pause state are applied at mint. Later edits use `set_api_key_network_rules` or `set_api_key_paused`. " +
			"Before replacement (including `-replace`), resolve all network entries and declare both network lists, " +
			"`paused` and `byok_mode` explicitly. " +
			"New keys do not inherit omitted controls. Import by key UUID, including for custom " +
			"workspaces. Match the existing workspace and mint-only fields to adopt a key without replacing it.",
		Attributes: map[string]schema.Attribute{
			"workspace_id": credentialWorkspaceAttribute(),
			"id": schema.StringAttribute{
				MarkdownDescription: "The key id.",
				Computed:            true,
				PlanModifiers:       []planmodifier.String{stringplanmodifier.UseStateForUnknown()},
			},
			"name": schema.StringAttribute{
				MarkdownDescription: "Human-readable key name, unique among active keys in the same credential workspace (case-insensitive).",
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
					"organization key. Exclusive with `team_id` and `end_customer_id`.",
				Optional:      true,
				PlanModifiers: fixedAtMint,
				Validators:    []validator.String{stringvalidator.ConflictsWith(path.MatchRoot("team_id"))},
			},
			"team_id": schema.StringAttribute{
				MarkdownDescription: "Attribute the key to this team (a team key, `create_team_api_key`). Exclusive with `user_id` and `end_customer_id`.",
				Optional:            true,
				PlanModifiers:       fixedAtMint,
			},
			"compute_access": schema.StringAttribute{
				MarkdownDescription: "Compute permission for GPU infrastructure and training: `none`, `read` or " +
					"`manage`. In a custom workspace only `none` is allowed and is the default. In the default " +
					"workspace, the key gets the most its shape allows when omitted: " +
					"`manage` for an organization key, `read` for a team key, and for a key bound to a member " +
					"what the server grants their role (`manage` for an enterprise admin, `read` for a member), " +
					"known after apply. A team key cannot hold `manage`, and a member's key asking for `manage` " +
					"is minted with `read`.",
				Optional:      true,
				Computed:      true,
				PlanModifiers: append([]planmodifier.String{computeAccessPlan{}}, fixedAtMint...),
				Validators:    []validator.String{stringvalidator.OneOf("none", "read", "manage")},
			},
			"byok_mode": schema.StringAttribute{
				MarkdownDescription: "Whether requests use the organization's provider key: `inherit` (the default at mint), " +
					"`disabled`, `preferred` or `required`. Omit to keep an existing key's mode, including on import. " +
					"Set `inherit` to remove the override. Changes do not replace the API key.",
				Optional:      true,
				Computed:      true,
				PlanModifiers: []planmodifier.String{stringplanmodifier.UseNonNullStateForUnknown()},
				Validators:    []validator.String{stringvalidator.OneOf("inherit", "disabled", "preferred", "required")},
			},
			"paused": schema.BoolAttribute{
				MarkdownDescription: "`true` refuses traffic without changing attribution, budget or history. " +
					"New keys start active unless paused. Omit to preserve the current status, including on import. Set `false` to resume.",
				Optional:      true,
				Computed:      true,
				PlanModifiers: []planmodifier.Bool{boolplanmodifier.UseNonNullStateForUnknown()},
			},
			"compaction_enabled": schema.BoolAttribute{
				MarkdownDescription: "Compact all traffic on the key at the gateway.",
				Optional:            true,
				Computed:            true,
				Default:             booldefault.StaticBool(false),
			},
			"limit_usd": schema.Float64Attribute{
				MarkdownDescription: "A spend ceiling for the key in USD (whole cents), counted over `limit_reset`'s window; a " +
					"request past it is refused with `402 usage_cap_exceeded`. Up to 1,000,000. Left out: no limit of " +
					"its own (the team's and the member's budgets still apply). Updated in place; needs a server with " +
					"`set_api_key_limit`.",
				Optional:   true,
				Validators: []validator.Float64{float64validator.Between(0.01, 1_000_000)},
			},
			"limit_reset": schema.StringAttribute{
				MarkdownDescription: "The window `limit_usd` counts over: `daily` (UTC day), `weekly` (ISO week from " +
					"Monday) or `monthly` (calendar month). Left out, the limit counts all time and never resets. " +
					"Needs `limit_usd`.",
				Optional:   true,
				Validators: []validator.String{stringvalidator.OneOf(limitResets...), stringvalidator.AlsoRequires(path.MatchRoot("limit_usd"))},
			},
			"expires_at": schema.StringAttribute{
				MarkdownDescription: "When the key stops working, RFC 3339 (`2027-12-31T23:59:59Z`), in the future when set. " +
					"Use millisecond precision or coarser. Extra trailing zeros are allowed. " +
					"A request after it is refused with `401 api_key_expired`. Updated in place. Changing only the " +
					"spelling of the same instant (for example, `+02:00` to `Z`) updates state without writing the expiry. " +
					"On replacement, the expiry must be known at plan time and still in the future, even if unchanged.",
				Optional: true,
			},
			"tags": schema.ListNestedAttribute{
				MarkdownDescription: "Up to five `key` / `value` labels, keys unique (case-insensitively) and without `:`; " +
					"`value` may be left out. The list replaces the key's tags on every apply. Filter keys by them " +
					"with `aireserve_api_keys`' `tag`.",
				Optional:   true,
				Validators: []validator.List{listvalidator.SizeAtMost(5)},
				NestedObject: schema.NestedAttributeObject{
					Attributes: map[string]schema.Attribute{
						"key":   schema.StringAttribute{Required: true, Validators: []validator.String{stringvalidator.LengthBetween(1, 64)}},
						"value": schema.StringAttribute{Optional: true, Validators: []validator.String{stringvalidator.LengthAtMost(128)}},
					},
				},
			},
			"rate_limit": rateLimitAttribute("The key's own rate limits (`set_api_key_rate_limit`)."),
			"ip_allowlist": schema.SetAttribute{
				MarkdownDescription: "Up to 100 source IPv4/IPv6 addresses or CIDRs. Omit to preserve the stored " +
					"allowlist, including after import. Set `[]` to allow any source address.",
				ElementType: types.StringType, Optional: true, Computed: true,
				Validators: []validator.Set{setvalidator.SizeAtMost(100)},
			},
			"allowed_countries": schema.SetAttribute{
				MarkdownDescription: "Up to 250 ISO 3166-1 alpha-2 country codes. Intersects with the organization's " +
					"country rules. Omit to preserve the stored allowlist. Set `[]` to remove the key's restriction.",
				ElementType: types.StringType, Optional: true, Computed: true,
				Validators: []validator.Set{setvalidator.SizeAtMost(250)},
			},
			"end_customer_id": schema.StringAttribute{
				MarkdownDescription: "For an organization key: the end customer its traffic reports under, for " +
					"`aireserve_customer_budget` and `aireserve_customer_model_policy`. Fixed at mint. Not for " +
					"member keys, team keys or custom workspaces.",
				Optional:      true,
				PlanModifiers: fixedAtMint,
				Validators:    []validator.String{stringvalidator.ConflictsWith(path.MatchRoot("team_id"), path.MatchRoot("user_id"))},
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
			"limit_remaining_usd": schema.Float64Attribute{MarkdownDescription: "What the key may still spend in the current window; null without a limit.", Computed: true},
			"window_usage_usd":    schema.Float64Attribute{MarkdownDescription: "What the key spent in the current window; 0 without a limit.", Computed: true},
			"window_started_at":   schema.StringAttribute{MarkdownDescription: "Start of the current window; null when the limit never resets or there is none.", Computed: true},
			"expired":             schema.BoolAttribute{MarkdownDescription: "`true` once `expires_at` has passed: requests on the key are refused.", Computed: true},
			"created_at":          schema.StringAttribute{Computed: true},
			"last_used_at":        schema.StringAttribute{MarkdownDescription: "Null until the key is first used.", Computed: true},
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
	if known(cfg.WorkspaceID) {
		cfg.validateWorkspace(&resp.Diagnostics)
	} else if !cfg.TeamID.IsNull() && cfg.ComputeAccess.ValueString() == "manage" {
		resp.Diagnostics.AddAttributeError(path.Root("compute_access"), "A team key cannot hold manage",
			"A team key reads GPU resources at most. Declare `read` or `none`, or leave `compute_access` out for `read`.")
	}
	// The server rounds to cents on both mint and update. Compare the round
	// trip, not limit*100 to an integer: 0.29*100 can be just below 29.
	if limit := cfg.LimitUsd.ValueFloat64(); known(cfg.LimitUsd) && math.Round(limit*100)/100 != limit {
		resp.Diagnostics.AddAttributeError(path.Root("limit_usd"), "API key limit must use whole cents",
			"Use at most two decimal places so the stored spend limit matches the configuration.")
	}
	if known(cfg.ExpiresAt) {
		if _, ok := parseKeyExpiry(cfg.ExpiresAt.ValueString()); !ok {
			resp.Diagnostics.AddAttributeError(path.Root("expires_at"), "API key expiry must use millisecond precision",
				"Use an RFC 3339 timestamp with no nonzero fractional digits after milliseconds, for example 2030-01-01T00:00:00.123Z.")
		}
	}
	validateNetworkList("ip_allowlist", cfg.IPAllowlist, canonicalIP, "Enter an IPv4 or IPv6 address or CIDR range.", &resp.Diagnostics)
	validateNetworkList("allowed_countries", cfg.AllowedCountries, canonicalCountry, "Enter two-letter ISO country codes.", &resp.Diagnostics)
}

func (m *apiKeyModel) validateWorkspace(diags *diag.Diagnostics) {
	if known(m.ComputeAccess) && m.ComputeAccess.ValueString() != "none" {
		diags.AddAttributeError(path.Root("compute_access"), "Custom workspace keys cannot grant compute access",
			"Set compute_access to `none` or omit it for a custom workspace.")
	}
	if known(m.EndCustomerID) {
		diags.AddAttributeError(path.Root("end_customer_id"), "Custom workspace keys cannot bind an end customer",
			"Only the default workspace supports end_customer_id.")
	}
}

// computeAccessPlan plans `compute_access` when the configuration leaves it
// out: the stored value on an existing key, none in a custom workspace,
// otherwise the most its shape allows in the default workspace.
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
	var teamID, userID, workspaceID types.String
	resp.Diagnostics.Append(req.Config.GetAttribute(ctx, path.Root("team_id"), &teamID)...)
	resp.Diagnostics.Append(req.Config.GetAttribute(ctx, path.Root("user_id"), &userID)...)
	resp.Diagnostics.Append(req.Config.GetAttribute(ctx, path.Root("workspace_id"), &workspaceID)...)
	if resp.Diagnostics.HasError() {
		return
	}
	switch {
	case workspaceID.IsUnknown():
		resp.PlanValue = types.StringUnknown()
	case !workspaceID.IsNull():
		resp.PlanValue = types.StringValue("none")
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

// Terraform plans the create half of a replacement with null prior state,
// before it can revoke the old key. Check the catalog here as well as at
// Create: an in-place setter does not imply support for atomic minting.
func (r *apiKeyResource) ModifyPlan(ctx context.Context, req resource.ModifyPlanRequest, resp *resource.ModifyPlanResponse) {
	if req.Plan.Raw.IsNull() || !req.State.Raw.IsNull() {
		return
	}
	var cfg apiKeyModel
	resp.Diagnostics.Append(req.Config.Get(ctx, &cfg)...)
	if resp.Diagnostics.HasError() {
		return
	}
	cfg.checkForcedReplacement(ctx, req, &resp.Diagnostics)
	if resp.Diagnostics.HasError() {
		return
	}

	// Inspect configuration, not the plan: omitted computed attributes are
	// unknown in the plan, but only configured references need support.
	var fields []string
	if !cfg.WorkspaceID.IsNull() {
		fields = append(fields, "workspaceId")
	}
	if !cfg.BYOKMode.IsNull() {
		fields = append(fields, "byokMode")
	}
	if !cfg.IPAllowlist.IsNull() {
		fields = append(fields, "ipAllowlist")
	}
	if !cfg.AllowedCountries.IsNull() {
		fields = append(fields, "allowedCountries")
	}
	if cfg.Paused.ValueBool() || cfg.Paused.IsUnknown() {
		fields = append(fields, "paused")
	}
	if len(fields) == 0 {
		return
	}

	// An unknown team_id could resolve to either a team or null.
	var ops []string
	if !known(cfg.TeamID) {
		ops = append(ops, "create_client_api_key")
	}
	if !cfg.TeamID.IsNull() {
		ops = append(ops, "create_team_api_key")
	}
	for _, op := range ops {
		if err := r.client.RequireInputs(ctx, op, fields); err != nil {
			resp.Diagnostics.AddError("Cannot verify AI Reserve controls", err.Error())
			return
		}
	}
}

func (r *apiKeyResource) Create(ctx context.Context, req resource.CreateRequest, resp *resource.CreateResponse) {
	var plan apiKeyModel
	resp.Diagnostics.Append(req.Plan.Get(ctx, &plan)...)
	if resp.Diagnostics.HasError() {
		return
	}

	input := credentialInput(plan.WorkspaceID, map[string]any{"name": plan.Name.ValueString()})
	optionalString(input, "category", plan.Category)
	op := "create_client_api_key"
	if !plan.TeamID.IsNull() {
		op = "create_team_api_key"
		input["teamId"] = plan.TeamID.ValueString()
	} else {
		optionalString(input, "userId", plan.UserID)
	}
	// Recheck references that were unknown during validation. A workspace
	// key must never request the default workspace's permission fallback.
	if !plan.WorkspaceID.IsNull() {
		plan.validateWorkspace(&resp.Diagnostics)
		input["computeAccess"] = "none"
	} else if plan.ComputeAccess.IsUnknown() {
		// A member-bound default key gets what the owner's role allows.
		input["computeAccess"] = "manage"
	} else {
		input["computeAccess"] = plan.ComputeAccess.ValueString()
	}
	// The controls ride on the create op, so a key is never alive without them.
	plan.networkInput(ctx, input, nil, &resp.Diagnostics)
	if plan.Paused.ValueBool() {
		input["paused"] = true
	}
	optionalString(input, "byokMode", plan.BYOKMode)
	optionalFloat64(input, "limitUsd", plan.LimitUsd)
	optionalString(input, "limitReset", plan.LimitReset)
	optionalString(input, "expiresAt", plan.ExpiresAt)
	if known(plan.Tags) {
		input["tags"] = tagsInput(ctx, plan.Tags, &resp.Diagnostics)
	}
	if known(plan.RateLimit) {
		rateLimitInput(ctx, input, plan.RateLimit, &resp.Diagnostics)
	}
	if op == "create_client_api_key" {
		optionalString(input, "endCustomerId", plan.EndCustomerID)
	}
	if resp.Diagnostics.HasError() {
		return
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
	if plan.CompactionEnabled.ValueBool() && !r.setCompaction(ctx, created.KeyID, true, &resp.Diagnostics) {
		return
	}
	read, ok := r.readKey(ctx, created.KeyID, &resp.Diagnostics)
	if !ok {
		return
	}
	plan.set(ctx, read, resp.Private, &resp.Diagnostics)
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
	state.set(ctx, &read, resp.Private, &resp.Diagnostics)
	resp.Diagnostics.Append(resp.State.Set(ctx, &state)...)
}

func (r *apiKeyResource) Update(ctx context.Context, req resource.UpdateRequest, resp *resource.UpdateResponse) {
	var plan, state apiKeyModel
	resp.Diagnostics.Append(req.Plan.Get(ctx, &plan)...)
	resp.Diagnostics.Append(req.State.Get(ctx, &state)...)
	if resp.Diagnostics.HasError() || !checkCredentialWorkspace(plan.WorkspaceID, state.WorkspaceID.ValueStringPointer(), &resp.Diagnostics) {
		return
	}
	keyID := state.ID.ValueString()
	// Pause before changing restrictions and only resume after they hold.
	if plan.Paused.ValueBool() && !state.Paused.ValueBool() && !r.setPaused(ctx, keyID, true, &resp.Diagnostics) {
		return
	}
	if known(plan.BYOKMode) && !plan.BYOKMode.Equal(state.BYOKMode) {
		input := map[string]any{"keyId": keyID, "byokMode": plan.BYOKMode.ValueString()}
		if _, ok := call(ctx, r.client, "set_api_key_byok_mode", input, nil, &resp.Diagnostics); !ok {
			return
		}
	}
	if !r.setNetworkRules(ctx, &plan, &state, &resp.Diagnostics) {
		return
	}
	if !plan.CompactionEnabled.Equal(state.CompactionEnabled) &&
		!r.setCompaction(ctx, keyID, plan.CompactionEnabled.ValueBool(), &resp.Diagnostics) {
		return
	}
	if !plan.LimitUsd.Equal(state.LimitUsd) || !plan.LimitReset.Equal(state.LimitReset) {
		input := map[string]any{"keyId": keyID, "limitUsd": nil, "limitReset": nil}
		optionalFloat64(input, "limitUsd", plan.LimitUsd)
		optionalString(input, "limitReset", plan.LimitReset)
		if _, ok := call(ctx, r.client, "set_api_key_limit", input, nil, &resp.Diagnostics); !ok {
			return
		}
	}
	if !sameExpiry(plan.ExpiresAt, state.ExpiresAt) {
		input := map[string]any{"keyId": keyID, "expiresAt": nil}
		optionalString(input, "expiresAt", plan.ExpiresAt)
		if _, ok := call(ctx, r.client, "set_api_key_expiry", input, nil, &resp.Diagnostics); !ok {
			return
		}
	}
	if !plan.Tags.Equal(state.Tags) {
		tags := []map[string]any{}
		if known(plan.Tags) {
			tags = tagsInput(ctx, plan.Tags, &resp.Diagnostics)
		}
		if _, ok := call(ctx, r.client, "set_api_key_tags", map[string]any{"keyId": keyID, "tags": tags}, nil, &resp.Diagnostics); !ok {
			return
		}
	}
	if !plan.RateLimit.Equal(state.RateLimit) {
		// All four windows go, the undeclared ones as null: the declaration
		// is then exactly what is stored (the op keeps a window left out).
		input := map[string]any{"keyId": keyID}
		rateLimitInput(ctx, input, plan.RateLimit, &resp.Diagnostics)
		if _, ok := call(ctx, r.client, "set_api_key_rate_limit", input, nil, &resp.Diagnostics); !ok {
			return
		}
	}
	if !plan.Paused.ValueBool() && state.Paused.ValueBool() && !r.setPaused(ctx, keyID, false, &resp.Diagnostics) {
		return
	}
	read, ok := r.readKey(ctx, keyID, &resp.Diagnostics)
	if !ok {
		return
	}
	plan.Key = state.Key
	plan.set(ctx, read, resp.Private, &resp.Diagnostics)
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
