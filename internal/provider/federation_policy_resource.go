package provider

import (
	"context"
	"net/url"
	"regexp"
	"strings"

	"github.com/hashicorp/terraform-plugin-framework-validators/int64validator"
	"github.com/hashicorp/terraform-plugin-framework-validators/setvalidator"
	"github.com/hashicorp/terraform-plugin-framework-validators/stringvalidator"
	"github.com/hashicorp/terraform-plugin-framework/diag"
	"github.com/hashicorp/terraform-plugin-framework/path"
	"github.com/hashicorp/terraform-plugin-framework/resource"
	"github.com/hashicorp/terraform-plugin-framework/resource/schema"
	"github.com/hashicorp/terraform-plugin-framework/resource/schema/int64default"
	"github.com/hashicorp/terraform-plugin-framework/resource/schema/int64planmodifier"
	"github.com/hashicorp/terraform-plugin-framework/resource/schema/planmodifier"
	"github.com/hashicorp/terraform-plugin-framework/resource/schema/setdefault"
	"github.com/hashicorp/terraform-plugin-framework/resource/schema/setplanmodifier"
	"github.com/hashicorp/terraform-plugin-framework/resource/schema/stringplanmodifier"
	"github.com/hashicorp/terraform-plugin-framework/schema/validator"
	"github.com/hashicorp/terraform-plugin-framework/tfsdk"
	"github.com/hashicorp/terraform-plugin-framework/types"

	"github.com/Audacity-Investments/terraform-provider-aireserve/internal/admin"
)

type federationPolicy struct {
	ID              string   `json:"policyId"`
	Name            string   `json:"name"`
	Issuer          string   `json:"issuer"`
	Audience        string   `json:"audience"`
	SubjectPattern  string   `json:"subjectPattern"`
	Scopes          []string `json:"scopes"`
	MaxTokenMinutes int64    `json:"maxTokenMinutes"`
	CreatedByEmail  *string  `json:"createdByEmail"`
	CreatedAt       string   `json:"createdAt"`
	LastUsedAt      *string  `json:"lastUsedAt"`
}

type federationPolicyRead struct {
	Policy federationPolicy `json:"policy"`
}

type federationPolicyModel struct {
	ID              types.String `tfsdk:"id"`
	Name            types.String `tfsdk:"name"`
	Issuer          types.String `tfsdk:"issuer"`
	Audience        types.String `tfsdk:"audience"`
	SubjectPattern  types.String `tfsdk:"subject_pattern"`
	Scopes          types.Set    `tfsdk:"scopes"`
	MaxTokenMinutes types.Int64  `tfsdk:"max_token_minutes"`
	CreatedByEmail  types.String `tfsdk:"created_by_email"`
	CreatedAt       types.String `tfsdk:"created_at"`
	LastUsedAt      types.String `tfsdk:"last_used_at"`
}

func (m *federationPolicyModel) set(p federationPolicy) {
	m.ID = types.StringValue(p.ID)
	m.Name = types.StringValue(p.Name)
	// The server strips trailing slashes from issuers.
	if strings.TrimRight(m.Issuer.ValueString(), "/") != p.Issuer {
		m.Issuer = types.StringValue(p.Issuer)
	}
	m.Audience = types.StringValue(p.Audience)
	m.SubjectPattern = types.StringValue(p.SubjectPattern)
	m.Scopes = stringSet(p.Scopes)
	m.MaxTokenMinutes = types.Int64Value(p.MaxTokenMinutes)
	m.CreatedByEmail = stringOrNull(p.CreatedByEmail)
	m.CreatedAt = types.StringValue(p.CreatedAt)
	m.LastUsedAt = stringOrNull(p.LastUsedAt)
}

type federationPolicyResource struct{ client *admin.Client }

func newFederationPolicyResource() resource.Resource { return &federationPolicyResource{} }

func (r *federationPolicyResource) Metadata(_ context.Context, req resource.MetadataRequest, resp *resource.MetadataResponse) {
	resp.TypeName = req.ProviderTypeName + "_federation_policy"
}

func (r *federationPolicyResource) Schema(_ context.Context, _ resource.SchemaRequest, resp *resource.SchemaResponse) {
	fixed := func(description string, max int, validators ...validator.String) schema.StringAttribute {
		return schema.StringAttribute{
			MarkdownDescription: description, Required: true,
			Validators:    append([]validator.String{stringvalidator.LengthBetween(1, max)}, validators...),
			PlanModifiers: []planmodifier.String{stringplanmodifier.RequiresReplace()},
		}
	}
	resp.Schema = schema.Schema{
		MarkdownDescription: "An immutable OIDC workload identity policy (`create_federation_policy`, `get_federation_policy`, " +
			"`delete_federation_policy`). Matching runners act as the creating admin. Any argument change replaces " +
			"the policy with a new ID; update runners to use that ID. Deleting stops new exchanges, not existing " +
			"tokens. Use a separate management token or another policy to replace or destroy the provider's own login.",
		Attributes: map[string]schema.Attribute{
			"id":     schema.StringAttribute{Computed: true, MarkdownDescription: "Policy ID for the runner's `federation_policy_id`."},
			"name":   fixed("Unique name within the organization.", 80),
			"issuer": fixed("OIDC issuer HTTPS URL, optionally with a path. No credentials, query or fragment.", 255),
			"audience": fixed("Required audience (`aud`) claim, conventionally `https://api.aireserve.com`.", 255,
				stringvalidator.RegexMatches(regexp.MustCompile(`^\S+$`), "The audience cannot contain spaces.")),
			"subject_pattern": fixed("Exact `sub` claim or a glob with a literal prefix. `*` matches even `/` and `:`.", 512,
				stringvalidator.RegexMatches(regexp.MustCompile(`^[^*]`), "The subject must start with a literal prefix.")),
			"scopes": schema.SetAttribute{
				MarkdownDescription: "Token scopes. Defaults to `mcp:read` and `mcp:write`. Other choices: `mcp:messages`, `mcp:compute`.",
				ElementType:         types.StringType, Optional: true, Computed: true,
				Default: setdefault.StaticValue(stringSet([]string{"mcp:read", "mcp:write"})),
				Validators: []validator.Set{setvalidator.SizeAtLeast(1), setvalidator.ValueStringsAre(
					stringvalidator.OneOf("mcp:read", "mcp:write", "mcp:messages", "mcp:compute"))},
				PlanModifiers: []planmodifier.Set{setplanmodifier.RequiresReplace()},
			},
			"max_token_minutes": schema.Int64Attribute{
				MarkdownDescription: "Lifetime of exchanged tokens in minutes, 1 to 720. Default 60.",
				Optional:            true, Computed: true, Default: int64default.StaticInt64(60),
				Validators:    []validator.Int64{int64validator.Between(1, 720)},
				PlanModifiers: []planmodifier.Int64{int64planmodifier.RequiresReplace()},
			},
			"created_by_email": schema.StringAttribute{Computed: true, MarkdownDescription: "Creating admin's email, when available."},
			"created_at":       schema.StringAttribute{Computed: true},
			"last_used_at":     schema.StringAttribute{Computed: true, MarkdownDescription: "Null until the first exchange."},
		},
	}
}

func (r *federationPolicyResource) Configure(_ context.Context, req resource.ConfigureRequest, resp *resource.ConfigureResponse) {
	r.client = clientFrom(req.ProviderData, &resp.Diagnostics)
}

func (r *federationPolicyResource) ValidateConfig(ctx context.Context, req resource.ValidateConfigRequest, resp *resource.ValidateConfigResponse) {
	var cfg federationPolicyModel
	resp.Diagnostics.Append(req.Config.Get(ctx, &cfg)...)
	if resp.Diagnostics.HasError() {
		return
	}
	if known(cfg.Issuer) {
		raw := cfg.Issuer.ValueString()
		u, err := url.Parse(raw)
		if err != nil || u.Scheme != "https" || u.Hostname() == "" || u.User != nil || strings.ContainsAny(raw, "?# \t\r\n") {
			resp.Diagnostics.AddAttributeError(path.Root("issuer"), "Invalid OIDC issuer", "Use an HTTPS issuer URL without credentials, query or fragment.")
		}
	}
	for name, value := range map[string]types.String{"name": cfg.Name, "subject_pattern": cfg.SubjectPattern} {
		if known(value) && strings.Join(strings.Fields(value.ValueString()), " ") != value.ValueString() {
			resp.Diagnostics.AddAttributeError(path.Root(name), "Invalid whitespace", "Use single spaces without leading or trailing whitespace.")
		}
	}
}

func (r *federationPolicyResource) Create(ctx context.Context, req resource.CreateRequest, resp *resource.CreateResponse) {
	var plan federationPolicyModel
	resp.Diagnostics.Append(req.Plan.Get(ctx, &plan)...)
	if resp.Diagnostics.HasError() {
		return
	}
	input := map[string]any{
		"name": plan.Name.ValueString(), "issuer": plan.Issuer.ValueString(),
		"audience": plan.Audience.ValueString(), "subjectPattern": plan.SubjectPattern.ValueString(),
		"scopes": setStrings(ctx, plan.Scopes, &resp.Diagnostics), "maxTokenMinutes": plan.MaxTokenMinutes.ValueInt64(),
	}
	if resp.Diagnostics.HasError() {
		return
	}
	var read federationPolicyRead
	if _, ok := call(ctx, r.client, "create_federation_policy", input, &read, &resp.Diagnostics); !ok {
		return
	}
	if read.Policy.ID == "" {
		resp.Diagnostics.AddError("Missing federation policy ID", "Check the organization's policies before retrying the create.")
		return
	}
	plan.set(read.Policy)
	resp.Diagnostics.Append(resp.State.Set(ctx, &plan)...)
}

func (r *federationPolicyResource) Read(ctx context.Context, req resource.ReadRequest, resp *resource.ReadResponse) {
	var state federationPolicyModel
	resp.Diagnostics.Append(req.State.Get(ctx, &state)...)
	if resp.Diagnostics.HasError() {
		return
	}
	var read federationPolicyRead
	_, err := r.client.Call(ctx, "get_federation_policy", map[string]any{"policyId": state.ID.ValueString()}, &read)
	if admin.IsNotFound(err) {
		resp.State.RemoveResource(ctx)
		return
	}
	if err != nil {
		resp.Diagnostics.AddError("AI Reserve get_federation_policy failed", err.Error())
		return
	}
	if !strings.EqualFold(read.Policy.ID, state.ID.ValueString()) {
		resp.Diagnostics.AddError("Unexpected federation policy ID", "AI Reserve did not return the requested policy.")
		return
	}
	state.set(read.Policy)
	resp.Diagnostics.Append(resp.State.Set(ctx, &state)...)
}

// Every input is immutable. Check deletions and replacements both at plan
// and at apply, where the provider credential might have changed.
func (r *federationPolicyResource) checkLogin(ctx context.Context, state tfsdk.State, diags *diag.Diagnostics) string {
	var id types.String
	diags.Append(state.GetAttribute(ctx, path.Root("id"), &id)...)
	if r.client != nil && r.client.UsesFederationPolicy(id.ValueString()) {
		diags.AddError("Cannot remove the provider's own federation policy",
			"Configure a separate management token or another federation policy before deleting or replacing this policy.")
	}
	return id.ValueString()
}

func (r *federationPolicyResource) ModifyPlan(ctx context.Context, req resource.ModifyPlanRequest, resp *resource.ModifyPlanResponse) {
	if !req.State.Raw.IsNull() && !req.Plan.Raw.Equal(req.State.Raw) {
		r.checkLogin(ctx, req.State, &resp.Diagnostics)
	}
}

func (r *federationPolicyResource) Update(_ context.Context, _ resource.UpdateRequest, resp *resource.UpdateResponse) {
	resp.Diagnostics.AddError("Immutable federation policy", "Federation policy changes must replace the policy.")
}

func (r *federationPolicyResource) Delete(ctx context.Context, req resource.DeleteRequest, resp *resource.DeleteResponse) {
	id := r.checkLogin(ctx, req.State, &resp.Diagnostics)
	if resp.Diagnostics.HasError() {
		return
	}
	input := map[string]any{"policyId": id}
	_, err := r.client.Call(ctx, "delete_federation_policy", input, nil)
	if err == nil || admin.IsNotFound(err) {
		return
	}
	// A policy removed before the confirmation step can be refused by
	// the resolver. Only an explicit not_found on read proves it is gone.
	if _, readErr := r.client.Call(ctx, "get_federation_policy", input, nil); !admin.IsNotFound(readErr) {
		resp.Diagnostics.AddError("AI Reserve delete_federation_policy failed", err.Error())
	}
}

func (r *federationPolicyResource) ImportState(ctx context.Context, req resource.ImportStateRequest, resp *resource.ImportStateResponse) {
	resource.ImportStatePassthroughID(ctx, path.Root("id"), req, resp)
}
