package provider

import (
	"context"

	"github.com/hashicorp/terraform-plugin-framework-validators/stringvalidator"
	"github.com/hashicorp/terraform-plugin-framework/datasource"
	"github.com/hashicorp/terraform-plugin-framework/datasource/schema"
	"github.com/hashicorp/terraform-plugin-framework/diag"
	"github.com/hashicorp/terraform-plugin-framework/path"
	"github.com/hashicorp/terraform-plugin-framework/schema/validator"
	"github.com/hashicorp/terraform-plugin-framework/types"

	"github.com/Audacity-Investments/terraform-provider-aireserve/internal/admin"
)

// All five guardrail reads share the same level report. Keep a nullable
// declaration distinct from the effective policy, even for inherited levels.
type guardrailLevel struct {
	Scope         types.String `tfsdk:"scope"`
	Declared      types.Object `tfsdk:"declared"`
	Effective     types.Object `tfsdk:"effective"`
	EffectiveFrom types.Object `tfsdk:"effective_from"`
	Inherits      types.Bool   `tfsdk:"inherits"`
}

func guardrailLevelOf(ctx context.Context, read *guardrailsRead, diags *diag.Diagnostics) guardrailLevel {
	d := read.Declared
	return guardrailLevel{
		Scope: types.StringValue(read.Scope), Inherits: types.BoolValue(read.Inherits),
		Declared: objectOf(ctx, guardrailsEffectiveTypes, guardrailsEffective{
			Secrets: stringOrNull(d.Secrets), Pii: stringOrNull(d.Pii), Injection: stringOrNull(d.Injection),
			InjectionAllowlist: stringList(d.InjectionAllowlist),
		}, diags),
		Effective: effectiveOf(ctx, read, diags), EffectiveFrom: effectiveFromOf(ctx, read, diags),
	}
}

func guardrailLevelAttributes() map[string]schema.Attribute {
	modes := func() map[string]schema.Attribute {
		return map[string]schema.Attribute{"secrets": cString(""), "pii": cString(""), "injection": cString("")}
	}
	policy := func(description string) schema.SingleNestedAttribute {
		fields := modes()
		fields["injection_allowlist"] = cStrings("Prompt injection allowlist phrases.")
		return schema.SingleNestedAttribute{Computed: true, MarkdownDescription: description, Attributes: fields}
	}
	return map[string]schema.Attribute{
		"scope":     cString("`organization`, `team`, `member` or `key`."),
		"inherits":  cBool("Whether any category inherits its mode from above."),
		"declared":  policy("Local declarations. A null category means this level does not set a mode."),
		"effective": policy("Modes that apply to requests, including inherited phrases."),
		"effective_from": schema.SingleNestedAttribute{Computed: true, Attributes: modes(),
			MarkdownDescription: "The scope that set each effective mode."},
	}
}

func newGuardrailsDataSource() datasource.DataSource {
	type lookup struct {
		ID       types.String `tfsdk:"id"`
		TeamID   types.String `tfsdk:"team_id"`
		UserID   types.String `tfsdk:"user_id"`
		APIKeyID types.String `tfsdk:"api_key_id"`
		guardrailLevel
	}
	attrs := guardrailLevelAttributes()
	attrs["id"] = cString("The target ID, or `organization`.")
	for _, scope := range guardrailsScopes {
		var conflicts []path.Expression
		for _, other := range guardrailsScopes {
			if scope.idAttr != other.idAttr {
				conflicts = append(conflicts, path.MatchRoot(other.idAttr))
			}
		}
		attrs[scope.idAttr] = schema.StringAttribute{
			Optional: true, MarkdownDescription: scope.idHelp,
			Validators: []validator.String{stringvalidator.LengthAtLeast(1), stringvalidator.ConflictsWith(conflicts...)},
		}
	}
	return &lookupDataSource[lookup]{
		suffix: "guardrails", attributes: attrs,
		description: "Effective request guardrails and their source. Omit all selectors for the organization " +
			"(`get_org_guardrails`), or specify one team, member or API key (`get_team_guardrails`, " +
			"`get_member_guardrails`, `get_api_key_guardrails`). Includes targets with no local policy.",
		read: func(ctx context.Context, client *admin.Client, m *lookup, diags *diag.Diagnostics) {
			op, input := "get_org_guardrails", map[string]any{}
			m.ID = types.StringValue(organizationID)
			targets := map[string]types.String{"team_id": m.TeamID, "user_id": m.UserID, "api_key_id": m.APIKeyID}
			for _, scope := range guardrailsScopes {
				if id := targets[scope.idAttr]; known(id) {
					op, m.ID = scope.getOp, id
					input[scope.idParam] = id.ValueString()
				}
			}
			var read guardrailsRead
			if _, ok := call(ctx, client, op, input, &read, diags); ok {
				m.guardrailLevel = guardrailLevelOf(ctx, &read, diags)
			}
		},
	}
}

type guardrailRuleMetadata struct {
	Kind      string  `json:"kind" tfsdk:"kind"`
	ID        string  `json:"id" tfsdk:"id"`
	Name      string  `json:"name" tfsdk:"name"`
	Team      *string `json:"team" tfsdk:"team"`
	Owner     *string `json:"owner" tfsdk:"owner"`
	UpdatedAt string  `json:"updatedAt" tfsdk:"updated_at"`
}

type guardrailRuleRow struct {
	guardrailRuleMetadata
	guardrailLevel
}

type guardrailRulesListModel struct {
	ID           string             `tfsdk:"id"`
	Organization guardrailLevel     `tfsdk:"organization"`
	Rules        []guardrailRuleRow `tfsdk:"rules"`
	TotalCount   int64              `tfsdk:"total_count"`
}

func guardrailRuleAttributes() map[string]schema.Attribute {
	attrs := guardrailLevelAttributes()
	attrs["kind"] = cString("`team`, `person` or `key`.")
	attrs["id"] = cString("Team, user or API key ID.")
	attrs["name"] = cString("Target display name.")
	attrs["team"] = cString("Member's or team key's team, when assigned.")
	attrs["owner"] = cString("Personal key's owner, when applicable.")
	attrs["updated_at"] = cString("When the local declarations last changed.")
	return attrs
}

var guardrailRulesDataSource = &listDataSource{
	suffix:      "guardrail_rules",
	description: "The organization's guardrails and every team, member and API key that declares its own rules (`list_guardrail_rules`, all pages).",
	attributes: map[string]schema.Attribute{
		"organization": schema.SingleNestedAttribute{Computed: true, Attributes: guardrailLevelAttributes()},
		"rules":        cRows("Declarations below the organization and the policy that applies to each.", guardrailRuleAttributes()),
		"total_count":  cInt("Number of targets below the organization with their own rules."),
	},
	read: func(ctx context.Context, client *admin.Client, diags *diag.Diagnostics) any {
		model := guardrailRulesListModel{ID: organizationID, Rules: []guardrailRuleRow{}}
		inventory := ruleInventory{op: "list_guardrail_rules"}
		for page := int64(1); ; page++ {
			var read struct {
				rulePage
				Organization guardrailsRead `json:"organization"`
				Rules        []struct {
					guardrailRuleMetadata
					guardrailsRead
				} `json:"rules"`
			}
			if _, ok := call(ctx, client, inventory.op, map[string]any{"page": page}, &read, diags); !ok {
				return nil
			}
			if !inventory.checkPage(page, read.rulePage, len(read.Rules), diags) {
				return nil
			}
			model.Organization = guardrailLevelOf(ctx, &read.Organization, diags)
			model.TotalCount = read.TotalCount
			for _, row := range read.Rules {
				if !inventory.add(row.Kind, row.ID, diags) {
					return nil
				}
				model.Rules = append(model.Rules, guardrailRuleRow{row.guardrailRuleMetadata, guardrailLevelOf(ctx, &row.guardrailsRead, diags)})
			}
			if !read.Truncated {
				return &model
			}
		}
	},
}
