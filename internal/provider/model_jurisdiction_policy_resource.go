package provider

import (
	"context"
	"regexp"
	"slices"

	"github.com/hashicorp/terraform-plugin-framework-validators/setvalidator"
	"github.com/hashicorp/terraform-plugin-framework-validators/stringvalidator"
	dsschema "github.com/hashicorp/terraform-plugin-framework/datasource/schema"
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

type jurisdictionPolicy struct {
	Countries []string `json:"allowedOriginCountries"`
	Regions   []string `json:"allowedProcessingRegions"`
}

type jurisdictionModel struct {
	ID        types.String `tfsdk:"id"`
	Countries types.Set    `tfsdk:"allowed_origin_countries"`
	Regions   types.Set    `tfsdk:"allowed_processing_regions"`
}

func (m jurisdictionModel) policy(ctx context.Context, diags *diag.Diagnostics) jurisdictionPolicy {
	p := jurisdictionPolicy{Countries: setStrings(ctx, m.Countries, diags), Regions: setStrings(ctx, m.Regions, diags)}
	slices.Sort(p.Countries)
	slices.Sort(p.Regions)
	return p
}

func (p jurisdictionPolicy) model(diags *diag.Diagnostics) *jurisdictionModel {
	// The API always returns both lists, even for an unrestricted organization.
	// Never interpret a missing field as permission to clear it.
	if p.Countries == nil || p.Regions == nil {
		diags.AddError("Incomplete jurisdiction policy", "Expected both allowedOriginCountries and allowedProcessingRegions from AI Reserve.")
		return nil
	}
	return &jurisdictionModel{ID: types.StringValue(organizationID), Countries: stringSet(p.Countries), Regions: stringSet(p.Regions)}
}

func getJurisdiction(ctx context.Context, client *admin.Client, diags *diag.Diagnostics) *jurisdictionModel {
	var read jurisdictionPolicy
	if _, ok := call(ctx, client, "get_model_jurisdiction_policy", map[string]any{}, &read, diags); !ok {
		return nil
	}
	return read.model(diags)
}

var modelJurisdictionDataSource = &listDataSource{
	suffix:      "model_jurisdiction_policy",
	description: "The organization's model jurisdiction policy (`get_model_jurisdiction_policy`). An empty set is unrestricted.",
	attributes: map[string]dsschema.Attribute{
		"allowed_origin_countries":   dsschema.SetAttribute{ElementType: types.StringType, Computed: true, MarkdownDescription: "Allowed model origin countries."},
		"allowed_processing_regions": dsschema.SetAttribute{ElementType: types.StringType, Computed: true, MarkdownDescription: "Allowed processing regions."},
	},
	read: func(ctx context.Context, client *admin.Client, diags *diag.Diagnostics) any {
		return getJurisdiction(ctx, client, diags)
	},
}

type modelJurisdictionResource struct{ client *admin.Client }

func newModelJurisdictionResource() resource.Resource { return &modelJurisdictionResource{} }

func (r *modelJurisdictionResource) Metadata(_ context.Context, req resource.MetadataRequest, resp *resource.MetadataResponse) {
	resp.TypeName = req.ProviderTypeName + "_model_jurisdiction_policy"
}

func (r *modelJurisdictionResource) Schema(_ context.Context, _ resource.SchemaRequest, resp *resource.SchemaResponse) {
	codes := func(description, pattern string) schema.SetAttribute {
		return schema.SetAttribute{
			MarkdownDescription: description + " Use `[]` for no restriction.",
			ElementType:         types.StringType, Required: true,
			Validators: []validator.Set{setvalidator.ValueStringsAre(
				stringvalidator.RegexMatches(regexp.MustCompile(pattern), "Use uppercase jurisdiction codes."))},
		}
	}
	resp.Schema = schema.Schema{
		MarkdownDescription: "The organization's model jurisdiction policy (`get_model_jurisdiction_policy`, " +
			"`set_model_jurisdiction_policy`). Both sets are required. Import as `organization` before changing " +
			"an existing restriction. Writes compare both lists against the last refresh; if another admin changed " +
			"the policy, review a new plan. Destroy forgets the policy without lifting any restrictions.",
		Attributes: map[string]schema.Attribute{
			"id": schema.StringAttribute{Computed: true, MarkdownDescription: "Always `organization`.",
				PlanModifiers: []planmodifier.String{stringplanmodifier.UseStateForUnknown()}},
			"allowed_origin_countries":   codes("Allowed model origin countries, as uppercase two-letter codes.", `^[A-Z]{2}$`),
			"allowed_processing_regions": codes("Allowed processing regions, as uppercase codes.", `^[A-Z][A-Z0-9_-]*$`),
		},
	}
}

func (r *modelJurisdictionResource) Configure(_ context.Context, req resource.ConfigureRequest, resp *resource.ConfigureResponse) {
	r.client = clientFrom(req.ProviderData, &resp.Diagnostics)
}

func (r *modelJurisdictionResource) write(ctx context.Context, plan, prior jurisdictionModel, state stateSetter, diags *diag.Diagnostics) {
	input := struct {
		jurisdictionPolicy
		Expected jurisdictionPolicy `json:"expected"`
	}{plan.policy(ctx, diags), prior.policy(ctx, diags)}
	if diags.HasError() {
		return
	}
	var stored jurisdictionPolicy
	if _, ok := call(ctx, r.client, "set_model_jurisdiction_policy", input, &stored, diags); !ok {
		return
	}
	if model := stored.model(diags); model != nil {
		diags.Append(state.Set(ctx, model)...)
	}
}

func (r *modelJurisdictionResource) Create(ctx context.Context, req resource.CreateRequest, resp *resource.CreateResponse) {
	var plan jurisdictionModel
	resp.Diagnostics.Append(req.Plan.Get(ctx, &plan)...)
	if resp.Diagnostics.HasError() {
		return
	}
	current := getJurisdiction(ctx, r.client, &resp.Diagnostics)
	if current == nil {
		return
	}
	if plan.Countries.Equal(current.Countries) && plan.Regions.Equal(current.Regions) {
		resp.Diagnostics.Append(resp.State.Set(ctx, current)...)
		return
	}
	if len(current.Countries.Elements()) > 0 || len(current.Regions.Elements()) > 0 {
		resp.Diagnostics.AddError("A model jurisdiction policy already exists", "Import it as `organization` and review the changes before applying.")
		return
	}
	r.write(ctx, plan, *current, &resp.State, &resp.Diagnostics)
}

func (r *modelJurisdictionResource) Read(ctx context.Context, _ resource.ReadRequest, resp *resource.ReadResponse) {
	if model := getJurisdiction(ctx, r.client, &resp.Diagnostics); model != nil {
		resp.Diagnostics.Append(resp.State.Set(ctx, model)...)
	}
}

func (r *modelJurisdictionResource) Update(ctx context.Context, req resource.UpdateRequest, resp *resource.UpdateResponse) {
	var plan, prior jurisdictionModel
	resp.Diagnostics.Append(req.Plan.Get(ctx, &plan)...)
	resp.Diagnostics.Append(req.State.Get(ctx, &prior)...)
	if resp.Diagnostics.HasError() {
		return
	}
	// Use the state this plan was based on. Reading again here would
	// silently accept a concurrent change as the expected value.
	r.write(ctx, plan, prior, &resp.State, &resp.Diagnostics)
}

func (r *modelJurisdictionResource) Delete(_ context.Context, _ resource.DeleteRequest, _ *resource.DeleteResponse) {
}

func (r *modelJurisdictionResource) ImportState(ctx context.Context, req resource.ImportStateRequest, resp *resource.ImportStateResponse) {
	if req.ID != organizationID {
		resp.Diagnostics.AddError("Unexpected import id", "Import the model jurisdiction policy as `organization`.")
		return
	}
	resource.ImportStatePassthroughID(ctx, path.Root("id"), req, resp)
}
