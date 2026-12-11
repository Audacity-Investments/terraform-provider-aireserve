package admin

import (
	"context"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"testing"
)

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
		{"executed failure", 422, `{"status":"executed","ok":false,"summary":"s","message":"Team not found"}`, false, "", "Team not found"},
		{"refused unknown op", 404, `{"status":"refused","code":"unknown_op","error":"Unknown operation"}`, false, "unknown_op", "Unknown operation"},
		{"refused scope", 403, `{"status":"refused","code":"insufficient_scope","error":"needs mcp:write"}`, false, "insufficient_scope", "needs mcp:write"},
		{"internal", 500, `{"status":"error","code":"internal_error","error":"boom"}`, false, "internal_error", "boom"},
		{"auth", 401, `{"error":"invalid_token","error_description":"expired"}`, false, "", "invalid_token"},
		{"html", 502, `<html>bad gateway</html>`, false, "", "unexpected response: <html>bad gateway</html>"},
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
