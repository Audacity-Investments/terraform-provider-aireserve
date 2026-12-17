package admin

import (
	"context"
	"encoding/json"
	"errors"
	"net/http"
	"net/http/httptest"
	"strings"
	"sync/atomic"
	"testing"
)

func TestGatewayRedirectsAreNotFollowed(t *testing.T) {
	for _, status := range []int{http.StatusTemporaryRedirect, http.StatusPermanentRedirect} {
		t.Run(http.StatusText(status), func(t *testing.T) {
			var requests atomic.Int32
			srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
				requests.Add(1)
				if r.URL.Path == "/unexpected" {
					t.Error("client followed a gateway redirect")
					w.WriteHeader(http.StatusNotFound)
					return
				}
				w.Header().Set("Location", "/unexpected")
				w.WriteHeader(status)
				// A redirect must not count as an executed operation either.
				_, _ = w.Write([]byte(`{"status":"executed","ok":true}`))
			}))
			defer srv.Close()
			ctx := t.Context()
			fed := NewFederated(srv.URL, Federation{PolicyID: "policy", Token: "fixture"})
			var exchangeErr *ExchangeError
			if _, err := fed.Exchange(ctx); !errors.As(err, &exchangeErr) || exchangeErr.HTTPStatus != status {
				t.Fatalf("expected rejected exchange with HTTP %d, got %v", status, err)
			}
			client := New(srv.URL, "fixture")
			var opErr *Error
			if _, err := client.Call(ctx, "get_team", map[string]any{}, nil); !errors.As(err, &opErr) || opErr.HTTPStatus != status {
				t.Fatalf("expected rejected operation with HTTP %d, got %v", status, err)
			}
			if err := client.RequireInputs(ctx, "get_team", []string{"teamId"}); err == nil || requests.Load() != 3 {
				t.Fatalf("expected one request per endpoint and a catalog error, got %d requests and %v", requests.Load(), err)
			}
		})
	}
}

func TestCredentialWorkspaceRequiresDeployedScope(t *testing.T) {
	var catalogs, posts atomic.Int32
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.Method == http.MethodGet && r.URL.Path == "/v1/admin/ops" {
			catalogs.Add(1)
			_, _ = w.Write([]byte(`{"ops":[{"id":"get_provider_key","inputSchema":{"properties":{"provider":{}}}}]}`))
			return
		}
		posts.Add(1)
		_, _ = w.Write([]byte(`{"status":"executed","ok":true}`))
	}))
	defer srv.Close()
	c := New(srv.URL, "test")
	ctx := context.Background()
	if _, err := c.Call(ctx, "get_provider_key", map[string]any{"provider": "openai"}, nil); err != nil || catalogs.Load() != 0 {
		t.Fatalf("an unscoped read must still work on an older server: %v", err)
	}
	for _, op := range []string{
		"create_client_api_key", "create_team_api_key", "list_client_api_keys",
		"get_provider_key", "list_provider_keys", "set_provider_key", "set_provider_key_policy", "remove_provider_key",
		"get_cloud_account", "list_cloud_accounts", "connect_cloud_account", "disconnect_cloud_account",
	} {
		in := map[string]any{"workspaceId": "abc12345-0000-4000-8000-000000000001"}
		if _, err := c.Call(ctx, op, in, nil); err == nil || !strings.Contains(err.Error(), op+".workspaceId") {
			t.Errorf("%s did not fail closed: %v", op, err)
		}
	}
	if _, err := c.Call(ctx, "get_provider_key", map[string]string{"workspaceId": ""}, nil); err == nil {
		t.Error("an unresolved workspace must not select the default")
	}
	if catalogs.Load() != 1 || posts.Load() != 1 {
		t.Fatalf("expected a cached catalog and only the unscoped POST, got %d and %d", catalogs.Load(), posts.Load())
	}
}

func TestRequireInputsCachesOnlyVerifiedCatalogs(t *testing.T) {
	var gets atomic.Int32
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.Method != http.MethodGet || r.URL.Path != "/v1/admin/ops" || r.UserAgent() != userAgent() {
			t.Errorf("unexpected catalog request %s %s (%s)", r.Method, r.URL.Path, r.UserAgent())
		}
		switch gets.Add(1) {
		case 1:
			w.WriteHeader(http.StatusServiceUnavailable)
		case 2:
			_, _ = w.Write([]byte(`{"ops":[`))
			return
		}
		_, _ = w.Write([]byte(`{"ops":[
			{"id":"create_client_api_key","inputSchema":{"properties":{"paused":{},"ipAllowlist":{}}}},
			{"id":"create_team_api_key","inputSchema":{"properties":{"paused":{}}}}
		]}`))
	}))
	defer srv.Close()
	c := New(srv.URL, "test")
	ctx := context.Background()
	fields := []string{"paused", "ipAllowlist"}
	for range 2 {
		if err := c.RequireInputs(ctx, "create_client_api_key", fields); err == nil {
			t.Error("a failed or malformed catalog must not authorize minting")
		}
	}
	if err := c.RequireInputs(ctx, "create_client_api_key", fields); err != nil {
		t.Fatalf("supported fields refused: %v", err)
	}
	if err := c.RequireInputs(ctx, "create_team_api_key", fields); err == nil || !strings.Contains(err.Error(), "create_team_api_key.ipAllowlist") {
		t.Errorf("must check every field on the selected operation: %v", err)
	}
	if gets.Load() != 3 {
		t.Fatalf("expected two failed checks and one cached catalog, got %d reads", gets.Load())
	}
}

func TestCatalogRefreshesOnlyRefusedFederatedTokens(t *testing.T) {
	for _, tc := range []struct {
		name      string
		federated bool
		accept    bool
		wantGets  int32
	}{
		{"renewed", true, true, 2},
		{"still refused", true, false, 2},
		{"static token", false, false, 1},
	} {
		t.Run(tc.name, func(t *testing.T) {
			var gets atomic.Int32
			srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
				switch r.URL.Path {
				case exchangePath:
					_, _ = w.Write([]byte(`{"access_token":"fed-` + itoa(int(gets.Load())) + `","expires_in":3600}`))
				case "/v1/admin/ops":
					if gets.Add(1) != 2 || !tc.accept || r.Header.Get("Authorization") != "Bearer fed-1" {
						w.WriteHeader(http.StatusUnauthorized)
						return
					}
					_, _ = w.Write([]byte(`{"ops":[{"id":"get_provider_key","inputSchema":{"properties":{"workspaceId":{}}}}]}`))
				default:
					t.Errorf("unexpected operation %s", r.URL.Path)
				}
			}))
			defer srv.Close()
			client := New(srv.URL, "test")
			if tc.federated {
				client = NewFederated(srv.URL, Federation{PolicyID: "policy", Token: "fixture"})
			}
			err := client.RequireInputs(context.Background(), "get_provider_key", []string{"workspaceId"})
			if (err == nil) != tc.accept || gets.Load() != tc.wantGets {
				t.Fatalf("catalog: %v, got %d reads, want %d", err, gets.Load(), tc.wantGets)
			}
		})
	}
}

func TestCallDecodesDataAndSendsBearer(t *testing.T) {
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.URL.Path != "/v1/admin/get_team" || r.Method != http.MethodPost {
			t.Errorf("unexpected %s %s", r.Method, r.URL.Path)
		}
		if got := r.Header.Get("Authorization"); got != "Bearer aireserve_mcp_x" {
			t.Errorf("authorization = %q", got)
		}
		var in map[string]any
		_ = json.NewDecoder(r.Body).Decode(&in)
		if in["teamId"] != "t1" {
			t.Errorf("input = %v", in)
		}
		_, _ = w.Write([]byte(`{"status":"executed","ok":true,"summary":"Read team","message":"Team Platform","data":{"teamId":"t1","name":"Platform"}}`))
	}))
	defer srv.Close()

	var out struct {
		TeamID string `json:"teamId"`
		Name   string `json:"name"`
	}
	outcome, err := New(srv.URL+"/", "aireserve_mcp_x").Call(context.Background(), "get_team", map[string]any{"teamId": "t1"}, &out)
	if err != nil {
		t.Fatal(err)
	}
	if !outcome.OK || out.Name != "Platform" {
		t.Fatalf("outcome %+v out %+v", outcome, out)
	}
}

// The high-stakes ops answer 428 first; Call confirms them itself, repeating
// the same body with the token, and tells OnConfirm the consent line.
func TestCallConfirmsHighStakesOps(t *testing.T) {
	var bodies []map[string]any
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		var in map[string]any
		_ = json.NewDecoder(r.Body).Decode(&in)
		bodies = append(bodies, in)
		if in["confirmToken"] == nil {
			w.WriteHeader(428)
			_, _ = w.Write([]byte(`{"status":"needs_confirmation","summary":"Create organization API key \"CI\"","confirmNote":"Mints a live credential.","confirmToken":"ct-1","error":"needs confirmation"}`))
			return
		}
		if in["confirmToken"] != "ct-1" || in["name"] != "CI" {
			w.WriteHeader(400)
			_, _ = w.Write([]byte(`{"status":"refused","code":"confirm_invalid","error":"bad retry"}`))
			return
		}
		_, _ = w.Write([]byte(`{"status":"executed","ok":true,"summary":"s","message":"created","data":{"keyId":"k1"},"secret":"aireserve_api_x"}`))
	}))
	defer srv.Close()

	c := New(srv.URL, "t")
	var confirmed []string
	c.OnConfirm = func(_ context.Context, op, summary, note string) {
		confirmed = append(confirmed, op+"|"+summary+"|"+note)
	}
	var out struct {
		KeyID string `json:"keyId"`
	}
	outcome, err := c.Call(context.Background(), "create_client_api_key", map[string]any{"name": "CI"}, &out)
	if err != nil {
		t.Fatal(err)
	}
	if outcome.Secret != "aireserve_api_x" || out.KeyID != "k1" {
		t.Fatalf("outcome %+v out %+v", outcome, out)
	}
	if len(bodies) != 2 || bodies[0]["confirmToken"] != nil || bodies[1]["confirmToken"] != "ct-1" {
		t.Fatalf("bodies = %v", bodies)
	}
	want := `create_client_api_key|Create organization API key "CI"|Mints a live credential.`
	if len(confirmed) != 1 || confirmed[0] != want {
		t.Fatalf("confirmed = %v", confirmed)
	}
}

// A door that keeps asking is a fault, not a loop.
func TestCallRefusesEndlessConfirmation(t *testing.T) {
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
		w.WriteHeader(428)
		_, _ = w.Write([]byte(`{"status":"needs_confirmation","summary":"s","confirmToken":"ct","error":"e"}`))
	}))
	defer srv.Close()
	_, err := New(srv.URL, "t").Call(context.Background(), "delete_team", map[string]any{"teamId": "t1"}, nil)
	e, ok := err.(*Error)
	if !ok || e.Status != "needs_confirmation" || e.HTTPStatus != 428 {
		t.Fatalf("err = %v", err)
	}
}

func TestCallAnswers(t *testing.T) {
	cases := []struct {
		name     string
		status   int
		body     string
		notFound bool
		code     string
		msg      string
	}{
		{"executed not found", 404, `{"status":"executed","ok":false,"code":"not_found","summary":"s","message":"No team with that id exists in this organization"}`, true, "not_found", "No team with that id exists in this organization"},
		{"missing result", 404, `{"status":"executed","code":"not_found"}`, false, "", "unexpected not-found response"},
		{"null result", 404, `{"status":"executed","ok":null,"code":"not_found"}`, false, "", "unexpected not-found response"},
		{"contradictory result", 404, `{"status":"executed","ok":true,"code":"not_found"}`, false, "", "unexpected not-found response"},
		{"wrong proposal status", 200, `{"status":"needs_confirmation","summary":"s","confirmToken":"ct"}`, false, "", "invalid confirmation proposal"},
		{"blank proposal token", 428, `{"status":"needs_confirmation","summary":"s","confirmToken":" "}`, false, "", "invalid confirmation proposal"},
		{"missing consent line", 428, `{"status":"needs_confirmation","confirmToken":"ct"}`, false, "", "invalid confirmation proposal"},
		{"executed failure", 422, `{"status":"executed","ok":false,"summary":"s","message":"Team not found"}`, false, "", "Team not found"},
		{"refused unknown op", 404, `{"status":"refused","code":"unknown_op","error":"Unknown operation"}`, false, "unknown_op", "Unknown operation"},
		{"refused scope", 403, `{"status":"refused","code":"insufficient_scope","error":"needs mcp:write"}`, false, "insufficient_scope", "needs mcp:write"},
		{"internal", 500, `{"status":"error","code":"internal_error","error":"boom"}`, false, "internal_error", "boom"},
		{"auth", 401, `{"error":"invalid_token","error_description":"expired"}`, false, "", "invalid_token"},
		{"internal not found", 500, `{"status":"executed","ok":false,"code":"not_found","message":"Retry"}`, false, "not_found", "Retry"},
		{"malformed credential response", 200, `{"secret":"do-not-print",`, false, "", "unexpected response: invalid JSON"},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
				w.WriteHeader(tc.status)
				_, _ = w.Write([]byte(tc.body))
			}))
			defer srv.Close()
			_, err := New(srv.URL, "t").Call(context.Background(), "get_team", map[string]any{}, nil)
			if err == nil {
				t.Fatal("expected error")
			}
			if IsNotFound(err) != tc.notFound {
				t.Errorf("IsNotFound = %v, want %v (%v)", IsNotFound(err), tc.notFound, err)
			}
			e, ok := err.(*Error)
			if !ok {
				t.Fatalf("not *Error: %T", err)
			}
			if e.Code != tc.code || e.Message != tc.msg || e.HTTPStatus != tc.status {
				t.Errorf("got %+v", e)
			}
		})
	}
}
