package provider

import (
	"context"

	"github.com/hashicorp/terraform-plugin-framework/attr"
	"github.com/hashicorp/terraform-plugin-framework/diag"
	"github.com/hashicorp/terraform-plugin-framework/types"
	"github.com/hashicorp/terraform-plugin-framework/types/basetypes"
)

// The per-scope resources (model policy, data rules, chat history) share one
// implementation across levels whose only schema difference is the name of
// the attribute holding the scope's id (team_id, user_id, api_key_id,
// end_customer_id). The model struct leaves that attribute out and carries
// the id in a `tfsdk:"-"` field; these two helpers bridge the gap.

type valueGetter interface {
	Get(context.Context, any) diag.Diagnostics
}

type valueSetter interface {
	Set(context.Context, any) diag.Diagnostics
}

// scopedGet unpacks a plan, state or configuration into model and returns
// the value of idAttr, which model does not declare.
func scopedGet(ctx context.Context, from valueGetter, idAttr string, model any, diags *diag.Diagnostics) string {
	var object types.Object
	diags.Append(from.Get(ctx, &object)...)
	if diags.HasError() {
		return ""
	}
	attrs := object.Attributes()
	attrTypes := object.AttributeTypes(ctx)
	scope, _ := attrs[idAttr].(types.String)
	delete(attrs, idAttr)
	delete(attrTypes, idAttr)
	rest, d := types.ObjectValue(attrTypes, attrs)
	diags.Append(d...)
	if diags.HasError() {
		return ""
	}
	diags.Append(rest.As(ctx, model, basetypes.ObjectAsOptions{})...)
	return scope.ValueString()
}

// scopedSet writes model as the state, with idAttr set to scope. attrTypes
// are the schema's attribute types (the state's schema type).
func scopedSet(ctx context.Context, to valueSetter, attrTypes map[string]attr.Type, idAttr, scope string, model any, diags *diag.Diagnostics) {
	rest := make(map[string]attr.Type, len(attrTypes))
	for name, t := range attrTypes {
		if name != idAttr {
			rest[name] = t
		}
	}
	object, d := types.ObjectValueFrom(ctx, rest, model)
	diags.Append(d...)
	if diags.HasError() {
		return
	}
	attrs := object.Attributes()
	attrs[idAttr] = types.StringValue(scope)
	full, d := types.ObjectValue(attrTypes, attrs)
	diags.Append(d...)
	if diags.HasError() {
		return
	}
	diags.Append(to.Set(ctx, full)...)
}

// schemaAttrTypes is the attribute types of a resource schema, as the
// framework exposes it on a state or plan.
func schemaAttrTypes(_ context.Context, schema interface{ Type() attr.Type }) map[string]attr.Type {
	return schema.Type().(basetypes.ObjectType).AttributeTypes()
}
