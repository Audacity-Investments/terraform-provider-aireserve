package provider

import (
	"context"

	"github.com/hashicorp/terraform-plugin-framework-validators/stringvalidator"
	"github.com/hashicorp/terraform-plugin-framework/diag"
	"github.com/hashicorp/terraform-plugin-framework/path"
	"github.com/hashicorp/terraform-plugin-framework/resource"
	"github.com/hashicorp/terraform-plugin-framework/resource/schema"
	"github.com/hashicorp/terraform-plugin-framework/resource/schema/planmodifier"
	"github.com/hashicorp/terraform-plugin-framework/resource/schema/stringplanmodifier"
	"github.com/hashicorp/terraform-plugin-framework/schema/validator"
	"github.com/hashicorp/terraform-plugin-framework/types"

	"github.com/Audacity-Investments/terraform-provider-aireserve/internal/admin"
)

var cloudAccountPlatforms = []string{"vertex", "azure-foundry", "bedrock"}

// get_cloud_account and connect_cloud_account's `account` return the same
// metadata: identifiers and the credential's suffix, never the credential.
type cloudAccountRead struct {
	Platform     string  `json:"platform"`
	WorkspaceID  *string `json:"workspaceId"`
	PlatformName string  `json:"platformName"`
	AuthKind     string  `json:"authKind"`
	Host         string  `json:"host"`
	ProjectID    *string `json:"projectId"`
	Location     *string `json:"location"`
	Region       *string `json:"region"`
	AccessKeyID  *string `json:"accessKeyId"`
	SecretSuffix string  `json:"secretSuffix"`
	Verified     bool    `json:"verified"`
	Catalog      bool    `json:"catalog"`
	UpdatedAt    string  `json:"updatedAt"`
}

func (a *cloudAccountRead) matches(workspace types.String, platform string) bool {
	return a.Platform != "" && a.Platform == platform && workspace.Equal(stringOrNull(a.WorkspaceID))
}

type cloudAccountsRead struct {
	Accounts []cloudAccountRead `json:"accounts"`
}

type cloudAccountModel struct {
	ID             types.String `tfsdk:"id"`
	WorkspaceID    types.String `tfsdk:"workspace_id"`
	Platform       types.String `tfsdk:"platform"`
	AuthKind       types.String `tfsdk:"auth_kind"`
	Secret         types.String `tfsdk:"secret_wo"`
	SecretVersion  types.String `tfsdk:"secret_wo_version"`
	Host           types.String `tfsdk:"host"`
	Location       types.String `tfsdk:"location"`
	Region         types.String `tfsdk:"region"`
	AccessKeyID    types.String `tfsdk:"access_key_id"`
	TenantID       types.String `tfsdk:"tenant_id"`
	EntraClientID  types.String `tfsdk:"entra_client_id"`
	SubscriptionID types.String `tfsdk:"subscription_id"`
	ResourceGroup  types.String `tfsdk:"resource_group"`
	AccountName    types.String `tfsdk:"account_name"`
	PlatformName   types.String `tfsdk:"platform_name"`
	StoredHost     types.String `tfsdk:"stored_host"`
	ProjectID      types.String `tfsdk:"project_id"`
	SecretSuffix   types.String `tfsdk:"secret_suffix"`
	Verified       types.Bool   `tfsdk:"verified"`
	Catalog        types.Bool   `tfsdk:"catalog"`
	UpdatedAt      types.String `tfsdk:"updated_at"`
}

// set copies a read onto the model. The configured inputs are kept as
// declared: the read returns the stored, normalized host as `stored_host`
// and only the identifiers the cloud shows (project, location, region,
// access key id); the Entra identifiers are never read back.
func (m *cloudAccountModel) set(read *cloudAccountRead) {
	m.WorkspaceID = stringOrNull(read.WorkspaceID)
	m.ID = credentialID(m.WorkspaceID, read.Platform)
	m.Platform = types.StringValue(read.Platform)
	m.AuthKind = types.StringValue(read.AuthKind)
	m.Secret = types.StringNull()
	m.PlatformName = types.StringValue(read.PlatformName)
	m.StoredHost = types.StringValue(read.Host)
	m.ProjectID = stringOrNull(read.ProjectID)
	m.SecretSuffix = types.StringValue(read.SecretSuffix)
	m.Verified = types.BoolValue(read.Verified)
	m.Catalog = types.BoolValue(read.Catalog)
	m.UpdatedAt = types.StringValue(read.UpdatedAt)
}

type cloudAccountResource struct {
	client *admin.Client
}

var (
	_ resource.Resource                = (*cloudAccountResource)(nil)
	_ resource.ResourceWithConfigure   = (*cloudAccountResource)(nil)
	_ resource.ResourceWithImportState = (*cloudAccountResource)(nil)
)

func newCloudAccountResource() resource.Resource { return &cloudAccountResource{} }

func (r *cloudAccountResource) Metadata(_ context.Context, req resource.MetadataRequest, resp *resource.MetadataResponse) {
	resp.TypeName = req.ProviderTypeName + "_cloud_account"
}

func (r *cloudAccountResource) Schema(_ context.Context, _ resource.SchemaRequest, resp *resource.SchemaResponse) {
	resp.Schema = schema.Schema{
		MarkdownDescription: "The organization's own account on one cloud (`connect_cloud_account`, " +
			"`disconnect_cloud_account`, read with `get_cloud_account`): a Google Cloud project for Vertex " +
			"AI, an Azure AI Foundry resource or an AWS account for Amazon Bedrock. The catalog's models on that " +
			"cloud then run on the organization's credential and the cloud bills the organization; the platform " +
			"bills $0. One account per cloud per credential workspace. The credential is checked " +
			"against the cloud when it is sent: a refused one is not stored; one the cloud could not confirm is " +
			"stored with `verified = false`. `secret_wo` is write-only: sent on create and whenever " +
			"`secret_wo_version` changes, stored encrypted, never read back and not kept in state. The other " +
			"inputs are sent with it. To change connection settings, set `secret_wo` and bump its version. " +
			"Creating or replacing an account requires `createOnly` support. Avoid `-replace` for rotation: " +
			"Terraform can disconnect the account before the cloud verifies the new credential. " +
			"To import without reconnecting, declare `platform`, the existing `auth_kind` and, for a custom " +
			"workspace, `workspace_id`.",
		Attributes: map[string]schema.Attribute{
			"workspace_id": credentialWorkspaceAttribute(),
			"id": schema.StringAttribute{
				MarkdownDescription: "The platform slug in the default workspace; `<workspace UUID>/<platform>` otherwise. Import by this ID.",
				Computed:            true,
				PlanModifiers:       []planmodifier.String{stringplanmodifier.UseStateForUnknown()},
			},
			"platform": schema.StringAttribute{
				MarkdownDescription: "`vertex`, `azure-foundry` or `bedrock`. Immutable. Use a separate resource address for a different platform.",
				Required:            true,
				Validators:          []validator.String{stringvalidator.OneOf(cloudAccountPlatforms...)},
			},
			"auth_kind": schema.StringAttribute{
				MarkdownDescription: "How the secret signs in: `service-account` (vertex: the whole downloaded JSON " +
					"key file), `api-key` (azure-foundry: the resource key; bedrock: the Bedrock API key), " +
					"`entra` (azure-foundry: an Entra app's client secret, with `tenant_id`, `entra_client_id`, " +
					"`subscription_id`, `resource_group` and `account_name`) or `access-key` (bedrock: an IAM " +
					"secret access key, with `access_key_id`). Change it in place with a new credential version.",
				Required:   true,
				Validators: []validator.String{stringvalidator.OneOf("service-account", "api-key", "entra", "access-key")},
			},
			"secret_wo": schema.StringAttribute{
				MarkdownDescription: "The credential. Write-only (Terraform 1.11.1+): never in plan or state. To " +
					"rotate, change `secret_wo_version` together with the new value. Supply it from an ephemeral " +
					"variable or an ephemeral resource. Required on create and reconnect; omit it and its version to adopt an existing connection.",
				Optional:  true,
				Sensitive: true,
				WriteOnly: true,
			},
			"secret_wo_version": schema.StringAttribute{
				MarkdownDescription: "Any string; change it together with `secret_wo` to have the new value sent.",
				Optional:            true,
			},
			"host":            schema.StringAttribute{MarkdownDescription: "azure-foundry: the resource's endpoint or hostname. Omit for vertex and bedrock (derived).", Optional: true},
			"location":        schema.StringAttribute{MarkdownDescription: "vertex: the Vertex AI location, e.g. `us-central1`.", Optional: true},
			"region":          schema.StringAttribute{MarkdownDescription: "bedrock: the Bedrock region, e.g. `us-east-1`.", Optional: true},
			"access_key_id":   schema.StringAttribute{MarkdownDescription: "bedrock access-key: the IAM access key id (`AKIA…`).", Optional: true},
			"tenant_id":       schema.StringAttribute{MarkdownDescription: "azure-foundry entra: the directory (tenant) id.", Optional: true},
			"entra_client_id": schema.StringAttribute{MarkdownDescription: "azure-foundry entra: the application (client) id of the Entra app.", Optional: true},
			"subscription_id": schema.StringAttribute{MarkdownDescription: "azure-foundry entra: the subscription id.", Optional: true},
			"resource_group":  schema.StringAttribute{MarkdownDescription: "azure-foundry entra: the resource group.", Optional: true},
			"account_name":    schema.StringAttribute{MarkdownDescription: "azure-foundry entra: the resource name.", Optional: true},
			"platform_name":   schema.StringAttribute{MarkdownDescription: "The cloud's display name.", Computed: true},
			"stored_host":     schema.StringAttribute{MarkdownDescription: "The hostname the account is stored with (normalized from `host`, or derived from `location` / `region`).", Computed: true},
			"project_id":      schema.StringAttribute{MarkdownDescription: "vertex: the project from the key file.", Computed: true},
			"secret_suffix":   schema.StringAttribute{MarkdownDescription: "The stored credential's last characters, for recognition.", Computed: true},
			"verified":        schema.BoolAttribute{MarkdownDescription: "Whether the cloud confirmed the credential when it was stored.", Computed: true},
			"catalog":         schema.BoolAttribute{MarkdownDescription: "Whether the account serves the catalog's models on this cloud.", Computed: true},
			"updated_at":      schema.StringAttribute{Computed: true},
		},
	}
}

func (r *cloudAccountResource) Configure(_ context.Context, req resource.ConfigureRequest, resp *resource.ConfigureResponse) {
	r.client = clientFrom(req.ProviderData, &resp.Diagnostics)
}

func readCloudAccount(ctx context.Context, client *admin.Client, workspace types.String, platform string) (*cloudAccountRead, error) {
	var read cloudAccountRead
	input := credentialInput(workspace, map[string]any{"platform": platform})
	if _, err := client.Call(ctx, "get_cloud_account", input, &read); err != nil {
		return nil, err
	}
	if !read.matches(workspace, platform) {
		return nil, errCredentialScope
	}
	return &read, nil
}

// connect sends the whole account: the credential from the configuration
// (write-only), the identifiers from the plan.
func (r *cloudAccountResource) connect(ctx context.Context, plan, config *cloudAccountModel, createOnly bool, diags *diag.Diagnostics, state stateSetter) {
	if !known(config.Secret) {
		diags.AddAttributeError(path.Root("secret_wo"), "Missing secret", "The account is sent whole, so `secret_wo` has to be in the configuration whenever it is created or changed.")
		return
	}
	input := credentialInput(plan.WorkspaceID, map[string]any{
		"platform": plan.Platform.ValueString(),
		"authKind": plan.AuthKind.ValueString(),
		"secret":   config.Secret.ValueString(),
	})
	optionalString(input, "host", plan.Host)
	optionalString(input, "location", plan.Location)
	optionalString(input, "region", plan.Region)
	optionalString(input, "accessKeyId", plan.AccessKeyID)
	optionalString(input, "tenantId", plan.TenantID)
	optionalString(input, "entraClientId", plan.EntraClientID)
	optionalString(input, "subscriptionId", plan.SubscriptionID)
	optionalString(input, "resourceGroup", plan.ResourceGroup)
	optionalString(input, "accountName", plan.AccountName)
	if createOnly {
		input["createOnly"] = true
	}
	// The write returns the stored account. A second read can fail after the
	// connection already exists and leave a create-only retry unable to adopt it.
	var connected struct {
		Account cloudAccountRead `json:"account"`
	}
	if _, ok := call(ctx, r.client, "connect_cloud_account", input, &connected, diags); !ok {
		return
	}
	if !connected.Account.matches(plan.WorkspaceID, plan.Platform.ValueString()) {
		diags.AddError("Unexpected cloud account", errCredentialScope.Error())
		return
	}
	if connected.Account.AuthKind != plan.AuthKind.ValueString() {
		diags.AddError("Unexpected cloud account authentication", "AI Reserve did not confirm the requested auth_kind. Check the connection before retrying.")
		return
	}
	plan.set(&connected.Account)
	diags.Append(state.Set(ctx, plan)...)
}

func (r *cloudAccountResource) finish(ctx context.Context, plan *cloudAccountModel, diags *diag.Diagnostics, state stateSetter) {
	read, err := readCloudAccount(ctx, r.client, plan.WorkspaceID, plan.Platform.ValueString())
	if err != nil {
		diags.AddError("AI Reserve get_cloud_account failed", err.Error())
		return
	}
	plan.set(read)
	diags.Append(state.Set(ctx, plan)...)
}

func (r *cloudAccountResource) Create(ctx context.Context, req resource.CreateRequest, resp *resource.CreateResponse) {
	var plan, config cloudAccountModel
	resp.Diagnostics.Append(req.Plan.Get(ctx, &plan)...)
	resp.Diagnostics.Append(req.Config.Get(ctx, &config)...)
	if resp.Diagnostics.HasError() {
		return
	}
	// connect_cloud_account is an upsert; never silently adopt a credential
	// that is outside this Terraform state by replacing it.
	existing, err := readCloudAccount(ctx, r.client, plan.WorkspaceID, plan.Platform.ValueString())
	if err != nil && !admin.IsNotFound(err) {
		resp.Diagnostics.AddError("AI Reserve get_cloud_account failed", err.Error())
		return
	}
	if existing != nil {
		resp.Diagnostics.AddError("Cloud account already exists", "Import the existing account as "+credentialID(plan.WorkspaceID, existing.Platform).ValueString()+" before reconnecting it.")
		return
	}
	r.connect(ctx, &plan, &config, true, &resp.Diagnostics, &resp.State)
}

func (r *cloudAccountResource) Read(ctx context.Context, req resource.ReadRequest, resp *resource.ReadResponse) {
	var state cloudAccountModel
	resp.Diagnostics.Append(req.State.Get(ctx, &state)...)
	if resp.Diagnostics.HasError() || !checkCredentialID(state.ID, state.WorkspaceID, state.Platform, &resp.Diagnostics) {
		return
	}
	read, err := readCloudAccount(ctx, r.client, state.WorkspaceID, state.Platform.ValueString())
	if admin.IsNotFound(err) {
		resp.State.RemoveResource(ctx)
		return
	}
	if err != nil {
		resp.Diagnostics.AddError("AI Reserve get_cloud_account failed", err.Error())
		return
	}
	state.set(read)
	resp.Diagnostics.Append(resp.State.Set(ctx, &state)...)
}

func (r *cloudAccountResource) Update(ctx context.Context, req resource.UpdateRequest, resp *resource.UpdateResponse) {
	var plan, state, config cloudAccountModel
	resp.Diagnostics.Append(req.Plan.Get(ctx, &plan)...)
	resp.Diagnostics.Append(req.State.Get(ctx, &state)...)
	resp.Diagnostics.Append(req.Config.Get(ctx, &config)...)
	if resp.Diagnostics.HasError() || !checkCredentialID(state.ID, plan.WorkspaceID, plan.Platform, &resp.Diagnostics) {
		return
	}
	if known(plan.SecretVersion) && !plan.SecretVersion.Equal(state.SecretVersion) {
		r.connect(ctx, &plan, &config, false, &resp.Diagnostics, &resp.State)
		return
	}
	r.finish(ctx, &plan, &resp.Diagnostics, &resp.State)
}

func (r *cloudAccountResource) Delete(ctx context.Context, req resource.DeleteRequest, resp *resource.DeleteResponse) {
	var state cloudAccountModel
	resp.Diagnostics.Append(req.State.Get(ctx, &state)...)
	if resp.Diagnostics.HasError() || !checkCredentialID(state.ID, state.WorkspaceID, state.Platform, &resp.Diagnostics) {
		return
	}
	// Today a missing account answers ok with removed:false; a later server
	// answers not_found. Both mean it is gone.
	input := credentialInput(state.WorkspaceID, map[string]any{"platform": state.Platform.ValueString()})
	_, err := r.client.Call(ctx, "disconnect_cloud_account", input, nil)
	if err != nil && !admin.IsNotFound(err) {
		resp.Diagnostics.AddError("AI Reserve disconnect_cloud_account failed", err.Error())
	}
}

func (r *cloudAccountResource) ImportState(ctx context.Context, req resource.ImportStateRequest, resp *resource.ImportStateResponse) {
	importCredential(ctx, req, resp, "platform", cloudAccountPlatforms)
}
