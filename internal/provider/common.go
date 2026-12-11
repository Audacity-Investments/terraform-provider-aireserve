package provider

import (
	"context"
	"fmt"

	"github.com/hashicorp/terraform-plugin-framework/diag"
	"github.com/hashicorp/terraform-plugin-framework/path"
	"github.com/hashicorp/terraform-plugin-framework/types"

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

// call runs one operation and turns a failure into a diagnostic on the
// resource, with the server's own words. The not-found case is the caller's
// to handle first (admin.IsNotFound), since a Read answers it by forgetting.
func call(ctx context.Context, client *admin.Client, op string, input any, out any, diags *diag.Diagnostics) (*admin.Outcome, bool) {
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
