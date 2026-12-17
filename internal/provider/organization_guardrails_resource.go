package provider

import (
	"context"

	"github.com/hashicorp/terraform-plugin-framework-validators/listvalidator"
	"github.com/hashicorp/terraform-plugin-framework/attr"
	"github.com/hashicorp/terraform-plugin-framework/diag"
	"github.com/hashicorp/terraform-plugin-framework/path"
	"github.com/hashicorp/terraform-plugin-framework/resource"
	"github.com/hashicorp/terraform-plugin-framework/resource/schema"
	"github.com/hashicorp/terraform-plugin-framework/resource/schema/listdefault"
	"github.com/hashicorp/terraform-plugin-framework/resource/schema/planmodifier"
	"github.com/hashicorp/terraform-plugin-framework/resource/schema/stringdefault"
	"github.com/hashicorp/terraform-plugin-framework/resource/schema/stringplanmodifier"
	"github.com/hashicorp/terraform-plugin-framework/schema/validator"
	"github.com/hashicorp/terraform-plugin-framework/types"

	"github.com/Audacity-Investments/terraform-provider-aireserve/internal/admin"
)

// organizationGuardrailsModel is the organization's own policy, which every
// team, member and key starts from. It inherits from nobody, so a category
// left out is `off` and the allowlist empty.
type organizationGuardrailsModel struct {
	ID                 types.String `tfsdk:"id"`
	Secrets            types.String `tfsdk:"secrets"`
	Pii                types.String `tfsdk:"pii"`
	Injection          types.String `tfsdk:"injection"`
	InjectionAllowlist types.List   `tfsdk:"injection_allowlist"`
}

func (m *organizationGuardrailsModel) set(ctx context.Context, read *guardrailsRead, diags *diag.Diagnostics) {
	m.ID = types.StringValue(organizationID)
	m.Secrets = declaredOrOff(read.Declared.Secrets)
	m.Pii = declaredOrOff(read.Declared.Pii)
	m.Injection = declaredOrOff(read.Declared.Injection)
	m.InjectionAllowlist = allowlistOrPrior(ctx, m.InjectionAllowlist, read.Declared.InjectionAllowlist, diags)
	if m.InjectionAllowlist.IsNull() {
		m.InjectionAllowlist = types.ListValueMust(types.StringType, []attr.Value{})
	}
}

// declaredOrOff reads the organization's declaration, which the server
// answers as null for a category it never set.
func declaredOrOff(mode *string) types.String {
	if mode == nil {
		return types.StringValue("off")
	}
	return types.StringValue(*mode)
}

type organizationGuardrailsResource struct {
	client *admin.Client
}

var (
	_ resource.Resource                = (*organizationGuardrailsResource)(nil)
	_ resource.ResourceWithConfigure   = (*organizationGuardrailsResource)(nil)
	_ resource.ResourceWithImportState = (*organizationGuardrailsResource)(nil)
)

func newOrganizationGuardrailsResource() resource.Resource { return &organizationGuardrailsResource{} }

func (r *organizationGuardrailsResource) Metadata(_ context.Context, req resource.MetadataRequest, resp *resource.MetadataResponse) {
	resp.TypeName = req.ProviderTypeName + "_organization_guardrails"
}

func (r *organizationGuardrailsResource) Schema(_ context.Context, _ resource.SchemaRequest, resp *resource.SchemaResponse) {
	attributes := map[string]schema.Attribute{
		"id": schema.StringAttribute{
			MarkdownDescription: "Always `" + organizationID + "`.",
			Computed:            true,
			PlanModifiers:       []planmodifier.String{stringplanmodifier.UseStateForUnknown()},
		},
	}
	for name, attribute := range guardrailAttributes("Left out: `off`.") {
		switch a := attribute.(type) {
		case schema.StringAttribute:
			a.Computed = true
			a.Default = stringdefault.StaticString("off")
			attributes[name] = a
		case schema.ListAttribute:
			a.MarkdownDescription = "The prompt injection allowlist every level starts from. The provider accepts up to " +
				"50 phrases of at most 200 UTF-8 bytes each. A phrase repeated with other casing is stored once. Left out: no phrases."
			a.Computed = true
			a.Default = listdefault.StaticValue(types.ListValueMust(types.StringType, []attr.Value{}))
			// The organization may declare an empty list (no phrases).
			a.Validators = []validator.List{listvalidator.SizeAtMost(guardrailAllowlistMaxPhrases), a.Validators[1]}
			attributes[name] = a
		}
	}
	resp.Schema = schema.Schema{
		MarkdownDescription: "The organization's request guardrails (`get_org_guardrails`, `set_org_guardrails`): the " +
			"mode for secrets, personal data and prompt injection in request bodies (`off`, `audit`, `redact`, " +
			"`block`; prompt injection has no `redact`) and the prompt injection allowlist, which every team, " +
			"member and key starts from and can only tighten (`aireserve_team_guardrails`, " +
			"`aireserve_member_guardrails`, `aireserve_api_key_guardrails`). Create and update replace the entire " +
			"existing policy. Even on the first apply, omitted categories are set to `off` and an omitted allowlist " +
			"is cleared. Destroying the resource leaves the policy in place. Import as `" + organizationID + "`. Needs a server " +
			"with the `guardrails` operations (December 2026).",
		Attributes: attributes,
	}
}

func (r *organizationGuardrailsResource) Configure(_ context.Context, req resource.ConfigureRequest, resp *resource.ConfigureResponse) {
	r.client = clientFrom(req.ProviderData, &resp.Diagnostics)
}

// apply sends every category, including `off`, and an empty allowlist as null.
func (r *organizationGuardrailsResource) apply(ctx context.Context, plan *organizationGuardrailsModel, diags *diag.Diagnostics) bool {
	input := map[string]any{}
	guardrailDeclaration(ctx, input, plan.Secrets, plan.Pii, plan.Injection, plan.InjectionAllowlist, diags)
	if diags.HasError() {
		return false
	}
	var read guardrailsRead
	if _, ok := call(ctx, r.client, "set_org_guardrails", input, &read, diags); !ok {
		return false
	}
	plan.set(ctx, &read, diags)
	return !diags.HasError()
}

func (r *organizationGuardrailsResource) Create(ctx context.Context, req resource.CreateRequest, resp *resource.CreateResponse) {
	var plan organizationGuardrailsModel
	resp.Diagnostics.Append(req.Plan.Get(ctx, &plan)...)
	if resp.Diagnostics.HasError() {
		return
	}
	if !r.apply(ctx, &plan, &resp.Diagnostics) {
		return
	}
	resp.Diagnostics.Append(resp.State.Set(ctx, &plan)...)
}

func (r *organizationGuardrailsResource) Read(ctx context.Context, req resource.ReadRequest, resp *resource.ReadResponse) {
	var state organizationGuardrailsModel
	resp.Diagnostics.Append(req.State.Get(ctx, &state)...)
	if resp.Diagnostics.HasError() {
		return
	}
	var read guardrailsRead
	if _, ok := call(ctx, r.client, "get_org_guardrails", map[string]any{}, &read, &resp.Diagnostics); !ok {
		return
	}
	state.set(ctx, &read, &resp.Diagnostics)
	resp.Diagnostics.Append(resp.State.Set(ctx, &state)...)
}

func (r *organizationGuardrailsResource) Update(ctx context.Context, req resource.UpdateRequest, resp *resource.UpdateResponse) {
	var plan organizationGuardrailsModel
	resp.Diagnostics.Append(req.Plan.Get(ctx, &plan)...)
	if resp.Diagnostics.HasError() {
		return
	}
	if !r.apply(ctx, &plan, &resp.Diagnostics) {
		return
	}
	resp.Diagnostics.Append(resp.State.Set(ctx, &plan)...)
}

// Delete forgets the resource and leaves the policy as it is: turning the
// organization's guardrails off is a decision to declare, not a side effect
// of removing a block.
func (r *organizationGuardrailsResource) Delete(_ context.Context, _ resource.DeleteRequest, _ *resource.DeleteResponse) {
}

func (r *organizationGuardrailsResource) ImportState(ctx context.Context, req resource.ImportStateRequest, resp *resource.ImportStateResponse) {
	if req.ID != organizationID {
		resp.Diagnostics.AddError("Unexpected import id", "The organization's guardrails are a singleton; import them as `"+organizationID+"`.")
		return
	}
	resp.Diagnostics.Append(resp.State.SetAttribute(ctx, path.Root("id"), organizationID)...)
}
