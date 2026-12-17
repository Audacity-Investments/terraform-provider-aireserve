package admin

import (
	"context"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"
)

// The exchange is RFC 8693 on /mcp/oauth/token: a form, no bearer, the
// policy id and the subject token; the answer's token is what every later
// call carries, renewed before expires_in runs out.
func TestFederatedClientExchangesAndRenews(t *testing.T) {
	var exchanges, bearers []string
	expiresIn := "3600"
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		switch r.URL.Path {
		case "/mcp/oauth/token":
			if r.Header.Get("Authorization") != "" || r.Header.Get("Content-Type") != "application/x-www-form-urlencoded" {
				t.Errorf("exchange request: auth %q content-type %q", r.Header.Get("Authorization"), r.Header.Get("Content-Type"))
			}
			_ = r.ParseForm()
			exchanges = append(exchanges, r.PostForm.Get("subject_token"))
			if r.PostForm.Get("grant_type") != "urn:ietf:params:oauth:grant-type:token-exchange" ||
				r.PostForm.Get("subject_token_type") != "urn:ietf:params:oauth:token-type:jwt" ||
				r.PostForm.Get("federation_policy_id") != "pol_1" || r.PostForm.Get("scope") != "management" {
				t.Errorf("exchange form = %v", r.PostForm)
			}
			_, _ = w.Write([]byte(`{"access_token":"aireserve_mcp_fed_` + itoa(len(exchanges)) + `","issued_token_type":"urn:ietf:params:oauth:token-type:access_token","token_type":"Bearer","expires_in":` + expiresIn + `,"scope":"mcp:read mcp:write"}`))
		case "/v1/admin/get_team":
			bearers = append(bearers, r.Header.Get("Authorization"))
			_, _ = w.Write([]byte(`{"status":"executed","ok":true,"summary":"s","message":"m","data":{"teamId":"t1"}}`))
		default:
			t.Errorf("unexpected path %s", r.URL.Path)
		}
	}))
	defer srv.Close()

	// Inline token: exchanged once at Exchange, reused by the calls.
	c := NewFederated(srv.URL, Federation{PolicyID: "pol_1", Token: "eyJ.one"})
	if !c.Federated() {
		t.Fatal("client should be federated")
	}
	expiresAt, err := c.Exchange(context.Background())
	if err != nil {
		t.Fatal(err)
	}
	if until := time.Until(expiresAt); until < 59*time.Minute || until > 61*time.Minute {
		t.Errorf("expiresAt %v from now, want about an hour", until)
	}
	for i := 0; i < 2; i++ {
		if _, err := c.Call(context.Background(), "get_team", map[string]any{"teamId": "t1"}, nil); err != nil {
			t.Fatal(err)
		}
	}
	if len(exchanges) != 1 || c.Exchanges() != 1 {
		t.Errorf("exchanges = %d, want 1", len(exchanges))
	}
	if len(bearers) != 2 || bearers[0] != "Bearer aireserve_mcp_fed_1" || bearers[1] != bearers[0] {
		t.Errorf("bearers = %v", bearers)
	}

	// A token file is read on every exchange, so a refreshed file is used;
	// a short expires_in makes the next call renew.
	dir := t.TempDir()
	file := filepath.Join(dir, "token")
	if err := os.WriteFile(file, []byte(" eyJ.file.one\n"), 0o600); err != nil {
		t.Fatal(err)
	}
	expiresIn = "10" // under renewBefore: every call exchanges again
	c = NewFederated(srv.URL, Federation{PolicyID: "pol_1", TokenFile: file})
	if _, err := c.Call(context.Background(), "get_team", map[string]any{"teamId": "t1"}, nil); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(file, []byte("eyJ.file.two"), 0o600); err != nil {
		t.Fatal(err)
	}
	if _, err := c.Call(context.Background(), "get_team", map[string]any{"teamId": "t1"}, nil); err != nil {
		t.Fatal(err)
	}
	if got := strings.Join(exchanges[1:], ","); got != "eyJ.file.one,eyJ.file.two" {
		t.Errorf("file tokens exchanged = %q", got)
	}
}

// A 401 from the door on an exchanged token exchanges again once and
// repeats; a second 401 is returned as the door's error, never a loop.
func TestFederatedClientRetriesOnceAfterARefusedToken(t *testing.T) {
	var minted int
	var accept string
	var attempts int
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		switch r.URL.Path {
		case "/mcp/oauth/token":
			minted++
			accept = "Bearer fed_" + itoa(minted)
			_, _ = w.Write([]byte(`{"access_token":"fed_` + itoa(minted) + `","token_type":"Bearer","expires_in":3600}`))
		case "/v1/admin/get_team":
			attempts++
			if r.Header.Get("Authorization") != accept || attempts == 1 {
				w.WriteHeader(401)
				_, _ = w.Write([]byte(`{"error":"invalid_token","error_description":"revoked"}`))
				return
			}
			_, _ = w.Write([]byte(`{"status":"executed","ok":true,"summary":"s","message":"m"}`))
		}
	}))
	defer srv.Close()
	c := NewFederated(srv.URL, Federation{PolicyID: "pol_1", Token: "eyJ"})
	if _, err := c.Call(context.Background(), "get_team", map[string]any{}, nil); err != nil {
		t.Fatalf("call after one refusal: %v", err)
	}
	if minted != 2 || attempts != 2 {
		t.Errorf("minted %d attempts %d, want 2 and 2", minted, attempts)
	}
}

// The endpoint's refusal is the error, in the OAuth shape with the server's
// description; a 5xx is not a refusal.
func TestFederatedClientSurfacesExchangeErrors(t *testing.T) {
	status := 400
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Retry-After", "60")
		w.WriteHeader(status)
		_, _ = w.Write([]byte(`{"error":"invalid_grant","error_description":"the token's subject does not match the policy's subject pattern"}`))
	}))
	defer srv.Close()
	c := NewFederated(srv.URL, Federation{PolicyID: "pol_1", Token: "eyJ"})
	_, err := c.Exchange(context.Background())
	if err == nil || !IsExchangeRefusal(err) {
		t.Fatalf("err = %v, want an exchange refusal", err)
	}
	if msg := err.Error(); !strings.Contains(msg, "invalid_grant") || !strings.Contains(msg, "subject pattern") || !strings.Contains(msg, "HTTP 400") {
		t.Errorf("message = %q", msg)
	}
	status = 503
	_, err = c.Exchange(context.Background())
	if err == nil || IsExchangeRefusal(err) {
		t.Fatalf("err = %v, want a non-refusal exchange error", err)
	}
	// A missing file is reported before anything is sent.
	c = NewFederated(srv.URL, Federation{PolicyID: "pol_1", TokenFile: filepath.Join(t.TempDir(), "absent")})
	if _, err := c.Exchange(context.Background()); err == nil || !strings.Contains(err.Error(), "read the OIDC token file") {
		t.Errorf("missing file: %v", err)
	}
}

func TestMalformedTokenResponseNeverAppearsInDiagnostics(t *testing.T) {
	for _, status := range []int{200, 503} {
		srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
			w.WriteHeader(status)
			_, _ = w.Write([]byte(`{"access_token":"secret-canary",`))
		}))
		c := NewFederated(srv.URL, Federation{PolicyID: "pol_1", Token: "eyJ"})
		_, err := c.Exchange(context.Background())
		srv.Close()
		if err == nil || strings.Contains(err.Error(), "secret-canary") {
			t.Errorf("unexpected diagnostic for %d: %v", status, err)
		}
	}
}

func itoa(n int) string {
	if n == 0 {
		return "0"
	}
	var b []byte
	for n > 0 {
		b = append([]byte{byte('0' + n%10)}, b...)
		n /= 10
	}
	return string(b)
}
