package provider

import (
	"encoding/json"
	"fmt"
	"maps"
	"net/http"
	"net/http/httptest"
	"strings"
	"sync"
	"time"
)

// fakeAdmin is an in-memory stand-in for /v1/admin that speaks the real
// envelope: status/ok/summary/message/data/secret, `code: not_found` with
// HTTP 404 for an id that names nothing, 422 for an executed failure, and the
// refusals. Every op the provider drives is here, with the server's own
// idempotence rules, so the acceptance tests run without credentials.
type fakeAdmin struct {
	mu           sync.Mutex
	server       *httptest.Server
	token        string
	teams        map[string]*fakeTeam
	keys         map[string]*fakeKey
	destinations map[string]*fakeDestination
	org          *fakeOrg
	settings     *fakeSettings
	scim         *fakeScim
	federation   *fakeFederation
	guardrails   *fakeGuardrails
	workspaces   map[string]*fakeCredentialWorkspace
	calls        []string
	seq          int
	// onCall sees every executed op with its input (the confirmation leg
	// excluded), for tests that assert what the provider sent.
	onCall func(op string, in map[string]any)
}

type fakeTeam struct {
	ID, Name       string
	ParentID       *string
	MemberCount    int64
	AllocationUsd  *float64
	TeamKeysBudget *float64
	MemberCaps     bool // a member holds a personal cap: remove_team_cap is refused
	RateLimits     fakeRateLimits
}

type fakeKey struct {
	ID, Name, Prefix, Suffix string
	Category, UserID, TeamID *string
	WorkspaceID              *string
	ComputeAccess            string
	BYOKMode                 string
	Paused, Revoked, Compact bool
	// The per-key controls (AIR-1876).
	LimitUsd                      *float64
	LimitReset                    *string
	ExpiresAt                     *string
	Tags                          []map[string]any
	EndCustomerID                 *string
	WindowUsage                   float64
	IPAllowlist, AllowedCountries []string
	// The key's own rate limits (AIR-1879).
	RateLimits fakeRateLimits
}

type fakeDestination struct {
	ID, Kind, Name string
	Config         map[string]any
	Selection      map[string]any
	Secret         string
	Enabled        bool
}

func newFakeAdmin(token string) *fakeAdmin {
	f := &fakeAdmin{
		token:        token,
		teams:        map[string]*fakeTeam{},
		keys:         map[string]*fakeKey{},
		destinations: map[string]*fakeDestination{},
		org:          newFakeOrg(),
		settings:     newFakeSettings(),
		scim:         newFakeScim(),
		guardrails:   newFakeGuardrails(),
		workspaces:   newFakeCredentialWorkspaces(),
	}
	f.server = httptest.NewServer(http.HandlerFunc(f.handle))
	return f
}

func (f *fakeAdmin) Close() { f.server.Close() }

func (k *fakeKey) applyNetwork(in map[string]any) bool {
	for field, target := range map[string]*[]string{"ipAllowlist": &k.IPAllowlist, "allowedCountries": &k.AllowedCountries} {
		if _, present := in[field]; !present {
			continue
		}
		entries, _ := strs(in, field)
		*target = nil
		for _, entry := range entries {
			value := canonicalIP(entry)
			if field == "allowedCountries" {
				value = canonicalCountry(entry)
			}
			if value == "" || value == "ZZ" {
				return false
			}
			if !contains(*target, value) {
				*target = append(*target, value)
			}
		}
	}
	return true
}

func (f *fakeAdmin) nextID(prefix string) string {
	f.seq++
	return fmt.Sprintf("%s%0*d-0000-4000-8000-000000000000", prefix, 8-len(prefix), f.seq)
}

func (f *fakeAdmin) callCount(op string) int {
	f.mu.Lock()
	defer f.mu.Unlock()
	n := 0
	for _, c := range f.calls {
		if c == op {
			n++
		}
	}
	return n
}

type reply struct {
	status int
	body   map[string]any
}

func executed(message string, data any) reply {
	body := map[string]any{"status": "executed", "ok": true, "summary": "s", "message": message}
	if data != nil {
		body["data"] = data
	}
	return reply{200, body}
}

func failed(message string) reply {
	return reply{422, map[string]any{"status": "executed", "ok": false, "summary": "s", "message": message}}
}

func notFound(message string) reply {
	return reply{404, map[string]any{"status": "executed", "ok": false, "code": "not_found", "summary": "s", "message": message}}
}

func refused(status int, code, message string) reply {
	return reply{status, map[string]any{"status": "refused", "code": code, "error": message}}
}

// alwaysConfirm mirrors the server's registry: these ops answer 428 with a
// confirmToken on a bare call and execute only when the same body is
// repeated with it. The gated leg is recorded as "confirm:<op>", so
// callCount(op) still counts executions alone.
var alwaysConfirm = map[string]bool{
	"set_api_key_byok_mode":           true,
	"set_api_key_limit":               true,
	"set_api_key_expiry":              true,
	"set_api_key_rate_limit":          true,
	"create_federation_policy":        true,
	"delete_federation_policy":        true,
	"create_credential_workspace":     true,
	"rename_credential_workspace":     true,
	"delete_credential_workspace":     true,
	"set_credential_workspace_grant":  true,
	"set_model_jurisdiction_policy":   true,
	"set_org_guardrails":              true,
	"set_team_guardrails":             true,
	"set_member_guardrails":           true,
	"set_api_key_guardrails":          true,
	"update_org_context":              true,
	"update_org_instructions":         true,
	"set_content_retention":           true,
	"set_org_data_rules":              true,
	"set_allowed_providers":           true,
	"set_blocked_providers":           true,
	"delete_team":                     true,
	"create_client_api_key":           true,
	"create_team_api_key":             true,
	"revoke_client_api_key":           true,
	"add_trace_export_destination":    true,
	"update_trace_export_destination": true,
	"remove_trace_export_destination": true,
	"set_customer_budget":             true,
	"remove_customer_budget":          true,
	"set_client_spend_cap":            true,
	"set_provider_key":                true,
	"set_provider_key_policy":         true,
	"remove_provider_key":             true,
	"connect_cloud_account":           true,
	"disconnect_cloud_account":        true,
	"set_team_model_policy":           true,
	"set_user_model_policy":           true,
	"set_api_key_model_policy":        true,
	"set_customer_model_policy":       true,
	"set_team_data_rules":             true,
	"set_member_data_rules":           true,
	"set_api_key_data_rules":          true,
	"set_team_chat_history":           true,
	"set_member_chat_history":         true,
	"update_provider_preference":      true,
	"update_tier_routing":             true,
	"update_router_tuning":            true,
	"set_router_endpoint":             true,
	"clear_router_endpoint":           true,
	"invite_user":                     true,
	"set_member_active":               true,
	"set_user_org_role":               true,
	"set_scim_group_mapping":          true,
	"remove_scim_group_mapping":       true,
	"set_scim_org_role_mapping":       true,
	"remove_scim_org_role_mapping":    true,
	"set_scim_role_mapping_enabled":   true,
}

const fakeDefaultCredentialScope = fakeDefaultCredentialWorkspaceID

var fakeScopedCredentialOps = []string{
	"create_client_api_key", "create_team_api_key", "list_client_api_keys",
	"get_provider_key", "list_provider_keys", "set_provider_key", "set_provider_key_policy", "remove_provider_key",
	"get_cloud_account", "list_cloud_accounts", "connect_cloud_account", "disconnect_cloud_account",
}

func (f *fakeAdmin) handle(w http.ResponseWriter, r *http.Request) {
	if r.URL.Path == "/mcp/oauth/token" {
		f.handleExchange(w, r)
		return
	}
	if r.Header.Get("Authorization") != "Bearer "+f.token && !f.acceptsExchanged(r.Header.Get("Authorization")) {
		w.WriteHeader(401)
		_, _ = w.Write([]byte(`{"error":"invalid_token","error_description":"unknown token"}`))
		return
	}
	op := strings.TrimPrefix(r.URL.Path, "/v1/admin/")
	if r.Method == http.MethodGet && op == "ops" {
		inputs := maps.Clone(guardedInputs)
		for _, op := range fakeScopedCredentialOps {
			inputs[op] = append([]string{"workspaceId"}, inputs[op]...)
		}
		var ops []map[string]any
		for name, fields := range inputs {
			properties := make(map[string]any)
			for _, field := range fields {
				properties[field] = struct{}{}
			}
			ops = append(ops, map[string]any{"id": name, "inputSchema": map[string]any{"properties": properties}})
		}
		ops = append(ops, fakeCredentialWorkspaceOps()...)
		_ = json.NewEncoder(w).Encode(map[string]any{"ops": ops})
		return
	}
	var in map[string]any
	if err := json.NewDecoder(r.Body).Decode(&in); err != nil {
		in = map[string]any{}
	}
	f.mu.Lock()
	var rep reply
	token, confirmed := in["confirmToken"].(string)
	delete(in, "confirmToken")
	switch {
	case alwaysConfirm[op] && !confirmed:
		f.calls = append(f.calls, "confirm:"+op)
		rep = reply{428, map[string]any{
			"status":       "needs_confirmation",
			"summary":      "Would run " + op,
			"confirmNote":  "fake note",
			"confirmToken": "ct-" + op,
			"error":        "This operation needs confirmation before it runs.",
		}}
	case alwaysConfirm[op] && token != "ct-"+op:
		rep = refused(400, "confirm_invalid", "That confirmation token is not valid.")
	case !alwaysConfirm[op] && confirmed:
		rep = refused(400, "confirm_invalid", "This operation takes no confirmation.")
	default:
		f.calls = append(f.calls, op)
		if f.onCall != nil {
			f.onCall(op, in)
		}
		rep = f.dispatch(op, in)
	}
	f.mu.Unlock()
	w.Header().Set("Content-Type", "application/json")
	w.WriteHeader(rep.status)
	_ = json.NewEncoder(w).Encode(rep.body)
}

func str(in map[string]any, key string) string {
	s, _ := in[key].(string)
	return s
}

func strPtr(in map[string]any, key string) *string {
	if s, ok := in[key].(string); ok {
		return &s
	}
	return nil
}

func num(in map[string]any, key string) (float64, bool) {
	n, ok := in[key].(float64)
	return n, ok
}

func (f *fakeAdmin) dispatch(op string, in map[string]any) reply {
	if contains(fakeScopedCredentialOps, op) && str(in, "workspaceId") == fakeDefaultCredentialScope {
		return refused(400, "invalid_input", "Omit workspaceId to select the default workspace")
	}
	switch op {
	// --- teams ---
	case "create_team":
		for _, t := range f.teams {
			if t.Name == str(in, "name") {
				return failed("A team with this name already exists")
			}
		}
		id := f.nextID("7ea4")
		f.teams[id] = &fakeTeam{ID: id, Name: str(in, "name"), ParentID: strPtr(in, "parentTeamId")}
		return executed("Team created", map[string]any{"teamId": id})
	case "get_team":
		t, ok := f.teams[str(in, "teamId")]
		if !ok {
			return notFound("No team with that id exists in this organization")
		}
		view := map[string]any{
			"teamId": t.ID, "name": t.Name, "parentTeamId": t.ParentID, "memberCount": t.MemberCount,
			"allocatedUsd": t.AllocationUsd, "ownUsd": t.AllocationUsd, "teamKeysBudgetUsd": t.TeamKeysBudget,
			"spendUsd": 12.5, "ownSpendUsd": 12.5, "budgetPeriod": "monthly",
		}
		t.RateLimits.view(view)
		return executed("Team "+t.Name, view)
	case "rename_team":
		t, ok := f.teams[str(in, "teamId")]
		if !ok {
			return failed("Team not found")
		}
		t.Name = str(in, "name")
		return executed("Team renamed", nil)
	case "delete_team":
		t, ok := f.teams[str(in, "teamId")]
		if !ok {
			// The op resolves its target before running: a missing team is
			// refused at proposal time, not answered as a failed execution.
			return refused(400, "invalid_input", "No team with that id is visible to you")
		}
		if t.MemberCount > 0 {
			return failed("Move the team's members first")
		}
		// As the gateway counts them: a deactivated member is still on the team.
		for _, u := range f.org.users {
			if !u.Deleted && u.TeamID != nil && *u.TeamID == t.ID {
				return failed("Team has 1 member(s); reassign before deleting")
			}
		}
		delete(f.teams, t.ID)
		return executed("Team deleted", nil)
	case "set_team_cap":
		t, ok := f.teams[str(in, "teamId")]
		if !ok {
			return failed("Team not found")
		}
		cap, _ := num(in, "budgetLimitUsd")
		t.AllocationUsd = &cap
		if keys, has := in["teamKeysBudgetUsd"]; has {
			if keys == nil {
				t.TeamKeysBudget = nil
			} else {
				v := keys.(float64)
				if v > cap {
					return failed("The team keys budget has to fit in the team's own budget")
				}
				t.TeamKeysBudget = &v
			}
		}
		// The four windows merge: a window given replaces that limit, one
		// left out keeps the stored one.
		if problem := t.RateLimits.merge(in); problem != "" {
			return refused(400, "invalid_input", problem)
		}
		out := map[string]any{"teamKeysBudgetUsd": t.TeamKeysBudget}
		t.RateLimits.view(out)
		return executed("Allocation set", out)
	case "remove_team_cap":
		t, ok := f.teams[str(in, "teamId")]
		if !ok {
			return failed("Team not found")
		}
		if t.MemberCaps {
			return failed("Refused while members hold personal spend caps")
		}
		t.AllocationUsd, t.TeamKeysBudget, t.RateLimits = nil, nil, fakeRateLimits{}
		return executed("Allocation removed", map[string]any{"removed": true})

	// --- keys ---
	case "create_client_api_key", "create_team_api_key":
		for _, k := range f.keys {
			if k.inWorkspace(str(in, "workspaceId")) && strings.EqualFold(k.Name, str(in, "name")) && !k.Revoked {
				return failed("A key with this name already exists")
			}
		}
		id := f.nextID("")
		k := &fakeKey{ID: id, Name: str(in, "name"), Prefix: "aireserve_api_" + id[:4], Suffix: id[4:8],
			Category: strPtr(in, "category"), WorkspaceID: strPtr(in, "workspaceId"), ComputeAccess: "manage", BYOKMode: "inherit"}
		if k.WorkspaceID != nil && (str(in, "computeAccess") != "none" || in["endCustomerId"] != nil) {
			return refused(400, "invalid_input", "Workspace keys require computeAccess none and no end customer")
		}
		if op == "create_team_api_key" {
			if _, ok := f.teams[str(in, "teamId")]; !ok {
				return failed("Team not found")
			}
			k.TeamID = strPtr(in, "teamId")
			// create_team_api_key takes none|read (default none); manage is refused.
			switch ca := str(in, "computeAccess"); ca {
			case "", "none":
				k.ComputeAccess = "none"
			case "read":
				k.ComputeAccess = "read"
			default:
				return refused(400, "invalid_input", "computeAccess: Invalid enum value")
			}
		} else {
			k.UserID = strPtr(in, "userId")
			k.EndCustomerID = strPtr(in, "endCustomerId")
			if ca := str(in, "computeAccess"); ca != "" {
				k.ComputeAccess = ca
			}
			if k.UserID != nil && k.ComputeAccess == "manage" {
				k.ComputeAccess = "read"
			}
		}
		if problem := k.applyControls(in); problem != "" {
			return refused(400, "invalid_input", problem)
		}
		if problem := k.RateLimits.merge(in); problem != "" {
			return refused(400, "invalid_input", problem)
		}
		if !k.applyNetwork(in) {
			return refused(400, "invalid_input", "Invalid network rule")
		}
		if k.WorkspaceID != nil {
			w := f.workspaces[*k.WorkspaceID]
			if w == nil {
				return notFound("Workspace not found")
			}
			if k.TeamID != nil && !contains(w.TeamIDs, *k.TeamID) {
				return failed("Grant this team access before creating a key")
			}
			w.HasKeyHistory = true
		}
		k.Paused = in["paused"] == true
		f.keys[id] = k
		secret := k.Prefix + "secretsecret" + k.Suffix
		body := executed("API key created", map[string]any{"keyId": id, "computeAccess": k.ComputeAccess})
		body.body["secret"] = secret
		body.body["sensitive"] = true
		return body
	case "get_client_api_key":
		k, ok := f.keys[str(in, "keyId")]
		if !ok {
			return notFound("No API key with that id exists in this organization")
		}
		scope := "organization"
		if k.UserID != nil {
			scope = "user"
		} else if k.TeamID != nil {
			scope = "team"
		}
		var revokedAt *string
		if k.Revoked {
			s := "2026-12-07T00:00:00.000Z"
			revokedAt = &s
		}
		view := map[string]any{
			"keyId": k.ID, "name": k.Name, "category": k.Category, "description": nil,
			"key": k.Prefix + "…" + k.Suffix, "scope": scope, "userId": k.UserID, "teamId": k.TeamID,
			"active": !k.Revoked, "paused": k.Paused, "compactionEnabled": k.Compact, "computeAccess": k.ComputeAccess,
			"lastUsedAt": nil, "createdAt": "2026-12-01T00:00:00.000Z", "revokedAt": revokedAt,
			"ipAllowlist": k.IPAllowlist, "allowedCountries": k.AllowedCountries,
		}
		for key, value := range k.controlsView() {
			view[key] = value
		}
		return executed("API key", view)
	case "set_api_key_byok_mode":
		k, ok := f.keys[str(in, "keyId")]
		if !ok || k.Revoked {
			return notFound("No active API key with that id exists in this organization")
		}
		if problem := k.applyControls(map[string]any{"byokMode": in["byokMode"]}); problem != "" {
			return refused(400, "invalid_input", problem)
		}
		return executed("BYOK mode set", map[string]any{"keyId": k.ID, "byokMode": k.BYOKMode})
	case "set_api_key_network_rules":
		k, ok := f.keys[str(in, "keyId")]
		if !ok || k.Revoked {
			return notFound("No active API key with that id exists in this organization")
		}
		if len(in) < 2 {
			return refused(400, "invalid_input", "Name ipAllowlist, allowedCountries or both")
		}
		if !k.applyNetwork(in) {
			return refused(400, "invalid_input", "Invalid network rule")
		}
		return executed("Network rules saved", map[string]any{"keyId": k.ID, "ipAllowlist": k.IPAllowlist, "allowedCountries": k.AllowedCountries})
	case "set_api_key_limit":
		k, ok := f.keys[str(in, "keyId")]
		if !ok || k.Revoked {
			return notFound("No active API key with that id exists in this organization")
		}
		if problem := k.applyControls(map[string]any{"limitUsd": in["limitUsd"], "limitReset": in["limitReset"]}); problem != "" {
			return refused(400, "invalid_input", problem)
		}
		if in["limitUsd"] == nil {
			k.LimitUsd, k.LimitReset = nil, nil
		} else if in["limitReset"] == nil {
			k.LimitReset = nil // keep the amount but stop resetting it
		}
		return executed("limit set", map[string]any{"keyId": k.ID, "limitUsd": k.LimitUsd, "limitReset": k.LimitReset})
	case "set_api_key_rate_limit":
		k, ok := f.keys[str(in, "keyId")]
		if !ok || k.Revoked {
			return notFound("No active API key with that id exists in this organization")
		}
		given := 0
		for _, field := range rateLimitFields {
			if _, present := in[field.param]; present {
				given++
			}
		}
		if given == 0 {
			return refused(400, "invalid_input", "Name at least one limit to set or clear")
		}
		if problem := k.RateLimits.merge(in); problem != "" {
			return refused(400, "invalid_input", problem)
		}
		out := map[string]any{"keyId": k.ID}
		k.RateLimits.view(out)
		return executed("rate limits set", out)
	case "set_api_key_expiry":
		k, ok := f.keys[str(in, "keyId")]
		if !ok || k.Revoked {
			return notFound("No active API key with that id exists in this organization")
		}
		if in["expiresAt"] == nil {
			k.ExpiresAt = nil
		} else if problem := k.applyControls(map[string]any{"expiresAt": in["expiresAt"]}); problem != "" {
			return refused(400, "invalid_input", problem)
		}
		return executed("expiry set", map[string]any{"keyId": k.ID, "expiresAt": k.ExpiresAt})
	case "set_api_key_tags":
		k, ok := f.keys[str(in, "keyId")]
		if !ok || k.Revoked {
			return notFound("No active API key with that id exists in this organization")
		}
		if _, present := in["tags"]; !present {
			return refused(400, "invalid_input", "tags is required")
		}
		if problem := k.applyControls(map[string]any{"tags": in["tags"]}); problem != "" {
			return refused(400, "invalid_input", problem)
		}
		return executed("tags set", map[string]any{"keyId": k.ID, "tags": k.Tags})
	case "set_api_key_paused":
		k, ok := f.keys[str(in, "keyId")]
		if !ok {
			return notFound("No API key with that id exists in this organization")
		}
		if k.Revoked {
			return failed("The key is revoked; revocation is permanent")
		}
		want, _ := in["paused"].(bool)
		if k.Paused == want {
			return executed("API key was already in that state", nil)
		}
		k.Paused = want
		return executed("API key toggled", nil)
	case "set_api_key_compaction":
		k, ok := f.keys[str(in, "keyId")]
		if !ok || k.Revoked {
			return failed("Key not found or revoked")
		}
		k.Compact, _ = in["enabled"].(bool)
		return executed("Compaction set", nil)
	case "revoke_client_api_key":
		k, ok := f.keys[str(in, "keyId")]
		if !ok {
			return failed("Key not found")
		}
		if k.Revoked {
			return notFound("Nothing was revoked — the key does not exist in this organization or was already revoked")
		}
		k.Revoked = true
		return executed("API key revoked", nil)

	// --- trace export ---
	case "add_trace_export_destination":
		kind := str(in, "kind")
		if kind != "otlp" && str(in, "secret") == "" {
			return refused(400, "invalid_input", kind+" needs secret")
		}
		if problem := destinationFieldsProblem(kind, in); problem != "" {
			return refused(400, "invalid_input", problem)
		}
		id := f.nextID("9b2c")
		d := &fakeDestination{ID: id, Kind: kind, Name: str(in, "name"), Config: configOf(kind, in), Secret: str(in, "secret"), Enabled: true}
		if enabled, ok := in["enabled"].(bool); ok {
			d.Enabled = enabled
		}
		if problem := d.applySelection(in); problem != "" {
			return refused(400, "invalid_input", problem)
		}
		if kind == "otlp" && d.Config["authHeader"] == nil {
			d.Config["authHeader"] = "Authorization: Bearer"
		}
		if kind == "datadog" && d.Config["service"] == nil {
			d.Config["service"] = "aireserve"
		}
		// The server fills the defaults in and normalizes the prefix, so a read
		// returns them whether or not the caller sent them.
		if kind == "langfuse" && d.Config["baseUrl"] == nil {
			d.Config["baseUrl"] = "https://cloud.langfuse.com"
		}
		if kind == "langsmith" && d.Config["endpoint"] == nil {
			d.Config["endpoint"] = "https://api.smith.langchain.com"
		}
		if kind == "s3" {
			prefix, _ := d.Config["prefix"].(string)
			d.Config["prefix"] = normalizedPrefix(prefix)
		}
		f.destinations[id] = d
		return executed("Destination added", map[string]any{"id": id})
	case "get_trace_export_destination":
		d, ok := f.destinations[str(in, "destinationId")]
		if !ok {
			return notFound("No trace export destination with that id exists in this organization")
		}
		return executed("destination", destinationView(d))
	case "update_trace_export_destination":
		d, ok := f.destinations[str(in, "destinationId")]
		if !ok {
			return notFound("No trace export destination with that id exists in this organization")
		}
		if problem := d.applySelection(in); problem != "" {
			return refused(400, "invalid_input", problem)
		}
		if name := str(in, "name"); name != "" {
			d.Name = name
		}
		for k, v := range configOf(d.Kind, in) {
			d.Config[k] = v
		}
		if d.Kind == "s3" {
			prefix, _ := d.Config["prefix"].(string)
			d.Config["prefix"] = normalizedPrefix(prefix)
		}
		if s := str(in, "secret"); s != "" {
			d.Secret = s
		}
		if clear, _ := in["clearSecret"].(bool); clear {
			if d.Kind != "otlp" {
				return failed("Only an otlp destination can run without a secret")
			}
			d.Secret = ""
		}
		return executed("Destination updated", nil)
	case "set_trace_export_destination_enabled":
		d, ok := f.destinations[str(in, "destinationId")]
		if !ok {
			return notFound("No trace export destination with that id exists in this organization")
		}
		want, _ := in["enabled"].(bool)
		d.Enabled = want
		return executed("set", nil)
	case "remove_trace_export_destination":
		d, ok := f.destinations[str(in, "destinationId")]
		if !ok {
			return notFound("Nothing was removed — the destination does not exist in this organization")
		}
		delete(f.destinations, d.ID)
		return executed("Destination removed", map[string]any{"removed": true})
	}
	if rep, handled := f.dispatchScim(op, in); handled {
		return rep
	}
	if rep, handled := f.dispatchCredentialWorkspaces(op, in); handled {
		return rep
	}
	if rep, handled := f.dispatchGuardrails(op, in); handled {
		return rep
	}
	if rep, handled := f.dispatchSettings(op, in); handled {
		return rep
	}
	if rep, handled := f.dispatchOrg(op, in); handled {
		return rep
	}
	return refused(404, "unknown_op", "Unknown operation \""+op+"\".")
}

func configOf(kind string, in map[string]any) map[string]any {
	out := map[string]any{}
	var keys []string
	switch kind {
	case "otlp":
		keys = []string{"endpoint", "authHeader"}
	case "webhook":
		keys = []string{"url"}
	case "datadog":
		keys = []string{"site", "service", "tags"}
	case "langfuse":
		keys = []string{"baseUrl", "publicKey"}
	case "s3":
		keys = []string{"bucket", "region", "prefix", "endpoint"}
	case "langsmith":
		keys = []string{"endpoint", "project"}
	}
	for _, k := range keys {
		if v, ok := in[k]; ok {
			out[k] = v
		}
	}
	return out
}

func (d *fakeDestination) applySelection(in map[string]any) string {
	if d.Selection == nil {
		d.Selection = map[string]any{"samplingRate": nil, "allowedWorkspaceIds": nil, "allowedTeamIds": nil, "allowedApiKeyIds": nil, "allowedModels": nil}
	}
	if raw, present := in["samplingRate"]; present {
		if rate, ok := raw.(float64); raw != nil && (!ok || rate < 0 || rate > 1) {
			return "samplingRate must be between 0 and 1"
		}
		d.Selection["samplingRate"] = raw
	}
	for _, field := range []string{"allowedWorkspaceIds", "allowedTeamIds", "allowedApiKeyIds", "allowedModels"} {
		if raw, present := in[field]; present {
			if values, ok := raw.([]any); raw != nil && (!ok || len(values) == 0) {
				return field + " must be a nonempty array or null"
			}
			d.Selection[field] = raw
		}
	}
	return ""
}

func fakeSuffix(secret string) string {
	return secret[max(0, len(secret)-4):]
}

func destinationView(d *fakeDestination) map[string]any {
	var suffix *string
	if d.Secret != "" {
		s := fakeSuffix(d.Secret)
		suffix = &s
	}
	row := map[string]any{
		"id": d.ID, "kind": d.Kind, "name": d.Name, "config": d.Config, "enabled": d.Enabled,
		"hasSecret": d.Secret != "", "secretSuffix": suffix,
		"createdAt": "2026-12-01T00:00:00.000Z", "updatedAt": "2026-12-01T00:00:00.000Z", "health": nil,
	}
	for k, v := range d.Selection {
		row[k] = v
	}
	return row
}

// destinationFieldsProblem mirrors the server's per-kind required fields and
// the S3 secret shape on add_trace_export_destination.
func destinationFieldsProblem(kind string, in map[string]any) string {
	required := map[string][]string{
		"otlp": {"endpoint"}, "webhook": {"url"}, "datadog": {"site"},
		"langfuse": {"publicKey"}, "s3": {"bucket", "region"}, "langsmith": {"project"},
	}
	for _, key := range required[kind] {
		if str(in, key) == "" {
			return kind + " needs " + key
		}
	}
	if kind == "s3" {
		secret := str(in, "secret")
		if !strings.Contains(secret, ":") || strings.HasPrefix(secret, ":") || strings.HasSuffix(secret, ":") {
			return "s3 secret must be ACCESS_KEY_ID:SECRET_ACCESS_KEY"
		}
	}
	return ""
}

// normalizedPrefix is the server's S3 prefix rule: default aireserve-traces/,
// no leading slash, a trailing slash added.
func normalizedPrefix(prefix string) string {
	prefix = strings.Trim(strings.TrimSpace(prefix), "/")
	if prefix == "" {
		return "aireserve-traces/"
	}
	return prefix + "/"
}

// applyControls writes the per-key controls from an op input with the
// server's rules (lib/api-keys/limits.ts): a positive limit up to 1,000,000,
// a reset only with a limit, an expiry in the future, at most five tags with
// unique keys and no colon. An absent field is left alone.
func (k *fakeKey) applyControls(in map[string]any) string {
	if _, present := in["byokMode"]; present {
		switch mode := str(in, "byokMode"); mode {
		case "inherit", "disabled", "preferred", "required":
			k.BYOKMode = mode
		default:
			return "byokMode: Invalid enum value"
		}
	}
	if raw, present := in["limitUsd"]; present && raw != nil {
		limit, _ := raw.(float64)
		if limit <= 0 || limit > 1_000_000 {
			return "limitUsd must be positive and at most 1,000,000"
		}
		k.LimitUsd = &limit
	}
	if raw, present := in["limitReset"]; present && raw != nil {
		reset, _ := raw.(string)
		switch reset {
		case "daily", "weekly", "monthly":
		default:
			return "limitReset must be daily, weekly or monthly"
		}
		if k.LimitUsd == nil {
			return "limitReset needs limitUsd"
		}
		k.LimitReset = &reset
	}
	if raw, present := in["expiresAt"]; present && raw != nil {
		at, _ := raw.(string)
		when, err := time.Parse(time.RFC3339Nano, at)
		if err != nil {
			return "expiresAt must be an ISO 8601 datetime"
		}
		if !when.After(time.Now()) {
			return "expiresAt must be in the future"
		}
		stored := when.UTC().Format("2006-01-02T15:04:05.000Z07:00")
		k.ExpiresAt = &stored
	}
	if raw, present := in["tags"]; present && raw != nil {
		list, _ := raw.([]any)
		if len(list) > 5 {
			return "At most 5 tags"
		}
		seen := map[string]bool{}
		tags := make([]map[string]any, 0, len(list))
		for _, item := range list {
			tag, _ := item.(map[string]any)
			key, _ := tag["key"].(string)
			if key == "" || strings.Contains(key, ":") {
				return "A tag key is 1 to 64 characters without a colon"
			}
			if seen[strings.ToLower(key)] {
				return "Tag keys must be unique"
			}
			seen[strings.ToLower(key)] = true
			var value any
			if v, ok := tag["value"].(string); ok {
				value = v
			}
			tags = append(tags, map[string]any{"key": key, "value": value})
		}
		k.Tags = tags
	}
	return ""
}

func (k *fakeKey) inWorkspace(id string) bool {
	if k.WorkspaceID == nil {
		return id == ""
	}
	return *k.WorkspaceID == id
}

// controlsView is the per-key part of every key read.
func (k *fakeKey) controlsView() map[string]any {
	var remaining, windowStart any
	if k.LimitUsd != nil {
		remaining = *k.LimitUsd - k.WindowUsage
		if k.LimitReset != nil {
			windowStart = "2026-12-01T00:00:00.000Z"
		}
	}
	expired := false
	if k.ExpiresAt != nil {
		if when, err := time.Parse(time.RFC3339Nano, *k.ExpiresAt); err == nil {
			expired = !when.After(time.Now())
		}
	}
	tags := k.Tags
	if tags == nil {
		tags = []map[string]any{}
	}
	view := map[string]any{
		"workspaceId": k.WorkspaceID,
		"limitUsd":    k.LimitUsd, "limitReset": k.LimitReset, "limitRemainingUsd": remaining, "windowUsageUsd": k.WindowUsage,
		"windowStartedAt": windowStart, "expiresAt": k.ExpiresAt, "expired": expired, "tags": tags, "endCustomerId": k.EndCustomerID,
	}
	if k.BYOKMode != "" {
		view["byokMode"] = k.BYOKMode
	}
	k.RateLimits.view(view)
	return view
}

// fakeRateLimits are the four windows (AIR-1879) on a key, a team's budget
// row or a member's cap: a whole number from 0 to 1,000,000,000, or nil.
type fakeRateLimits struct {
	RPM, RPD, TPM, TPD *float64
}

func (l *fakeRateLimits) slot(param string) **float64 {
	switch param {
	case "requestsPerMinute":
		return &l.RPM
	case "requestsPerDay":
		return &l.RPD
	case "tokensPerMinute":
		return &l.TPM
	default:
		return &l.TPD
	}
}

// merge is the server's reading of a submission that keeps what is left
// out: a number replaces that limit, null clears it, an absent field keeps
// the stored one. A fraction, a negative or a number past the ceiling is
// refused naming the field.
func (l *fakeRateLimits) merge(in map[string]any) string {
	for _, field := range rateLimitFields {
		raw, present := in[field.param]
		if !present {
			continue
		}
		if raw == nil {
			*l.slot(field.param) = nil
			continue
		}
		n, ok := raw.(float64)
		if !ok || n != float64(int64(n)) || n < 0 {
			return "The " + field.attr + " limit must be a whole number of zero or more"
		}
		if n > rateLimitMax {
			return "The " + field.attr + " limit can't exceed 1,000,000,000"
		}
		*l.slot(field.param) = &n
	}
	return ""
}

// replace is the server's reading of a submission that replaces the row:
// a field left out is no limit.
func (l *fakeRateLimits) replace(in map[string]any) string {
	*l = fakeRateLimits{}
	full := map[string]any{}
	for _, field := range rateLimitFields {
		full[field.param] = in[field.param]
	}
	return l.merge(full)
}

// view puts the four on a read, nil for a window not set.
func (l fakeRateLimits) view(out map[string]any) {
	out["requestsPerMinute"], out["requestsPerDay"], out["tokensPerMinute"], out["tokensPerDay"] = l.RPM, l.RPD, l.TPM, l.TPD
}

// tagMatches is list_client_api_keys' `tag` filter: `team` matches the key
// with any value, `team:billing` that exact value, case-insensitively.
func (k *fakeKey) tagMatches(filter string) bool {
	wantKey, wantValue, exact := strings.Cut(strings.ToLower(filter), ":")
	for _, tag := range k.Tags {
		key, _ := tag["key"].(string)
		if strings.ToLower(key) != wantKey {
			continue
		}
		if !exact {
			return true
		}
		if value, ok := tag["value"].(string); ok && strings.ToLower(value) == wantValue {
			return true
		}
	}
	return false
}
