package admin

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net/http"
	"net/url"
	"os"
	"strings"
	"sync"
	"time"
)

// Workload identity federation: instead of a stored management token, the
// pipeline hands the provider the OIDC token its platform already gives it
// and the id of a federation policy an admin created; the client exchanges
// the one for a short-lived management token (RFC 8693) at the gateway's
// token endpoint and renews it before it runs out.

// FederationPolicyEnv names the policy when `federation_policy_id` is left out.
const FederationPolicyEnv = "AIRESERVE_FEDERATION_POLICY_ID"

// OIDCTokenEnv carries the platform's OIDC token when `oidc_token` is left out.
const OIDCTokenEnv = "AIRESERVE_OIDC_TOKEN"

// OIDCTokenFileEnv names a file holding the OIDC token when `oidc_token_file`
// is left out; the file is read again on every exchange, so a platform that
// refreshes it (a Kubernetes projected token) keeps a long apply alive.
const OIDCTokenFileEnv = "AIRESERVE_OIDC_TOKEN_FILE"

// exchangePath is where the gateway runs the token exchange.
const exchangePath = "/mcp/oauth/token"

const (
	grantTokenExchange = "urn:ietf:params:oauth:grant-type:token-exchange"
	tokenTypeJWT       = "urn:ietf:params:oauth:token-type:jwt"
	tokenTypeAccess    = "urn:ietf:params:oauth:token-type:access_token"
	exchangeScope      = "management"
)

// renewBefore is how long before the management token's end the client
// exchanges again, so a call never starts on a token about to lapse.
const renewBefore = 30 * time.Second

// Federation is the workload-identity credential: the policy that may be
// asked, and the OIDC token to ask with, either inline or in a file.
type Federation struct {
	PolicyID  string
	Token     string
	TokenFile string
}

// ExchangeError is the token endpoint refusing the exchange, in the OAuth
// error shape (RFC 6749 section 5.2).
type ExchangeError struct {
	HTTPStatus  int
	Code        string
	Description string
	RetryAfter  string
}

func (e *ExchangeError) Error() string {
	msg := "token exchange failed"
	if e.Code != "" {
		msg += ": " + e.Code
	}
	if e.Description != "" {
		msg += ": " + e.Description
	}
	if e.RetryAfter != "" {
		msg += " (retry after " + e.RetryAfter + "s)"
	}
	return fmt.Sprintf("%s (HTTP %d)", msg, e.HTTPStatus)
}

// IsExchangeRefusal reports whether err is the token endpoint refusing the
// grant itself (a policy, subject or token problem), as opposed to a
// transport failure or a 5xx.
func IsExchangeRefusal(err error) bool {
	var e *ExchangeError
	return errors.As(err, &e) && e.HTTPStatus >= 400 && e.HTTPStatus < 500
}

// federated is the client's live view of an exchanged token.
type federated struct {
	source    Federation
	mu        sync.Mutex
	token     string
	expiresAt time.Time
	// Exchanges counts the exchanges run, for the provider's log and tests.
	exchanges int
}

// NewFederated returns a client that authenticates by exchanging the
// platform's OIDC token against the policy. Nothing is exchanged until
// Exchange or the first call.
func NewFederated(baseURL string, source Federation) *Client {
	c := New(baseURL, "")
	c.fed = &federated{source: source}
	return c
}

// Federated reports whether the client authenticates by exchange.
func (c *Client) Federated() bool { return c.fed != nil }

// UsesFederationPolicy lets the provider protect its own sign-in path.
func (c *Client) UsesFederationPolicy(id string) bool {
	return c.fed != nil && strings.EqualFold(c.fed.source.PolicyID, id)
}

// Exchanges is how many token exchanges the client has run.
func (c *Client) Exchanges() int {
	if c.fed == nil {
		return 0
	}
	c.fed.mu.Lock()
	defer c.fed.mu.Unlock()
	return c.fed.exchanges
}

// subjectToken is the OIDC token to present: the inline value, or the file
// read fresh so a refreshed file is picked up.
func (f *federated) subjectToken() (string, error) {
	if f.source.Token != "" {
		return f.source.Token, nil
	}
	raw, err := os.ReadFile(f.source.TokenFile)
	if err != nil {
		return "", fmt.Errorf("read the OIDC token file %s: %w", f.source.TokenFile, err)
	}
	token := strings.TrimSpace(string(raw))
	if token == "" {
		return "", fmt.Errorf("the OIDC token file %s is empty", f.source.TokenFile)
	}
	return token, nil
}

// Exchange runs the token exchange now and keeps the management token it
// returns. Expiry is what the server says; the token itself never leaves the
// client.
func (c *Client) Exchange(ctx context.Context) (time.Time, error) {
	if c.fed == nil {
		return time.Time{}, errors.New("the client holds a management token; nothing to exchange")
	}
	c.fed.mu.Lock()
	defer c.fed.mu.Unlock()
	return c.exchangeLocked(ctx)
}

func (c *Client) exchangeLocked(ctx context.Context) (time.Time, error) {
	f := c.fed
	subject, err := f.subjectToken()
	if err != nil {
		return time.Time{}, err
	}
	form := url.Values{
		"grant_type":           {grantTokenExchange},
		"subject_token_type":   {tokenTypeJWT},
		"subject_token":        {subject},
		"federation_policy_id": {f.source.PolicyID},
		"requested_token_type": {tokenTypeAccess},
		"scope":                {exchangeScope},
	}
	req, err := http.NewRequestWithContext(ctx, http.MethodPost, c.baseURL+exchangePath, strings.NewReader(form.Encode()))
	if err != nil {
		return time.Time{}, fmt.Errorf("token exchange: build request: %w", err)
	}
	req.Header.Set("Content-Type", "application/x-www-form-urlencoded")
	req.Header.Set("Accept", "application/json")
	req.Header.Set("User-Agent", userAgent())

	res, err := c.http.Do(req)
	if err != nil {
		return time.Time{}, fmt.Errorf("token exchange: %w", err)
	}
	defer res.Body.Close()
	raw, err := io.ReadAll(io.LimitReader(res.Body, 1<<20))
	if err != nil {
		return time.Time{}, fmt.Errorf("token exchange: read response: %w", err)
	}
	if res.StatusCode != http.StatusOK {
		var oauth struct {
			Error       string `json:"error"`
			Description string `json:"error_description"`
		}
		if err := json.Unmarshal(raw, &oauth); err != nil || (oauth.Error == "" && oauth.Description == "") {
			// The response may contain a partial access_token. Never echo it.
			return time.Time{}, &ExchangeError{HTTPStatus: res.StatusCode, Description: "unexpected token endpoint response", RetryAfter: res.Header.Get("Retry-After")}
		}
		return time.Time{}, &ExchangeError{HTTPStatus: res.StatusCode, Code: oauth.Error, Description: oauth.Description, RetryAfter: res.Header.Get("Retry-After")}
	}
	var granted struct {
		AccessToken string `json:"access_token"`
		TokenType   string `json:"token_type"`
		ExpiresIn   int64  `json:"expires_in"`
	}
	if err := json.Unmarshal(raw, &granted); err != nil || granted.AccessToken == "" {
		return time.Time{}, &ExchangeError{HTTPStatus: res.StatusCode, Description: "the token endpoint did not return a valid access_token response"}
	}
	f.token = granted.AccessToken
	f.expiresAt = time.Now().Add(time.Duration(granted.ExpiresIn) * time.Second)
	f.exchanges++
	return f.expiresAt, nil
}

// bearer is the token to send: the static one, or the exchanged one,
// renewed first when it is missing or about to lapse.
func (c *Client) bearer(ctx context.Context) (string, error) {
	if c.fed == nil {
		return c.token, nil
	}
	c.fed.mu.Lock()
	defer c.fed.mu.Unlock()
	if c.fed.token == "" || time.Until(c.fed.expiresAt) < renewBefore {
		if _, err := c.exchangeLocked(ctx); err != nil {
			return "", err
		}
	}
	return c.fed.token, nil
}

// forget drops the exchanged token after the door refused it, so the next
// call exchanges again; only when the refused token is still the current
// one, so concurrent calls do not each trigger an exchange.
func (c *Client) forget(refused string) {
	if c.fed == nil {
		return
	}
	c.fed.mu.Lock()
	defer c.fed.mu.Unlock()
	if c.fed.token == refused {
		c.fed.token = ""
	}
}
