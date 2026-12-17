package provider

import (
	"context"

	"github.com/hashicorp/terraform-plugin-framework-validators/stringvalidator"
	"github.com/hashicorp/terraform-plugin-framework/datasource"
	"github.com/hashicorp/terraform-plugin-framework/datasource/schema"
	"github.com/hashicorp/terraform-plugin-framework/diag"
	"github.com/hashicorp/terraform-plugin-framework/schema/validator"
	"github.com/hashicorp/terraform-plugin-framework/types"

	"github.com/Audacity-Investments/terraform-provider-aireserve/internal/admin"
)

// Like listDataSource, but the lookup takes arguments. Each read fills
// the computed fields on its typed configuration model.
type lookupDataSource[T any] struct {
	suffix      string
	description string
	attributes  map[string]schema.Attribute
	read        func(context.Context, *admin.Client, *T, *diag.Diagnostics)
	client      *admin.Client
}

func (d *lookupDataSource[T]) Metadata(_ context.Context, req datasource.MetadataRequest, resp *datasource.MetadataResponse) {
	resp.TypeName = req.ProviderTypeName + "_" + d.suffix
}

func (d *lookupDataSource[T]) Schema(_ context.Context, _ datasource.SchemaRequest, resp *datasource.SchemaResponse) {
	resp.Schema = schema.Schema{MarkdownDescription: d.description, Attributes: d.attributes}
}

func (d *lookupDataSource[T]) Configure(_ context.Context, req datasource.ConfigureRequest, resp *datasource.ConfigureResponse) {
	d.client = clientFrom(req.ProviderData, &resp.Diagnostics)
}

func (d *lookupDataSource[T]) Read(ctx context.Context, req datasource.ReadRequest, resp *datasource.ReadResponse) {
	var model T
	resp.Diagnostics.Append(req.Config.Get(ctx, &model)...)
	if resp.Diagnostics.HasError() {
		return
	}
	d.read(ctx, d.client, &model, &resp.Diagnostics)
	if !resp.Diagnostics.HasError() {
		resp.Diagnostics.Append(resp.State.Set(ctx, &model)...)
	}
}

func newMemberDataSource() datasource.DataSource {
	type member struct {
		orgUsersRow
		CreatedAt types.String `tfsdk:"created_at"`
	}
	attrs := orgUserAttributes()
	attrs["id"] = schema.StringAttribute{Required: true, MarkdownDescription: "Organization user ID."}
	attrs["created_at"] = cString("When the account was created.")
	return &lookupDataSource[member]{
		suffix: "member", attributes: attrs,
		description: "One organization member (`get_org_user`), including the home team, SCIM identity provider and inactive or deleted status.",
		read: func(ctx context.Context, client *admin.Client, m *member, diags *diag.Diagnostics) {
			var read struct {
				orgUserRead
				CreatedAt string `json:"createdAt"`
			}
			if _, ok := call(ctx, client, "get_org_user", map[string]any{"userId": m.ID.ValueString()}, &read, diags); ok {
				m.orgUsersRow = userRow(read.orgUserRead)
				m.CreatedAt = types.StringValue(read.CreatedAt)
			}
		},
	}
}

func newTeamMembersDataSource() datasource.DataSource {
	type membership struct {
		ID         types.String  `tfsdk:"id"`
		TeamID     types.String  `tfsdk:"team_id"`
		Members    []orgUsersRow `tfsdk:"members"`
		TotalCount types.Int64   `tfsdk:"total_count"`
	}
	return &lookupDataSource[membership]{
		suffix: "team_members",
		description: "People whose home team matches `team_id`, including inactive but not deleted accounts. " +
			"Reads every page of `list_org_users`. This reporting roster does not show everyone who can access a credential workspace.",
		attributes: map[string]schema.Attribute{
			"id": cString("The team ID."),
			"team_id": schema.StringAttribute{Required: true, MarkdownDescription: "Home team ID.",
				Validators: []validator.String{stringvalidator.LengthAtLeast(1)}},
			"members":     cRows("Accounts with this home team, excluding access-only memberships.", orgUserAttributes()),
			"total_count": cInt("Number of matching accounts."),
		},
		read: func(ctx context.Context, client *admin.Client, m *membership, diags *diag.Diagnostics) {
			m.ID = m.TeamID
			m.Members = listOrgUsers(ctx, client, m.TeamID.ValueString(), diags)
			m.TotalCount = types.Int64Value(int64(len(m.Members)))
		},
	}
}

func newProviderKeyDataSource() datasource.DataSource {
	type metadata struct {
		ID            types.String `tfsdk:"id"`
		WorkspaceID   types.String `tfsdk:"workspace_id"`
		ModelProvider types.String `tfsdk:"model_provider"`
		ProviderName  types.String `tfsdk:"provider_name"`
		KeySuffix     types.String `tfsdk:"key_suffix"`
		UpdatedAt     types.String `tfsdk:"updated_at"`
		providerKeyEligibility
	}
	attrs := providerKeyAttributes()
	attrs["id"] = cString("Provider slug, prefixed by `<workspace UUID>/` for a custom workspace.")
	attrs["workspace_id"] = credentialWorkspaceSelector()
	attrs["model_provider"] = schema.StringAttribute{Required: true, MarkdownDescription: "Provider slug, e.g. `openai`.",
		Validators: []validator.String{stringvalidator.OneOf(providerKeyProviders...)}}
	return &lookupDataSource[metadata]{
		suffix:      "provider_key",
		description: "One stored provider credential's metadata and eligibility (`get_provider_key`), never the key.",
		attributes:  attrs,
		read: func(ctx context.Context, client *admin.Client, m *metadata, diags *diag.Diagnostics) {
			read, err := readProviderKey(ctx, client, m.WorkspaceID, m.ModelProvider.ValueString())
			if err != nil {
				diags.AddError("AI Reserve get_provider_key failed", err.Error())
				return
			}
			m.ID = credentialID(m.WorkspaceID, read.Provider)
			m.ProviderName = types.StringValue(read.ProviderName)
			m.KeySuffix = types.StringValue(read.KeySuffix)
			m.UpdatedAt = types.StringValue(read.UpdatedAt)
			m.providerKeyEligibility = read.eligibility(ctx, diags)
		},
	}
}

func newCloudAccountDataSource() datasource.DataSource {
	type metadata struct {
		ID types.String `tfsdk:"id"`
		cloudAccountsRow
	}
	attrs := cloudAccountAttributes()
	attrs["id"] = cString("Platform slug, prefixed by `<workspace UUID>/` for a custom workspace.")
	attrs["workspace_id"] = credentialWorkspaceSelector()
	attrs["platform"] = schema.StringAttribute{Required: true, MarkdownDescription: "`vertex`, `azure-foundry` or `bedrock`.",
		Validators: []validator.String{stringvalidator.OneOf(cloudAccountPlatforms...)}}
	return &lookupDataSource[metadata]{
		suffix: "cloud_account", attributes: attrs,
		description: "One connected cloud account (`get_cloud_account`): identifiers and credential suffix, never the credential.",
		read: func(ctx context.Context, client *admin.Client, m *metadata, diags *diag.Diagnostics) {
			read, err := readCloudAccount(ctx, client, m.WorkspaceID, m.Platform.ValueString())
			if err != nil {
				diags.AddError("AI Reserve get_cloud_account failed", err.Error())
				return
			}
			m.ID = credentialID(m.WorkspaceID, read.Platform)
			m.cloudAccountsRow = cloudAccountRow(*read)
		},
	}
}
