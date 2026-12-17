package provider

import (
	"context"
	"errors"
	"strings"

	"github.com/hashicorp/terraform-plugin-framework-validators/stringvalidator"
	"github.com/hashicorp/terraform-plugin-framework/attr"
	"github.com/hashicorp/terraform-plugin-framework/diag"
	"github.com/hashicorp/terraform-plugin-framework/path"
	"github.com/hashicorp/terraform-plugin-framework/resource"
	"github.com/hashicorp/terraform-plugin-framework/resource/schema"
	"github.com/hashicorp/terraform-plugin-framework/resource/schema/booldefault"
	"github.com/hashicorp/terraform-plugin-framework/resource/schema/boolplanmodifier"
	"github.com/hashicorp/terraform-plugin-framework/resource/schema/planmodifier"
	"github.com/hashicorp/terraform-plugin-framework/resource/schema/stringplanmodifier"
	"github.com/hashicorp/terraform-plugin-framework/schema/validator"
	"github.com/hashicorp/terraform-plugin-framework/types"

	"github.com/Audacity-Investments/terraform-provider-aireserve/internal/admin"
)

// orgUserRead is one row of list_org_users' `users`, and get_org_user's data.
type orgUserRead struct {
	ID       string  `json:"id"`
	Name     *string `json:"name"`
	Email    string  `json:"email"`
	Role     string  `json:"role"`
	IsActive bool    `json:"isActive"`
	Deleted  bool    `json:"deleted"`
	TeamID   *string `json:"teamId"`
	TeamName *string `json:"teamName"`
	// ManagedBy names the identity provider that writes this person through
	// SCIM (`okta`, `entra`, `custom`); nil when the portal does.
	ManagedBy *string `json:"managedBy"`
}

type orgUsersRead struct {
	Users      []orgUserRead `json:"users"`
	TotalCount int64         `json:"totalCount"`
	Page       int64         `json:"page"`
	Truncated  bool          `json:"truncated"`
}

type memberModel struct {
	ID                  types.String `tfsdk:"id"`
	Email               types.String `tfsdk:"email"`
	Name                types.String `tfsdk:"name"`
	Role                types.String `tfsdk:"role"`
	TeamID              types.String `tfsdk:"team_id"`
	SendOnboardingEmail types.Bool   `tfsdk:"send_onboarding_email"`
	Active              types.Bool   `tfsdk:"active"`
	IsActive            types.Bool   `tfsdk:"is_active"`
	Deleted             types.Bool   `tfsdk:"deleted"`
	TeamName            types.String `tfsdk:"team_name"`
	ManagedBy           types.String `tfsdk:"managed_by"`
}

// Null is meaningful: a member can be unassigned or lose their name outside Terraform.
func (m *memberModel) set(read *orgUserRead) {
	m.ID = types.StringValue(read.ID)
	m.Email = types.StringValue(read.Email)
	m.Name = stringOrNull(read.Name)
	m.Role = types.StringValue(read.Role)
	m.TeamID = stringOrNull(read.TeamID)
	m.Active = types.BoolValue(read.IsActive)
	m.IsActive = types.BoolValue(read.IsActive)
	m.Deleted = types.BoolValue(read.Deleted)
	m.TeamName = stringOrNull(read.TeamName)
	m.ManagedBy = stringOrNull(read.ManagedBy)
}

// invite_user creates an active account. Keep only the accepted inputs and
// creation defaults, not a requested deactivation or unknown read-only fields.
func (m memberModel) inviteState(id string) memberModel {
	created := memberModel{
		ID:                  types.StringValue(id),
		Email:               m.Email,
		Role:                m.Role,
		SendOnboardingEmail: m.SendOnboardingEmail,
		Active:              types.BoolValue(true),
		IsActive:            types.BoolValue(true),
		Deleted:             types.BoolValue(false),
	}
	if known(m.Name) {
		created.Name = m.Name
	}
	if known(m.TeamID) {
		created.TeamID = m.TeamID
	}
	return created
}

// managedByLabel is the identity provider as a diagnostic names it.
func managedByLabel(kind string) string {
	switch kind {
	case "okta":
		return "Okta"
	case "entra":
		return "Microsoft Entra ID"
	default:
		return "the identity provider"
	}
}

type memberResource struct {
	client *admin.Client
}

var (
	_ resource.Resource                = (*memberResource)(nil)
	_ resource.ResourceWithConfigure   = (*memberResource)(nil)
	_ resource.ResourceWithImportState = (*memberResource)(nil)
	_ resource.ResourceWithModifyPlan  = (*memberResource)(nil)
)

func newMemberResource() resource.Resource { return &memberResource{} }

func (r *memberResource) Metadata(_ context.Context, req resource.MetadataRequest, resp *resource.MetadataResponse) {
	resp.TypeName = req.ProviderTypeName + "_member"
}

func (r *memberResource) Schema(_ context.Context, _ resource.SchemaRequest, resp *resource.SchemaResponse) {
	resp.Schema = schema.Schema{
		MarkdownDescription: "A member of the organization (`invite_user`, `get_org_user`, `set_user_org_role`, " +
			"`assign_member_team`, `update_member_profile`, `set_member_active`). Creating one invites the " +
			"email and, by default, sends it the onboarding link. There is no delete off the portal: destroying " +
			"the resource deactivates the member (`set_member_active` with `false`), which locks them out of " +
			"every session and keeps their account and history, and moves them to Unassigned so their team can " +
			"be deleted. A member deleted in the portal is planned for " +
			"recreation. A member the identity provider writes through SCIM (`managed_by` set) keeps the " +
			"directory's name, email, active state, role and home team. Manage them through the directory or mappings instead; " +
			"destroying the resource leaves the account to the identity provider. Import by user id.",
		Attributes: map[string]schema.Attribute{
			"id": schema.StringAttribute{
				MarkdownDescription: "The user id.",
				Computed:            true,
				PlanModifiers:       []planmodifier.String{stringplanmodifier.UseStateForUnknown()},
			},
			"email": schema.StringAttribute{
				MarkdownDescription: "The member's email; fixed at invite, so changing it replaces the member.",
				Required:            true,
				Validators:          []validator.String{stringvalidator.LengthBetween(3, 255)},
			},
			"name": schema.StringAttribute{
				MarkdownDescription: "Display name.",
				Optional:            true,
				Computed:            true,
				PlanModifiers:       []planmodifier.String{stringplanmodifier.UseStateForUnknown()},
				Validators:          []validator.String{stringvalidator.LengthBetween(1, 255)},
			},
			"role": schema.StringAttribute{
				MarkdownDescription: "`user` (a member), `viewer` (a member who also reads organization-wide " +
					"analytics) or `enterprise_admin` (runs the organization). Omit for user at invite or to keep the existing role.",
				Optional:      true,
				Computed:      true,
				PlanModifiers: []planmodifier.String{stringplanmodifier.UseStateForUnknown()},
				Validators:    []validator.String{stringvalidator.OneOf("user", "viewer", "enterprise_admin")},
			},
			"team_id": schema.StringAttribute{
				MarkdownDescription: "Home team for billing, reporting and policy. Omit for Unassigned on manual accounts or to " +
					"follow SCIM on directory accounts. This resource does not manage additional access teams.",
				Optional: true,
				Computed: true,
			},
			"send_onboarding_email": schema.BoolAttribute{
				MarkdownDescription: "Whether the invite emails the onboarding link. Used on create only; " +
					"changing it later does nothing.",
				Optional: true,
				Computed: true,
				Default:  booldefault.StaticBool(true),
			},
			"active": schema.BoolAttribute{
				MarkdownDescription: "`false` deactivates the member (locks them out); `true` reactivates. Omit for active at invite or to keep the existing status.",
				Optional:            true,
				Computed:            true,
				PlanModifiers:       []planmodifier.Bool{boolplanmodifier.UseStateForUnknown()},
			},
			"is_active": schema.BoolAttribute{MarkdownDescription: "Whether the account is active, as of the last read.", Computed: true},
			"deleted":   schema.BoolAttribute{MarkdownDescription: "Whether the account was soft-deleted in the portal.", Computed: true},
			"team_name": schema.StringAttribute{MarkdownDescription: "The home team's name; null for Unassigned.", Computed: true},
			"managed_by": schema.StringAttribute{
				MarkdownDescription: "`okta`, `entra` or `custom` when the organization's identity provider writes this " +
					"person through SCIM; null for a manual account. A directory-managed account is read-only here.",
				Computed: true,
			},
		},
	}
}

func (r *memberResource) Configure(_ context.Context, req resource.ConfigureRequest, resp *resource.ConfigureResponse) {
	r.client = clientFrom(req.ProviderData, &resp.Diagnostics)
}

// Directory adoption can happen between applies. Do not let invite defaults
// demote, reactivate or unassign someone provisioned by the IdP. Explicit
// changes to a managed account belong in the IdP or mapping resources.
func (r *memberResource) ModifyPlan(ctx context.Context, req resource.ModifyPlanRequest, resp *resource.ModifyPlanResponse) {
	if req.Plan.Raw.IsNull() {
		return
	}
	var config, state memberModel
	resp.Diagnostics.Append(req.Config.Get(ctx, &config)...)
	if !req.State.Raw.IsNull() {
		resp.Diagnostics.Append(req.State.Get(ctx, &state)...)
	}
	if resp.Diagnostics.HasError() {
		return
	}
	if !known(state.ManagedBy) {
		// Only default these fields for a new invitation. Importing an
		// inactive administrator must not silently reactivate or demote them.
		if req.State.Raw.IsNull() {
			if config.Role.IsNull() {
				resp.Diagnostics.Append(resp.Plan.SetAttribute(ctx, path.Root("role"), types.StringValue("user"))...)
			}
			if config.Active.IsNull() {
				resp.Diagnostics.Append(resp.Plan.SetAttribute(ctx, path.Root("active"), types.BoolValue(true))...)
			}
		} else if !config.Email.Equal(state.Email) {
			// Only manual accounts can be replaced. An unknown directory email
			// must resolve against this account, not plan a new invitation.
			resp.RequiresReplace = append(resp.RequiresReplace, path.Root("email"))
		}
		// team_id is computed only for directory-managed accounts.
		if config.TeamID.IsNull() {
			resp.Diagnostics.Append(resp.Plan.SetAttribute(ctx, path.Root("team_id"), types.StringNull())...)
		}
		return
	}
	idp := managedByLabel(state.ManagedBy.ValueString())
	unresolved := false
	for _, field := range []struct {
		name                string
		configured, current attr.Value
	}{
		{"email", config.Email, state.Email},
		{"name", config.Name, state.Name},
		{"role", config.Role, state.Role},
		{"team_id", config.TeamID, state.TeamID},
		{"active", config.Active, state.Active},
	} {
		if field.configured.IsUnknown() {
			unresolved = true
		} else if !field.configured.IsNull() && !field.configured.Equal(field.current) {
			resp.Diagnostics.AddAttributeError(path.Root(field.name), "Managed by "+idp,
				"This member is managed by "+idp+". Change "+field.name+" through the identity provider or its SCIM mappings, not aireserve_member.")
		}
	}
	// Terraform calls ModifyPlan again at apply with expressions resolved.
	// Substituting state now could hide a change to a directory-owned field.
	if unresolved || resp.Diagnostics.HasError() {
		return
	}
	// No remote write is possible, so the computed fields are known too.
	resp.Diagnostics.Append(req.Plan.GetAttribute(ctx, path.Root("send_onboarding_email"), &state.SendOnboardingEmail)...)
	resp.Diagnostics.Append(resp.Plan.Set(ctx, &state)...)
}

// findUser looks a member up by email or by id through list_org_users; nil
// when no account matches.
func (r *memberResource) findUser(ctx context.Context, match func(*orgUserRead) bool, search string) (*orgUserRead, error) {
	input := map[string]any{"includeDeleted": true}
	if search != "" {
		input["search"] = search
	}
	for page := int64(1); ; page++ {
		input["page"] = page
		var read orgUsersRead
		if _, err := r.client.Call(ctx, "list_org_users", input, &read); err != nil {
			return nil, err
		}
		for i := range read.Users {
			if match(&read.Users[i]) {
				return &read.Users[i], nil
			}
		}
		if !read.Truncated || len(read.Users) == 0 {
			return nil, nil
		}
	}
}

// byID reads one member (get_org_user); nil when no account has the id.
func (r *memberResource) byID(ctx context.Context, id string) (*orgUserRead, error) {
	var read orgUserRead
	_, err := r.client.Call(ctx, "get_org_user", map[string]any{"userId": id}, &read)
	if admin.IsNotFound(err) {
		return nil, nil
	}
	if err != nil {
		return nil, err
	}
	if read.ID == "" || !strings.EqualFold(read.ID, id) {
		return nil, errors.New("get_org_user returned a missing or different user id")
	}
	return &read, nil
}

func (r *memberResource) byEmail(ctx context.Context, email string) (*orgUserRead, error) {
	return r.findUser(ctx, func(u *orgUserRead) bool { return strings.EqualFold(u.Email, email) }, email)
}

func (r *memberResource) readForApply(ctx context.Context, id string, diags *diag.Diagnostics) *orgUserRead {
	read, err := r.byID(ctx, id)
	if err != nil {
		diags.AddError("AI Reserve get_org_user failed", err.Error())
		return nil
	}
	if read == nil || read.Deleted {
		diags.AddError("AI Reserve member vanished", "User "+id+" no longer exists. Refresh and replan.")
		return nil
	}
	return read
}

func (r *memberResource) finish(ctx context.Context, plan *memberModel, diags *diag.Diagnostics, state stateSetter) {
	read := r.readForApply(ctx, plan.ID.ValueString(), diags)
	if read == nil {
		return
	}
	plan.set(read)
	diags.Append(state.Set(ctx, plan)...)
}

func (r *memberResource) Create(ctx context.Context, req resource.CreateRequest, resp *resource.CreateResponse) {
	var plan memberModel
	resp.Diagnostics.Append(req.Plan.Get(ctx, &plan)...)
	if resp.Diagnostics.HasError() {
		return
	}
	if !known(plan.Email) || !known(plan.Role) || !known(plan.SendOnboardingEmail) || !known(plan.Active) {
		resp.Diagnostics.AddError("Unknown member invitation settings", "Resolve the email, role, onboarding and active settings before inviting this member.")
		return
	}
	email := plan.Email.ValueString()
	input := map[string]any{
		"email":               email,
		"role":                plan.Role.ValueString(),
		"sendOnboardingEmail": plan.SendOnboardingEmail.ValueBool(),
	}
	optionalString(input, "name", plan.Name)
	optionalString(input, "teamId", plan.TeamID)
	var invited struct {
		UserID string `json:"userId"`
	}
	if _, ok := call(ctx, r.client, "invite_user", input, &invited, &resp.Diagnostics); !ok {
		return
	}
	var read *orgUserRead
	var err error
	if invited.UserID != "" {
		// Never lose a successful invite to a failed lookup. An error on a
		// completed create would taint it and plan a duplicate invitation.
		resp.Diagnostics.Append(resp.State.Set(ctx, plan.inviteState(invited.UserID))...)
		if resp.Diagnostics.HasError() {
			return
		}
		read, err = r.byID(ctx, invited.UserID)
		if read == nil {
			detail := "get_org_user did not find the invited account."
			if err != nil {
				detail = err.Error()
			}
			if plan.Active.ValueBool() {
				resp.Diagnostics.AddWarning("Could not refresh invited member",
					"User "+invited.UserID+" was created and saved in state. Refresh to verify the account.\n\n"+detail)
			} else {
				resp.Diagnostics.AddError("Could not deactivate invited member",
					"User "+invited.UserID+" was created active. Terraform could not check directory ownership, so it did not deactivate the account. Verify access before retrying.\n\n"+detail)
			}
			return
		}
	} else {
		// A server from before invite_user returned the id: find the account by its email.
		read, err = r.byEmail(ctx, email)
		if err != nil {
			resp.Diagnostics.AddError("AI Reserve read of the invited member failed", err.Error())
			return
		}
		if read == nil || read.ID == "" {
			resp.Diagnostics.AddError("AI Reserve invite_user left no account", "The invite ran but list_org_users does not identify "+email+".")
			return
		}
	}
	// Record the live account before a follow-up can fail.
	created := plan
	created.set(read)
	resp.Diagnostics.Append(resp.State.Set(ctx, &created)...)
	if resp.Diagnostics.HasError() {
		return
	}
	if !plan.Active.ValueBool() && read.IsActive {
		if read.ManagedBy != nil {
			resp.Diagnostics.AddError("Account adopted by the identity provider", "Deactivate this member through the identity provider.")
			return
		}
		if _, ok := call(ctx, r.client, "set_member_active", map[string]any{"userId": read.ID, "active": false}, nil, &resp.Diagnostics); !ok {
			return
		}
		// The write confirmed the only field changed since the live read.
		created.Active = types.BoolValue(false)
		created.IsActive = created.Active
		resp.Diagnostics.Append(resp.State.Set(ctx, &created)...)
	}
}

func (r *memberResource) Read(ctx context.Context, req resource.ReadRequest, resp *resource.ReadResponse) {
	var state memberModel
	resp.Diagnostics.Append(req.State.Get(ctx, &state)...)
	if resp.Diagnostics.HasError() {
		return
	}
	read, err := r.byID(ctx, state.ID.ValueString())
	if err != nil {
		resp.Diagnostics.AddError("AI Reserve get_org_user failed", err.Error())
		return
	}
	// Gone, or soft-deleted in the portal: plan it for recreation.
	if read == nil || read.Deleted {
		resp.State.RemoveResource(ctx)
		return
	}
	state.set(read)
	resp.Diagnostics.Append(resp.State.Set(ctx, &state)...)
}

func (r *memberResource) Update(ctx context.Context, req resource.UpdateRequest, resp *resource.UpdateResponse) {
	var plan, state memberModel
	resp.Diagnostics.Append(req.Plan.Get(ctx, &plan)...)
	resp.Diagnostics.Append(req.State.Get(ctx, &state)...)
	if resp.Diagnostics.HasError() {
		return
	}
	id := state.ID.ValueString()
	d := &resp.Diagnostics
	// A saved plan does not refresh state at apply. SCIM can take ownership
	// even when the server still accepts manual role or team overrides.
	read := r.readForApply(ctx, id, d)
	if read == nil {
		return
	}
	if !state.ManagedBy.Equal(stringOrNull(read.ManagedBy)) {
		d.AddError("Member ownership changed", "Directory ownership of this member changed since planning. Refresh and replan before making changes.")
		return
	}
	if known(state.ManagedBy) {
		// A config-only onboarding flag can still change after adoption.
		plan.set(read)
		d.Append(resp.State.Set(ctx, &plan)...)
		return
	}
	if !plan.Name.Equal(state.Name) && known(plan.Name) {
		if _, ok := call(ctx, r.client, "update_member_profile", map[string]any{"userId": id, "name": plan.Name.ValueString()}, nil, d); !ok {
			return
		}
	}
	if !plan.Role.Equal(state.Role) {
		if _, ok := call(ctx, r.client, "set_user_org_role", map[string]any{"userId": id, "role": plan.Role.ValueString()}, nil, d); !ok {
			return
		}
	}
	if !plan.TeamID.Equal(state.TeamID) {
		var teamID any
		if known(plan.TeamID) {
			teamID = plan.TeamID.ValueString()
		}
		if _, ok := call(ctx, r.client, "assign_member_team", map[string]any{"userId": id, "teamId": teamID}, nil, d); !ok {
			return
		}
	}
	if !plan.Active.Equal(state.Active) {
		if _, ok := call(ctx, r.client, "set_member_active", map[string]any{"userId": id, "active": plan.Active.ValueBool()}, nil, d); !ok {
			return
		}
	}
	plan.ID = state.ID
	r.finish(ctx, &plan, d, &resp.State)
}

// Delete deactivates the member and moves them to Unassigned: there is no
// delete off the portal, and a deactivated account keeps its history and can
// be reactivated.
func (r *memberResource) Delete(ctx context.Context, req resource.DeleteRequest, resp *resource.DeleteResponse) {
	var state memberModel
	resp.Diagnostics.Append(req.State.Get(ctx, &state)...)
	if resp.Diagnostics.HasError() {
		return
	}
	warnManaged := func(owner string) {
		idp := managedByLabel(owner)
		resp.Diagnostics.AddWarning("Member left to "+idp,
			state.Email.ValueString()+" is written by "+idp+" through SCIM, so Terraform forgets the resource without deactivating the account. Remove them in "+idp+" to deactivate them here.")
	}
	if known(state.ManagedBy) {
		warnManaged(state.ManagedBy.ValueString())
		return
	}
	// Even an inactive manual account in a saved plan may have been
	// reactivated or adopted by SCIM. Check again if the write is refused.
	forget := func(read *orgUserRead) bool {
		if read == nil || read.Deleted || !read.IsActive {
			return true
		}
		if read.ManagedBy != nil {
			warnManaged(*read.ManagedBy)
			return true
		}
		return false
	}
	id := state.ID.ValueString()
	read, err := r.byID(ctx, id)
	if err != nil {
		resp.Diagnostics.AddError("AI Reserve get_org_user failed", err.Error())
		return
	}
	// A deactivated member still counts as a member of their team, and the
	// server refuses to delete a team that has one. Without this a destroy of a
	// member and the team they were placed on fails at the team.
	leaveTeam := func(read *orgUserRead) {
		if read == nil || read.Deleted || read.ManagedBy != nil || read.TeamID == nil {
			return
		}
		if _, err := r.client.Call(ctx, "assign_member_team", map[string]any{"userId": id, "teamId": nil}, nil); err != nil && !admin.IsNotFound(err) {
			resp.Diagnostics.AddWarning("Member left on their team",
				state.Email.ValueString()+" is deactivated but could not be moved to Unassigned ("+err.Error()+"). Their team cannot be deleted until they are moved.")
		}
	}
	if forget(read) {
		leaveTeam(read)
		return
	}
	_, err = r.client.Call(ctx, "set_member_active", map[string]any{"userId": id, "active": false}, nil)
	if err == nil {
		leaveTeam(read)
		return
	}
	if admin.IsNotFound(err) {
		return
	}
	if read, readErr := r.byID(ctx, id); readErr == nil && forget(read) {
		return
	}
	resp.Diagnostics.AddError("AI Reserve set_member_active failed", err.Error())
}

func (r *memberResource) ImportState(ctx context.Context, req resource.ImportStateRequest, resp *resource.ImportStateResponse) {
	resource.ImportStatePassthroughID(ctx, path.Root("id"), req, resp)
}
