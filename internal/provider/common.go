package provider

import (
	"context"
	"fmt"

	"github.com/hashicorp/terraform-plugin-framework/attr"
	"github.com/hashicorp/terraform-plugin-framework/diag"
	"github.com/hashicorp/terraform-plugin-framework/path"
	"github.com/hashicorp/terraform-plugin-framework/types"
	"github.com/hashicorp/terraform-plugin-go/tftypes"

	"github.com/Audacity-Investments/terraform-provider-aireserve/internal/admin"
)

func pathRoot(name string) path.Path { return path.Root(name) }

// clientFrom unpacks the configured admin client that provider.Configure
// stored, or explains why a resource got nothing (the provider block failed).
func clientFrom(providerData any, diags *diag.Diagnostics) *admin.Client {
	if providerData == nil {
		return nil
	}
	client, ok := providerData.(*admin.Client)
	if !ok {
		diags.AddError("Unexpected provider data", fmt.Sprintf("expected *admin.Client, got %T", providerData))
		return nil
	}
	return client
}

// Credential policies are written as one complete set, even when the
// configuration only specifies one dimension.
var providerPolicyInputs = []string{"enabled", "allowedModels", "allowedUserIds", "allowedTeamIds", "allowedApiKeyIds"}

// These operations predate their policy fields. An unchecked create on an
// older deployment could expose an unrestricted credential or export.
var guardedInputs = map[string][]string{
	"create_client_api_key":           {"byokMode", "ipAllowlist", "allowedCountries", "paused"},
	"create_team_api_key":             {"byokMode", "ipAllowlist", "allowedCountries", "paused"},
	"set_provider_key":                append([]string{"createOnly", "expectedPolicy"}, providerPolicyInputs...),
	"set_provider_key_policy":         {"expectedPolicy"},
	"connect_cloud_account":           {"createOnly"},
	"add_trace_export_destination":    {"enabled", "samplingRate", "allowedModels", "allowedTeamIds", "allowedApiKeyIds", "allowedWorkspaceIds"},
	"update_trace_export_destination": {"samplingRate", "allowedModels", "allowedTeamIds", "allowedApiKeyIds", "allowedWorkspaceIds"},
}

// call runs one operation and turns a failure into a diagnostic on the
// resource, with the server's own words. The not-found case is the caller's
// to handle first (admin.IsNotFound), since a Read answers it by forgetting.
func call(ctx context.Context, client *admin.Client, op string, input any, out any, diags *diag.Diagnostics) (*admin.Outcome, bool) {
	if body, ok := input.(map[string]any); ok {
		var fields []string
		for _, name := range guardedInputs[op] {
			if _, supplied := body[name]; supplied {
				fields = append(fields, name)
			}
		}
		if len(fields) > 0 {
			if err := client.RequireInputs(ctx, op, fields); err != nil {
				diags.AddError("Cannot verify AI Reserve controls", err.Error())
				return nil, false
			}
		}
	}
	outcome, err := client.Call(ctx, op, input, out)
	if err != nil {
		diags.AddError("AI Reserve "+op+" failed", err.Error())
		return nil, false
	}
	return outcome, true
}

// stringOrNull maps a nullable string from an outcome to a state value.
func stringOrNull(value *string) types.String {
	if value == nil {
		return types.StringNull()
	}
	return types.StringValue(*value)
}

// floatOrNull maps a nullable number from an outcome to a state value.
func floatOrNull(value *float64) types.Float64 {
	if value == nil {
		return types.Float64Null()
	}
	return types.Float64Value(*value)
}

// optionalString adds key to input only when the attribute is set.
func optionalString(input map[string]any, key string, value types.String) {
	if !value.IsNull() && !value.IsUnknown() {
		input[key] = value.ValueString()
	}
}

// optionalFloat64 adds key to input only when the attribute is set.
func optionalFloat64(input map[string]any, key string, value types.Float64) {
	if !value.IsNull() && !value.IsUnknown() {
		input[key] = value.ValueFloat64()
	}
}

// optionalBool adds key to input only when the attribute is set.
func optionalBool(input map[string]any, key string, value types.Bool) {
	if !value.IsNull() && !value.IsUnknown() {
		input[key] = value.ValueBool()
	}
}

// nullableInt64 adds key to input as the number, or as JSON null when the
// attribute is unset, for operations whose null clears a stored limit.
func nullableInt64(input map[string]any, key string, value types.Int64) {
	if value.IsNull() || value.IsUnknown() {
		input[key] = nil
		return
	}
	input[key] = value.ValueInt64()
}

// int64OrNull maps a nullable integer from an outcome to a state value.
func int64OrNull(value *int64) types.Int64 {
	if value == nil {
		return types.Int64Null()
	}
	return types.Int64Value(*value)
}

// boolOrNull maps a nullable boolean from an outcome to a state value.
func boolOrNull(value *bool) types.Bool {
	if value == nil {
		return types.BoolNull()
	}
	return types.BoolValue(*value)
}

// stringList maps a list of strings from an outcome to a state value; a
// nil slice is a null list, an empty slice an empty list.
func stringList(values []string) types.List {
	if values == nil {
		return types.ListNull(types.StringType)
	}
	elements := make([]attr.Value, 0, len(values))
	for _, v := range values {
		elements = append(elements, types.StringValue(v))
	}
	return types.ListValueMust(types.StringType, elements)
}

// stringListOrNull is stringList with an empty list read as null, for lists
// whose "none" the server returns as [] and a configuration leaves out.
func stringListOrNull(values []string) types.List {
	if len(values) == 0 {
		return types.ListNull(types.StringType)
	}
	return stringList(values)
}

// stringSet treats a nil slice as the empty set (no restrictions).
func stringSet(values []string) types.Set {
	elements := make([]attr.Value, 0, len(values))
	for _, value := range values {
		elements = append(elements, types.StringValue(value))
	}
	return types.SetValueMust(types.StringType, elements)
}

// setStrings keeps an explicit empty set as [] on the wire, not JSON null.
func setStrings(ctx context.Context, set types.Set, diags *diag.Diagnostics) []string {
	values := []string{}
	diags.Append(set.ElementsAs(ctx, &values, false)...)
	return values
}

// int64List maps a list of integers from an outcome to a state value.
func int64List(values []int64) types.List {
	if values == nil {
		return types.ListNull(types.Int64Type)
	}
	elements := make([]attr.Value, 0, len(values))
	for _, v := range values {
		elements = append(elements, types.Int64Value(v))
	}
	return types.ListValueMust(types.Int64Type, elements)
}

// stringsOf unpacks a known list attribute; null and unknown read as nil.
func stringsOf(ctx context.Context, list types.List, diags *diag.Diagnostics) []string {
	if list.IsNull() || list.IsUnknown() {
		return nil
	}
	var out []string
	diags.Append(list.ElementsAs(ctx, &out, false)...)
	return out
}

// optionalStrings adds key to input only when the list attribute is set.
func optionalStrings(ctx context.Context, input map[string]any, key string, list types.List, diags *diag.Diagnostics) {
	if list.IsNull() || list.IsUnknown() {
		return
	}
	values := stringsOf(ctx, list, diags)
	if values == nil {
		values = []string{}
	}
	input[key] = values
}

// objectOf builds a state object from a struct whose fields carry tfsdk
// tags, with the attribute types the schema declares for it.
func objectOf(ctx context.Context, attrTypes map[string]attr.Type, value any, diags *diag.Diagnostics) types.Object {
	object, d := types.ObjectValueFrom(ctx, attrTypes, value)
	diags.Append(d...)
	return object
}

// listOf builds a state list of objects from a slice of tagged structs.
func listOf(ctx context.Context, attrTypes map[string]attr.Type, values any, diags *diag.Diagnostics) types.List {
	list, d := types.ListValueFrom(ctx, types.ObjectType{AttrTypes: attrTypes}, values)
	diags.Append(d...)
	return list
}

// known reports whether an attribute value carries a value to act on.
func known(value attr.Value) bool { return !value.IsNull() && !value.IsUnknown() }

// nullOf is the null value of an attribute type.
func nullOf(t attr.Type) attr.Value {
	ctx := context.Background()
	value, err := t.ValueFromTerraform(ctx, tftypes.NewValue(t.TerraformType(ctx), nil))
	if err != nil {
		panic(err)
	}
	return value
}
