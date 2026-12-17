package provider

import (
	"encoding/json"
	"net/http"
	"strings"
	"time"
)

// fakeFederation is the token endpoint's state: the one policy the fake
// knows, the OIDC token it accepts for it, and the management tokens it has
// minted (each valid until its expiry or until a test revokes it). The
// refusals mirror apps/web/app/mcp/oauth/token/route.ts.
type fakeFederation struct {
	policyID    string
	subject     string // the OIDC token the policy accepts; "" accepts any non-empty token
	expiresIn   int64  // seconds, what the endpoint answers
	minted      map[string]time.Time
	exchanges   int
	lastScope   string
	lastForm    map[string]string
	unreachable bool // answer 503 temporarily_unavailable
}

func newFakeFederation(policyID string) *fakeFederation {
	return &fakeFederation{policyID: policyID, expiresIn: 3600, minted: map[string]time.Time{}}
}

// acceptsExchanged reports whether the bearer is a live exchanged token.
func (f *fakeAdmin) acceptsExchanged(header string) bool {
	if f.federation == nil {
		return false
	}
	token := strings.TrimPrefix(header, "Bearer ")
	f.mu.Lock()
	defer f.mu.Unlock()
	until, ok := f.federation.minted[token]
	return ok && time.Now().Before(until)
}

// revokeExchanged forgets every token the endpoint minted, as a revocation
// or an early expiry would; the next call with one answers 401.
func (f *fakeAdmin) revokeExchanged() {
	f.mu.Lock()
	defer f.mu.Unlock()
	f.federation.minted = map[string]time.Time{}
}

func oauthError(w http.ResponseWriter, status int, code, description string) {
	w.Header().Set("Content-Type", "application/json")
	w.Header().Set("Cache-Control", "no-store")
	if status == http.StatusTooManyRequests {
		w.Header().Set("Retry-After", "60")
	}
	w.WriteHeader(status)
	_ = json.NewEncoder(w).Encode(map[string]string{"error": code, "error_description": description})
}

func (f *fakeAdmin) handleExchange(w http.ResponseWriter, r *http.Request) {
	if f.federation == nil {
		oauthError(w, 400, "unsupported_grant_type", "this organization has no federation policies")
		return
	}
	if r.Method != http.MethodPost || r.Header.Get("Authorization") != "" {
		oauthError(w, 400, "invalid_request", "POST the form without an Authorization header")
		return
	}
	if err := r.ParseForm(); err != nil {
		oauthError(w, 400, "invalid_request", "the body is not a form")
		return
	}
	form := map[string]string{}
	for key := range r.PostForm {
		form[key] = r.PostForm.Get(key)
	}
	f.mu.Lock()
	defer f.mu.Unlock()
	fed := f.federation
	fed.lastForm = form
	fed.calls(f)
	if fed.unreachable {
		oauthError(w, 503, "temporarily_unavailable", "the issuer's discovery document could not be fetched")
		return
	}
	if form["grant_type"] != "urn:ietf:params:oauth:grant-type:token-exchange" {
		oauthError(w, 400, "unsupported_grant_type", "grant_type must be the token exchange grant")
		return
	}
	if form["subject_token_type"] != "urn:ietf:params:oauth:token-type:jwt" {
		oauthError(w, 400, "invalid_request", "subject_token_type must be a jwt")
		return
	}
	if scope := form["scope"]; scope != "" && scope != "management" {
		oauthError(w, 400, "invalid_scope", "only the management scope can be requested")
		return
	}
	if form["federation_policy_id"] != fed.policyID {
		oauthError(w, 400, "invalid_grant", "no federation policy with that id exists")
		return
	}
	subject := form["subject_token"]
	if subject == "" || (fed.subject != "" && subject != fed.subject) {
		oauthError(w, 400, "invalid_grant", "the token's subject does not match the policy's subject pattern")
		return
	}
	fed.exchanges++
	fed.lastScope = form["scope"]
	token := "aireserve_mcp_fed" + strings.Repeat("0", 12) + itoa(fed.exchanges)
	fed.minted[token] = time.Now().Add(time.Duration(fed.expiresIn) * time.Second)
	w.Header().Set("Content-Type", "application/json")
	w.Header().Set("Cache-Control", "no-store")
	_ = json.NewEncoder(w).Encode(map[string]any{
		"access_token":      token,
		"issued_token_type": "urn:ietf:params:oauth:token-type:access_token",
		"token_type":        "Bearer",
		"expires_in":        fed.expiresIn,
		"scope":             "mcp:read mcp:write",
	})
}

// calls records the exchange beside the ops, so callCount("exchange") works.
func (fed *fakeFederation) calls(f *fakeAdmin) { f.calls = append(f.calls, "exchange") }

func itoa(n int) string {
	if n == 0 {
		return "0"
	}
	var digits []byte
	for n > 0 {
		digits = append([]byte{byte('0' + n%10)}, digits...)
		n /= 10
	}
	return string(digits)
}
