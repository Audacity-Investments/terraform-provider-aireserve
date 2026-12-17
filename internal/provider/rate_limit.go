package provider

import (
	"context"

	"github.com/hashicorp/terraform-plugin-framework-validators/int64validator"
	"github.com/hashicorp/terraform-plugin-framework/attr"
	"github.com/hashicorp/terraform-plugin-framework/diag"
	"github.com/hashicorp/terraform-plugin-framework/resource/schema"
	"github.com/hashicorp/terraform-plugin-framework/schema/validator"
	"github.com/hashicorp/terraform-plugin-framework/types"
	"github.com/hashicorp/terraform-plugin-framework/types/basetypes"

	dsschema "github.com/hashicorp/terraform-plugin-framework/datasource/schema"
)

// Rate limits (AIR-1879) are the same four windows wherever they hang: an
// API key's own (`set_api_key_rate_limit`), a team's (on its budget row,
// `set_team_cap`) and a member's (`set_user_spend_cap`). The server names
// them requestsPerMinute, requestsPerDay, tokensPerMinute and tokensPerDay,
// each a whole number from 0 (refuse everything) to 1,000,000,000, or null
// for no limit of that kind. The provider declares them as one `rate_limit`
// object so a configuration reads the same on every resource.

// rateLimitFields are the four windows, in the server's field names and the
// configuration's, in the order the documentation lists them.
var rateLimitFields = []struct{ param, attr string }{
	{"requestsPerMinute", "requests_per_minute"},
	{"requestsPerDay", "requests_per_day"},
	{"tokensPerMinute", "tokens_per_minute"},
	{"tokensPerDay", "tokens_per_day"},
}

const rateLimitMax = 1_000_000_000

// rateLimitRead is the four limits as every read answers them; embedded in
// the key, team and spend-cap payloads. Absent on an older server, which
// reads as no limits.
type rateLimitRead struct {
	RequestsPerMinute *int64 `json:"requestsPerMinute"`
	RequestsPerDay    *int64 `json:"requestsPerDay"`
	TokensPerMinute   *int64 `json:"tokensPerMinute"`
	TokensPerDay      *int64 `json:"tokensPerDay"`
}

func (r rateLimitRead) any() bool {
	return r.RequestsPerMinute != nil || r.RequestsPerDay != nil || r.TokensPerMinute != nil || r.TokensPerDay != nil
}

type rateLimitModel struct {
	RequestsPerMinute types.Int64 `tfsdk:"requests_per_minute"`
	RequestsPerDay    types.Int64 `tfsdk:"requests_per_day"`
	TokensPerMinute   types.Int64 `tfsdk:"tokens_per_minute"`
	TokensPerDay      types.Int64 `tfsdk:"tokens_per_day"`
}

var rateLimitTypes = map[string]attr.Type{
	"requests_per_minute": types.Int64Type,
	"requests_per_day":    types.Int64Type,
	"tokens_per_minute":   types.Int64Type,
	"tokens_per_day":      types.Int64Type,
}

var rateLimitObjectType = types.ObjectType{AttrTypes: rateLimitTypes}

const rateLimitDescription = "Requests and tokens per calendar minute and per UTC day, each a whole number or left " +
	"out for no limit of that kind (`0` refuses every request). A request past a window is refused with " +
	"`429 RATE_LIMIT_EXCEEDED` and a `Retry-After` to the window's end. Token windows are checked against what " +
	"the window already holds and counted after the response, so one request may overshoot them. Declare at " +
	"least one of the four; leave the block out for no limits of its own."

// rateLimitAttribute is the `rate_limit` argument of a resource: an optional
// object with the four optional windows, at least one of them declared.
func rateLimitAttribute(owner string) schema.SingleNestedAttribute {
	window := func(description string) schema.Int64Attribute {
		return schema.Int64Attribute{
			MarkdownDescription: description,
			Optional:            true,
			Validators:          []validator.Int64{int64validator.Between(0, rateLimitMax)},
		}
	}
	return schema.SingleNestedAttribute{
		MarkdownDescription: owner + " " + rateLimitDescription,
		Optional:            true,
		Validators:          []validator.Object{atLeastOneWindow{}},
		Attributes: map[string]schema.Attribute{
			"requests_per_minute": window("Requests per calendar minute."),
			"requests_per_day":    window("Requests per UTC day."),
			"tokens_per_minute":   window("Tokens (prompt and completion) per calendar minute."),
			"tokens_per_day":      window("Tokens per UTC day."),
		},
	}
}

// atLeastOneWindow refuses an empty `rate_limit` block, which would declare
// nothing and read back as null.
type atLeastOneWindow struct{}

func (atLeastOneWindow) Description(context.Context) string {
	return "at least one of the four windows is declared"
}

func (v atLeastOneWindow) MarkdownDescription(ctx context.Context) string { return v.Description(ctx) }

func (atLeastOneWindow) ValidateObject(ctx context.Context, req validator.ObjectRequest, resp *validator.ObjectResponse) {
	if !known(req.ConfigValue) {
		return
	}
	for _, value := range req.ConfigValue.Attributes() {
		if !value.IsNull() {
			return
		}
	}
	resp.Diagnostics.AddAttributeError(req.Path, "Empty rate limit",
		"Declare at least one of requests_per_minute, requests_per_day, tokens_per_minute or tokens_per_day, "+
			"or leave rate_limit out for no limits of its own.")
}

// rateLimitReadOnly is the same object on a data source, read back.
func rateLimitReadOnly(description string) dsschema.SingleNestedAttribute {
	return dsschema.SingleNestedAttribute{
		MarkdownDescription: description + " Null when none of the four is set.",
		Computed:            true,
		Attributes: map[string]dsschema.Attribute{
			"requests_per_minute": dsschema.Int64Attribute{Computed: true},
			"requests_per_day":    dsschema.Int64Attribute{Computed: true},
			"tokens_per_minute":   dsschema.Int64Attribute{Computed: true},
			"tokens_per_day":      dsschema.Int64Attribute{Computed: true},
		},
	}
}

// rateLimitValues unpacks a known `rate_limit` object; a null or unknown
// object reads as four nulls.
func rateLimitValues(ctx context.Context, object types.Object, diags *diag.Diagnostics) rateLimitModel {
	var model rateLimitModel
	if !known(object) {
		return rateLimitModel{
			RequestsPerMinute: types.Int64Null(), RequestsPerDay: types.Int64Null(),
			TokensPerMinute: types.Int64Null(), TokensPerDay: types.Int64Null(),
		}
	}
	diags.Append(object.As(ctx, &model, basetypes.ObjectAsOptions{})...)
	return model
}

func (m rateLimitModel) field(attrName string) types.Int64 {
	switch attrName {
	case "requests_per_minute":
		return m.RequestsPerMinute
	case "requests_per_day":
		return m.RequestsPerDay
	case "tokens_per_minute":
		return m.TokensPerMinute
	default:
		return m.TokensPerDay
	}
}

// rateLimitInput puts all four windows on a set input, each the declared
// number or JSON null, for the ops whose null clears a stored limit: the
// declaration is then exactly what is stored.
func rateLimitInput(ctx context.Context, input map[string]any, object types.Object, diags *diag.Diagnostics) {
	values := rateLimitValues(ctx, object, diags)
	for _, f := range rateLimitFields {
		nullableInt64(input, f.param, values.field(f.attr))
	}
}

// rateLimitOf maps the stored windows onto state: null when the server holds
// none and the configuration declares none, so an undeclared `rate_limit`
// plans nothing; otherwise the object, with the windows not set left null.
func rateLimitOf(ctx context.Context, prior types.Object, read rateLimitRead, diags *diag.Diagnostics) types.Object {
	if !read.any() && !known(prior) {
		return types.ObjectNull(rateLimitTypes)
	}
	return rateLimitObject(ctx, read, diags)
}

// rateLimitObject is the four windows as a state object, nulls and all.
func rateLimitObject(ctx context.Context, read rateLimitRead, diags *diag.Diagnostics) types.Object {
	return objectOf(ctx, rateLimitTypes, rateLimitModel{
		RequestsPerMinute: int64OrNull(read.RequestsPerMinute),
		RequestsPerDay:    int64OrNull(read.RequestsPerDay),
		TokensPerMinute:   int64OrNull(read.TokensPerMinute),
		TokensPerDay:      int64OrNull(read.TokensPerDay),
	}, diags)
}

// rateLimitObjectOrNull is rateLimitObject for a data source: null when
// nothing is set.
func rateLimitObjectOrNull(ctx context.Context, read rateLimitRead, diags *diag.Diagnostics) types.Object {
	if !read.any() {
		return types.ObjectNull(rateLimitTypes)
	}
	return rateLimitObject(ctx, read, diags)
}
