package provider

import (
	"context"
	"encoding/json"
	"strings"

	"github.com/hashicorp/terraform-plugin-framework/attr"
	"github.com/hashicorp/terraform-plugin-framework/datasource"
	"github.com/hashicorp/terraform-plugin-framework/datasource/schema"
	"github.com/hashicorp/terraform-plugin-framework/diag"
	"github.com/hashicorp/terraform-plugin-framework/types"

	"github.com/Audacity-Investments/terraform-provider-aireserve/internal/admin"
)

// listDataSource is one read-only projection of a list or summary operation:
// the schema it exposes and the read that fills a model for the state.
type listDataSource struct {
	suffix      string
	description string
	attributes  map[string]schema.Attribute
	read        func(ctx context.Context, client *admin.Client, diags *diag.Diagnostics) any
	client      *admin.Client
}

var (
	_ datasource.DataSource              = (*listDataSource)(nil)
	_ datasource.DataSourceWithConfigure = (*listDataSource)(nil)
)

func (d *listDataSource) Metadata(_ context.Context, req datasource.MetadataRequest, resp *datasource.MetadataResponse) {
	resp.TypeName = req.ProviderTypeName + "_" + d.suffix
}

func (d *listDataSource) Schema(_ context.Context, _ datasource.SchemaRequest, resp *datasource.SchemaResponse) {
	attributes := map[string]schema.Attribute{
		"id": schema.StringAttribute{MarkdownDescription: "Always `" + organizationID + "`.", Computed: true},
	}
	for name, attribute := range d.attributes {
		attributes[name] = attribute
	}
	resp.Schema = schema.Schema{MarkdownDescription: d.description, Attributes: attributes}
}

func (d *listDataSource) Configure(_ context.Context, req datasource.ConfigureRequest, resp *datasource.ConfigureResponse) {
	d.client = clientFrom(req.ProviderData, &resp.Diagnostics)
}

func (d *listDataSource) Read(ctx context.Context, _ datasource.ReadRequest, resp *datasource.ReadResponse) {
	model := d.read(ctx, d.client, &resp.Diagnostics)
	if resp.Diagnostics.HasError() {
		return
	}
	resp.Diagnostics.Append(resp.State.Set(ctx, model)...)
}

func newListDataSources() []func() datasource.DataSource {
	defs := []*listDataSource{
		teamsDataSource, orgUsersDataSource,
		traceExportDestinationsDataSource, walletDataSource, customerBudgetsDataSource, userSpendCapsDataSource,
		dataRulesDataSource, guardrailRulesDataSource, chatHistoryRulesDataSource, routingDataSource, organizationBrandingDataSource,
		organizationSettingsDataSource, modelGovernanceDataSource, modelJurisdictionDataSource, providersDataSource, federationPoliciesDataSource,
		scimDirectoryDataSource, scimGroupMappingsDataSource, scimOrgRoleMappingsDataSource, scimSyncIssuesDataSource,
	}
	// Credential lists read a workspace selector from configuration.
	out := []func() datasource.DataSource{newProviderKeysDataSource, newCloudAccountsDataSource}
	for _, def := range defs {
		def := def
		out = append(out, func() datasource.DataSource {
			return &listDataSource{suffix: def.suffix, description: def.description, attributes: def.attributes, read: def.read}
		})
	}
	return out
}

// computed shorthands for the list schemas.
func cString(description string) schema.StringAttribute {
	return schema.StringAttribute{MarkdownDescription: description, Computed: true}
}
func cBool(description string) schema.BoolAttribute {
	return schema.BoolAttribute{MarkdownDescription: description, Computed: true}
}
func cInt(description string) schema.Int64Attribute {
	return schema.Int64Attribute{MarkdownDescription: description, Computed: true}
}
func cFloat(description string) schema.Float64Attribute {
	return schema.Float64Attribute{MarkdownDescription: description, Computed: true}
}
func cStrings(description string) schema.ListAttribute {
	return schema.ListAttribute{MarkdownDescription: description, ElementType: types.StringType, Computed: true}
}
func cRows(description string, attributes map[string]schema.Attribute) schema.ListNestedAttribute {
	return schema.ListNestedAttribute{
		MarkdownDescription: description,
		Computed:            true,
		NestedObject:        schema.NestedAttributeObject{Attributes: attributes},
	}
}

var federationPoliciesDataSource = &listDataSource{
	suffix:      "federation_policies",
	description: "The organization's OIDC workload identity policies (`list_federation_policies`). The API returns at most 25; check `truncated`.",
	attributes: map[string]schema.Attribute{
		"policies": cRows("Policies in server order.", map[string]schema.Attribute{
			"id": cString("Policy ID."), "name": cString(""), "issuer": cString(""), "audience": cString(""),
			"subject_pattern": cString(""), "scopes": schema.SetAttribute{ElementType: types.StringType, Computed: true},
			"max_token_minutes": cInt(""), "created_by_email": cString(""), "created_at": cString(""), "last_used_at": cString(""),
		}),
		"total_count": cInt("Number of policies in the organization."),
		"truncated":   cBool("More policies exist than are returned."),
	},
	read: func(ctx context.Context, client *admin.Client, diags *diag.Diagnostics) any {
		var read struct {
			Items      []federationPolicy `json:"items"`
			TotalCount int64              `json:"totalCount"`
			Truncated  bool               `json:"truncated"`
		}
		if _, ok := call(ctx, client, "list_federation_policies", map[string]any{}, &read, diags); !ok {
			return nil
		}
		rows := make([]federationPolicyModel, len(read.Items))
		for i, policy := range read.Items {
			rows[i].set(policy)
		}
		return struct {
			ID         string                  `tfsdk:"id"`
			Policies   []federationPolicyModel `tfsdk:"policies"`
			TotalCount int64                   `tfsdk:"total_count"`
			Truncated  bool                    `tfsdk:"truncated"`
		}{organizationID, rows, read.TotalCount, read.Truncated}
	},
}

// --- teams ------------------------------------------------------------------

type teamsRow struct {
	TeamID            types.String  `tfsdk:"team_id"`
	Name              types.String  `tfsdk:"name"`
	Depth             types.Int64   `tfsdk:"depth"`
	MemberCount       types.Int64   `tfsdk:"member_count"`
	AllocationUsd     types.Float64 `tfsdk:"allocation_usd"`
	SpendUsd          types.Float64 `tfsdk:"spend_usd"`
	OwnUsd            types.Float64 `tfsdk:"own_usd"`
	TeamKeysBudgetUsd types.Float64 `tfsdk:"team_keys_budget_usd"`
	MemberBudgetsUsd  types.Float64 `tfsdk:"member_budgets_usd"`
	OwnSpendUsd       types.Float64 `tfsdk:"own_spend_usd"`
	TeamKeySpendUsd   types.Float64 `tfsdk:"team_key_spend_usd"`
}

var teamsRowTypes = map[string]attr.Type{
	"team_id": types.StringType, "name": types.StringType, "depth": types.Int64Type, "member_count": types.Int64Type,
	"allocation_usd": types.Float64Type, "spend_usd": types.Float64Type, "own_usd": types.Float64Type,
	"team_keys_budget_usd": types.Float64Type, "member_budgets_usd": types.Float64Type,
	"own_spend_usd": types.Float64Type, "team_key_spend_usd": types.Float64Type,
}

type teamsModel struct {
	ID                 types.String  `tfsdk:"id"`
	ClientCapUsd       types.Float64 `tfsdk:"client_cap_usd"`
	ClientSpendUsd     types.Float64 `tfsdk:"client_spend_usd"`
	BudgetPeriod       types.String  `tfsdk:"budget_period"`
	TotalAllocatedUsd  types.Float64 `tfsdk:"total_allocated_usd"`
	UnallocatedPoolUsd types.Float64 `tfsdk:"unallocated_pool_usd"`
	UnassignedCapUsd   types.Float64 `tfsdk:"unassigned_cap_usd"`
	UnassignedSpendUsd types.Float64 `tfsdk:"unassigned_spend_usd"`
	Teams              types.List    `tfsdk:"teams"`
	Truncated          types.Bool    `tfsdk:"truncated"`
	TotalCount         types.Int64   `tfsdk:"total_count"`
}

var teamsDataSource = &listDataSource{
	suffix: "teams",
	description: "The budget allocation table (`get_team_allocations`): the organization cap and spend, the " +
		"Unassigned pool, and every team's allocation and spend, in tree order (`depth` conveys the hierarchy). " +
		"The read returns at most 25 teams; `truncated` says when there are more.",
	attributes: map[string]schema.Attribute{
		"client_cap_usd":       cFloat("The organization-wide cap; null when none."),
		"client_spend_usd":     cFloat("Organization spend this period."),
		"budget_period":        cString("`daily`, `monthly` or `total`."),
		"total_allocated_usd":  cFloat("The sum of top-level team allocations."),
		"unallocated_pool_usd": cFloat("What the cap leaves unallocated; null without a cap."),
		"unassigned_cap_usd":   cFloat("The Unassigned pool's cap; null when none."),
		"unassigned_spend_usd": cFloat("What members without a team have spent this period."),
		"teams": cRows("The teams, in tree order.", map[string]schema.Attribute{
			"team_id": cString(""), "name": cString(""), "depth": cInt("0 for a top-level team."), "member_count": cInt(""),
			"allocation_usd": cFloat("The subtree's total allocation; null when none."), "spend_usd": cFloat("Spend across the subtree."),
			"own_usd": cFloat("The team's own headroom; null when none."), "team_keys_budget_usd": cFloat("What the team's own keys may spend; null when none."),
			"member_budgets_usd": cFloat("The sum of members' personal caps."), "own_spend_usd": cFloat("Spend against the team itself."),
			"team_key_spend_usd": cFloat("The part of own spend from its own keys."),
		}),
		"truncated":   cBool("Whether more teams exist than the read returned."),
		"total_count": cInt("The number of teams when truncated; null otherwise."),
	},
	read: func(ctx context.Context, client *admin.Client, diags *diag.Diagnostics) any {
		read, ok := readAllocations(ctx, client, diags)
		if !ok {
			return nil
		}
		rows := make([]teamsRow, 0, len(read.Teams))
		for _, t := range read.Teams {
			rows = append(rows, teamsRow{
				TeamID: types.StringValue(t.TeamID), Name: types.StringValue(t.Name), Depth: types.Int64Value(t.Depth),
				MemberCount: types.Int64Value(t.MemberCount), AllocationUsd: floatOrNull(t.AllocatedUsd),
				SpendUsd: types.Float64Value(t.SpendUsd), OwnUsd: floatOrNull(t.OwnUsd), TeamKeysBudgetUsd: floatOrNull(t.TeamKeysBudgetUsd),
				MemberBudgetsUsd: types.Float64Value(t.MemberBudgetsUsd), OwnSpendUsd: types.Float64Value(t.OwnSpendUsd),
				TeamKeySpendUsd: types.Float64Value(t.TeamKeySpendUsd),
			})
		}
		return &teamsModel{
			ID: types.StringValue(organizationID), ClientCapUsd: floatOrNull(read.ClientCapUsd),
			ClientSpendUsd: types.Float64Value(read.ClientSpendUsd), BudgetPeriod: types.StringValue(read.BudgetPeriod),
			TotalAllocatedUsd: types.Float64Value(read.TotalAllocatedUsd), UnallocatedPoolUsd: floatOrNull(read.UnallocatedPoolUsd),
			UnassignedCapUsd: floatOrNull(read.UnassignedPool.CapUsd), UnassignedSpendUsd: types.Float64Value(read.UnassignedPool.SpendUsd),
			Teams: listOf(ctx, teamsRowTypes, rows, diags), Truncated: types.BoolValue(read.Truncated), TotalCount: truncatedCount(read.Truncated, read.TotalCount),
		}
	},
}

// truncatedCount is the total a capped read reports only when it was cut.
func truncatedCount(truncated bool, total int64) types.Int64 {
	if !truncated {
		return types.Int64Null()
	}
	return types.Int64Value(total)
}

// --- org users --------------------------------------------------------------

type orgUsersRow struct {
	ID        types.String `tfsdk:"id"`
	Name      types.String `tfsdk:"name"`
	Email     types.String `tfsdk:"email"`
	Role      types.String `tfsdk:"role"`
	IsActive  types.Bool   `tfsdk:"is_active"`
	Deleted   types.Bool   `tfsdk:"deleted"`
	TeamID    types.String `tfsdk:"team_id"`
	TeamName  types.String `tfsdk:"team_name"`
	ManagedBy types.String `tfsdk:"managed_by"`
}

func orgUserAttributes() map[string]schema.Attribute {
	return map[string]schema.Attribute{
		"id": cString(""), "name": cString(""), "email": cString(""), "role": cString("`user`, `viewer` or `enterprise_admin`."),
		"is_active": cBool(""), "deleted": cBool(""),
		"team_id": cString("Home team ID, or null for Unassigned."), "team_name": cString("Home team name, or null for Unassigned."),
		"managed_by": cString("The SCIM identity provider (`okta`, `entra`, `custom`), or null for a portal-managed user."),
	}
}

func userRow(u orgUserRead) orgUsersRow {
	return orgUsersRow{
		ID: types.StringValue(u.ID), Name: stringOrNull(u.Name), Email: types.StringValue(u.Email), Role: types.StringValue(u.Role),
		IsActive: types.BoolValue(u.IsActive), Deleted: types.BoolValue(u.Deleted), TeamID: stringOrNull(u.TeamID),
		TeamName: stringOrNull(u.TeamName), ManagedBy: stringOrNull(u.ManagedBy),
	}
}

// list_org_users returns the home teamId on each row, not as a request filter.
// Walk every page, including those with no matches.
func listOrgUsers(ctx context.Context, client *admin.Client, teamID string, diags *diag.Diagnostics) []orgUsersRow {
	rows := []orgUsersRow{}
	for page := int64(1); ; page++ {
		var read orgUsersRead
		input := map[string]any{"includeDeleted": teamID == "", "page": page}
		if _, ok := call(ctx, client, "list_org_users", input, &read, diags); !ok {
			return nil
		}
		for _, u := range read.Users {
			if teamID != "" && (u.Deleted || u.TeamID == nil || !strings.EqualFold(*u.TeamID, teamID)) {
				continue
			}
			rows = append(rows, userRow(u))
		}
		if !read.Truncated {
			return rows
		}
		if len(read.Users) == 0 || read.Page != page {
			diags.AddError("Incomplete member list", "AI Reserve did not return the requested page of list_org_users.")
			return nil
		}
	}
}

type orgUsersModel struct {
	ID         types.String  `tfsdk:"id"`
	Users      []orgUsersRow `tfsdk:"users"`
	TotalCount types.Int64   `tfsdk:"total_count"`
}

var orgUsersDataSource = &listDataSource{
	suffix: "org_users",
	description: "Every user account of the organization (`list_org_users`, all pages), inactive and " +
		"soft-deleted ones included.",
	attributes: map[string]schema.Attribute{
		"users":       cRows("", orgUserAttributes()),
		"total_count": cInt(""),
	},
	read: func(ctx context.Context, client *admin.Client, diags *diag.Diagnostics) any {
		rows := listOrgUsers(ctx, client, "", diags)
		return &orgUsersModel{ID: types.StringValue(organizationID), Users: rows, TotalCount: types.Int64Value(int64(len(rows)))}
	},
}

// --- provider keys ----------------------------------------------------------

type providerKeysRow struct {
	WorkspaceID  types.String `tfsdk:"workspace_id"`
	Provider     types.String `tfsdk:"provider"`
	ProviderName types.String `tfsdk:"provider_name"`
	KeySuffix    types.String `tfsdk:"key_suffix"`
	UpdatedAt    types.String `tfsdk:"updated_at"`
	providerKeyEligibility
}

func providerKeyAttributes() map[string]schema.Attribute {
	attrs := map[string]schema.Attribute{
		"provider_name": cString("Provider display name."),
		"key_suffix":    cString("Last four characters of the key."),
		"updated_at":    cString("When the key or its policy was last updated."),
		"enabled":       cBool("Whether the credential may be used."),
	}
	for _, name := range providerKeyFilters {
		description := "Null when unrestricted."
		if name == "allowed_team_ids" {
			description = providerKeyTeamFilter + " " + description
		}
		attrs[name] = schema.SetAttribute{Computed: true, ElementType: types.StringType, MarkdownDescription: description}
	}
	return attrs
}

type providerKeysModel struct {
	ID          types.String      `tfsdk:"id"`
	WorkspaceID types.String      `tfsdk:"workspace_id"`
	Keys        []providerKeysRow `tfsdk:"keys"`
}

func providerKeysList() schema.ListNestedAttribute {
	attrs := providerKeyAttributes()
	attrs["provider"] = cString("Provider slug.")
	attrs["workspace_id"] = cString("Credential workspace UUID; null for the default workspace.")
	return cRows("Provider metadata and eligibility.", attrs)
}

func newProviderKeysDataSource() datasource.DataSource {
	return &lookupDataSource[providerKeysModel]{
		suffix:      "provider_keys",
		description: "One workspace's provider credential metadata and eligibility (`list_provider_keys`), never the key.",
		attributes: map[string]schema.Attribute{
			"id":           cString("The selected workspace UUID or `" + organizationID + "` for the default workspace."),
			"workspace_id": credentialWorkspaceSelector(),
			"keys":         providerKeysList(),
		},
		read: func(ctx context.Context, client *admin.Client, m *providerKeysModel, diags *diag.Diagnostics) {
			input := credentialInput(m.WorkspaceID, map[string]any{})
			var read providerKeysRead
			if _, ok := call(ctx, client, "list_provider_keys", input, &read, diags); !ok {
				return
			}
			m.ID = credentialListID(m.WorkspaceID)
			m.Keys = make([]providerKeysRow, 0, len(read.Keys))
			for _, k := range read.Keys {
				if !checkCredentialWorkspace(m.WorkspaceID, k.WorkspaceID, diags) {
					return
				}
				m.Keys = append(m.Keys, providerKeysRow{
					WorkspaceID: stringOrNull(k.WorkspaceID),
					Provider:    types.StringValue(k.Provider), ProviderName: types.StringValue(k.ProviderName),
					KeySuffix: types.StringValue(k.KeySuffix), UpdatedAt: types.StringValue(k.UpdatedAt),
					providerKeyEligibility: k.eligibility(ctx, diags),
				})
			}
		},
	}
}

// --- cloud accounts ---------------------------------------------------------

type cloudAccountsRow struct {
	WorkspaceID  types.String `tfsdk:"workspace_id"`
	Platform     types.String `tfsdk:"platform"`
	PlatformName types.String `tfsdk:"platform_name"`
	AuthKind     types.String `tfsdk:"auth_kind"`
	Host         types.String `tfsdk:"host"`
	ProjectID    types.String `tfsdk:"project_id"`
	Location     types.String `tfsdk:"location"`
	Region       types.String `tfsdk:"region"`
	AccessKeyID  types.String `tfsdk:"access_key_id"`
	SecretSuffix types.String `tfsdk:"secret_suffix"`
	Verified     types.Bool   `tfsdk:"verified"`
	Catalog      types.Bool   `tfsdk:"catalog"`
	UpdatedAt    types.String `tfsdk:"updated_at"`
}

type cloudAccountsModel struct {
	ID          types.String       `tfsdk:"id"`
	WorkspaceID types.String       `tfsdk:"workspace_id"`
	Accounts    []cloudAccountsRow `tfsdk:"accounts"`
}

func cloudAccountAttributes() map[string]schema.Attribute {
	return map[string]schema.Attribute{
		"workspace_id": cString("Credential workspace UUID; null for the default workspace."),
		"platform":     cString("`vertex`, `azure-foundry` or `bedrock`."), "platform_name": cString(""), "auth_kind": cString(""),
		"host": cString("The stored hostname."), "project_id": cString(""), "location": cString(""), "region": cString(""),
		"access_key_id": cString(""), "secret_suffix": cString(""), "verified": cBool(""), "catalog": cBool("Whether the account serves the catalog's models on this cloud."),
		"updated_at": cString(""),
	}
}

func cloudAccountRow(a cloudAccountRead) cloudAccountsRow {
	return cloudAccountsRow{
		WorkspaceID: stringOrNull(a.WorkspaceID),
		Platform:    types.StringValue(a.Platform), PlatformName: types.StringValue(a.PlatformName), AuthKind: types.StringValue(a.AuthKind),
		Host: types.StringValue(a.Host), ProjectID: stringOrNull(a.ProjectID), Location: stringOrNull(a.Location), Region: stringOrNull(a.Region),
		AccessKeyID: stringOrNull(a.AccessKeyID), SecretSuffix: types.StringValue(a.SecretSuffix), Verified: types.BoolValue(a.Verified),
		Catalog: types.BoolValue(a.Catalog), UpdatedAt: types.StringValue(a.UpdatedAt),
	}
}

func newCloudAccountsDataSource() datasource.DataSource {
	return &lookupDataSource[cloudAccountsModel]{
		suffix:      "cloud_accounts",
		description: "One workspace's connected cloud accounts (`list_cloud_accounts`): identifiers and credential suffix, never the credential.",
		attributes: map[string]schema.Attribute{
			"id":           cString("The selected workspace UUID or `" + organizationID + "` for the default workspace."),
			"workspace_id": credentialWorkspaceSelector(),
			"accounts":     cRows("", cloudAccountAttributes()),
		},
		read: func(ctx context.Context, client *admin.Client, m *cloudAccountsModel, diags *diag.Diagnostics) {
			var read cloudAccountsRead
			input := credentialInput(m.WorkspaceID, map[string]any{})
			if _, ok := call(ctx, client, "list_cloud_accounts", input, &read, diags); !ok {
				return
			}
			m.ID = credentialListID(m.WorkspaceID)
			m.Accounts = make([]cloudAccountsRow, 0, len(read.Accounts))
			for _, a := range read.Accounts {
				if !checkCredentialWorkspace(m.WorkspaceID, a.WorkspaceID, diags) {
					return
				}
				m.Accounts = append(m.Accounts, cloudAccountRow(a))
			}
		},
	}
}

// --- trace export destinations ---------------------------------------------

type destinationsRow struct {
	ID           types.String `tfsdk:"id"`
	Kind         types.String `tfsdk:"kind"`
	KindLabel    types.String `tfsdk:"kind_label"`
	Name         types.String `tfsdk:"name"`
	Target       types.String `tfsdk:"target"`
	Enabled      types.Bool   `tfsdk:"enabled"`
	HasSecret    types.Bool   `tfsdk:"has_secret"`
	SecretSuffix types.String `tfsdk:"secret_suffix"`
	CreatedAt    types.String `tfsdk:"created_at"`
	Health       types.String `tfsdk:"health"`
}

var destinationsRowTypes = map[string]attr.Type{
	"id": types.StringType, "kind": types.StringType, "kind_label": types.StringType, "name": types.StringType, "target": types.StringType,
	"enabled": types.BoolType, "has_secret": types.BoolType, "secret_suffix": types.StringType, "created_at": types.StringType, "health": types.StringType,
}

type destinationsModel struct {
	ID           types.String `tfsdk:"id"`
	Destinations types.List   `tfsdk:"destinations"`
	Limit        types.Int64  `tfsdk:"limit"`
}

var traceExportDestinationsDataSource = &listDataSource{
	suffix:      "trace_export_destinations",
	description: "The organization's trace export destinations (`list_trace_export_destinations`) with delivery health.",
	attributes: map[string]schema.Attribute{
		"destinations": cRows("", map[string]schema.Attribute{
			"id": cString(""), "kind": cString("`otlp`, `webhook`, `datadog`, `langfuse`, `s3` or `langsmith`."), "kind_label": cString(""), "name": cString(""),
			"target": cString("Where it points, as a label."), "enabled": cBool(""), "has_secret": cBool(""), "secret_suffix": cString(""),
			"created_at": cString(""), "health": cString("The delivery health as JSON; null when nothing was delivered yet."),
		}),
		"limit": cInt("Destinations allowed per organization."),
	},
	read: func(ctx context.Context, client *admin.Client, diags *diag.Diagnostics) any {
		var read struct {
			Destinations []struct {
				ID           string          `json:"id"`
				Kind         string          `json:"kind"`
				KindLabel    string          `json:"kindLabel"`
				Name         string          `json:"name"`
				Target       string          `json:"target"`
				Enabled      bool            `json:"enabled"`
				HasSecret    bool            `json:"hasSecret"`
				SecretSuffix *string         `json:"secretSuffix"`
				CreatedAt    string          `json:"createdAt"`
				Health       json.RawMessage `json:"health"`
			} `json:"destinations"`
			Limit int64 `json:"limit"`
		}
		if _, ok := call(ctx, client, "list_trace_export_destinations", map[string]any{}, &read, diags); !ok {
			return nil
		}
		rows := make([]destinationsRow, 0, len(read.Destinations))
		for _, d := range read.Destinations {
			health := types.StringNull()
			if len(d.Health) > 0 && string(d.Health) != "null" {
				health = types.StringValue(string(d.Health))
			}
			rows = append(rows, destinationsRow{
				ID: types.StringValue(d.ID), Kind: types.StringValue(d.Kind), KindLabel: types.StringValue(d.KindLabel), Name: types.StringValue(d.Name),
				Target: types.StringValue(d.Target), Enabled: types.BoolValue(d.Enabled), HasSecret: types.BoolValue(d.HasSecret),
				SecretSuffix: stringOrNull(d.SecretSuffix), CreatedAt: types.StringValue(d.CreatedAt), Health: health,
			})
		}
		return &destinationsModel{ID: types.StringValue(organizationID), Destinations: listOf(ctx, destinationsRowTypes, rows, diags), Limit: types.Int64Value(read.Limit)}
	},
}

// --- wallet -----------------------------------------------------------------

type walletModel struct {
	ID                types.String  `tfsdk:"id"`
	Found             types.Bool    `tfsdk:"found"`
	BalanceUsd        types.Float64 `tfsdk:"balance_usd"`
	LastEpochYieldPct types.Float64 `tfsdk:"last_epoch_yield_pct"`
	LastEpochYieldUsd types.Float64 `tfsdk:"last_epoch_yield_usd"`
}

var walletDataSource = &listDataSource{
	suffix:      "wallet",
	description: "The organization's wallet (`get_wallet_summary`): balance and last-epoch yield. `found = false` means the wallet is not enrolled; the figures are then null.",
	attributes: map[string]schema.Attribute{
		"found":                cBool(""),
		"balance_usd":          cFloat(""),
		"last_epoch_yield_pct": cFloat(""),
		"last_epoch_yield_usd": cFloat(""),
	},
	read: func(ctx context.Context, client *admin.Client, diags *diag.Diagnostics) any {
		var read struct {
			Found             bool     `json:"found"`
			BalanceUsd        *float64 `json:"balanceUsd"`
			LastEpochYieldPct *float64 `json:"lastEpochYieldPct"`
			LastEpochYieldUsd *float64 `json:"lastEpochYieldUsd"`
		}
		if _, ok := call(ctx, client, "get_wallet_summary", map[string]any{}, &read, diags); !ok {
			return nil
		}
		return &walletModel{
			ID: types.StringValue(organizationID), Found: types.BoolValue(read.Found), BalanceUsd: floatOrNull(read.BalanceUsd),
			LastEpochYieldPct: floatOrNull(read.LastEpochYieldPct), LastEpochYieldUsd: floatOrNull(read.LastEpochYieldUsd),
		}
	},
}

// --- customer budgets -------------------------------------------------------

type customerBudgetsRow struct {
	EndCustomerID   types.String  `tfsdk:"end_customer_id"`
	AmountUsd       types.Float64 `tfsdk:"amount_usd"`
	Period          types.String  `tfsdk:"period"`
	HardStop        types.Bool    `tfsdk:"hard_stop"`
	AlertThresholds types.List    `tfsdk:"alert_thresholds"`
	SpentUsd        types.Float64 `tfsdk:"spent_usd"`
	RemainingUsd    types.Float64 `tfsdk:"remaining_usd"`
	PercentUsed     types.Float64 `tfsdk:"percent_used"`
	PeriodStart     types.String  `tfsdk:"period_start"`
	UpdatedAt       types.String  `tfsdk:"updated_at"`
}

var customerBudgetsRowTypes = map[string]attr.Type{
	"end_customer_id": types.StringType, "amount_usd": types.Float64Type, "period": types.StringType, "hard_stop": types.BoolType,
	"alert_thresholds": types.ListType{ElemType: types.Int64Type}, "spent_usd": types.Float64Type, "remaining_usd": types.Float64Type,
	"percent_used": types.Float64Type, "period_start": types.StringType, "updated_at": types.StringType,
}

type customerBudgetsModel struct {
	ID         types.String `tfsdk:"id"`
	Budgets    types.List   `tfsdk:"budgets"`
	Truncated  types.Bool   `tfsdk:"truncated"`
	TotalCount types.Int64  `tfsdk:"total_count"`
}

var customerBudgetsDataSource = &listDataSource{
	suffix:      "customer_budgets",
	description: "Every end customer with a budget (`get_customer_budget` with no id), closest to its limit first. At most 25 rows; `truncated` says when there are more.",
	attributes: map[string]schema.Attribute{
		"budgets": cRows("", map[string]schema.Attribute{
			"end_customer_id": cString(""), "amount_usd": cFloat(""), "period": cString("`monthly` or `total`."), "hard_stop": cBool(""),
			"alert_thresholds": schema.ListAttribute{ElementType: types.Int64Type, Computed: true}, "spent_usd": cFloat(""), "remaining_usd": cFloat(""),
			"percent_used": cFloat(""), "period_start": cString(""), "updated_at": cString(""),
		}),
		"truncated":   cBool(""),
		"total_count": cInt("The number of budgets when truncated; null otherwise."),
	},
	read: func(ctx context.Context, client *admin.Client, diags *diag.Diagnostics) any {
		var read struct {
			customerBudgetsRead
			Truncated  bool  `json:"truncated"`
			TotalCount int64 `json:"totalCount"`
		}
		if _, ok := call(ctx, client, "get_customer_budget", map[string]any{}, &read, diags); !ok {
			return nil
		}
		rows := make([]customerBudgetsRow, 0, len(read.Budgets))
		for _, b := range read.Budgets {
			rows = append(rows, customerBudgetsRow{
				EndCustomerID: types.StringValue(b.EndCustomerID), AmountUsd: types.Float64Value(b.AmountUsd), Period: types.StringValue(b.Period),
				HardStop: types.BoolValue(b.HardStop), AlertThresholds: int64List(b.AlertThresholds), SpentUsd: types.Float64Value(b.SpentUsd),
				RemainingUsd: types.Float64Value(b.RemainingUsd), PercentUsed: types.Float64Value(b.PercentUsed), PeriodStart: stringOrNull(b.PeriodStart),
				UpdatedAt: types.StringValue(b.UpdatedAt),
			})
		}
		return &customerBudgetsModel{
			ID: types.StringValue(organizationID), Budgets: listOf(ctx, customerBudgetsRowTypes, rows, diags),
			Truncated: types.BoolValue(read.Truncated), TotalCount: truncatedCount(read.Truncated, read.TotalCount),
		}
	},
}

// --- user spend caps --------------------------------------------------------

type userSpendCapsRow struct {
	UserID            types.String  `tfsdk:"user_id"`
	CapUsd            types.Float64 `tfsdk:"cap_usd"`
	RequestsPerMinute types.Int64   `tfsdk:"requests_per_minute"`
	RequestsPerDay    types.Int64   `tfsdk:"requests_per_day"`
	TokensPerMinute   types.Int64   `tfsdk:"tokens_per_minute"`
	TokensPerDay      types.Int64   `tfsdk:"tokens_per_day"`
	SpendUsd          types.Float64 `tfsdk:"spend_usd"`
}

var userSpendCapsRowTypes = map[string]attr.Type{
	"user_id": types.StringType, "cap_usd": types.Float64Type, "requests_per_minute": types.Int64Type, "requests_per_day": types.Int64Type,
	"tokens_per_minute": types.Int64Type, "tokens_per_day": types.Int64Type, "spend_usd": types.Float64Type,
}

type userSpendCapsModel struct {
	ID         types.String `tfsdk:"id"`
	Caps       types.List   `tfsdk:"caps"`
	Truncated  types.Bool   `tfsdk:"truncated"`
	TotalCount types.Int64  `tfsdk:"total_count"`
}

var userSpendCapsDataSource = &listDataSource{
	suffix:      "user_spend_caps",
	description: "Every member with a personal spend cap (`list_user_spend_caps`), with lifetime spend. At most 25 rows; `truncated` says when there are more.",
	attributes: map[string]schema.Attribute{
		"caps": cRows("", map[string]schema.Attribute{
			"user_id": cString(""), "cap_usd": cFloat("Null for a row that carries rate limits only."), "requests_per_minute": cInt(""), "requests_per_day": cInt(""),
			"tokens_per_minute": cInt(""), "tokens_per_day": cInt(""), "spend_usd": cFloat(""),
		}),
		"truncated":   cBool(""),
		"total_count": cInt("The number of caps when truncated; null otherwise."),
	},
	read: func(ctx context.Context, client *admin.Client, diags *diag.Diagnostics) any {
		var read struct {
			userSpendCapsRead
			Truncated  bool  `json:"truncated"`
			TotalCount int64 `json:"totalCount"`
		}
		if _, ok := call(ctx, client, "list_user_spend_caps", map[string]any{}, &read, diags); !ok {
			return nil
		}
		rows := make([]userSpendCapsRow, 0, len(read.Caps))
		for _, c := range read.Caps {
			rows = append(rows, userSpendCapsRow{
				UserID: types.StringValue(c.UserID), CapUsd: floatOrNull(c.CapUsd), RequestsPerMinute: int64OrNull(c.RequestsPerMinute),
				RequestsPerDay: int64OrNull(c.RequestsPerDay), TokensPerMinute: int64OrNull(c.TokensPerMinute),
				TokensPerDay: int64OrNull(c.TokensPerDay), SpendUsd: types.Float64Value(c.SpendUsd),
			})
		}
		return &userSpendCapsModel{
			ID: types.StringValue(organizationID), Caps: listOf(ctx, userSpendCapsRowTypes, rows, diags),
			Truncated: types.BoolValue(read.Truncated), TotalCount: truncatedCount(read.Truncated, read.TotalCount),
		}
	},
}

// Rule inventories return one row per (kind, id) and a total across
// all pages. Never publish a partial inventory or append a page twice.
type rulePage struct {
	Page       int64 `json:"page"`
	TotalCount int64 `json:"totalCount"`
	Truncated  bool  `json:"truncated"`
}

type ruleInventory struct {
	op    string
	total int64
	seen  map[[2]string]bool
}

func (i *ruleInventory) checkPage(requested int64, page rulePage, size int, diags *diag.Diagnostics) bool {
	if requested == 1 {
		i.total = page.TotalCount
		i.seen = make(map[[2]string]bool)
	}
	count := int64(len(i.seen) + size)
	if page.Page != requested || page.TotalCount != i.total || (page.Truncated && size == 0) ||
		count > i.total || page.Truncated != (count < i.total) {
		diags.AddError("Incomplete rule inventory", "AI Reserve returned an unexpected page or inconsistent rule count for "+i.op+". Retry the read.")
		return false
	}
	return true
}

func (i *ruleInventory) add(kind, id string, diags *diag.Diagnostics) bool {
	target := [2]string{kind, id}
	if kind == "" || id == "" || i.seen[target] {
		diags.AddError("Incomplete rule inventory", "AI Reserve returned an incomplete or repeated target for "+i.op+". Retry the read.")
		return false
	}
	i.seen[target] = true
	return true
}

// --- data rules -------------------------------------------------------------

type dataRulesRow struct {
	Kind      types.String `tfsdk:"kind"`
	ID        types.String `tfsdk:"id"`
	Name      types.String `tfsdk:"name"`
	Team      types.String `tfsdk:"team"`
	Owner     types.String `tfsdk:"owner"`
	On        types.List   `tfsdk:"on"`
	UpdatedAt types.String `tfsdk:"updated_at"`
}

var dataRulesRowTypes = map[string]attr.Type{
	"kind": types.StringType, "id": types.StringType, "name": types.StringType, "team": types.StringType, "owner": types.StringType,
	"on": types.ListType{ElemType: types.StringType}, "updated_at": types.StringType,
}

type dataRulesListModel struct {
	ID           types.String `tfsdk:"id"`
	Organization types.Object `tfsdk:"organization"`
	Rules        types.List   `tfsdk:"rules"`
	TotalCount   types.Int64  `tfsdk:"total_count"`
}

var dataRulesDataSource = &listDataSource{
	suffix: "data_rules",
	description: "The organization's own four data rules and every team, person and API key with rules of its " +
		"own (`list_data_rules`, all pages).",
	attributes: map[string]schema.Attribute{
		"organization": schema.SingleNestedAttribute{
			MarkdownDescription: "The organization's own four rules, which everything below starts from.",
			Computed:            true,
			Attributes: map[string]schema.Attribute{
				"zero_retention_only": cBool(""), "prc_models_blocked": cBool(""), "training_models_blocked": cBool(""), "unverified_retention_models_blocked": cBool(""),
			},
		},
		"rules": cRows("", map[string]schema.Attribute{
			"kind": cString("`team`, `person` or `key`."), "id": cString(""), "name": cString(""), "team": cString("A person's or a team key's team; null otherwise."),
			"owner": cString("The person a personal key belongs to; null otherwise."), "on": cStrings("The rules this level turns on itself, in the server's names (`zeroRetentionOnly`, `prcModelsBlocked`, `trainingModelsBlocked`, `unverifiedRetentionModelsBlocked`)."),
			"updated_at": cString(""),
		}),
		"total_count": cInt(""),
	},
	read: func(ctx context.Context, client *admin.Client, diags *diag.Diagnostics) any {
		rows := []dataRulesRow{}
		inventory := ruleInventory{op: "list_data_rules"}
		var org map[string]bool
		for page := int64(1); ; page++ {
			var read struct {
				rulePage
				Organization map[string]bool `json:"organization"`
				Rules        []struct {
					Kind      string   `json:"kind"`
					ID        string   `json:"id"`
					Name      string   `json:"name"`
					Team      *string  `json:"team"`
					Owner     *string  `json:"owner"`
					On        []string `json:"on"`
					UpdatedAt string   `json:"updatedAt"`
				} `json:"rules"`
			}
			if _, ok := call(ctx, client, inventory.op, map[string]any{"page": page}, &read, diags); !ok {
				return nil
			}
			if !inventory.checkPage(page, read.rulePage, len(read.Rules), diags) {
				return nil
			}
			org = read.Organization
			for _, r := range read.Rules {
				if !inventory.add(r.Kind, r.ID, diags) {
					return nil
				}
				on := r.On
				if on == nil {
					on = []string{}
				}
				rows = append(rows, dataRulesRow{
					Kind: types.StringValue(r.Kind), ID: types.StringValue(r.ID), Name: types.StringValue(r.Name), Team: stringOrNull(r.Team),
					Owner: stringOrNull(r.Owner), On: stringList(on), UpdatedAt: types.StringValue(r.UpdatedAt),
				})
			}
			if !read.Truncated {
				break
			}
		}
		return &dataRulesListModel{
			ID: types.StringValue(organizationID),
			Organization: objectOf(ctx, dataRulesAppliesTypes, dataRulesApplies{
				ZeroRetentionOnly: types.BoolValue(org["zeroRetentionOnly"]), PrcModelsBlocked: types.BoolValue(org["prcModelsBlocked"]),
				TrainingModelsBlocked: types.BoolValue(org["trainingModelsBlocked"]), UnverifiedRetentionModelsBlocked: types.BoolValue(org["unverifiedRetentionModelsBlocked"]),
			}, diags),
			Rules: listOf(ctx, dataRulesRowTypes, rows, diags), TotalCount: types.Int64Value(inventory.total),
		}
	},
}

// --- chat history rules -----------------------------------------------------

type chatHistoryRow struct {
	Kind        types.String `tfsdk:"kind"`
	ID          types.String `tfsdk:"id"`
	Name        types.String `tfsdk:"name"`
	Team        types.String `tfsdk:"team"`
	ChatHistory types.String `tfsdk:"chat_history"`
	DaysKept    types.String `tfsdk:"days_kept"`
	Exceptions  types.List   `tfsdk:"exceptions"`
	Applies     types.Object `tfsdk:"applies"`
	UpdatedAt   types.String `tfsdk:"updated_at"`
}

var chatHistoryRowTypes = map[string]attr.Type{
	"kind": types.StringType, "id": types.StringType, "name": types.StringType, "team": types.StringType,
	"chat_history": types.StringType, "days_kept": types.StringType, "exceptions": types.ListType{ElemType: types.StringType},
	"applies": types.ObjectType{AttrTypes: chatHistoryAppliesTypes}, "updated_at": types.StringType,
}

type chatHistoryListModel struct {
	ID           types.String `tfsdk:"id"`
	Organization types.Object `tfsdk:"organization"`
	Rules        types.List   `tfsdk:"rules"`
	TotalCount   types.Int64  `tfsdk:"total_count"`
}

var chatHistoryRulesDataSource = &listDataSource{
	suffix: "chat_history_rules",
	description: "The organization's own chat history setting and every team and person with a setting of its " +
		"own (`list_chat_history_rules`, all pages).",
	attributes: map[string]schema.Attribute{
		"organization": schema.SingleNestedAttribute{
			MarkdownDescription: "The organization's own setting. While `chat_history` is false, no team or person stores chat.",
			Computed:            true,
			Attributes:          map[string]schema.Attribute{"chat_history": cBool(""), "days_kept": cInt("Null = kept until deleted.")},
		},
		"rules": cRows("", map[string]schema.Attribute{
			"kind": cString("`team` or `person`."), "id": cString(""), "name": cString(""), "team": cString("A person's team; null otherwise."),
			"chat_history": cString("This level's own choice: `inherit`, `off` or `on`."), "days_kept": cString("This level's own days: `inherit`, `keep` or a number."),
			"exceptions": cStrings(""),
			"applies": schema.SingleNestedAttribute{
				Computed:   true,
				Attributes: map[string]schema.Attribute{"chat_history": cBool(""), "days_kept": cInt("")},
			},
			"updated_at": cString(""),
		}),
		"total_count": cInt(""),
	},
	read: func(ctx context.Context, client *admin.Client, diags *diag.Diagnostics) any {
		rows := []chatHistoryRow{}
		inventory := ruleInventory{op: "list_chat_history_rules"}
		var org chatHistorySetting
		for page := int64(1); ; page++ {
			var read struct {
				rulePage
				Organization chatHistorySetting `json:"organization"`
				Rules        []struct {
					chatHistoryRead
					Kind      string  `json:"kind"`
					ID        string  `json:"id"`
					Name      string  `json:"name"`
					Team      *string `json:"team"`
					UpdatedAt string  `json:"updatedAt"`
				} `json:"rules"`
			}
			if _, ok := call(ctx, client, inventory.op, map[string]any{"page": page}, &read, diags); !ok {
				return nil
			}
			if !inventory.checkPage(page, read.rulePage, len(read.Rules), diags) {
				return nil
			}
			org = read.Organization
			for _, r := range read.Rules {
				if !inventory.add(r.Kind, r.ID, diags) {
					return nil
				}
				var level chatHistoryModel
				level.set(ctx, r.ID, &r.chatHistoryRead, diags)
				rows = append(rows, chatHistoryRow{
					Kind: types.StringValue(r.Kind), ID: types.StringValue(r.ID), Name: types.StringValue(r.Name), Team: stringOrNull(r.Team),
					ChatHistory: level.ChatHistory, DaysKept: level.DaysKept, Exceptions: level.Exceptions, Applies: level.Applies,
					UpdatedAt: types.StringValue(r.UpdatedAt),
				})
			}
			if !read.Truncated {
				break
			}
		}
		return &chatHistoryListModel{
			ID:           types.StringValue(organizationID),
			Organization: objectOf(ctx, chatHistoryAppliesTypes, chatHistoryApplies{ChatHistory: types.BoolValue(org.ChatHistory), DaysKept: int64OrNull(org.DaysKept)}, diags),
			Rules:        listOf(ctx, chatHistoryRowTypes, rows, diags), TotalCount: types.Int64Value(inventory.total),
		}
	},
}

// --- routing ----------------------------------------------------------------

type routingDataModel struct {
	ID                 types.String `tfsdk:"id"`
	DefaultModelID     types.String `tfsdk:"default_model_id"`
	ModelRouter        types.String `tfsdk:"model_router"`
	ProviderPreference types.Object `tfsdk:"provider_preference"`
	TierSwitching      types.Object `tfsdk:"tier_switching"`
	Router             types.Object `tfsdk:"router"`
	ByoEndpoint        types.Object `tfsdk:"byo_endpoint"`
	SameModelFailover  types.Bool   `tfsdk:"same_model_failover"`
}

var routingDataSource = &listDataSource{
	suffix:      "routing",
	description: "The organization's routing setup (`get_routing_overview`): default model, provider preference, tier switching, the Auto router and the bring-your-own endpoint.",
	attributes: map[string]schema.Attribute{
		"default_model_id": cString("The stored default chat model; null when the platform default applies."),
		"model_router":     cString("Which router is in effect."),
		"provider_preference": schema.SingleNestedAttribute{Computed: true, Attributes: map[string]schema.Attribute{
			"preset": cString(""),
			"weights": schema.SingleNestedAttribute{Computed: true, Attributes: map[string]schema.Attribute{
				"price": cInt(""), "latency": cInt(""), "reliability": cInt(""),
			}},
			"excluded_providers":            cStrings(""),
			"keep_conversation_on_provider": cBool(""),
			"pinned_provider":               cString(""),
			"provider_shares":               schema.MapAttribute{ElementType: types.Int64Type, Computed: true},
		}},
		"tier_switching": schema.SingleNestedAttribute{Computed: true, MarkdownDescription: "Null until tier switching was ever set.", Attributes: map[string]schema.Attribute{
			"enabled": cBool(""), "efficient_model_id": cString(""), "reasoning_effort": cString(""), "sensitivity": cString(""),
		}},
		"router": schema.SingleNestedAttribute{Computed: true, Attributes: map[string]schema.Attribute{
			"enrolled_catalog_ids": cStrings(""), "blocked_catalog_ids": cStrings(""),
			"tuning": schema.SingleNestedAttribute{Computed: true, Attributes: map[string]schema.Attribute{
				"smarter": cInt(""), "cheaper": cInt(""), "faster": cInt(""),
			}},
			"instructions": cString("Cut to 500 characters."),
		}},
		"byo_endpoint": schema.SingleNestedAttribute{Computed: true, MarkdownDescription: "Null when no endpoint is set.", Attributes: map[string]schema.Attribute{
			"endpoint_url": cString("Cut to 140 characters."), "method": cString(""), "tune_with": cString(""), "validated_at": cString(""),
		}},
		"same_model_failover": cBool(""),
	},
	read: func(ctx context.Context, client *admin.Client, diags *diag.Diagnostics) any {
		var read routingRead
		if _, ok := call(ctx, client, "get_routing_overview", map[string]any{}, &read, diags); !ok {
			return nil
		}
		// The resource's own projection, with everything read.
		model := routingModel{
			ProviderPreference: types.ObjectNull(providerPreferenceTypes), TierSwitching: types.ObjectNull(tierSwitchingTypes),
			Router: types.ObjectNull(routerTypes), ByoEndpoint: types.ObjectNull(byoEndpointTypes),
		}
		model.set(ctx, &read, diags, true)
		return &routingDataModel{
			ID: types.StringValue(organizationID), DefaultModelID: model.DefaultModelID, ModelRouter: types.StringValue(read.ModelRouter.Choice),
			ProviderPreference: model.ProviderPreference, TierSwitching: model.TierSwitching, Router: model.Router, ByoEndpoint: model.ByoEndpoint,
			SameModelFailover: types.BoolValue(read.SameModelFailover),
		}
	},
}

// --- organization branding --------------------------------------------------

var organizationBrandingDataSource = &listDataSource{
	suffix:      "organization_branding",
	description: "The organization's branding (`get_org_branding`).",
	attributes: map[string]schema.Attribute{
		"whitelabeling_enabled": cBool(""),
		"window_title":          cString("Null for the default."),
		"has_logo":              cBool(""),
		"updated_at":            cString(""),
	},
	read: func(ctx context.Context, client *admin.Client, diags *diag.Diagnostics) any {
		var read brandingRead
		if _, ok := call(ctx, client, "get_org_branding", map[string]any{}, &read, diags); !ok {
			return nil
		}
		var model brandingModel
		model.set(&read)
		return &model
	},
}

// --- organization settings --------------------------------------------------

var organizationSettingsDataSource = &listDataSource{
	suffix: "organization_settings",
	description: "The organization's settings (`get_org_settings`): the chat context and instructions, content " +
		"logging and retention, the compaction default and the four organization-wide data rules.",
	attributes: map[string]schema.Attribute{
		"context":                             cString("The organization context text; null when none."),
		"context_enabled":                     cBool("Whether the context is applied."),
		"context_active":                      cBool("Enabled and non-empty: the context reaches requests."),
		"instructions":                        cString("The organization-wide chat instructions; null when none."),
		"instructions_enabled":                cBool("Whether the instructions are applied."),
		"instructions_active":                 cBool("Enabled and non-empty: the instructions reach requests."),
		"content_logging_enabled":             cBool("Whether prompt and response text is stored."),
		"content_retention_days":              schema.Int64Attribute{MarkdownDescription: "Days stored content is kept; `0` keeps it until purged by hand.", Computed: true},
		"compaction_default":                  cBool("Gateway context compaction for keyless traffic."),
		"zero_retention_only":                 cBool(""),
		"prc_models_blocked":                  cBool(""),
		"training_models_blocked":             cBool(""),
		"unverified_retention_models_blocked": cBool(""),
	},
	read: func(ctx context.Context, client *admin.Client, diags *diag.Diagnostics) any {
		var read orgSettingsRead
		if _, ok := call(ctx, client, "get_org_settings", map[string]any{}, &read, diags); !ok {
			return nil
		}
		var model orgSettingsModel
		model.set(&read)
		return &model
	},
}

// --- model governance -------------------------------------------------------

var modelGovernanceDataSource = &listDataSource{
	suffix: "model_governance",
	description: "The organization's model governance (`get_model_governance`, with the blocked providers completed from " +
		"`get_routing_overview`): the selection lock and the allow-only and block lists of models, makers and " +
		"serving providers every scope inherits.",
	attributes: map[string]schema.Attribute{
		"selection_locked":  cBool("Members cannot change the model in chat."),
		"allowed_models":    cStrings("Allow-only model ids; null when there is no allow list."),
		"blocked_models":    cStrings("Blocked model ids; null when none."),
		"allowed_makers":    cStrings("Allow-only makers; null when there is no allow list."),
		"blocked_makers":    cStrings("Blocked makers; null when none."),
		"allowed_providers": cStrings("Allow-only serving provider slugs; null when any provider may serve."),
		"blocked_providers": cStrings("Every blocked serving provider slug, pooled providers excluded in the provider preference included; null when none."),
		"default_model_id":  cString("The organization's default chat model; null for the platform default."),
	},
	read: func(ctx context.Context, client *admin.Client, diags *diag.Diagnostics) any {
		var read governanceRead
		if _, ok := call(ctx, client, "get_model_governance", map[string]any{}, &read, diags); !ok {
			return nil
		}
		// The whole block list: get_model_governance leaves out the pooled
		// providers, which are the provider preference's exclusions.
		excluded, ok := excludedProviders(ctx, client, diags)
		if !ok {
			return nil
		}
		read.BlockedProviders = withUndeclared(read.BlockedProviders, excluded, nil)
		var model governanceModel
		model.set(ctx, &read, diags)
		return &model
	},
}
