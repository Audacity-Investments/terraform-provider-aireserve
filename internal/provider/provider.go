// Package provider is the aireserve Terraform provider: one management token,
// four resources and three data sources over the admin API's operations.
package provider

import (
	"context"
	"os"

	"github.com/hashicorp/terraform-plugin-framework/datasource"
	"github.com/hashicorp/terraform-plugin-framework/provider"
	"github.com/hashicorp/terraform-plugin-framework/provider/schema"
	"github.com/hashicorp/terraform-plugin-framework/resource"
	"github.com/hashicorp/terraform-plugin-framework/types"
	"github.com/hashicorp/terraform-plugin-log/tflog"

	"github.com/Audacity-Investments/terraform-provider-aireserve/internal/admin"
)

// New returns the provider factory providerserver.Serve and the tests use.
func New(version string) func() provider.Provider {
	return func() provider.Provider {
		return &aireserveProvider{version: version}
	}
}

type aireserveProvider struct {
	version string
}

type providerModel struct {
	ManagementToken types.String `tfsdk:"management_token"`
	BaseURL         types.String `tfsdk:"base_url"`
}

var _ provider.Provider = (*aireserveProvider)(nil)

func (p *aireserveProvider) Metadata(_ context.Context, _ provider.MetadataRequest, resp *provider.MetadataResponse) {
	resp.TypeName = "aireserve"
	resp.Version = p.version
}

func (p *aireserveProvider) Schema(_ context.Context, _ provider.SchemaRequest, resp *provider.SchemaResponse) {
	resp.Schema = schema.Schema{
		MarkdownDescription: "Manages an AI Reserve organization's teams, budgets, API keys and trace export " +
			"destinations through the [admin API](https://docs.aireserve.com/capabilities/admin-api). " +
			"Every resource is one or more admin operations run as the management token's owner, so what the " +
			"provider does an enterprise admin could do by hand, and every change lands in the organization's " +
			"activity log.",
		Attributes: map[string]schema.Attribute{
			"management_token": schema.StringAttribute{
				MarkdownDescription: "A management token (`aireserve_mcp_…`) with the Read and Manage permissions, " +
					"from the portal Keys page or `aireserve login`. Falls back to `" + admin.TokenEnv + "`.",
				Optional:  true,
				Sensitive: true,
			},
			"base_url": schema.StringAttribute{
				MarkdownDescription: "The gateway address. Defaults to `" + admin.DefaultBaseURL + "`, or `" +
					admin.BaseURLEnv + "` when set.",
				Optional: true,
			},
		},
	}
}

func (p *aireserveProvider) Configure(ctx context.Context, req provider.ConfigureRequest, resp *provider.ConfigureResponse) {
	var cfg providerModel
	resp.Diagnostics.Append(req.Config.Get(ctx, &cfg)...)
	if resp.Diagnostics.HasError() {
		return
	}

	token := cfg.ManagementToken.ValueString()
	if token == "" {
		token = os.Getenv(admin.TokenEnv)
	}
	if token == "" {
		resp.Diagnostics.AddAttributeError(
			pathRoot("management_token"),
			"Missing management token",
			"Set `management_token` in the provider block or export "+admin.TokenEnv+". "+
				"Mint one on the portal Keys page under Management Keys, or run `aireserve login`.",
		)
		return
	}

	baseURL := cfg.BaseURL.ValueString()
	if baseURL == "" {
		baseURL = os.Getenv(admin.BaseURLEnv)
	}
	if baseURL == "" {
		baseURL = admin.DefaultBaseURL
	}

	client := admin.New(baseURL, token)
	// The admin API describes every high-stakes change before it runs; the
	// provider confirms it at once and leaves the consent line in the log.
	client.OnConfirm = func(ctx context.Context, op, summary, note string) {
		tflog.Info(ctx, "confirming high-stakes operation", map[string]any{"op": op, "summary": summary, "note": note})
	}
	resp.ResourceData = client
	resp.DataSourceData = client
}

func (p *aireserveProvider) Resources(_ context.Context) []func() resource.Resource {
	return []func() resource.Resource{
		newTeamResource,
		newTeamBudgetResource,
		newAPIKeyResource,
		newTraceExportDestinationResource,
	}
}

func (p *aireserveProvider) DataSources(_ context.Context) []func() datasource.DataSource {
	return []func() datasource.DataSource{
		newTeamDataSource,
		newAPIKeyDataSource,
		newTraceExportDestinationDataSource,
	}
}
