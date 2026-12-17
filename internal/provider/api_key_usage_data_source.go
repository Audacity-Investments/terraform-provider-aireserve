package provider

import (
	"context"
	"time"

	"github.com/hashicorp/terraform-plugin-framework/datasource"
	"github.com/hashicorp/terraform-plugin-framework/datasource/schema"
	"github.com/hashicorp/terraform-plugin-framework/diag"
	"github.com/hashicorp/terraform-plugin-framework/path"
	"github.com/hashicorp/terraform-plugin-framework/types"

	"github.com/Audacity-Investments/terraform-provider-aireserve/internal/admin"
)

type keyUsage struct {
	KeyID       string   `json:"keyId" tfsdk:"key_id"`
	Name        *string  `json:"name" tfsdk:"name"`
	Requests    int64    `json:"requests" tfsdk:"requests"`
	TotalTokens *int64   `json:"totalTokens" tfsdk:"total_tokens"`
	CostUSD     *float64 `json:"costUsd" tfsdk:"cost_usd"`
}

type apiKeyUsageModel struct {
	ID         types.String `tfsdk:"id"`
	StartDate  types.String `tfsdk:"start_date"`
	EndDate    types.String `tfsdk:"end_date"`
	Keys       []keyUsage   `tfsdk:"keys"`
	TotalCount types.Int64  `tfsdk:"total_count"`
	Truncated  types.Bool   `tfsdk:"truncated"`
}

func newAPIKeyUsageDataSource() datasource.DataSource {
	return &lookupDataSource[apiKeyUsageModel]{
		suffix: "api_key_usage",
		description: "Per-key usage totals (`get_client_api_key_usage`). The API returns up to 25 keys by " +
			"descending cost, without pagination or a key filter. When `truncated` is true, an absent key may still have usage.",
		attributes: map[string]schema.Attribute{
			"id":         cString("Always `organization`."),
			"start_date": schema.StringAttribute{Optional: true, MarkdownDescription: "Inclusive start date (`YYYY-MM-DD`)."},
			"end_date":   schema.StringAttribute{Optional: true, MarkdownDescription: "Inclusive end date (`YYYY-MM-DD`)."},
			"keys": cRows("Per-key totals for this date range.", map[string]schema.Attribute{
				"key_id": cString("API key ID."), "name": cString("Key name, if available."), "requests": cInt("Request count."),
				"total_tokens": cInt("Tokens, if reported."), "cost_usd": cFloat("Cost in USD rounded to cents, if reported."),
			}),
			"total_count": cInt("Number of keys before truncation."),
			"truncated":   cBool("Whether there are additional keys."),
		},
		read: readKeyUsage,
	}
}

func readKeyUsage(ctx context.Context, client *admin.Client, m *apiKeyUsageModel, diags *diag.Diagnostics) {
	for name, date := range map[string]types.String{"start_date": m.StartDate, "end_date": m.EndDate} {
		if known(date) {
			if _, err := time.Parse(time.DateOnly, date.ValueString()); err != nil {
				diags.AddAttributeError(path.Root(name), "Invalid usage date", "Enter a date as YYYY-MM-DD.")
			}
		}
	}
	if known(m.StartDate) && known(m.EndDate) && m.EndDate.ValueString() < m.StartDate.ValueString() {
		diags.AddAttributeError(path.Root("end_date"), "Invalid usage range", "The end date cannot precede the start date.")
	}
	if diags.HasError() {
		return
	}
	input := map[string]any{}
	optionalString(input, "startDate", m.StartDate)
	optionalString(input, "endDate", m.EndDate)
	var read struct {
		Keys       []keyUsage `json:"keys"`
		TotalCount int64      `json:"totalCount"`
		Truncated  bool       `json:"truncated"`
	}
	if _, ok := call(ctx, client, "get_client_api_key_usage", input, &read, diags); !ok {
		return
	}
	m.ID = types.StringValue(organizationID)
	m.Keys = read.Keys
	m.TotalCount = types.Int64Value(read.TotalCount)
	m.Truncated = types.BoolValue(read.Truncated)
}
