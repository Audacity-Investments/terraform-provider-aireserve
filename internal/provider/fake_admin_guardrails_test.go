package provider

import "strings"

// fakeGuardrails is the request-guardrails state the fake admin keeps for
// aireserve_organization_guardrails and the three scoped resources. Each
// op's reply mirrors the server's rules in apps/web/lib/ops/domains/
// guardrails.ts and packages/db/src/queries/guardrail-rules.ts: a mode per
// category (prompt injection without redact), null = inherit below the
// organization (off / no phrases at it), phrases trimmed and de-duplicated
// case-insensitively, a level that ends up saying nothing keeps no row,
// and the resolver walks organization → team chain → member → key, each
// level only tightening.
type fakeGuardrails struct {
	org   fakeGuardrailRule
	rules map[string]*fakeGuardrailRule // "team:<id>", "user:<id>", "key:<id>"
}

type fakeGuardrailRule struct {
	Secrets, Pii, Injection *string
	Allowlist               []string
}

func newFakeGuardrails() *fakeGuardrails {
	return &fakeGuardrails{rules: map[string]*fakeGuardrailRule{}}
}

func (r *fakeGuardrailRule) saysNothing() bool {
	return r.Secrets == nil && r.Pii == nil && r.Injection == nil && len(r.Allowlist) == 0
}

var fakeModeRank = map[string]int{"off": 0, "audit": 1, "redact": 2, "block": 3}

// fakeGuardrailLevel is one level of the walk: its scope word and its rule.
type fakeGuardrailLevel struct {
	scope string
	rule  *fakeGuardrailRule
}

// chainFor is the levels that reach a target, the organization first.
func (f *fakeAdmin) guardrailChain(kind, id string) []fakeGuardrailLevel {
	g := f.guardrails
	levels := []fakeGuardrailLevel{{"organization", &g.org}}
	teams := func(teamID *string) {
		var chain []string
		for cur := teamID; cur != nil; {
			t := f.teams[*cur]
			if t == nil {
				break
			}
			chain = append([]string{t.ID}, chain...)
			cur = t.ParentID
		}
		for _, tid := range chain {
			levels = append(levels, fakeGuardrailLevel{"team", g.rules["team:"+tid]})
		}
	}
	person := func(userID *string) {
		if userID == nil {
			return
		}
		if u := f.org.users[*userID]; u != nil {
			teams(u.TeamID)
		}
		levels = append(levels, fakeGuardrailLevel{"member", g.rules["user:"+*userID]})
	}
	switch kind {
	case "team":
		teams(&id)
	case "user":
		person(&id)
	case "key":
		if k := f.keys[id]; k != nil {
			if k.UserID != nil {
				person(k.UserID)
			} else {
				teams(k.TeamID)
			}
		}
		levels = append(levels, fakeGuardrailLevel{"key", g.rules["key:"+id]})
	}
	return levels
}

// levelView is the levelOutput every guardrails read and set carries.
func (f *fakeAdmin) guardrailLevelView(kind, id string) map[string]any {
	levels := f.guardrailChain(kind, id)
	var own *fakeGuardrailRule
	scope := "organization"
	if kind != "org" {
		last := levels[len(levels)-1]
		own, scope = last.rule, last.scope
	} else {
		own = &f.guardrails.org
	}
	if own == nil {
		own = &fakeGuardrailRule{}
	}
	effective := map[string]string{"secrets": "off", "pii": "off", "injection": "off"}
	from := map[string]string{"secrets": "organization", "pii": "organization", "injection": "organization"}
	phrases := []string{}
	for _, level := range levels {
		if level.rule == nil {
			continue
		}
		for category, declared := range map[string]*string{"secrets": level.rule.Secrets, "pii": level.rule.Pii, "injection": level.rule.Injection} {
			if declared == nil {
				continue
			}
			// A declaration equal to the floor counts as set at this level.
			if fakeModeRank[*declared] >= fakeModeRank[effective[category]] {
				effective[category] = *declared
				from[category] = level.scope
			}
		}
		phrases = append(phrases, level.rule.Allowlist...)
	}
	var declaredAllowlist any
	if len(own.Allowlist) > 0 {
		declaredAllowlist = own.Allowlist
	}
	inherits := kind != "org" && (own.Secrets == nil || own.Pii == nil || own.Injection == nil)
	return map[string]any{
		"scope": scope,
		"declared": map[string]any{
			"secrets": own.Secrets, "pii": own.Pii, "injection": own.Injection, "injectionAllowlist": declaredAllowlist,
		},
		"effective": map[string]any{
			"secrets": effective["secrets"], "pii": effective["pii"], "injection": effective["injection"], "injectionAllowlist": phrases,
		},
		"effectiveFrom": map[string]any{"secrets": from["secrets"], "pii": from["pii"], "injection": from["injection"]},
		"inherits":      inherits,
	}
}

// applyGuardrailChange is the server's reading of a set: a field given
// replaces the declaration (null = inherit, or off / no phrases at the
// organization), a field left out is kept; at least one must be given.
func applyGuardrailChange(rule *fakeGuardrailRule, in map[string]any) (changed []string, problem string) {
	said := false
	modes := map[string]**string{"secrets": &rule.Secrets, "pii": &rule.Pii, "injection": &rule.Injection}
	for _, category := range []string{"secrets", "pii", "injection"} {
		raw, present := in[category]
		if !present {
			continue
		}
		said = true
		slot := modes[category]
		if raw == nil {
			if *slot != nil {
				changed = append(changed, category)
			}
			*slot = nil
			continue
		}
		mode, _ := raw.(string)
		allowed := fakeModeRank[mode] > 0 || mode == "off"
		if category == "injection" && mode == "redact" {
			allowed = false
		}
		if !allowed {
			return nil, category + ": Invalid enum value"
		}
		if *slot == nil || **slot != mode {
			changed = append(changed, category)
		}
		*slot = &mode
	}
	if raw, present := in["injectionAllowlist"]; present {
		said = true
		var next []string
		if raw != nil {
			list, ok := raw.([]any)
			if !ok {
				return nil, "injectionAllowlist: Expected array"
			}
			if len(list) > guardrailAllowlistMaxPhrases {
				return nil, "injectionAllowlist: Array must contain at most 50 element(s)"
			}
			raws := make([]string, 0, len(list))
			for _, item := range list {
				phrase, _ := item.(string)
				if strings.TrimSpace(phrase) == "" || len(strings.TrimSpace(phrase)) > guardrailAllowlistMaxPhraseLength {
					return nil, "injectionAllowlist: String must contain between 1 and 200 character(s)"
				}
				raws = append(raws, phrase)
			}
			next = normalizeAllowlist(raws)
		}
		if !sameStringSlice(rule.Allowlist, next) {
			changed = append(changed, "injectionAllowlist")
		}
		rule.Allowlist = next
	}
	if !said {
		return nil, "Say what to change: set at least one of secrets, pii, injection or injectionAllowlist."
	}
	if changed == nil {
		changed = []string{}
	}
	return changed, ""
}

func (f *fakeAdmin) dispatchGuardrails(op string, in map[string]any) (reply, bool) {
	g := f.guardrails
	// set answers like get, plus the fields the save changed.
	set := func(kind, id, key string, extra map[string]any) reply {
		var rule *fakeGuardrailRule
		if kind == "org" {
			rule = &g.org
		} else {
			rule = g.rules[key]
			if rule == nil {
				rule = &fakeGuardrailRule{}
			}
		}
		changed, problem := applyGuardrailChange(rule, in)
		if problem != "" {
			return refused(400, "invalid_input", problem)
		}
		if kind != "org" {
			if rule.saysNothing() {
				delete(g.rules, key)
			} else {
				g.rules[key] = rule
			}
		}
		data := f.guardrailLevelView(kind, id)
		data["_note"] = "n"
		data["changed"] = changed
		for k, v := range extra {
			data[k] = v
		}
		message := "Guardrails updated"
		if len(changed) == 0 {
			message = "Nothing to change"
		}
		return executed(message, data)
	}
	get := func(kind, id string, extra map[string]any) reply {
		data := f.guardrailLevelView(kind, id)
		data["_note"] = "n"
		for k, v := range extra {
			data[k] = v
		}
		return executed("Holds", data)
	}
	switch op {
	case "get_org_guardrails":
		return get("org", "", nil), true
	case "set_org_guardrails":
		return set("org", "", "", nil), true
	case "get_team_guardrails", "set_team_guardrails":
		id := str(in, "teamId")
		t, ok := f.teams[id]
		if !ok {
			return refused(400, "invalid_input", "No team with that id is visible to you"), true
		}
		extra := map[string]any{"team": t.Name}
		if op == "get_team_guardrails" {
			return get("team", id, extra), true
		}
		return set("team", id, "team:"+id, extra), true
	case "get_member_guardrails", "set_member_guardrails":
		id := str(in, "userId")
		u, ok := f.org.users[id]
		if !ok || u.Deleted {
			return refused(400, "invalid_input", "No member with that id is visible to you"), true
		}
		extra := map[string]any{"member": u.Email}
		if op == "get_member_guardrails" {
			return get("user", id, extra), true
		}
		return set("user", id, "user:"+id, extra), true
	case "get_api_key_guardrails", "set_api_key_guardrails":
		id := str(in, "keyId")
		k, ok := f.keys[id]
		if !ok || k.Revoked {
			return notFound("No active API key with that id exists in this organization"), true
		}
		extra := map[string]any{"key": k.Name}
		if op == "get_api_key_guardrails" {
			return get("key", id, extra), true
		}
		return set("key", id, "key:"+id, extra), true
	case "list_guardrail_rules":
		rows := []map[string]any{}
		for key := range g.rules {
			kind, id, _ := strings.Cut(key, ":")
			row := f.guardrailLevelView(kind, id)
			row["id"], row["updatedAt"] = id, fakeNow
			row["team"], row["owner"] = nil, nil
			switch kind {
			case "team":
				row["kind"], row["name"] = "team", f.teams[id].Name
			case "user":
				row["kind"], row["name"] = "person", f.org.users[id].Email
				row["team"] = f.userView(f.org.users[id])["teamName"]
			default:
				row["kind"], row["name"] = "key", f.keys[id].Name
				if user := f.keys[id].UserID; user != nil {
					row["owner"] = f.org.users[*user].Email
				}
				if team := f.keys[id].TeamID; team != nil {
					row["team"] = f.teams[*team].Name
				}
			}
			rows = append(rows, row)
		}
		page := inventoryPage(in, "rules", rows)
		page["organization"] = f.guardrailLevelView("org", "")
		return executed("rules", page), true
	}
	return reply{}, false
}
