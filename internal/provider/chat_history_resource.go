package provider

import (
	"context"
	"encoding/json"
	"strconv"

	"github.com/hashicorp/terraform-plugin-framework-validators/stringvalidator"
	"github.com/hashicorp/terraform-plugin-framework/attr"
	"github.com/hashicorp/terraform-plugin-framework/diag"
	"github.com/hashicorp/terraform-plugin-framework/path"
	"github.com/hashicorp/terraform-plugin-framework/resource"
	"github.com/hashicorp/terraform-plugin-framework/resource/schema"
	"github.com/hashicorp/terraform-plugin-framework/resource/schema/planmodifier"
	"github.com/hashicorp/terraform-plugin-framework/resource/schema/stringdefault"
	"github.com/hashicorp/terraform-plugin-framework/resource/schema/stringplanmodifier"
	"github.com/hashicorp/terraform-plugin-framework/schema/validator"
	"github.com/hashicorp/terraform-plugin-framework/types"

	"github.com/Audacity-Investments/terraform-provider-aireserve/internal/admin"
)

// chatHistoryRead is a get_*_chat_history payload. `own.daysKept` is a
// number or one of "inherit" / "keep", so it is decoded raw.
type chatHistoryRead struct {
	Own struct {
		ChatHistory string          `json:"chatHistory"`
		DaysKept    json.RawMessage `json:"daysKept"`
		Exceptions  []string        `json:"exceptions"`
	} `json:"own"`
	Inherited chatHistorySetting `json:"inherited"`
	Applies   chatHistorySetting `json:"applies"`
}

type chatHistorySetting struct {
	ChatHistory bool   `json:"chatHistory"`
	DaysKept    *int64 `json:"daysKept"`
}

type chatHistoryModel struct {
	ID          types.String `tfsdk:"id"`
	ChatHistory types.String `tfsdk:"chat_history"`
	DaysKept    types.String `tfsdk:"days_kept"`
	Exceptions  types.List   `tfsdk:"exceptions"`
	Applies     types.Object `tfsdk:"applies"`
}

type chatHistoryApplies struct {
	ChatHistory types.Bool  `tfsdk:"chat_history"`
	DaysKept    types.Int64 `tfsdk:"days_kept"`
}

var chatHistoryAppliesTypes = map[string]attr.Type{
	"chat_history": types.BoolType,
	"days_kept":    types.Int64Type,
}

// daysKeptString renders own.daysKept as the string the attribute holds:
// "inherit", "keep" or the number.
func daysKeptString(raw json.RawMessage) string {
	var s string
	if err := json.Unmarshal(raw, &s); err == nil {
		return s
	}
	var n int64
	if err := json.Unmarshal(raw, &n); err == nil {
		return strconv.FormatInt(n, 10)
	}
	return "inherit"
}

// daysKeptInput turns the attribute into the op's value: the number, or the word.
func daysKeptInput(value string) any {
	if n, err := strconv.ParseInt(value, 10, 64); err == nil {
		return n
	}
	return value
}

func (m *chatHistoryModel) set(ctx context.Context, scopeID string, read *chatHistoryRead, diags *diag.Diagnostics) {
	m.ID = types.StringValue(scopeID)
	m.ChatHistory = types.StringValue(read.Own.ChatHistory)
	m.DaysKept = types.StringValue(daysKeptString(read.Own.DaysKept))
	exceptions := read.Own.Exceptions
	if exceptions == nil {
		exceptions = []string{}
	}
	m.Exceptions = stringList(exceptions)
	m.Applies = objectOf(ctx, chatHistoryAppliesTypes, chatHistoryApplies{
		ChatHistory: types.BoolValue(read.Applies.ChatHistory),
		DaysKept:    int64OrNull(read.Applies.DaysKept),
	}, diags)
}

type chatHistoryScope struct {
	suffix, idAttr, idParam, getOp, setOp, description, idHelp string
}

var chatHistoryScopes = []chatHistoryScope{
	{
		suffix: "team_chat_history", idAttr: "team_id", idParam: "teamId",
		getOp: "get_team_chat_history", setOp: "set_team_chat_history",
		description: "A team's chat history setting (`get_team_chat_history`, `set_team_chat_history`), for the " +
			"team, its sub-teams and everyone in them.",
		idHelp: "The team (`aireserve_team.x.id`).",
	},
	{
		suffix: "member_chat_history", idAttr: "user_id", idParam: "userId",
		getOp: "get_member_chat_history", setOp: "set_member_chat_history",
		description: "One member's chat history setting (`get_member_chat_history`, `set_member_chat_history`).",
		idHelp:      "The member (`aireserve_member.x.id`).",
	},
}

func newChatHistoryResources() []func() resource.Resource {
	out := make([]func() resource.Resource, 0, len(chatHistoryScopes))
	for _, scope := range chatHistoryScopes {
		scope := scope
		out = append(out, func() resource.Resource { return &chatHistoryResource{scope: scope} })
	}
	return out
}

type chatHistoryResource struct {
	scope  chatHistoryScope
	client *admin.Client
}

var (
	_ resource.Resource                = (*chatHistoryResource)(nil)
	_ resource.ResourceWithConfigure   = (*chatHistoryResource)(nil)
	_ resource.ResourceWithImportState = (*chatHistoryResource)(nil)
)

func (r *chatHistoryResource) Metadata(_ context.Context, req resource.MetadataRequest, resp *resource.MetadataResponse) {
	resp.TypeName = req.ProviderTypeName + "_" + r.scope.suffix
}

// Numeric days must round-trip through the API's integer representation.
type daysKeptValidator struct{}

func (daysKeptValidator) Description(context.Context) string {
	return "inherit, keep, or a number of days from 1 to 3650 without a sign or leading zeros"
}
func (v daysKeptValidator) MarkdownDescription(ctx context.Context) string { return v.Description(ctx) }
func (daysKeptValidator) ValidateString(_ context.Context, req validator.StringRequest, resp *validator.StringResponse) {
	if !known(req.ConfigValue) {
		return
	}
	s := req.ConfigValue.ValueString()
	if s == "inherit" || s == "keep" {
		return
	}
	n, err := strconv.ParseInt(s, 10, 64)
	if err != nil || n < 1 || n > 3650 || strconv.FormatInt(n, 10) != s {
		resp.Diagnostics.AddAttributeError(req.Path, "Invalid days_kept", "Use `inherit`, `keep`, or a whole number from 1 to 3650 without a sign or leading zeros.")
	}
}

func (r *chatHistoryResource) Schema(_ context.Context, _ resource.SchemaRequest, resp *resource.SchemaResponse) {
	resp.Schema = schema.Schema{
		MarkdownDescription: r.scope.description + " Settings flow down from the organization through the teams " +
			"to the person; a level may only tighten (history off, or fewer days). Only an organization admin " +
			"loosens, as an exception stored at that level and listed in `exceptions`. The organization's own " +
			"off switch is absolute. Every apply sends both values. Destroying the resource sets both to " +
			"`inherit`. One per scope; import by the scope's id.",
		Attributes: map[string]schema.Attribute{
			"id": schema.StringAttribute{
				MarkdownDescription: "The scope's id.",
				Computed:            true,
				PlanModifiers:       []planmodifier.String{stringplanmodifier.UseStateForUnknown()},
			},
			r.scope.idAttr: schema.StringAttribute{
				MarkdownDescription: r.scope.idHelp,
				Required:            true,
				PlanModifiers:       []planmodifier.String{stringplanmodifier.RequiresReplace()},
				Validators:          []validator.String{stringvalidator.LengthAtLeast(1)},
			},
			"chat_history": schema.StringAttribute{
				MarkdownDescription: "`off` stops storing new chat; `on` turns it back on under a level that has it " +
					"off (organization admins only, an exception); `inherit` (the default) clears this level's choice.",
				Optional:   true,
				Computed:   true,
				Default:    stringdefault.StaticString("inherit"),
				Validators: []validator.String{stringvalidator.OneOf("inherit", "off", "on")},
			},
			"days_kept": schema.StringAttribute{
				MarkdownDescription: "Days stored chat is kept before the daily purge deletes it, `1` to `3650` without a sign or leading zeros; " +
					"`keep` keeps it until deleted (an exception); `inherit` (the default) clears this level's days.",
				Optional:   true,
				Computed:   true,
				Default:    stringdefault.StaticString("inherit"),
				Validators: []validator.String{daysKeptValidator{}},
			},
			"exceptions": schema.ListAttribute{
				MarkdownDescription: "The fields an organization admin set looser than the level above: `chatHistory`, `daysKept`.",
				ElementType:         types.StringType,
				Computed:            true,
			},
			"applies": schema.SingleNestedAttribute{
				MarkdownDescription: "What applies at this level.",
				Computed:            true,
				Attributes: map[string]schema.Attribute{
					"chat_history": schema.BoolAttribute{MarkdownDescription: "True when chat is stored.", Computed: true},
					"days_kept":    schema.Int64Attribute{MarkdownDescription: "Days kept; null = until deleted.", Computed: true},
				},
			},
		},
	}
}

func (r *chatHistoryResource) Configure(_ context.Context, req resource.ConfigureRequest, resp *resource.ConfigureResponse) {
	r.client = clientFrom(req.ProviderData, &resp.Diagnostics)
}

func (r *chatHistoryResource) apply(ctx context.Context, plan *chatHistoryModel, scopeID string, diags *diag.Diagnostics) bool {
	input := map[string]any{
		r.scope.idParam: scopeID,
		"chatHistory":   plan.ChatHistory.ValueString(),
		"daysKept":      daysKeptInput(plan.DaysKept.ValueString()),
	}
	var read chatHistoryRead
	if _, ok := call(ctx, r.client, r.scope.setOp, input, &read, diags); !ok {
		return false
	}
	plan.set(ctx, scopeID, &read, diags)
	return !diags.HasError()
}

func (r *chatHistoryResource) Create(ctx context.Context, req resource.CreateRequest, resp *resource.CreateResponse) {
	var plan chatHistoryModel
	scopeID := scopedGet(ctx, req.Plan, r.scope.idAttr, &plan, &resp.Diagnostics)
	if resp.Diagnostics.HasError() {
		return
	}
	if !r.apply(ctx, &plan, scopeID, &resp.Diagnostics) {
		return
	}
	scopedSet(ctx, &resp.State, schemaAttrTypes(ctx, resp.State.Schema), r.scope.idAttr, scopeID, &plan, &resp.Diagnostics)
}

func (r *chatHistoryResource) Read(ctx context.Context, req resource.ReadRequest, resp *resource.ReadResponse) {
	var state chatHistoryModel
	scopeID := scopedGet(ctx, req.State, r.scope.idAttr, &state, &resp.Diagnostics)
	if resp.Diagnostics.HasError() {
		return
	}
	var read chatHistoryRead
	_, err := r.client.Call(ctx, r.scope.getOp, map[string]any{r.scope.idParam: scopeID}, &read)
	if admin.IsNotFound(err) {
		resp.State.RemoveResource(ctx)
		return
	}
	if err != nil {
		resp.Diagnostics.AddError("AI Reserve "+r.scope.getOp+" failed", err.Error())
		return
	}
	state.set(ctx, scopeID, &read, &resp.Diagnostics)
	scopedSet(ctx, &resp.State, schemaAttrTypes(ctx, resp.State.Schema), r.scope.idAttr, scopeID, &state, &resp.Diagnostics)
}

func (r *chatHistoryResource) Update(ctx context.Context, req resource.UpdateRequest, resp *resource.UpdateResponse) {
	var plan chatHistoryModel
	scopeID := scopedGet(ctx, req.Plan, r.scope.idAttr, &plan, &resp.Diagnostics)
	if resp.Diagnostics.HasError() {
		return
	}
	if !r.apply(ctx, &plan, scopeID, &resp.Diagnostics) {
		return
	}
	scopedSet(ctx, &resp.State, schemaAttrTypes(ctx, resp.State.Schema), r.scope.idAttr, scopeID, &plan, &resp.Diagnostics)
}

// Delete clears this level's choices: both values `inherit`.
func (r *chatHistoryResource) Delete(ctx context.Context, req resource.DeleteRequest, resp *resource.DeleteResponse) {
	var state chatHistoryModel
	scopeID := scopedGet(ctx, req.State, r.scope.idAttr, &state, &resp.Diagnostics)
	if resp.Diagnostics.HasError() {
		return
	}
	input := map[string]any{r.scope.idParam: scopeID, "chatHistory": "inherit", "daysKept": "inherit"}
	_, err := r.client.Call(ctx, r.scope.setOp, input, nil)
	if err != nil && !admin.IsNotFound(err) {
		resp.Diagnostics.AddError("AI Reserve "+r.scope.setOp+" failed", err.Error())
	}
}

func (r *chatHistoryResource) ImportState(ctx context.Context, req resource.ImportStateRequest, resp *resource.ImportStateResponse) {
	resource.ImportStatePassthroughID(ctx, path.Root("id"), req, resp)
	resp.Diagnostics.Append(resp.State.SetAttribute(ctx, path.Root(r.scope.idAttr), req.ID)...)
}
