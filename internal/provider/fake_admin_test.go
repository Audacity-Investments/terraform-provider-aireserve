package provider

import (
	"encoding/json"
	"fmt"
	"net/http"
	"net/http/httptest"
	"strings"
	"sync"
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
	calls        []string
	seq          int
}

type fakeTeam struct {
	ID, Name       string
	ParentID       *string
	MemberCount    int64
	AllocationUsd  *float64
	TeamKeysBudget *float64
	MemberCaps     bool // a member holds a personal cap: remove_team_cap is refused
}

type fakeKey struct {
	ID, Name, Prefix, Suffix string
	Category, UserID, TeamID *string
	ComputeAccess            string
	Paused, Revoked, Compact bool
}

type fakeDestination struct {
	ID, Kind, Name string
	Config         map[string]any
	Secret         string
	Enabled        bool
}

func newFakeAdmin(token string) *fakeAdmin {
	f := &fakeAdmin{
		token:        token,
		teams:        map[string]*fakeTeam{},
		keys:         map[string]*fakeKey{},
		destinations: map[string]*fakeDestination{},
	}
	f.server = httptest.NewServer(http.HandlerFunc(f.handle))
	return f
}

func (f *fakeAdmin) Close() { f.server.Close() }

func (f *fakeAdmin) nextID(prefix string) string {
	f.seq++
	return fmt.Sprintf("%s%08d-0000-4000-8000-000000000000", prefix, f.seq)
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
	"delete_team":                     true,
	"create_client_api_key":           true,
	"create_team_api_key":             true,
	"revoke_client_api_key":           true,
	"add_trace_export_destination":    true,
	"update_trace_export_destination": true,
	"remove_trace_export_destination": true,
}

func (f *fakeAdmin) handle(w http.ResponseWriter, r *http.Request) {
	if r.Header.Get("Authorization") != "Bearer "+f.token {
		w.WriteHeader(401)
		_, _ = w.Write([]byte(`{"error":"invalid_token","error_description":"unknown token"}`))
		return
	}
	op := strings.TrimPrefix(r.URL.Path, "/v1/admin/")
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
		return executed("Team "+t.Name, map[string]any{
			"teamId": t.ID, "name": t.Name, "parentTeamId": t.ParentID, "memberCount": t.MemberCount,
			"allocatedUsd": t.AllocationUsd, "ownUsd": t.AllocationUsd, "teamKeysBudgetUsd": t.TeamKeysBudget,
			"spendUsd": 12.5, "ownSpendUsd": 12.5, "budgetPeriod": "monthly",
		})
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
		return executed("Allocation set", nil)
	case "remove_team_cap":
		t, ok := f.teams[str(in, "teamId")]
		if !ok {
			return failed("Team not found")
		}
		if t.MemberCaps {
			return failed("Refused while members hold personal spend caps")
		}
		t.AllocationUsd, t.TeamKeysBudget = nil, nil
		return executed("Allocation removed", map[string]any{"removed": true})

	// --- keys ---
	case "create_client_api_key", "create_team_api_key":
		for _, k := range f.keys {
			if k.Name == str(in, "name") && !k.Revoked {
				return failed("A key with this name already exists")
			}
		}
		id := f.nextID("3fa4")
		k := &fakeKey{ID: id, Name: str(in, "name"), Prefix: "aireserve_api_" + id[:4], Suffix: id[4:8],
			Category: strPtr(in, "category"), ComputeAccess: "manage"}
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
			if ca := str(in, "computeAccess"); ca != "" {
				k.ComputeAccess = ca
			}
			if k.UserID != nil && k.ComputeAccess == "manage" {
				k.ComputeAccess = "read"
			}
		}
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
		return executed("API key", map[string]any{
			"keyId": k.ID, "name": k.Name, "category": k.Category, "description": nil,
			"key": k.Prefix + "…" + k.Suffix, "scope": scope, "userId": k.UserID, "teamId": k.TeamID,
			"active": !k.Revoked, "paused": k.Paused, "compactionEnabled": k.Compact, "computeAccess": k.ComputeAccess,
			"lastUsedAt": nil, "createdAt": "2026-12-01T00:00:00.000Z", "revokedAt": revokedAt,
		})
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
		id := f.nextID("9b2c")
		d := &fakeDestination{ID: id, Kind: kind, Name: str(in, "name"), Config: configOf(kind, in), Secret: str(in, "secret"), Enabled: true}
		if kind == "otlp" && d.Config["authHeader"] == nil {
			d.Config["authHeader"] = "Authorization: Bearer"
		}
		if kind == "datadog" && d.Config["service"] == nil {
			d.Config["service"] = "aireserve"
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
		if name := str(in, "name"); name != "" {
			d.Name = name
		}
		for k, v := range configOf(d.Kind, in) {
			d.Config[k] = v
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
	}
	for _, k := range keys {
		if v, ok := in[k]; ok {
			out[k] = v
		}
	}
	return out
}

func destinationView(d *fakeDestination) map[string]any {
	var suffix *string
	if d.Secret != "" {
		s := d.Secret[len(d.Secret)-4:]
		suffix = &s
	}
	return map[string]any{
		"id": d.ID, "kind": d.Kind, "name": d.Name, "config": d.Config, "enabled": d.Enabled,
		"hasSecret": d.Secret != "", "secretSuffix": suffix,
		"createdAt": "2026-12-01T00:00:00.000Z", "updatedAt": "2026-12-01T00:00:00.000Z", "health": nil,
	}
}
