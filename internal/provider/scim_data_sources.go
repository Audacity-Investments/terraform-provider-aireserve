package provider

import (
	"context"

	"github.com/hashicorp/terraform-plugin-framework/attr"
	"github.com/hashicorp/terraform-plugin-framework/datasource"
	"github.com/hashicorp/terraform-plugin-framework/datasource/schema"
	"github.com/hashicorp/terraform-plugin-framework/diag"
	"github.com/hashicorp/terraform-plugin-framework/types"

	"github.com/Audacity-Investments/terraform-provider-aireserve/internal/admin"
)

// The SCIM data sources (AIR-1878): the directory the identity provider
// writes through, the groups it pushed, the mappings on top of them and what
// the last syncs could not do. Nothing here can create a group or show the
// token; the token is the provider's secret, shown once on the portal.

// --- directory -------------------------------------------------------------

type scimDirectoryRead struct {
	Enabled                 bool    `json:"enabled"`
	ID                      *string `json:"id"`
	IdpKind                 *string `json:"idpKind"`
	RoleMappingEnabled      bool    `json:"roleMappingEnabled"`
	BaseURL                 *string `json:"baseUrl"`
	TokenPrefix             *string `json:"tokenPrefix"`
	TokenSuffix             *string `json:"tokenSuffix"`
	TokenCreatedAt          *string `json:"tokenCreatedAt"`
	PreviousTokenGraceUntil *string `json:"previousTokenGraceUntil"`
	LastRequestAt           *string `json:"lastRequestAt"`
	ManagedUsers            int64   `json:"managedUsers"`
	Groups                  int64   `json:"groups"`
	OpenIssues              int64   `json:"openIssues"`
	PrerequisiteProblem     *string `json:"prerequisiteProblem"`
	CreatedAt               *string `json:"createdAt"`
	DisabledAt              *string `json:"disabledAt"`
}

type scimDirectoryModel struct {
	ID                      types.String `tfsdk:"id"`
	Enabled                 types.Bool   `tfsdk:"enabled"`
	DirectoryID             types.String `tfsdk:"directory_id"`
	IdpKind                 types.String `tfsdk:"idp_kind"`
	RoleMappingEnabled      types.Bool   `tfsdk:"role_mapping_enabled"`
	BaseURL                 types.String `tfsdk:"base_url"`
	TokenPrefix             types.String `tfsdk:"token_prefix"`
	TokenSuffix             types.String `tfsdk:"token_suffix"`
	TokenCreatedAt          types.String `tfsdk:"token_created_at"`
	PreviousTokenGraceUntil types.String `tfsdk:"previous_token_grace_until"`
	LastRequestAt           types.String `tfsdk:"last_request_at"`
	ManagedUsers            types.Int64  `tfsdk:"managed_users"`
	Groups                  types.Int64  `tfsdk:"groups"`
	OpenIssues              types.Int64  `tfsdk:"open_issues"`
	PrerequisiteProblem     types.String `tfsdk:"prerequisite_problem"`
	CreatedAt               types.String `tfsdk:"created_at"`
	DisabledAt              types.String `tfsdk:"disabled_at"`
}

var scimDirectoryDataSource = &listDataSource{
	suffix: "scim_directory",
	description: "The organization's SCIM provisioning connection (`get_scim_directory`): whether it is on, the " +
		"identity provider, the base URL the provider posts to, the current token's prefix and suffix (never " +
		"the token), whether organization roles follow groups, and how many people and groups the provider " +
		"manages. Provisioning is enabled and the token minted on the portal.",
	attributes: map[string]schema.Attribute{
		"enabled":                    cBool("Whether the identity provider can write to the organization right now."),
		"directory_id":               cString("The directory's id; null when provisioning was never enabled."),
		"idp_kind":                   cString("`okta`, `entra` or `custom`; null when never enabled."),
		"role_mapping_enabled":       cBool("Whether `aireserve_scim_org_role_mapping` resources apply."),
		"base_url":                   cString("The SCIM 2.0 base URL the identity provider is given."),
		"token_prefix":               cString("The current token's first characters, for recognition; the token itself is shown once on the portal."),
		"token_suffix":               cString("The current token's last characters."),
		"token_created_at":           cString(""),
		"previous_token_grace_until": cString("Set while a rotated-out token still verifies."),
		"last_request_at":            cString("When the identity provider last called the SCIM endpoint; null before the first call."),
		"managed_users":              cInt("People the identity provider writes."),
		"groups":                     cInt("Groups the identity provider pushed."),
		"open_issues":                cInt("Sync issues waiting for an admin (`aireserve_scim_sync_issues`)."),
		"prerequisite_problem":       cString("Why provisioning cannot be enabled yet (single sign-on first); null when it can, or already is."),
		"created_at":                 cString(""),
		"disabled_at":                cString("Set while provisioning is off. Group-based workspace access pauses; saved mappings and direct user grants remain."),
	},
	read: func(ctx context.Context, client *admin.Client, diags *diag.Diagnostics) any {
		var read scimDirectoryRead
		if _, ok := call(ctx, client, "get_scim_directory", map[string]any{}, &read, diags); !ok {
			return nil
		}
		return &scimDirectoryModel{
			ID:                      types.StringValue(organizationID),
			Enabled:                 types.BoolValue(read.Enabled),
			DirectoryID:             stringOrNull(read.ID),
			IdpKind:                 stringOrNull(read.IdpKind),
			RoleMappingEnabled:      types.BoolValue(read.RoleMappingEnabled),
			BaseURL:                 stringOrNull(read.BaseURL),
			TokenPrefix:             stringOrNull(read.TokenPrefix),
			TokenSuffix:             stringOrNull(read.TokenSuffix),
			TokenCreatedAt:          stringOrNull(read.TokenCreatedAt),
			PreviousTokenGraceUntil: stringOrNull(read.PreviousTokenGraceUntil),
			LastRequestAt:           stringOrNull(read.LastRequestAt),
			ManagedUsers:            types.Int64Value(read.ManagedUsers),
			Groups:                  types.Int64Value(read.Groups),
			OpenIssues:              types.Int64Value(read.OpenIssues),
			PrerequisiteProblem:     stringOrNull(read.PrerequisiteProblem),
			CreatedAt:               stringOrNull(read.CreatedAt),
			DisabledAt:              stringOrNull(read.DisabledAt),
		}
	},
}

// --- groups ----------------------------------------------------------------

type scimGroupRead struct {
	ID          string  `json:"id"`
	ExternalID  *string `json:"externalId"`
	DisplayName string  `json:"displayName"`
	Active      bool    `json:"active"`
	MemberCount int64   `json:"memberCount"`
	CreatedAt   string  `json:"createdAt"`
	UpdatedAt   string  `json:"updatedAt"`
}

type scimGroupsRead struct {
	Groups     []scimGroupRead `json:"groups"`
	TotalCount int64           `json:"totalCount"`
}

type scimGroupRow struct {
	ID          types.String `tfsdk:"id"`
	ExternalID  types.String `tfsdk:"external_id"`
	DisplayName types.String `tfsdk:"display_name"`
	Active      types.Bool   `tfsdk:"active"`
	MemberCount types.Int64  `tfsdk:"member_count"`
	CreatedAt   types.String `tfsdk:"created_at"`
	UpdatedAt   types.String `tfsdk:"updated_at"`
}

var scimGroupRowTypes = map[string]attr.Type{
	"id": types.StringType, "external_id": types.StringType, "display_name": types.StringType, "active": types.BoolType,
	"member_count": types.Int64Type, "created_at": types.StringType, "updated_at": types.StringType,
}

type scimGroupsModel struct {
	ID          types.String `tfsdk:"id"`
	DisplayName types.String `tfsdk:"display_name"`
	ExternalID  types.String `tfsdk:"external_id"`
	Groups      types.List   `tfsdk:"groups"`
	TotalCount  types.Int64  `tfsdk:"total_count"`
}

// scimGroupsDataSource takes filters, so it is its own type rather than a
// listDataSource (whose reads take nothing from the configuration).
type scimGroupsDataSource struct {
	client *admin.Client
}

var (
	_ datasource.DataSource              = (*scimGroupsDataSource)(nil)
	_ datasource.DataSourceWithConfigure = (*scimGroupsDataSource)(nil)
)

func newScimGroupsDataSource() datasource.DataSource { return &scimGroupsDataSource{} }

func (d *scimGroupsDataSource) Metadata(_ context.Context, req datasource.MetadataRequest, resp *datasource.MetadataResponse) {
	resp.TypeName = req.ProviderTypeName + "_scim_groups"
}

func (d *scimGroupsDataSource) Schema(_ context.Context, _ datasource.SchemaRequest, resp *datasource.SchemaResponse) {
	resp.Schema = schema.Schema{
		MarkdownDescription: "The groups the identity provider pushed through SCIM (`list_scim_groups`), with " +
			"member counts, optionally narrowed to one by its exact name or by the provider's own id. Groups are " +
			"never created here: they arrive when the provider pushes them, and a group the provider deleted " +
			"stays listed as inactive so the mappings on it remain visible.",
		Attributes: map[string]schema.Attribute{
			"id":           schema.StringAttribute{MarkdownDescription: "Always `" + organizationID + "`.", Computed: true},
			"display_name": schema.StringAttribute{MarkdownDescription: "Keep only the group with exactly this name.", Optional: true},
			"external_id":  schema.StringAttribute{MarkdownDescription: "Keep only the group with this id in the identity provider (an Entra object id).", Optional: true},
			"groups": cRows("", map[string]schema.Attribute{
				"id": cString("The group id, for `aireserve_scim_group_mapping` and `aireserve_scim_org_role_mapping`."), "external_id": cString("The identity provider's id for the group; null when it sent none."),
				"display_name": cString(""), "active": cBool("`false` once the identity provider deleted the group."), "member_count": cInt(""),
				"created_at": cString(""), "updated_at": cString(""),
			}),
			"total_count": cInt(""),
		},
	}
}

func (d *scimGroupsDataSource) Configure(_ context.Context, req datasource.ConfigureRequest, resp *datasource.ConfigureResponse) {
	d.client = clientFrom(req.ProviderData, &resp.Diagnostics)
}

func (d *scimGroupsDataSource) Read(ctx context.Context, req datasource.ReadRequest, resp *datasource.ReadResponse) {
	var cfg scimGroupsModel
	resp.Diagnostics.Append(req.Config.Get(ctx, &cfg)...)
	if resp.Diagnostics.HasError() {
		return
	}
	input := map[string]any{}
	optionalString(input, "displayName", cfg.DisplayName)
	optionalString(input, "externalId", cfg.ExternalID)
	var read scimGroupsRead
	if _, ok := call(ctx, d.client, "list_scim_groups", input, &read, &resp.Diagnostics); !ok {
		return
	}
	rows := make([]scimGroupRow, 0, len(read.Groups))
	for _, g := range read.Groups {
		rows = append(rows, scimGroupRow{
			ID: types.StringValue(g.ID), ExternalID: stringOrNull(g.ExternalID), DisplayName: types.StringValue(g.DisplayName),
			Active: types.BoolValue(g.Active), MemberCount: types.Int64Value(g.MemberCount),
			CreatedAt: types.StringValue(g.CreatedAt), UpdatedAt: types.StringValue(g.UpdatedAt),
		})
	}
	cfg.ID = types.StringValue(organizationID)
	cfg.Groups = listOf(ctx, scimGroupRowTypes, rows, &resp.Diagnostics)
	cfg.TotalCount = types.Int64Value(read.TotalCount)
	resp.Diagnostics.Append(resp.State.Set(ctx, &cfg)...)
}

// --- one group mapping -----------------------------------------------------

type scimGroupMappingDataModel struct {
	ID               types.String `tfsdk:"id"`
	ScimGroupID      types.String `tfsdk:"scim_group_id"`
	GroupDisplayName types.String `tfsdk:"group_display_name"`
	GroupActive      types.Bool   `tfsdk:"group_active"`
	TeamID           types.String `tfsdk:"team_id"`
	TeamName         types.String `tfsdk:"team_name"`
	Precedence       types.Int64  `tfsdk:"precedence"`
	PlacedCount      types.Int64  `tfsdk:"placed_count"`
	CreatedAt        types.String `tfsdk:"created_at"`
	UpdatedAt        types.String `tfsdk:"updated_at"`
}

func (m *scimGroupMappingDataModel) set(read *scimGroupMappingRead) {
	m.ID = types.StringValue(read.ID)
	m.ScimGroupID = types.StringValue(read.GroupID)
	m.GroupDisplayName = types.StringValue(read.GroupDisplayName)
	m.GroupActive = types.BoolValue(read.GroupActive)
	m.TeamID = types.StringValue(read.TeamID)
	m.TeamName = types.StringValue(read.TeamName)
	m.Precedence = types.Int64Value(read.Precedence)
	m.PlacedCount = types.Int64Value(read.PlacedCount)
	m.CreatedAt = types.StringValue(read.CreatedAt)
	m.UpdatedAt = types.StringValue(read.UpdatedAt)
}

type scimGroupMappingDataSource struct {
	client *admin.Client
}

var (
	_ datasource.DataSource              = (*scimGroupMappingDataSource)(nil)
	_ datasource.DataSourceWithConfigure = (*scimGroupMappingDataSource)(nil)
)

func newScimGroupMappingDataSource() datasource.DataSource { return &scimGroupMappingDataSource{} }

func (d *scimGroupMappingDataSource) Metadata(_ context.Context, req datasource.MetadataRequest, resp *datasource.MetadataResponse) {
	resp.TypeName = req.ProviderTypeName + "_scim_group_mapping"
}

func (d *scimGroupMappingDataSource) Schema(_ context.Context, _ datasource.SchemaRequest, resp *datasource.SchemaResponse) {
	resp.Schema = schema.Schema{
		MarkdownDescription: "One group-to-team mapping by id (`get_scim_group_mapping`).",
		Attributes: map[string]schema.Attribute{
			"id":                 schema.StringAttribute{MarkdownDescription: "The mapping id.", Required: true},
			"scim_group_id":      cString(""),
			"group_display_name": cString(""),
			"group_active":       cBool("`false` once the identity provider deleted the group."),
			"team_id":            cString(""),
			"team_name":          cString(""),
			"precedence":         cInt(scimHomePrecedence),
			"placed_count":       cInt(scimPlacedCount),
			"created_at":         cString(""),
			"updated_at":         cString(""),
		},
	}
}

func (d *scimGroupMappingDataSource) Configure(_ context.Context, req datasource.ConfigureRequest, resp *datasource.ConfigureResponse) {
	d.client = clientFrom(req.ProviderData, &resp.Diagnostics)
}

func (d *scimGroupMappingDataSource) Read(ctx context.Context, req datasource.ReadRequest, resp *datasource.ReadResponse) {
	var cfg scimGroupMappingDataModel
	resp.Diagnostics.Append(req.Config.Get(ctx, &cfg)...)
	if resp.Diagnostics.HasError() {
		return
	}
	var read scimGroupMappingRead
	if _, ok := call(ctx, d.client, "get_scim_group_mapping", map[string]any{"mappingId": cfg.ID.ValueString()}, &read, &resp.Diagnostics); !ok {
		return
	}
	cfg.set(&read)
	resp.Diagnostics.Append(resp.State.Set(ctx, &cfg)...)
}

// --- every group mapping ---------------------------------------------------

type scimGroupMappingsRead struct {
	Mappings   []scimGroupMappingRead `json:"mappings"`
	TotalCount int64                  `json:"totalCount"`
}

var scimGroupMappingRowTypes = map[string]attr.Type{
	"id": types.StringType, "scim_group_id": types.StringType, "group_display_name": types.StringType, "group_active": types.BoolType,
	"team_id": types.StringType, "team_name": types.StringType, "precedence": types.Int64Type, "placed_count": types.Int64Type,
	"created_at": types.StringType, "updated_at": types.StringType,
}

type scimGroupMappingsModel struct {
	ID         types.String `tfsdk:"id"`
	Mappings   types.List   `tfsdk:"mappings"`
	TotalCount types.Int64  `tfsdk:"total_count"`
}

var scimGroupMappingsDataSource = &listDataSource{
	suffix: "scim_group_mappings",
	description: "Every group-to-team mapping (`list_scim_group_mappings`). One group can map to multiple teams. " +
		"Mappings on deleted groups remain listed with `group_active = false`.",
	attributes: map[string]schema.Attribute{
		"mappings": cRows("", map[string]schema.Attribute{
			"id": cString(""), "scim_group_id": cString(""), "group_display_name": cString(""), "group_active": cBool(""),
			"team_id": cString(""), "team_name": cString(""), "precedence": cInt(scimHomePrecedence), "placed_count": cInt(scimPlacedCount),
			"created_at": cString(""), "updated_at": cString(""),
		}),
		"total_count": cInt(""),
	},
	read: func(ctx context.Context, client *admin.Client, diags *diag.Diagnostics) any {
		var read scimGroupMappingsRead
		if _, ok := call(ctx, client, "list_scim_group_mappings", map[string]any{}, &read, diags); !ok {
			return nil
		}
		rows := make([]scimGroupMappingDataModel, 0, len(read.Mappings))
		for i := range read.Mappings {
			var row scimGroupMappingDataModel
			row.set(&read.Mappings[i])
			rows = append(rows, row)
		}
		return &scimGroupMappingsModel{ID: types.StringValue(organizationID), Mappings: listOf(ctx, scimGroupMappingRowTypes, rows, diags), TotalCount: types.Int64Value(read.TotalCount)}
	},
}

// --- role mappings -----------------------------------------------------------

type scimOrgRoleMappingRow struct {
	ID               types.String `tfsdk:"id"`
	ScimGroupID      types.String `tfsdk:"scim_group_id"`
	GroupDisplayName types.String `tfsdk:"group_display_name"`
	GroupActive      types.Bool   `tfsdk:"group_active"`
	Role             types.String `tfsdk:"role"`
	Precedence       types.Int64  `tfsdk:"precedence"`
	CreatedAt        types.String `tfsdk:"created_at"`
	UpdatedAt        types.String `tfsdk:"updated_at"`
}

var scimOrgRoleMappingRowTypes = map[string]attr.Type{
	"id": types.StringType, "scim_group_id": types.StringType, "group_display_name": types.StringType, "group_active": types.BoolType,
	"role": types.StringType, "precedence": types.Int64Type, "created_at": types.StringType, "updated_at": types.StringType,
}

type scimOrgRoleMappingsModel struct {
	ID                 types.String `tfsdk:"id"`
	RoleMappingEnabled types.Bool   `tfsdk:"role_mapping_enabled"`
	Mappings           types.List   `tfsdk:"mappings"`
	TotalCount         types.Int64  `tfsdk:"total_count"`
}

var scimOrgRoleMappingsDataSource = &listDataSource{
	suffix: "scim_org_role_mappings",
	description: "Every group-to-role mapping (`list_scim_org_role_mappings`) and whether they apply right now " +
		"(`role_mapping_enabled`, the directory's roles-from-groups switch).",
	attributes: map[string]schema.Attribute{
		"role_mapping_enabled": cBool("Whether organization roles follow groups right now."),
		"mappings": cRows("", map[string]schema.Attribute{
			"id": cString(""), "scim_group_id": cString(""), "group_display_name": cString(""), "group_active": cBool(""),
			"role": cString("`enterprise_admin`, `viewer` or `user`."), "precedence": cInt(""), "created_at": cString(""), "updated_at": cString(""),
		}),
		"total_count": cInt(""),
	},
	read: func(ctx context.Context, client *admin.Client, diags *diag.Diagnostics) any {
		var read scimOrgRoleMappingsRead
		if _, ok := call(ctx, client, "list_scim_org_role_mappings", map[string]any{}, &read, diags); !ok {
			return nil
		}
		rows := make([]scimOrgRoleMappingRow, 0, len(read.Mappings))
		for _, m := range read.Mappings {
			rows = append(rows, scimOrgRoleMappingRow{
				ID: types.StringValue(m.ID), ScimGroupID: types.StringValue(m.GroupID), GroupDisplayName: types.StringValue(m.GroupDisplayName),
				GroupActive: types.BoolValue(m.GroupActive), Role: types.StringValue(m.Role), Precedence: types.Int64Value(m.Precedence),
				CreatedAt: types.StringValue(m.CreatedAt), UpdatedAt: types.StringValue(m.UpdatedAt),
			})
		}
		return &scimOrgRoleMappingsModel{
			ID: types.StringValue(organizationID), RoleMappingEnabled: types.BoolValue(read.RoleMappingEnabled),
			Mappings: listOf(ctx, scimOrgRoleMappingRowTypes, rows, diags), TotalCount: types.Int64Value(read.TotalCount),
		}
	},
}

// --- sync issues -------------------------------------------------------------

type scimSyncIssueRead struct {
	ID        string `json:"id"`
	UserID    string `json:"userId"`
	UserEmail string `json:"userEmail"`
	Kind      string `json:"kind"`
	Detail    string `json:"detail"`
	UpdatedAt string `json:"updatedAt"`
}

type scimSyncIssuesRead struct {
	Issues     []scimSyncIssueRead `json:"issues"`
	TotalCount int64               `json:"totalCount"`
}

type scimSyncIssueRow struct {
	ID        types.String `tfsdk:"id"`
	UserID    types.String `tfsdk:"user_id"`
	UserEmail types.String `tfsdk:"user_email"`
	Kind      types.String `tfsdk:"kind"`
	Detail    types.String `tfsdk:"detail"`
	UpdatedAt types.String `tfsdk:"updated_at"`
}

var scimSyncIssueRowTypes = map[string]attr.Type{
	"id": types.StringType, "user_id": types.StringType, "user_email": types.StringType, "kind": types.StringType,
	"detail": types.StringType, "updated_at": types.StringType,
}

type scimSyncIssuesModel struct {
	ID         types.String `tfsdk:"id"`
	Issues     types.List   `tfsdk:"issues"`
	TotalCount types.Int64  `tfsdk:"total_count"`
}

var scimSyncIssuesDataSource = &listDataSource{
	suffix: "scim_sync_issues",
	description: "Open SCIM issues (`list_scim_sync_issues`), one per person and kind. Overlapping team mappings " +
		"are normal. A budget can block a home team move without preventing the new team's workspace grants. " +
		"Issues close when the next sync no longer finds the problem.",
	attributes: map[string]schema.Attribute{
		"issues": cRows("", map[string]schema.Attribute{
			"id": cString(""), "user_id": cString(""), "user_email": cString(""),
			"kind": cString("`team_move_refused` (budget), `role_decided_by_precedence` (competing roles) or `last_admin_kept` " +
				"(prevented demotion). Older `team_decided_by_precedence` warnings clear on reconciliation."),
			"detail": cString("What happened, in the server's words."), "updated_at": cString("When the issue was last found again."),
		}),
		"total_count": cInt(""),
	},
	read: func(ctx context.Context, client *admin.Client, diags *diag.Diagnostics) any {
		var read scimSyncIssuesRead
		if _, ok := call(ctx, client, "list_scim_sync_issues", map[string]any{}, &read, diags); !ok {
			return nil
		}
		rows := make([]scimSyncIssueRow, 0, len(read.Issues))
		for _, i := range read.Issues {
			rows = append(rows, scimSyncIssueRow{
				ID: types.StringValue(i.ID), UserID: types.StringValue(i.UserID), UserEmail: types.StringValue(i.UserEmail),
				Kind: types.StringValue(i.Kind), Detail: types.StringValue(i.Detail), UpdatedAt: types.StringValue(i.UpdatedAt),
			})
		}
		return &scimSyncIssuesModel{ID: types.StringValue(organizationID), Issues: listOf(ctx, scimSyncIssueRowTypes, rows, diags), TotalCount: types.Int64Value(read.TotalCount)}
	},
}
