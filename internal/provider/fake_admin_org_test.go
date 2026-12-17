package provider

import (
	"bytes"
	"encoding/json"
	"fmt"
	"slices"
	"strings"
)

// fakeOrg is the organization-level state the fake admin keeps for the
// resources beyond teams, keys and destinations: spend caps, customer
// budgets, provider credentials, model policies, data rules, chat history,
// branding, routing and members. Each op's reply mirrors the server's own
// idempotence and refusal rules (see the monorepo domain files).
type fakeOrg struct {
	userCaps      map[string]*fakeUserCap
	customers     map[string]*fakeCustomerBudget
	clientCap     *float64
	unassignedCap *float64
	providerKeys  map[string]string // workspace/provider (or bare provider in default) → key
	keyPolicies   map[string]map[string]any
	cloudAccounts map[string]*fakeCloudAccount
	keyUsage      []map[string]any
	policies      map[string]map[string]any // "team:<id>" → policy lists (nil entry = inherits)
	dataRules     map[string]map[string]string
	chatHistory   map[string]*fakeChatHistory
	whitelabeling bool
	windowTitle   *string
	defaultModel  *string
	preference    map[string]any
	tier          map[string]any
	routerModels  []string
	routerBlocked []string
	tuning        map[string]any
	instructions  *string
	byoEndpoint   map[string]any
	users         map[string]*fakeUser
	providerKeyNF bool // remove_provider_key answers not_found for a missing key (the later server)
	overPromised  bool // team budgets promise more than the wallet holds: clearing the cap is refused
}

type fakeUserCap struct {
	CapUsd float64
	fakeRateLimits
}

type fakeCustomerBudget struct {
	AmountUsd  float64
	Period     string
	HardStop   bool
	Thresholds []float64
	StartsAt   *string
}

type fakeCloudAccount struct {
	AuthKind, Host, Secret string
	Location, Region       *string
	AccessKeyID            *string
	Verified               bool
}

type fakeChatHistory struct {
	History  string // "inherit" | "off" | "on"
	DaysKept any    // "inherit" | "keep" | float64
}

type fakeUser struct {
	ID, Email, Role string
	Name            *string
	TeamID          *string
	Active, Deleted bool
	// ManagedBy names the identity provider that writes this person through
	// SCIM (AIR-1878); MappedTeam says a group mapping placed them on their team.
	ManagedBy  *string
	MappedTeam bool
}

func newFakeOrg() *fakeOrg {
	return &fakeOrg{
		userCaps:      map[string]*fakeUserCap{},
		customers:     map[string]*fakeCustomerBudget{},
		providerKeys:  map[string]string{},
		keyPolicies:   map[string]map[string]any{},
		cloudAccounts: map[string]*fakeCloudAccount{},
		policies:      map[string]map[string]any{},
		dataRules:     map[string]map[string]string{},
		chatHistory:   map[string]*fakeChatHistory{},
		preference: map[string]any{
			"preset": "balanced", "weights": map[string]any{"price": 34, "latency": 33, "reliability": 33},
			"pinnedProvider": nil, "providerShares": nil, "excludedProviders": []string{}, "keepConversationOnProvider": true,
		},
		routerModels:  []string{},
		routerBlocked: []string{},
		users:         map[string]*fakeUser{},
	}
}

const fakeNow = "2026-12-10T00:00:00.000Z"

var fakeProviderNames = map[string]string{"openai": "OpenAI", "anthropic": "Anthropic", "grok": "xAI", "deepseek": "DeepSeek", "kimi": "Moonshot"}
var fakePlatformNames = map[string]string{"vertex": "Google Cloud Vertex AI", "azure-foundry": "Azure AI Foundry", "bedrock": "Amazon Bedrock"}

func strs(in map[string]any, key string) ([]string, bool) {
	raw, ok := in[key].([]any)
	if !ok {
		return nil, false
	}
	out := make([]string, 0, len(raw))
	for _, v := range raw {
		out = append(out, fmt.Sprint(v))
	}
	return out, true
}

func fakeCredentialSlot(in map[string]any, slug string) string {
	if workspace := str(in, "workspaceId"); workspace != "" {
		return workspace + "/" + slug
	}
	return slug
}

func fakeCredentialParts(slot string) (workspace, slug string) {
	if workspace, slug, ok := strings.Cut(slot, "/"); ok {
		return workspace, slug
	}
	return "", slot
}

// Omitting policy entirely on set_provider_key preserves the stored policy.
// If supplied, require all five fields so the fake catches partial resets.
func (f *fakeAdmin) providerPolicy(slot string, in map[string]any, required bool) string {
	fields := []string{"enabled", "allowedTeamIds", "allowedApiKeyIds", "allowedUserIds", "allowedModels"}
	if expected, present := in["expectedPolicy"]; present {
		key, exists := f.org.providerKeys[slot]
		if !exists || in["createOnly"] == true {
			return "The expected policy requires an existing key"
		}
		view := f.org.providerKeyView(slot, key)
		live := map[string]any{}
		for _, field := range fields {
			live[field] = view[field]
		}
		// JSON treats seeded []string and wire []any the same.
		got, _ := json.Marshal(live)
		want, _ := json.Marshal(expected)
		if !bytes.Equal(got, want) {
			return "The provider key policy changed. Refresh and review a new plan."
		}
	}
	policy := map[string]any{}
	for _, k := range fields {
		if v, ok := in[k]; ok {
			if values, ok := v.([]any); ok && len(values) == 0 {
				return k + " cannot be empty"
			}
			policy[k] = v
		}
	}
	if len(policy) == 0 && !required {
		return ""
	}
	if _, ok := policy["enabled"].(bool); !ok || len(policy) != 5 {
		return "expected enabled and all four filters"
	}
	ids, _ := strs(in, "allowedApiKeyIds")
	for _, id := range ids {
		if k := f.keys[id]; k == nil || !k.inWorkspace(str(in, "workspaceId")) {
			return "Allowed API keys must belong to this workspace"
		}
	}
	f.org.keyPolicies[slot] = policy
	return ""
}

func (o *fakeOrg) providerKeyView(slot, key string) map[string]any {
	workspace, provider := fakeCredentialParts(slot)
	row := map[string]any{
		"workspaceId": nil,
		"provider":    provider, "providerName": fakeProviderNames[provider], "keySuffix": fakeSuffix(key), "updatedAt": fakeNow,
		"enabled": true, "allowedTeamIds": nil, "allowedApiKeyIds": nil, "allowedUserIds": nil, "allowedModels": nil,
	}
	if workspace != "" {
		row["workspaceId"] = workspace
	}
	for k, v := range o.keyPolicies[slot] {
		row[k] = v
	}
	return row
}

// policyView renders a stored policy as the server's `policy` object.
func policyView(p map[string]any) map[string]any {
	nonEmpty := func(k string) []string {
		if v, ok := strs(p, k); ok && len(v) > 0 {
			return v
		}
		return nil
	}
	list := func(k string) []string {
		if v := nonEmpty(k); v != nil {
			return v
		}
		return []string{}
	}
	allow := func(k string) any {
		if v := nonEmpty(k); v != nil {
			return v
		}
		return nil
	}
	view := map[string]any{
		"allowedModels": allow("allowedModels"), "blockedModels": list("blockedModels"),
		"allowedProviders": allow("allowedProviders"), "blockedProviders": list("blockedProviders"),
	}
	// The maker lists are present only when the policy has a maker rule.
	if nonEmpty("allowedMakers") != nil || nonEmpty("blockedMakers") != nil {
		view["allowedMakers"], view["blockedMakers"] = allow("allowedMakers"), list("blockedMakers")
	}
	return view
}

func policyIsOpen(p map[string]any) bool {
	for _, k := range []string{"allowedModels", "blockedModels", "allowedProviders", "blockedProviders", "allowedMakers", "blockedMakers"} {
		if v, ok := strs(p, k); ok && len(v) > 0 {
			return false
		}
	}
	return true
}

func (f *fakeAdmin) setPolicy(scope string, in map[string]any) reply {
	if policyIsOpen(in) {
		delete(f.org.policies, scope)
		return executed("inherits", map[string]any{"inherits": true, "policy": policyView(nil)})
	}
	f.org.policies[scope] = in
	return executed("updated", map[string]any{"inherits": false, "policy": policyView(in)})
}

func (f *fakeAdmin) getPolicy(scope string) reply {
	p, ok := f.org.policies[scope]
	return executed("policy", map[string]any{"inherits": !ok, "policy": policyView(p), "inherited": policyView(nil)})
}

func dataRulesView(own map[string]string) map[string]any {
	ownView, applies := map[string]any{}, map[string]any{}
	for _, name := range dataRuleSwitches {
		v := own[name]
		if v == "" {
			v = "inherit"
		}
		ownView[name] = v
		applies[name] = v == "on"
	}
	return map[string]any{"_note": "n", "own": ownView, "inherited": map[string]any{}, "applies": applies}
}

func (f *fakeAdmin) setDataRules(scope string, in map[string]any) reply {
	own := f.org.dataRules[scope]
	if own == nil {
		own = map[string]string{}
	}
	changed := []string{}
	said := false
	for _, name := range dataRuleSwitches {
		v, ok := in[name].(string)
		if !ok {
			continue
		}
		said = true
		if v != "on" && v != "inherit" {
			return refused(400, "invalid_input", name+": Invalid enum value")
		}
		if own[name] != v && !(own[name] == "" && v == "inherit") {
			changed = append(changed, name)
		}
		own[name] = v
	}
	if !said {
		return refused(400, "invalid_input", "Say which rule to change.")
	}
	f.org.dataRules[scope] = own
	data := dataRulesView(own)
	data["changed"] = changed
	return executed("Data rules updated", data)
}

func chatHistoryView(h *fakeChatHistory) map[string]any {
	if h == nil {
		h = &fakeChatHistory{History: "inherit", DaysKept: "inherit"}
	}
	on := h.History != "off"
	var days any = float64(30)
	if h.DaysKept == "keep" {
		days = nil
	} else if n, ok := h.DaysKept.(float64); ok {
		days = n
	}
	exceptions := []string{}
	if h.History == "on" {
		exceptions = append(exceptions, "chatHistory")
	}
	if h.DaysKept == "keep" {
		exceptions = append(exceptions, "daysKept")
	}
	return map[string]any{
		"own":       map[string]any{"chatHistory": h.History, "daysKept": h.DaysKept, "exceptions": exceptions},
		"inherited": map[string]any{"chatHistory": true, "daysKept": 30},
		"applies":   map[string]any{"chatHistory": on, "daysKept": days},
	}
}

func (f *fakeAdmin) setChatHistory(scope string, in map[string]any) reply {
	h := f.org.chatHistory[scope]
	if h == nil {
		h = &fakeChatHistory{History: "inherit", DaysKept: "inherit"}
	}
	_, hasHistory := in["chatHistory"]
	_, hasDays := in["daysKept"]
	if !hasHistory && !hasDays {
		return refused(400, "invalid_input", "Say what to change: chatHistory, daysKept, or both.")
	}
	changed := false
	if hasHistory {
		v, _ := in["chatHistory"].(string)
		if v != "inherit" && v != "off" && v != "on" {
			return refused(400, "invalid_input", "chatHistory: Invalid enum value")
		}
		changed = changed || h.History != v
		h.History = v
	}
	if hasDays {
		switch v := in["daysKept"].(type) {
		case string:
			if v != "inherit" && v != "keep" {
				return refused(400, "invalid_input", "daysKept: Invalid enum value")
			}
			changed = changed || h.DaysKept != v
			h.DaysKept = v
		case float64:
			if v < 1 || v > 3650 {
				return refused(400, "invalid_input", "daysKept: out of range")
			}
			changed = changed || h.DaysKept != v
			h.DaysKept = v
		}
	}
	f.org.chatHistory[scope] = h
	data := chatHistoryView(h)
	data["changed"] = changed
	return executed("saved", data)
}

func (f *fakeAdmin) tierView() any {
	if f.org.tier == nil {
		return nil
	}
	return f.org.tier
}

func (f *fakeAdmin) byoView() any {
	if f.org.byoEndpoint == nil {
		return nil
	}
	return map[string]any{
		"url": f.org.byoEndpoint["endpointUrl"], "method": f.org.byoEndpoint["method"],
		"tuneWith": f.org.byoEndpoint["tuneWith"], "validatedAt": fakeNow,
	}
}

func (f *fakeAdmin) userView(u *fakeUser) map[string]any {
	var team any
	if u.TeamID != nil {
		if t, ok := f.teams[*u.TeamID]; ok {
			team = t.Name
		}
	}
	var teamID any
	if u.TeamID != nil {
		teamID = *u.TeamID
	}
	var managedBy any
	if u.ManagedBy != nil {
		managedBy = *u.ManagedBy
	}
	return map[string]any{
		"id": u.ID, "name": u.Name, "email": u.Email, "role": u.Role, "isActive": u.Active, "deleted": u.Deleted,
		"teamId": teamID, "teamName": team, "managedBy": managedBy,
	}
}

// The paged inventory operations return at most 25 records in stable order.
func inventoryPage(in map[string]any, field string, rows []map[string]any) map[string]any {
	slices.SortFunc(rows, func(a, b map[string]any) int { return strings.Compare(str(a, "id"), str(b, "id")) })
	n, _ := num(in, "page")
	page := max(1, int(n))
	start := min((page-1)*25, len(rows))
	end := min(start+25, len(rows))
	return map[string]any{"_note": "n", field: rows[start:end], "totalCount": len(rows), "page": page, "truncated": end < len(rows)}
}

// dispatchOrg answers the organization-level ops; false for an op it does not know.
func (f *fakeAdmin) dispatchOrg(op string, in map[string]any) (reply, bool) {
	o := f.org
	switch op {
	case "get_client_api_key_usage":
		total := len(o.keyUsage)
		keys := append([]map[string]any{}, o.keyUsage[:min(total, 25)]...)
		return executed("Usage", map[string]any{"keys": keys, "totalCount": total, "truncated": total > 25}), true
	// --- user spend caps ---
	case "set_user_spend_cap":
		u, ok := o.users[str(in, "userId")]
		if !ok || u.Deleted {
			return refused(400, "invalid_input", "No member with that id is visible to you"), true
		}
		cap, _ := num(in, "budgetLimitUsd")
		if cap > 0 && u.TeamID != nil {
			if t := f.teams[*u.TeamID]; t != nil && t.AllocationUsd == nil {
				return failed("Set the team's budget first"), true
			}
		}
		row := &fakeUserCap{CapUsd: cap}
		if problem := row.replace(in); problem != "" {
			return refused(400, "invalid_input", problem), true
		}
		o.userCaps[u.ID] = row
		out := map[string]any{"capUsd": cap}
		row.view(out)
		return executed("cap set", out), true
	case "remove_user_spend_cap":
		u, ok := o.users[str(in, "userId")]
		if !ok {
			return refused(400, "invalid_input", "No member with that id is visible to you"), true
		}
		_, had := o.userCaps[u.ID]
		delete(o.userCaps, u.ID)
		return executed("cap removed", map[string]any{"removed": had}), true
	case "get_user_spend_cap":
		id := str(in, "userId")
		if _, ok := o.users[id]; !ok {
			return refused(400, "invalid_input", "No member with that id is visible to you"), true
		}
		c, ok := o.userCaps[id]
		if !ok {
			return notFound("No spend cap exists for that user in this organization"), true
		}
		return executed("cap", c.capView(id)), true
	case "list_user_spend_caps":
		caps := []map[string]any{}
		for id, c := range o.userCaps {
			if want := str(in, "userId"); want != "" && want != id {
				continue
			}
			caps = append(caps, c.capView(id))
		}
		return executed("caps", map[string]any{"caps": caps}), true

	// --- customer budgets ---
	case "set_customer_budget":
		id := str(in, "endCustomerId")
		if strings.TrimSpace(id) == "" {
			return refused(400, "invalid_input", "Not a valid customer id"), true
		}
		amount, _ := num(in, "amountUsd")
		if amount < 0.01 {
			return refused(400, "invalid_input", "Enter a budget of at least $0.01"), true
		}
		period := str(in, "period")
		b := o.customers[id]
		if b == nil {
			b = &fakeCustomerBudget{HardStop: false, Thresholds: []float64{50, 80, 100}}
		}
		b.AmountUsd, b.Period = amount, period
		if hs, ok := in["hardStop"].(bool); ok {
			b.HardStop = hs
		}
		if raw, ok := in["alertThresholds"].([]any); ok {
			b.Thresholds = nil
			for _, v := range raw {
				b.Thresholds = append(b.Thresholds, v.(float64))
			}
		}
		if s, ok := in["startsAt"].(string); ok {
			if period != "total" {
				return refused(400, "invalid_input", "A start date only fits a project budget"), true
			}
			b.StartsAt = &s
		}
		o.customers[id] = b
		return executed("budget set", f.customerBudgetView(id, b)), true
	case "remove_customer_budget":
		id := str(in, "endCustomerId")
		_, had := o.customers[id]
		delete(o.customers, id)
		return executed("removed", map[string]any{"removed": had}), true
	case "get_customer_budget":
		if id := str(in, "endCustomerId"); id != "" {
			b, ok := o.customers[id]
			if !ok {
				return executed("no budget", map[string]any{"_note": "n", "budgets": []any{}}), true
			}
			return executed("budget", map[string]any{"_note": "n", "budgets": []any{f.customerBudgetView(id, b)}}), true
		}
		budgets := []any{}
		for id, b := range o.customers {
			budgets = append(budgets, f.customerBudgetView(id, b))
		}
		return executed("budgets", map[string]any{"_note": "n", "budgets": budgets}), true

	// --- organization cap + unassigned pool ---
	case "set_client_spend_cap":
		if raw, present := in["capUsd"]; present && raw == nil {
			if o.overPromised {
				return failed("Team budgets still promise more than the wallet holds"), true
			}
			o.clientCap = nil
			return executed("cleared", nil), true
		}
		cap, ok := num(in, "capUsd")
		if !ok || cap < 0 {
			return refused(400, "invalid_input", "capUsd: Expected number"), true
		}
		o.clientCap = &cap
		return executed("set", nil), true
	case "get_client_spend_summary":
		return executed("summary", map[string]any{"capUsd": o.clientCap, "spendUsd": 42.5, "budgetPeriod": "monthly", "budgetResetAt": "2027-01-01T00:00:00.000Z"}), true
	case "set_unassigned_pool_cap":
		cap, ok := num(in, "budgetLimitUsd")
		if !ok || cap < 0 {
			return refused(400, "invalid_input", "budgetLimitUsd: Expected number"), true
		}
		o.unassignedCap = &cap
		return executed("set", nil), true
	case "remove_unassigned_pool_cap":
		for id, c := range o.userCaps {
			if u := o.users[id]; u != nil && u.TeamID == nil && c.CapUsd > 0 {
				return failed("Refused while a member without a team holds a personal spend cap"), true
			}
		}
		had := o.unassignedCap != nil
		o.unassignedCap = nil
		return executed("removed", map[string]any{"removed": had}), true
	case "get_team_allocations":
		teams := []map[string]any{}
		for _, t := range f.teams {
			teams = append(teams, map[string]any{
				"teamId": t.ID, "name": t.Name, "depth": 0, "memberCount": t.MemberCount, "allocatedUsd": t.AllocationUsd, "spendUsd": 12.5,
				"ownUsd": t.AllocationUsd, "teamKeysBudgetUsd": t.TeamKeysBudget, "memberBudgetsUsd": 0, "ownSpendUsd": 12.5, "teamKeySpendUsd": 0,
				"maxAllocationUsd": nil, "walletMaxAllocationUsd": nil, "requiresParentCap": false,
			})
		}
		return executed("allocations", map[string]any{
			"_note": "n", "clientCapUsd": o.clientCap, "clientSpendUsd": 42.5, "budgetPeriod": "monthly", "totalAllocatedUsd": 0,
			"unallocatedPoolUsd": nil, "walletCeiling": nil,
			"unassignedPool": map[string]any{"capUsd": o.unassignedCap, "memberCount": 2, "spendUsd": 1.5, "organizationKeySpendUsd": 0, "removedPeopleAndKeysSpendUsd": 0, "walletMaxAllocationUsd": nil},
			"teams":          teams,
		}), true

	// --- provider keys ---
	case "set_provider_key":
		p, key := str(in, "provider"), str(in, "key")
		if _, ok := fakeProviderNames[p]; !ok {
			return refused(400, "invalid_input", "provider: Invalid enum value"), true
		}
		if len(key) < 8 {
			return refused(400, "invalid_input", "key: String must contain at least 8 character(s)"), true
		}
		slot := fakeCredentialSlot(in, p)
		_, replaced := o.providerKeys[slot]
		if replaced && in["createOnly"] == true {
			return failed("Provider key already exists"), true
		}
		if problem := f.providerPolicy(slot, in, false); problem != "" {
			return refused(400, "invalid_input", problem), true
		}
		o.providerKeys[slot] = key
		saved := o.providerKeyView(slot, key)
		saved["replaced"] = replaced
		return executed("set", saved), true
	case "set_provider_key_policy":
		slot := fakeCredentialSlot(in, str(in, "provider"))
		if _, ok := o.providerKeys[slot]; !ok {
			return notFound("No key stored for this provider"), true
		}
		if _, hasKey := in["key"]; hasKey {
			return refused(400, "invalid_input", "policy updates must not include key"), true
		}
		if problem := f.providerPolicy(slot, in, true); problem != "" {
			return refused(400, "invalid_input", problem), true
		}
		return executed("policy updated", o.providerKeyView(slot, o.providerKeys[slot])), true
	case "remove_provider_key":
		p := str(in, "provider")
		slot := fakeCredentialSlot(in, p)
		_, had := o.providerKeys[slot]
		if !had && o.providerKeyNF {
			return notFound("No " + fakeProviderNames[p] + " key is stored"), true
		}
		delete(o.providerKeys, slot)
		delete(o.keyPolicies, slot)
		return executed("removed", map[string]any{"provider": p, "removed": had}), true
	case "get_provider_key":
		p := str(in, "provider")
		if _, ok := fakeProviderNames[p]; !ok {
			return refused(400, "invalid_input", "provider: Invalid enum value"), true
		}
		slot := fakeCredentialSlot(in, p)
		key, ok := o.providerKeys[slot]
		if !ok {
			return notFound(fmt.Sprintf("No %s provider key is stored for this organization", fakeProviderNames[p])), true
		}
		return executed("key", o.providerKeyView(slot, key)), true
	case "list_provider_keys":
		keys := []map[string]any{}
		for slot, key := range o.providerKeys {
			if workspace, _ := fakeCredentialParts(slot); workspace == str(in, "workspaceId") {
				keys = append(keys, o.providerKeyView(slot, key))
			}
		}
		return executed("keys", map[string]any{"keys": keys, "providers": []any{}, "howItWorks": "h"}), true

	// --- cloud accounts ---
	case "connect_cloud_account":
		platform, kind, secret := str(in, "platform"), str(in, "authKind"), str(in, "secret")
		if _, ok := fakePlatformNames[platform]; !ok {
			return refused(400, "invalid_input", "platform: Invalid enum value"), true
		}
		if secret == "" {
			return refused(400, "invalid_input", "secret: String must contain at least 1 character(s)"), true
		}
		a := &fakeCloudAccount{AuthKind: kind, Secret: secret, Verified: true, Location: strPtr(in, "location"), Region: strPtr(in, "region"), AccessKeyID: strPtr(in, "accessKeyId")}
		switch platform {
		case "vertex":
			if kind != "service-account" {
				return refused(400, "invalid_input", "vertex signs in with service-account"), true
			}
			if a.Location == nil {
				return refused(400, "invalid_input", "vertex with service-account needs location"), true
			}
			a.Host = *a.Location + "-aiplatform.googleapis.com"
		case "azure-foundry":
			host := str(in, "host")
			if host == "" {
				return refused(400, "invalid_input", "azure-foundry with "+kind+" needs host"), true
			}
			a.Host = strings.ToLower(strings.TrimSuffix(strings.TrimPrefix(host, "https://"), "/"))
		case "bedrock":
			if a.Region == nil {
				return refused(400, "invalid_input", "bedrock with "+kind+" needs region"), true
			}
			if kind == "access-key" && a.AccessKeyID == nil {
				return refused(400, "invalid_input", "bedrock with access-key needs accessKeyId"), true
			}
			a.Host = "bedrock-runtime." + *a.Region + ".amazonaws.com"
		}
		if strings.HasPrefix(secret, "unconfirmable") {
			a.Verified = false
		}
		if strings.HasPrefix(secret, "refused") {
			return failed("The cloud refused the credential"), true
		}
		slot := fakeCredentialSlot(in, platform)
		_, replaced := o.cloudAccounts[slot]
		if replaced && in["createOnly"] == true {
			return failed("Cloud account already exists"), true
		}
		o.cloudAccounts[slot] = a
		return executed("connected", map[string]any{"account": f.cloudAccountView(slot, a), "replaced": replaced, "verified": a.Verified}), true
	case "disconnect_cloud_account":
		platform := str(in, "platform")
		slot := fakeCredentialSlot(in, platform)
		_, had := o.cloudAccounts[slot]
		delete(o.cloudAccounts, slot)
		return executed("disconnected", map[string]any{"platform": platform, "removed": had}), true
	case "get_cloud_account":
		platform := str(in, "platform")
		if _, ok := fakePlatformNames[platform]; !ok {
			return refused(400, "invalid_input", "platform: Invalid enum value"), true
		}
		slot := fakeCredentialSlot(in, platform)
		a, ok := o.cloudAccounts[slot]
		if !ok {
			return notFound(fmt.Sprintf("No %s account is connected for this organization", fakePlatformNames[platform])), true
		}
		return executed("account", f.cloudAccountView(slot, a)), true
	case "list_cloud_accounts":
		accounts := []map[string]any{}
		for slot, a := range o.cloudAccounts {
			if workspace, _ := fakeCredentialParts(slot); workspace == str(in, "workspaceId") {
				accounts = append(accounts, f.cloudAccountView(slot, a))
			}
		}
		return executed("accounts", map[string]any{"accounts": accounts, "platforms": []any{}, "howItWorks": "h"}), true

	// --- model policies ---
	case "get_team_model_policy", "set_team_model_policy":
		id := str(in, "teamId")
		if _, ok := f.teams[id]; !ok {
			return refused(400, "invalid_input", "No team with that id is visible to you"), true
		}
		if op == "get_team_model_policy" {
			return f.getPolicy("team:" + id), true
		}
		return f.setPolicy("team:"+id, in), true
	case "get_user_model_policy", "set_user_model_policy":
		id := str(in, "userId")
		if u, ok := o.users[id]; !ok || u.Deleted {
			return refused(400, "invalid_input", "No member with that id is visible to you"), true
		}
		if op == "get_user_model_policy" {
			return f.getPolicy("user:" + id), true
		}
		return f.setPolicy("user:"+id, in), true
	case "get_api_key_model_policy", "set_api_key_model_policy":
		id := str(in, "keyId")
		if k, ok := f.keys[id]; !ok || k.Revoked {
			return failed("Key not found"), true
		}
		if op == "get_api_key_model_policy" {
			return f.getPolicy("key:" + id), true
		}
		return f.setPolicy("key:"+id, in), true
	case "set_customer_model_policy":
		id := str(in, "endCustomerId")
		if strings.TrimSpace(id) == "" {
			return refused(400, "invalid_input", "Not a valid customer id"), true
		}
		return f.setPolicy("customer:"+id, in), true
	case "get_customer_model_policy":
		id := str(in, "endCustomerId")
		if strings.TrimSpace(id) == "" {
			return refused(400, "invalid_input", "Not a valid customer id"), true
		}
		p, ok := o.policies["customer:"+id]
		if !ok {
			return notFound("No model access policy exists for that customer in this organization"), true
		}
		return executed("policy", map[string]any{"endCustomerId": id, "policy": policyView(p), "updatedAt": fakeNow}), true
	case "list_customer_model_policies":
		policies := []map[string]any{}
		for scope, p := range o.policies {
			if strings.HasPrefix(scope, "customer:") {
				policies = append(policies, map[string]any{"endCustomerId": strings.TrimPrefix(scope, "customer:"), "policy": policyView(p), "updatedAt": fakeNow})
			}
		}
		return executed("policies", map[string]any{"_note": "n", "policies": policies}), true

	// --- data rules ---
	case "get_team_data_rules", "set_team_data_rules":
		id := str(in, "teamId")
		if _, ok := f.teams[id]; !ok {
			return refused(400, "invalid_input", "No team with that id is visible to you"), true
		}
		if op == "get_team_data_rules" {
			return executed("rules", dataRulesView(o.dataRules["team:"+id])), true
		}
		return f.setDataRules("team:"+id, in), true
	case "get_member_data_rules", "set_member_data_rules":
		id := str(in, "userId")
		if u, ok := o.users[id]; !ok || u.Deleted {
			return refused(400, "invalid_input", "No member with that id is visible to you"), true
		}
		if op == "get_member_data_rules" {
			return executed("rules", dataRulesView(o.dataRules["user:"+id])), true
		}
		return f.setDataRules("user:"+id, in), true
	case "get_api_key_data_rules", "set_api_key_data_rules":
		id := str(in, "keyId")
		if k, ok := f.keys[id]; !ok || k.Revoked {
			return failed("Key not found"), true
		}
		if op == "get_api_key_data_rules" {
			data := dataRulesView(o.dataRules["key:"+id])
			data["key"], data["organizationPrcBlockLifted"] = "k", false
			return executed("rules", data), true
		}
		return f.setDataRules("key:"+id, in), true
	case "list_data_rules":
		rules := []map[string]any{}
		for scope, own := range o.dataRules {
			on := []string{}
			for _, name := range dataRuleSwitches {
				if own[name] == "on" {
					on = append(on, name)
				}
			}
			kind, id, _ := strings.Cut(scope, ":")
			if kind == "user" {
				kind = "person"
			}
			rules = append(rules, map[string]any{"kind": kind, "id": id, "name": "n", "team": nil, "owner": nil, "on": on, "updatedAt": fakeNow})
		}
		return executed("rules", map[string]any{
			"_note": "n", "organization": map[string]any{"zeroRetentionOnly": false, "prcModelsBlocked": true, "trainingModelsBlocked": false, "unverifiedRetentionModelsBlocked": false},
			"rules": rules, "totalCount": len(rules), "page": 1, "truncated": false,
		}), true

	// --- chat history ---
	case "get_team_chat_history", "set_team_chat_history":
		id := str(in, "teamId")
		if _, ok := f.teams[id]; !ok {
			return refused(400, "invalid_input", "No team with that id is visible to you"), true
		}
		if op == "get_team_chat_history" {
			data := chatHistoryView(o.chatHistory["team:"+id])
			data["team"] = f.teams[id].Name
			return executed("chat history", data), true
		}
		return f.setChatHistory("team:"+id, in), true
	case "get_member_chat_history", "set_member_chat_history":
		id := str(in, "userId")
		if u, ok := o.users[id]; !ok || u.Deleted {
			return refused(400, "invalid_input", "No member with that id is visible to you"), true
		}
		if op == "get_member_chat_history" {
			data := chatHistoryView(o.chatHistory["user:"+id])
			data["member"] = o.users[id].Email
			return executed("chat history", data), true
		}
		return f.setChatHistory("user:"+id, in), true
	case "list_chat_history_rules":
		rules := []map[string]any{}
		for scope, h := range o.chatHistory {
			kind, id, _ := strings.Cut(scope, ":")
			if kind == "user" {
				kind = "person"
			}
			row := chatHistoryView(h)
			row["kind"], row["id"], row["name"], row["team"], row["updatedAt"] = kind, id, "n", nil, fakeNow
			rules = append(rules, row)
		}
		return executed("rules", map[string]any{
			"organization": map[string]any{"chatHistory": true, "daysKept": 30},
			"rules":        rules, "totalCount": len(rules), "page": 1, "truncated": false,
		}), true

	// --- branding ---
	case "get_org_branding":
		return executed("branding", map[string]any{"whitelabelingEnabled": o.whitelabeling, "windowTitle": o.windowTitle, "hasLogo": false, "updatedAt": fakeNow}), true
	case "set_whitelabeling":
		o.whitelabeling, _ = in["enabled"].(bool)
		return executed("set", nil), true
	case "set_window_title":
		title := strings.TrimSpace(str(in, "title"))
		if title == "" {
			o.windowTitle = nil
		} else {
			o.windowTitle = &title
		}
		return executed("set", nil), true

	// --- routing ---
	case "get_routing_overview":
		var instructions any
		if o.instructions != nil {
			s := *o.instructions
			if len(s) > 500 {
				s = s[:500] + "…"
			}
			instructions = s
		}
		return executed("overview", map[string]any{
			"_note":        "n",
			"defaultModel": map[string]any{"stored": o.defaultModel, "effectiveInChat": "auto", "isAuto": o.defaultModel == nil, "selectionLocked": false},
			"modelRouter": map[string]any{
				"choice": "aireserve", "tuning": o.tuning, "instructions": instructions,
				"enrolledCatalogIds": o.routerModels, "blockedCatalogIds": o.routerBlocked,
				"tierSwitching": f.tierView(), "byoEndpoint": f.byoView(),
			},
			"providerPreference": o.preference,
			"sameModelFailover":  false,
			"fallbackChains":     map[string]any{"chains": []any{}, "totalCount": 0, "truncated": false},
		}), true
	case "set_org_default_model":
		raw, present := in["modelId"]
		if !present {
			return refused(400, "invalid_input", "modelId: Required"), true
		}
		if raw == nil {
			o.defaultModel = nil
		} else {
			s := raw.(string)
			if s == "not-a-model" {
				return refused(400, "invalid_input", "modelId: Unknown model id"), true
			}
			o.defaultModel = &s
		}
		return executed("set", nil), true
	case "update_provider_preference":
		preset := str(in, "preset")
		weights, _ := in["weights"].(map[string]any)
		if preset == "custom" && weights == nil {
			return refused(400, "invalid_input", "Custom preset needs weights"), true
		}
		if preset == "split" && in["providerShares"] == nil {
			return refused(400, "invalid_input", "Split preset needs providerShares"), true
		}
		if weights == nil {
			weights = map[string]any{"price": 34, "latency": 33, "reliability": 33}
			if preset == "cheapest" {
				weights = map[string]any{"price": 70, "latency": 15, "reliability": 15}
			}
		}
		excluded, _ := strs(in, "excludedProviders")
		if excluded == nil {
			excluded = []string{}
		}
		for _, p := range excluded {
			if !fakePooledProvider(p) {
				return refused(400, "invalid_input", "excludedProviders: Not a pooled serving provider"), true
			}
		}
		keep := true
		if k, ok := in["keepConversationOnProvider"].(bool); ok {
			keep = k
		}
		pin := o.preference["pinnedProvider"]
		if raw, present := in["pinnedProvider"]; present {
			pin = raw
		}
		if preset == "split" {
			pin = nil
		}
		o.preference = map[string]any{
			"preset": preset, "weights": weights, "excludedProviders": excluded, "keepConversationOnProvider": keep,
			"pinnedProvider": pin, "providerShares": in["providerShares"],
		}
		return executed("updated", nil), true
	case "update_tier_routing":
		enabled, _ := in["enabled"].(bool)
		effort := str(in, "reasoningEffort")
		if effort == "" {
			effort = "none"
		}
		o.tier = map[string]any{"enabled": enabled, "efficientModelId": str(in, "efficientModelId"), "reasoningEffort": effort, "sensitivity": in["sensitivity"]}
		return executed("set", nil), true
	case "update_router_selections":
		models, hasModels := strs(in, "routerModelIds")
		blocked, hasBlocked := strs(in, "routerBlockedModelIds")
		if !hasModels && !hasBlocked {
			return refused(400, "invalid_input", "Provide an enrollment list, a blocklist, or both"), true
		}
		if hasModels {
			o.routerModels = models
		}
		if hasBlocked {
			o.routerBlocked = blocked
		}
		return executed("saved", nil), true
	case "update_router_tuning":
		tuning, hasTuning := in["tuning"].(map[string]any)
		instructions, hasInstructions := in["instructions"].(string)
		if !hasTuning && !hasInstructions {
			return refused(400, "invalid_input", "Provide a tuning balance, instructions, or both"), true
		}
		if hasTuning {
			if tuning["smarter"].(float64)+tuning["cheaper"].(float64)+tuning["faster"].(float64) != 100 {
				return refused(400, "invalid_input", "Tuning percentages must sum to exactly 100"), true
			}
			o.tuning = tuning
		}
		if hasInstructions {
			if strings.TrimSpace(instructions) == "" {
				o.instructions = nil
			} else {
				o.instructions = &instructions
			}
		}
		return executed("updated", nil), true
	case "set_router_endpoint":
		url := str(in, "endpointUrl")
		if strings.Contains(url, "dead.example") {
			return failed("The endpoint did not answer within 5 seconds — nothing was saved"), true
		}
		tuneWith := str(in, "tuneWith")
		if tuneWith == "" {
			tuneWith = "native"
		}
		o.byoEndpoint = map[string]any{"endpointUrl": url, "method": str(in, "method"), "tuneWith": tuneWith}
		return executed("saved", nil), true
	case "clear_router_endpoint":
		o.byoEndpoint = nil
		return executed("removed", nil), true

	// --- members ---
	case "invite_user":
		email := str(in, "email")
		for _, u := range o.users {
			if strings.EqualFold(u.Email, email) {
				return failed("A user with this email already exists"), true
			}
		}
		role := str(in, "role")
		if role == "" {
			role = "user"
		}
		u := &fakeUser{ID: f.nextID("5e11"), Email: email, Role: role, Name: strPtr(in, "name"), Active: true}
		if teamID := strPtr(in, "teamId"); teamID != nil {
			if _, ok := f.teams[*teamID]; !ok {
				return refused(400, "invalid_input", "No team with that id is visible to you"), true
			}
			u.TeamID = teamID
		}
		o.users[u.ID] = u
		return executed("User "+email+" created", map[string]any{"userId": u.ID, "onboardingEmailSent": true}), true
	case "get_org_user":
		u, ok := o.users[str(in, "userId")]
		if !ok {
			return notFound("No user with that id exists in this organization"), true
		}
		view := f.userView(u)
		view["createdAt"] = fakeNow
		return executed("user", view), true
	case "list_org_users":
		users := []map[string]any{}
		search := strings.ToLower(str(in, "search"))
		includeDeleted, _ := in["includeDeleted"].(bool)
		for _, u := range o.users {
			if u.Deleted && !includeDeleted {
				continue
			}
			if search != "" && !strings.Contains(strings.ToLower(u.Email), search) && (u.Name == nil || !strings.Contains(strings.ToLower(*u.Name), search)) {
				continue
			}
			users = append(users, f.userView(u))
		}
		return executed("users", inventoryPage(in, "users", users)), true
	case "update_member_profile":
		u, ok := o.users[str(in, "userId")]
		if !ok || u.Deleted {
			return refused(400, "invalid_input", "No member with that id is visible to you"), true
		}
		if name := strPtr(in, "name"); name != nil && (u.Name == nil || *u.Name != *name) {
			if rep, refusedByIdp := f.scimManagedRefusal(u, "name"); refusedByIdp {
				return rep, true
			}
			u.Name = name
		}
		return executed("updated", nil), true
	case "assign_member_team":
		u, ok := o.users[str(in, "userId")]
		if !ok || u.Deleted {
			return refused(400, "invalid_input", "No member with that id is visible to you"), true
		}
		if rep, refusedByIdp := f.scimManagedRefusal(u, "team"); refusedByIdp {
			return rep, true
		}
		if teamID := strPtr(in, "teamId"); teamID != nil {
			if _, ok := f.teams[*teamID]; !ok {
				return refused(400, "invalid_input", "No team with that id is visible to you"), true
			}
			u.TeamID = teamID
		} else {
			u.TeamID = nil
		}
		return executed("moved", nil), true
	case "set_member_active":
		u, ok := o.users[str(in, "userId")]
		if !ok || u.Deleted {
			return refused(400, "invalid_input", "No member with that id is visible to you"), true
		}
		active, _ := in["active"].(bool)
		if u.Active == active {
			return refused(400, "invalid_input", fmt.Sprintf("%s is already %s.", u.Email, map[bool]string{true: "active", false: "deactivated"}[active])), true
		}
		if rep, refusedByIdp := f.scimManagedRefusal(u, "status"); refusedByIdp {
			return rep, true
		}
		u.Active = active
		return executed("set", nil), true
	case "set_user_org_role":
		u, ok := o.users[str(in, "userId")]
		if !ok || u.Deleted {
			return refused(400, "invalid_input", "No member with that id is visible to you"), true
		}
		if rep, refusedByIdp := f.scimManagedRefusal(u, "role"); refusedByIdp {
			return rep, true
		}
		u.Role = str(in, "role")
		return executed("set", nil), true
	case "get_wallet_summary":
		return executed("wallet", map[string]any{"found": true, "balanceUsd": 1234.56, "lastEpochYieldPct": 4.2, "lastEpochYieldUsd": 51.85}), true
	case "list_client_api_keys":
		includeRevoked, _ := in["includeRevoked"].(bool)
		includeExpired, _ := in["includeExpired"].(bool)
		keys := []map[string]any{}
		active := 0
		for _, k := range f.keys {
			if !k.inWorkspace(str(in, "workspaceId")) || (k.Revoked && !includeRevoked) {
				continue
			}
			view := k.controlsView()
			if expired, _ := view["expired"].(bool); expired && !includeExpired {
				continue
			}
			if team := str(in, "teamId"); team != "" && (k.TeamID == nil || *k.TeamID != team) {
				continue
			}
			if user := str(in, "userId"); user != "" && (k.UserID == nil || *k.UserID != user) {
				continue
			}
			if tag := str(in, "tag"); tag != "" && !k.tagMatches(tag) {
				continue
			}
			bound := "organization"
			if k.TeamID != nil {
				if team := f.teams[*k.TeamID]; team != nil {
					bound = "team " + team.Name
				}
			}
			row := map[string]any{
				"keyId": k.ID, "name": k.Name, "category": k.Category, "key": k.Prefix + "…" + k.Suffix, "boundTo": bound,
				"active": !k.Revoked, "paused": k.Paused, "compactionEnabled": k.Compact, "computeAccess": k.ComputeAccess,
				"lastUsedAt": nil, "createdAt": "2026-12-01T00:00:00.000Z",
			}
			for key, value := range view {
				row[key] = value
			}
			if !k.Revoked {
				active++
			}
			keys = append(keys, row)
		}
		return executed("keys", map[string]any{
			"keys": keys[:min(25, len(keys))], "totalCount": len(keys), "activeCount": active, "truncated": len(keys) > 25, "note": "n",
		}), true
	case "list_trace_export_destinations":
		destinations := []map[string]any{}
		for _, d := range f.destinations {
			v := destinationView(d)
			v["kindLabel"], v["target"] = strings.ToUpper(d.Kind), "t"
			destinations = append(destinations, v)
		}
		return executed("destinations", map[string]any{"_note": "n", "destinations": destinations, "limit": 10, "eventSchema": "aireserve.trace.v1"}), true
	}
	return reply{}, false
}

func (f *fakeAdmin) customerBudgetView(id string, b *fakeCustomerBudget) map[string]any {
	spent := 12.34
	var start any
	if b.Period == "total" {
		start = fakeNow
		if b.StartsAt != nil {
			start = *b.StartsAt
		}
	} else {
		start = "2026-12-01T00:00:00.000Z"
	}
	thresholds := []float64{}
	thresholds = append(thresholds, b.Thresholds...)
	return map[string]any{
		"endCustomerId": id, "amountUsd": b.AmountUsd, "period": b.Period, "hardStop": b.HardStop, "alertThresholds": thresholds,
		"spentUsd": spent, "remainingUsd": b.AmountUsd - spent, "percentUsed": 100 * spent / b.AmountUsd, "periodStart": start, "updatedAt": fakeNow,
	}
}

func (f *fakeAdmin) cloudAccountView(slot string, a *fakeCloudAccount) map[string]any {
	workspace, platform := fakeCredentialParts(slot)
	var project any
	if platform == "vertex" {
		project = "proj-1"
	}
	row := map[string]any{
		"workspaceId": nil,
		"platform":    platform, "platformName": fakePlatformNames[platform], "authKind": a.AuthKind, "host": a.Host, "projectId": project,
		"location": a.Location, "region": a.Region, "accessKeyId": a.AccessKeyID, "secretSuffix": fakeSuffix(a.Secret),
		"verified": a.Verified, "catalog": true, "updatedAt": fakeNow,
	}
	if workspace != "" {
		row["workspaceId"] = workspace
	}
	return row
}

// addUser seeds a member directly, for tests whose subject is not the invite.
// capView is one cap as get_user_spend_cap and list_user_spend_caps answer it.
func (c *fakeUserCap) capView(userID string) map[string]any {
	out := map[string]any{"userId": userID, "capUsd": c.CapUsd, "spendUsd": 3.25}
	c.view(out)
	return out
}

func (f *fakeAdmin) addUser(email string, teamID *string) string {
	f.mu.Lock()
	defer f.mu.Unlock()
	u := &fakeUser{ID: f.nextID("5e11"), Email: email, Role: "user", Active: true, TeamID: teamID}
	f.org.users[u.ID] = u
	return u.ID
}
