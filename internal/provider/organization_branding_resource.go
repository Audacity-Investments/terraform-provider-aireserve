package provider

import (
	"context"

	"github.com/hashicorp/terraform-plugin-framework-validators/stringvalidator"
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

// brandingRead is get_org_branding's data payload.
type brandingRead struct {
	WhitelabelingEnabled bool    `json:"whitelabelingEnabled"`
	WindowTitle          *string `json:"windowTitle"`
	HasLogo              bool    `json:"hasLogo"`
	UpdatedAt            string  `json:"updatedAt"`
}

type brandingModel struct {
	ID                   types.String `tfsdk:"id"`
	WhitelabelingEnabled types.Bool   `tfsdk:"whitelabeling_enabled"`
	WindowTitle          types.String `tfsdk:"window_title"`
	HasLogo              types.Bool   `tfsdk:"has_logo"`
	UpdatedAt            types.String `tfsdk:"updated_at"`
}

func (m *brandingModel) set(read *brandingRead) {
	m.ID = types.StringValue(organizationID)
	m.WhitelabelingEnabled = types.BoolValue(read.WhitelabelingEnabled)
	m.WindowTitle = textOrPrior(m.WindowTitle, read.WindowTitle)
	m.HasLogo = types.BoolValue(read.HasLogo)
	m.UpdatedAt = types.StringValue(read.UpdatedAt)
}

type brandingResource struct {
	client *admin.Client
}

var (
	_ resource.Resource                = (*brandingResource)(nil)
	_ resource.ResourceWithConfigure   = (*brandingResource)(nil)
	_ resource.ResourceWithImportState = (*brandingResource)(nil)
)

func newOrganizationBrandingResource() resource.Resource { return &brandingResource{} }

func (r *brandingResource) Metadata(_ context.Context, req resource.MetadataRequest, resp *resource.MetadataResponse) {
	resp.TypeName = req.ProviderTypeName + "_organization_branding"
}

func (r *brandingResource) Schema(_ context.Context, _ resource.SchemaRequest, resp *resource.SchemaResponse) {
	resp.Schema = schema.Schema{
		MarkdownDescription: "The organization's branding (`set_whitelabeling`, `set_window_title`, read through " +
			"`get_org_branding`): whether the portal is whitelabeled and the browser window title. The logo " +
			"is uploaded in the portal and only reported here. A singleton, id `organization`; import with " +
			"that id. Destroying the resource turns whitelabeling off and clears the custom title.",
		Attributes: map[string]schema.Attribute{
			"id": schema.StringAttribute{
				MarkdownDescription: "Always `organization`.",
				Computed:            true,
				PlanModifiers:       []planmodifier.String{stringplanmodifier.UseStateForUnknown()},
			},
			"whitelabeling_enabled": schema.BoolAttribute{
				MarkdownDescription: "Whether to use whitelabeled branding. Defaults to `false`; omitting it turns whitelabeling off even if enabled in the portal.",
				Optional:            true,
				Computed:            true,
				Default:             booldefault.StaticBool(false),
			},
			"window_title": schema.StringAttribute{
				MarkdownDescription: "Custom browser window title; omit for the default.",
				Optional:            true,
				Validators:          []validator.String{stringvalidator.LengthBetween(1, 255)},
			},
			"has_logo":   schema.BoolAttribute{MarkdownDescription: "Whether a logo is uploaded.", Computed: true},
			"updated_at": schema.StringAttribute{Computed: true},
		},
	}
}

func (r *brandingResource) Configure(_ context.Context, req resource.ConfigureRequest, resp *resource.ConfigureResponse) {
	r.client = clientFrom(req.ProviderData, &resp.Diagnostics)
}

func (r *brandingResource) finish(ctx context.Context, model *brandingModel, diags *diag.Diagnostics, state stateSetter) {
	var read brandingRead
	if _, ok := call(ctx, r.client, "get_org_branding", map[string]any{}, &read, diags); !ok {
		return
	}
	model.set(&read)
	diags.Append(state.Set(ctx, model)...)
}

func (r *brandingResource) setWhitelabeling(ctx context.Context, enabled bool, diags *diag.Diagnostics) bool {
	_, ok := call(ctx, r.client, "set_whitelabeling", map[string]any{"enabled": enabled}, nil, diags)
	return ok
}

// setTitle sends the title, or an empty string to restore the default.
func (r *brandingResource) setTitle(ctx context.Context, title types.String, diags *diag.Diagnostics) bool {
	_, ok := call(ctx, r.client, "set_window_title", map[string]any{"title": title.ValueString()}, nil, diags)
	return ok
}

func (r *brandingResource) Create(ctx context.Context, req resource.CreateRequest, resp *resource.CreateResponse) {
	var plan brandingModel
	resp.Diagnostics.Append(req.Plan.Get(ctx, &plan)...)
	if resp.Diagnostics.HasError() {
		return
	}
	if !known(plan.WhitelabelingEnabled) || plan.WindowTitle.IsUnknown() {
		resp.Diagnostics.AddError("Unknown branding settings", "Resolve whitelabeling_enabled and window_title before applying branding.")
		return
	}
	if !r.setWhitelabeling(ctx, plan.WhitelabelingEnabled.ValueBool(), &resp.Diagnostics) {
		return
	}
	// These are independent writes. Keep only what the server acknowledged
	// so a failed apply can still be destroyed without a successful refresh.
	saved := brandingModel{ID: types.StringValue(organizationID), WhitelabelingEnabled: plan.WhitelabelingEnabled}
	resp.Diagnostics.Append(resp.State.Set(ctx, &saved)...)
	if resp.Diagnostics.HasError() || !r.setTitle(ctx, plan.WindowTitle, &resp.Diagnostics) {
		return
	}
	saved.WindowTitle = plan.WindowTitle
	resp.Diagnostics.Append(resp.State.Set(ctx, &saved)...)
	if resp.Diagnostics.HasError() {
		return
	}
	r.finish(ctx, &saved, &resp.Diagnostics, &resp.State)
}

func (r *brandingResource) Read(ctx context.Context, req resource.ReadRequest, resp *resource.ReadResponse) {
	var state brandingModel
	resp.Diagnostics.Append(req.State.Get(ctx, &state)...)
	if resp.Diagnostics.HasError() {
		return
	}
	r.finish(ctx, &state, &resp.Diagnostics, &resp.State)
}

func (r *brandingResource) Update(ctx context.Context, req resource.UpdateRequest, resp *resource.UpdateResponse) {
	var plan, state brandingModel
	resp.Diagnostics.Append(req.Plan.Get(ctx, &plan)...)
	resp.Diagnostics.Append(req.State.Get(ctx, &state)...)
	if resp.Diagnostics.HasError() {
		return
	}
	if !plan.WhitelabelingEnabled.Equal(state.WhitelabelingEnabled) &&
		!r.setWhitelabeling(ctx, plan.WhitelabelingEnabled.ValueBool(), &resp.Diagnostics) {
		return
	}
	if !plan.WindowTitle.Equal(state.WindowTitle) && !r.setTitle(ctx, plan.WindowTitle, &resp.Diagnostics) {
		return
	}
	r.finish(ctx, &plan, &resp.Diagnostics, &resp.State)
}

func (r *brandingResource) Delete(ctx context.Context, req resource.DeleteRequest, resp *resource.DeleteResponse) {
	if !r.setWhitelabeling(ctx, false, &resp.Diagnostics) {
		return
	}
	r.setTitle(ctx, types.StringNull(), &resp.Diagnostics)
}

func (r *brandingResource) ImportState(ctx context.Context, req resource.ImportStateRequest, resp *resource.ImportStateResponse) {
	if req.ID != organizationID {
		resp.Diagnostics.AddError("Unexpected import id", "The organization branding is a singleton; import it as `"+organizationID+"`.")
		return
	}
	resp.Diagnostics.Append(resp.State.SetAttribute(ctx, path.Root("id"), organizationID)...)
}
