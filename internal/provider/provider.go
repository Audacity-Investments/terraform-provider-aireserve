// Package provider implements the AI Reserve Terraform resources and data
// sources over the admin API.
package provider

import (
	"context"
	"errors"
	"net/url"
	"os"
	"time"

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
	ManagementToken    types.String `tfsdk:"management_token"`
	BaseURL            types.String `tfsdk:"base_url"`
	FederationPolicyID types.String `tfsdk:"federation_policy_id"`
	OIDCToken          types.String `tfsdk:"oidc_token"`
	OIDCTokenFile      types.String `tfsdk:"oidc_token_file"`
}

var _ provider.Provider = (*aireserveProvider)(nil)

func (p *aireserveProvider) Metadata(_ context.Context, _ provider.MetadataRequest, resp *provider.MetadataResponse) {
	resp.TypeName = "aireserve"
	resp.Version = p.version
}

func (p *aireserveProvider) Schema(_ context.Context, _ provider.SchemaRequest, resp *provider.SchemaResponse) {
	resp.Schema = schema.Schema{
		MarkdownDescription: "Manages an AI Reserve organization's teams, budgets, spend caps, members, API keys, " +
			"provider credentials, model governance and jurisdiction policies, data rules, guardrails, chat history, branding, " +
			"organization settings, routing, OIDC federation policies, SCIM mappings and trace export destinations " +
			"through the [admin API](https://docs.aireserve.com/capabilities/admin-api). " +
			"Every resource is one or more admin operations run as the management token's owner, so what the " +
			"provider does an enterprise admin could do by hand, and every change lands in the organization's " +
			"activity log.",
		Attributes: map[string]schema.Attribute{
			"management_token": schema.StringAttribute{
				MarkdownDescription: "A management token (`aireserve_mcp_…`) with the Read and Manage permissions, " +
					"from the portal Keys page or `aireserve login`. Falls back to `" + admin.TokenEnv + "`. " +
					"Exclusive with `federation_policy_id`: a pipeline that has its platform's OIDC token needs no " +
					"stored token at all.",
				Optional:  true,
				Sensitive: true,
			},
			"base_url": schema.StringAttribute{
				MarkdownDescription: "The gateway address. Defaults to `" + admin.DefaultBaseURL + "`, or `" +
					admin.BaseURLEnv + "` when set.",
				Optional: true,
			},
			"federation_policy_id": schema.StringAttribute{
				MarkdownDescription: "Workload identity: the id of a federation policy an admin created on the portal Keys " +
					"page (or with `create_federation_policy`) naming the repository or branch that may ask. With " +
					"`oidc_token` or `oidc_token_file` the provider exchanges the pipeline's OIDC token for a management " +
					"token that lives for the policy's lifetime, renews it before it runs out, and stores nothing. Falls " +
					"back to `" + admin.FederationPolicyEnv + "`. Exclusive with `management_token`.",
				Optional: true,
			},
			"oidc_token": schema.StringAttribute{
				MarkdownDescription: "The OIDC token the platform issued to the job, as it issued it (GitHub Actions: the " +
					"`id-token: write` request with audience `https://api.aireserve.com`). Falls back to `" + admin.OIDCTokenEnv + "`.",
				Optional:  true,
				Sensitive: true,
			},
			"oidc_token_file": schema.StringAttribute{
				MarkdownDescription: "A file holding the OIDC token, for platforms that write it to disk (GitLab's " +
					"`id_tokens`, a Kubernetes projected token). Read again on every exchange, so a file the platform " +
					"refreshes keeps a long apply alive. Used when `oidc_token` is unset. Falls back to `" + admin.OIDCTokenFileEnv + "`.",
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

	// A value that is only known after apply (a resource attribute, a module
	// output) cannot configure the client: refuse it with the fix, rather
	// than reading it as empty and failing later with a confusing message.
	for _, arg := range []struct {
		name  string
		title string
		value types.String
		env   string
	}{
		{"management_token", "management token", cfg.ManagementToken, admin.TokenEnv},
		{"base_url", "base URL", cfg.BaseURL, admin.BaseURLEnv},
		{"federation_policy_id", "federation policy id", cfg.FederationPolicyID, admin.FederationPolicyEnv},
		{"oidc_token", "OIDC token", cfg.OIDCToken, admin.OIDCTokenEnv},
		{"oidc_token_file", "OIDC token file", cfg.OIDCTokenFile, admin.OIDCTokenFileEnv},
	} {
		if arg.value.IsUnknown() {
			resp.Diagnostics.AddAttributeError(
				pathRoot(arg.name),
				"Unknown "+arg.title,
				"`"+arg.name+"` is not known at plan time. Give it a value that is known before apply "+
					"(a variable, a literal) or leave it out and export "+arg.env+".",
			)
		}
	}
	if resp.Diagnostics.HasError() {
		return
	}

	orEnv := func(value types.String, env string) string {
		if v := value.ValueString(); v != "" {
			return v
		}
		return os.Getenv(env)
	}
	token := orEnv(cfg.ManagementToken, admin.TokenEnv)
	federation := admin.Federation{
		PolicyID:  orEnv(cfg.FederationPolicyID, admin.FederationPolicyEnv),
		Token:     orEnv(cfg.OIDCToken, admin.OIDCTokenEnv),
		TokenFile: orEnv(cfg.OIDCTokenFile, admin.OIDCTokenFileEnv),
	}
	hasOIDC := federation.Token != "" || federation.TokenFile != ""

	switch {
	case token != "" && (federation.PolicyID != "" || hasOIDC):
		resp.Diagnostics.AddError(
			"Two credentials configured",
			"Both a management token and workload identity (`federation_policy_id` / `oidc_token` / `oidc_token_file`, "+
				"or their environment variables) are set. Use one: unset "+admin.TokenEnv+" to exchange the OIDC token, "+
				"or drop the federation arguments to use the stored token.",
		)
		return
	case federation.PolicyID != "" && !hasOIDC:
		resp.Diagnostics.AddAttributeError(
			pathRoot("federation_policy_id"),
			"Missing OIDC token",
			"`federation_policy_id` names the policy but nothing supplies the token to exchange. Set `oidc_token` "+
				"(or "+admin.OIDCTokenEnv+") to the token the platform issued, or `oidc_token_file` (or "+
				admin.OIDCTokenFileEnv+") to the file it wrote it to.",
		)
		return
	case federation.PolicyID == "" && hasOIDC:
		resp.Diagnostics.AddAttributeError(
			pathRoot("federation_policy_id"),
			"Missing federation policy",
			"An OIDC token is supplied but no policy says what it may become. Set `federation_policy_id` (or "+
				admin.FederationPolicyEnv+") to the policy an admin created on the portal Keys page.",
		)
		return
	case token == "" && federation.PolicyID == "":
		resp.Diagnostics.AddAttributeError(
			pathRoot("management_token"),
			"Missing management token",
			"Set `management_token` in the provider block or export "+admin.TokenEnv+". "+
				"Mint one on the portal Keys page under Management Keys, or run `aireserve login`. A CI pipeline "+
				"can instead set `federation_policy_id` with `oidc_token` or `oidc_token_file` and store nothing.",
		)
		return
	}

	baseURL := orEnv(cfg.BaseURL, admin.BaseURLEnv)
	if baseURL == "" {
		baseURL = admin.DefaultBaseURL
	}

	var client *admin.Client
	if federation.PolicyID != "" {
		client = admin.NewFederated(baseURL, federation)
		// Exchange now, so a wrong policy, audience or subject fails the plan
		// here with the server's reason, not on the first resource read.
		expiresAt, err := client.Exchange(ctx)
		if err != nil {
			resp.Diagnostics.AddError("Workload identity exchange failed", exchangeAdvice(err))
			return
		}
		tflog.Info(ctx, "exchanged the pipeline's OIDC token for a management token", map[string]any{
			"policy": federation.PolicyID, "expiresAt": expiresAt.UTC().Format(time.RFC3339),
		})
	} else {
		client = admin.New(baseURL, token)
	}
	// The admin API describes every high-stakes change before it runs; the
	// provider confirms it at once and leaves the consent line in the log.
	client.OnConfirm = func(ctx context.Context, op, summary, note string) {
		tflog.Info(ctx, "confirming high-stakes operation", map[string]any{"op": op, "summary": summary, "note": note})
	}
	resp.ResourceData = client
	resp.DataSourceData = client
}

func (p *aireserveProvider) Resources(_ context.Context) []func() resource.Resource {
	resources := []func() resource.Resource{
		newTeamResource,
		newTeamBudgetResource,
		newCredentialWorkspaceResource,
		newCredentialWorkspaceGrantResource,
		newAPIKeyResource,
		newFederationPolicyResource,
		newTraceExportDestinationResource,
		newUserSpendCapResource,
		newCustomerBudgetResource,
		newOrganizationSpendCapResource,
		newUnassignedPoolCapResource,
		newProviderKeyResource,
		newCloudAccountResource,
		newOrganizationBrandingResource,
		newRoutingResource,
		newOrganizationSettingsResource,
		newModelGovernanceResource,
		newModelJurisdictionResource,
		newOrganizationGuardrailsResource,
		newMemberResource,
		newScimGroupMappingResource,
		newScimOrgRoleMappingResource,
		newScimRoleMappingEnabledResource,
	}
	resources = append(resources, newModelPolicyResources()...)
	resources = append(resources, newDataRulesResources()...)
	resources = append(resources, newGuardrailsResources()...)
	resources = append(resources, newChatHistoryResources()...)
	return resources
}

func (p *aireserveProvider) DataSources(_ context.Context) []func() datasource.DataSource {
	sources := []func() datasource.DataSource{
		newTeamDataSource,
		newTeamMembersDataSource,
		newMemberDataSource,
		newGuardrailsDataSource,
		newCredentialWorkspaceDataSource,
		newCredentialWorkspacesDataSource,
		newAPIKeyDataSource,
		newAPIKeysDataSource,
		newAPIKeyUsageDataSource,
		newProviderKeyDataSource,
		newCloudAccountDataSource,
		newTraceExportDestinationDataSource,
		newScimGroupsDataSource,
		newScimGroupMappingDataSource,
		newModelsDataSource,
		newModelDataSource,
	}
	return append(sources, newListDataSources()...)
}

// exchangeAdvice turns a failed exchange into the sentence that names the
// fix: the server's own words first, then what each refusal usually means.
func exchangeAdvice(err error) string {
	msg := err.Error()
	var endpoint *admin.ExchangeError
	var transport *url.Error
	switch {
	case errors.Is(err, context.Canceled):
		return msg
	case errors.As(err, &transport):
		return msg + ". Check `base_url` and connectivity to the token endpoint."
	case !errors.As(err, &endpoint):
		return msg // For example, a token file was missing or empty.
	case endpoint.HTTPStatus >= 500 && endpoint.HTTPStatus < 600:
		return msg + ". The token endpoint reported a server error; try again."
	case !admin.IsExchangeRefusal(err):
		return msg
	}
	switch endpoint.Code {
	case "invalid_grant":
		return msg + ". The policy, the token's issuer or audience, or its subject did not match: compare the " +
			"policy on the portal Keys page with the token the platform issued (audience `https://api.aireserve.com`, " +
			"subject such as `repo:acme/infra:ref:refs/heads/main`), and check the policy's admin is still an " +
			"enterprise admin."
	case "slow_down":
		return msg + ". This policy exchanged too often in the last minute; a pipeline normally exchanges once per run."
	}
	return msg
}
