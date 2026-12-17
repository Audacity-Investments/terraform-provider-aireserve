package provider

import (
	"context"
	"regexp"
	"slices"

	"github.com/hashicorp/terraform-plugin-framework-validators/setvalidator"
	"github.com/hashicorp/terraform-plugin-framework-validators/stringvalidator"
	"github.com/hashicorp/terraform-plugin-framework/attr"
	"github.com/hashicorp/terraform-plugin-framework/diag"
	"github.com/hashicorp/terraform-plugin-framework/path"
	"github.com/hashicorp/terraform-plugin-framework/resource/schema"
	"github.com/hashicorp/terraform-plugin-framework/resource/schema/planmodifier"
	"github.com/hashicorp/terraform-plugin-framework/schema/validator"
	"github.com/hashicorp/terraform-plugin-framework/tfsdk"
	"github.com/hashicorp/terraform-plugin-framework/types"
)

var (
	filterModelID   = stringvalidator.RegexMatches(regexp.MustCompile(`^[!-~]{1,255}$`), "must not be blank; use up to 255 printable ASCII characters without spaces")
	filterBYOKModel = stringvalidator.RegexMatches(regexp.MustCompile(`^[a-zA-Z0-9][a-zA-Z0-9._:/-]{0,254}$`), "must not be blank; use a direct model ID of up to 255 characters")
)

func trafficFilter(description string, entry validator.String) schema.SetAttribute {
	return schema.SetAttribute{
		MarkdownDescription: description + " Supply 1–100 entries. Removing a filter previously applied by Terraform clears it.",
		ElementType:         types.StringType,
		Optional:            true,
		Computed:            true,
		PlanModifiers:       []planmodifier.Set{filterPlan{}},
		Validators: []validator.Set{
			setvalidator.SizeAtLeast(1),
			setvalidator.SizeAtMost(100),
			setvalidator.NoNullValues(),
			setvalidator.ValueStringsAre(entry),
		},
	}
}

// Terraform represents both omission and null as null in the configuration.
// Remember which filters were declared on the last apply, so omission clears
// those filters but never widens a credential or export adopted by import or
// upgraded from a provider that didn't know about the filters.
type filterPlan struct{}

func (filterPlan) Description(context.Context) string {
	return "Keep filters that Terraform did not set."
}
func (p filterPlan) MarkdownDescription(ctx context.Context) string { return p.Description(ctx) }

// A static default would silently turn an imported key or export back on.
func (filterPlan) PlanModifyBool(_ context.Context, req planmodifier.BoolRequest, resp *planmodifier.BoolResponse) {
	if req.Plan.Raw.IsNull() || !req.ConfigValue.IsNull() {
		return
	}
	if req.State.Raw.IsNull() {
		resp.PlanValue = types.BoolValue(true)
	} else if known(req.StateValue) {
		resp.PlanValue = req.StateValue
	}
}

// A new export or removal of a managed sampling rate selects all matches.
// Otherwise preserve the server's rate, including zero.
func (filterPlan) PlanModifyFloat64(ctx context.Context, req planmodifier.Float64Request, resp *planmodifier.Float64Response) {
	if req.Plan.Raw.IsNull() || !req.ConfigValue.IsNull() {
		return
	}
	managed, d := req.Private.GetKey(ctx, req.Path.String())
	resp.Diagnostics.Append(d...)
	if req.State.Raw.IsNull() || len(managed) > 0 {
		resp.PlanValue = types.Float64Value(1)
	} else if known(req.StateValue) {
		resp.PlanValue = req.StateValue
	}
}

func (filterPlan) PlanModifySet(ctx context.Context, req planmodifier.SetRequest, resp *planmodifier.SetResponse) {
	if req.Plan.Raw.IsNull() || !req.ConfigValue.IsNull() {
		return
	}
	managed, d := req.Private.GetKey(ctx, req.Path.String())
	resp.Diagnostics.Append(d...)
	if req.State.Raw.IsNull() || len(managed) > 0 {
		resp.PlanValue = types.SetNull(types.StringType)
		return
	}
	resp.PlanValue = req.StateValue
}

type privateWriter interface {
	SetKey(context.Context, string, []byte) diag.Diagnostics
}

func rememberFilters(ctx context.Context, cfg tfsdk.Config, private privateWriter, diags *diag.Diagnostics, fields ...string) {
	if diags.HasError() {
		return
	}
	for _, field := range fields {
		var value attr.Value
		diags.Append(cfg.GetAttribute(ctx, path.Root(field), &value)...)
		if diags.HasError() {
			return
		}
		var managed []byte
		if known(value) {
			managed = []byte("true")
		}
		diags.Append(private.SetKey(ctx, field, managed)...)
	}
}

func filterSet(ctx context.Context, values []string, diags *diag.Diagnostics) types.Set {
	if values == nil {
		return types.SetNull(types.StringType)
	}
	set, d := types.SetValueFrom(ctx, types.StringType, values)
	diags.Append(d...)
	return set
}

// A null filter explicitly lifts a restriction. Never turn an unresolved or
// invalid set into null on the wire.
func putFilter(ctx context.Context, input map[string]any, key string, value types.Set, diags *diag.Diagnostics) {
	if value.IsNull() {
		input[key] = nil
		return
	}
	if value.IsUnknown() || len(value.Elements()) == 0 {
		diags.AddError("Invalid traffic filter", key+" must be a known, nonempty set or null.")
		return
	}
	var values []string
	diags.Append(value.ElementsAs(ctx, &values, false)...)
	slices.Sort(values)
	input[key] = values
}
