package provider

import (
	"context"
	"slices"
	"strings"

	"github.com/hashicorp/terraform-plugin-framework-validators/stringvalidator"
	"github.com/hashicorp/terraform-plugin-framework/diag"
	"github.com/hashicorp/terraform-plugin-framework/resource"
	"github.com/hashicorp/terraform-plugin-framework/resource/schema"
	"github.com/hashicorp/terraform-plugin-framework/resource/schema/planmodifier"
	"github.com/hashicorp/terraform-plugin-framework/resource/schema/stringplanmodifier"
	"github.com/hashicorp/terraform-plugin-framework/schema/validator"
	"github.com/hashicorp/terraform-plugin-framework/types"

	"github.com/Audacity-Investments/terraform-provider-aireserve/internal/admin"
)

type credentialWorkspaceGrantModel struct {
	ID          types.String `tfsdk:"id"`
	WorkspaceID types.String `tfsdk:"workspace_id"`
	SubjectKind types.String `tfsdk:"subject_kind"`
	SubjectID   types.String `tfsdk:"subject_id"`
}

func (m credentialWorkspaceGrantModel) identity() string {
	return m.WorkspaceID.ValueString() + "/" + m.SubjectKind.ValueString() + "/" + m.SubjectID.ValueString()
}

func (m credentialWorkspaceGrantModel) present(workspace *credentialWorkspaceRead) bool {
	ids := workspace.UserIDs
	if m.SubjectKind.ValueString() == "team" {
		ids = workspace.TeamIDs
	}
	return slices.Contains(ids, m.SubjectID.ValueString())
}

type credentialWorkspaceGrantResource struct{ client *admin.Client }

func newCredentialWorkspaceGrantResource() resource.Resource {
	return &credentialWorkspaceGrantResource{}
}

func (r *credentialWorkspaceGrantResource) Metadata(_ context.Context, req resource.MetadataRequest, resp *resource.MetadataResponse) {
	resp.TypeName = req.ProviderTypeName + "_credential_workspace_grant"
}

func (r *credentialWorkspaceGrantResource) Schema(_ context.Context, _ resource.SchemaRequest, resp *resource.SchemaResponse) {
	fixed := func(description string, check validator.String) schema.StringAttribute {
		return schema.StringAttribute{
			MarkdownDescription: description, Required: true,
			Validators:    []validator.String{check},
			PlanModifiers: []planmodifier.String{stringplanmodifier.RequiresReplace()},
		}
	}
	resp.Schema = schema.Schema{
		MarkdownDescription: "One direct user or team grant in a custom credential workspace (`set_credential_workspace_grant`). " +
			"Users can inherit grants through multiple teams, but not through parent or child teams. " +
			"For directory users, every active SCIM team mapping counts while provisioning is enabled. " +
			"Team keys require a grant to the owning team itself. Import by `workspace_id/subject_kind/subject_id`. " +
			"Changing any argument replaces the grant. Destroy removes only this grant; losing the last access path stops bound keys on their next request.",
		Attributes: map[string]schema.Attribute{
			"id":           schema.StringAttribute{Computed: true, MarkdownDescription: "The composite import ID."},
			"workspace_id": fixed("Custom workspace UUID in lowercase. Access to `default` is implicit.", credentialWorkspaceIDCheck),
			"subject_kind": fixed("`user` or `team`.", stringvalidator.OneOf("user", "team")),
			"subject_id":   fixed("Organization user or team UUID in lowercase.", credentialWorkspaceIDCheck),
		},
	}
}

func (r *credentialWorkspaceGrantResource) Configure(_ context.Context, req resource.ConfigureRequest, resp *resource.ConfigureResponse) {
	r.client = clientFrom(req.ProviderData, &resp.Diagnostics)
}

func (r *credentialWorkspaceGrantResource) set(ctx context.Context, m credentialWorkspaceGrantModel, granted bool, diags *diag.Diagnostics) {
	const op = "set_credential_workspace_grant"
	input := map[string]any{
		"workspaceId": m.WorkspaceID.ValueString(),
		"subjectKind": m.SubjectKind.ValueString(),
		"subjectId":   m.SubjectID.ValueString(),
		"granted":     granted,
	}
	if granted {
		// Close the race with a manual grant between the read and confirmation.
		if err := r.client.RequireInputs(ctx, op, []string{"createOnly"}); err != nil {
			diags.AddError("Cannot verify credential workspace grant creation", err.Error())
			return
		}
		input["createOnly"] = true
	}
	var out struct {
		WorkspaceID string `json:"workspaceId"`
		SubjectKind string `json:"subjectKind"`
		SubjectID   string `json:"subjectId"`
		Granted     *bool  `json:"granted"`
	}
	_, err := r.client.Call(ctx, op, input, &out)
	if !granted && admin.IsNotFound(err) {
		return
	}
	if err != nil {
		diags.AddError("AI Reserve set_credential_workspace_grant failed", err.Error())
		return
	}
	if out.WorkspaceID != m.WorkspaceID.ValueString() || out.SubjectKind != m.SubjectKind.ValueString() ||
		out.SubjectID != m.SubjectID.ValueString() || out.Granted == nil || *out.Granted != granted {
		diags.AddError("Unexpected credential workspace grant", "AI Reserve did not confirm the requested workspace, subject and grant status.")
	}
}

func (r *credentialWorkspaceGrantResource) Create(ctx context.Context, req resource.CreateRequest, resp *resource.CreateResponse) {
	var plan credentialWorkspaceGrantModel
	resp.Diagnostics.Append(req.Plan.Get(ctx, &plan)...)
	if resp.Diagnostics.HasError() {
		return
	}
	read := customCredentialWorkspace(ctx, r.client, plan.WorkspaceID.ValueString(), false, &resp.Diagnostics)
	if read == nil {
		return
	}
	if plan.present(read) {
		resp.Diagnostics.AddError("Credential workspace grant already exists", "To manage this direct grant, import it using ID "+plan.identity()+".")
		return
	}
	r.set(ctx, plan, true, &resp.Diagnostics)
	if resp.Diagnostics.HasError() {
		return
	}
	plan.ID = types.StringValue(plan.identity())
	resp.Diagnostics.Append(resp.State.Set(ctx, &plan)...)
}

func (r *credentialWorkspaceGrantResource) Read(ctx context.Context, req resource.ReadRequest, resp *resource.ReadResponse) {
	var state credentialWorkspaceGrantModel
	resp.Diagnostics.Append(req.State.Get(ctx, &state)...)
	if resp.Diagnostics.HasError() {
		return
	}
	read := customCredentialWorkspace(ctx, r.client, state.WorkspaceID.ValueString(), true, &resp.Diagnostics)
	if resp.Diagnostics.HasError() {
		return
	}
	if read == nil || !state.present(read) {
		resp.State.RemoveResource(ctx)
		return
	}
	resp.Diagnostics.Append(resp.State.Set(ctx, &state)...)
}

func (r *credentialWorkspaceGrantResource) Update(_ context.Context, _ resource.UpdateRequest, resp *resource.UpdateResponse) {
	resp.Diagnostics.AddError("Immutable credential workspace grant", "Changing the workspace or subject must replace the grant.")
}

func (r *credentialWorkspaceGrantResource) Delete(ctx context.Context, req resource.DeleteRequest, resp *resource.DeleteResponse) {
	var state credentialWorkspaceGrantModel
	resp.Diagnostics.Append(req.State.Get(ctx, &state)...)
	if resp.Diagnostics.HasError() {
		return
	}
	read := customCredentialWorkspace(ctx, r.client, state.WorkspaceID.ValueString(), true, &resp.Diagnostics)
	if read == nil || !state.present(read) {
		return
	}
	r.set(ctx, state, false, &resp.Diagnostics)
}

func (r *credentialWorkspaceGrantResource) ImportState(ctx context.Context, req resource.ImportStateRequest, resp *resource.ImportStateResponse) {
	parts := strings.Split(req.ID, "/")
	if len(parts) != 3 || !credentialWorkspaceUUID.MatchString(parts[0]) || (parts[1] != "user" && parts[1] != "team") || !credentialWorkspaceUUID.MatchString(parts[2]) {
		resp.Diagnostics.AddError("Invalid credential workspace grant ID", "Use workspace_id/subject_kind/subject_id with two full lowercase UUIDs and either user or team.")
		return
	}
	state := credentialWorkspaceGrantModel{
		ID: types.StringValue(req.ID), WorkspaceID: types.StringValue(parts[0]),
		SubjectKind: types.StringValue(parts[1]), SubjectID: types.StringValue(parts[2]),
	}
	read := customCredentialWorkspace(ctx, r.client, parts[0], false, &resp.Diagnostics)
	if read == nil {
		return
	}
	if !state.present(read) {
		resp.Diagnostics.AddError("Credential workspace grant not found", "Import requires an existing direct grant, not access through another subject.")
		return
	}
	resp.Diagnostics.Append(resp.State.Set(ctx, &state)...)
}
