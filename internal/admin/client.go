// Package admin is the thin HTTP client the provider drives the AI Reserve
// admin API with: one POST per operation at /v1/admin/{opId}, a management
// token as the bearer, and the one outcome envelope every operation returns.
//
// It deliberately knows nothing about resources. Each resource names the
// operations it needs and decodes `data` into its own shape, so a new
// operation on the server is a new call here and nothing else changes.
package admin

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net/http"
	"strings"
	"sync"
	"time"
)

// DefaultBaseURL is the production gateway.
const DefaultBaseURL = "https://api.aireserve.com"

// TokenEnv is the environment variable the provider reads a management token
// from when the configuration leaves `management_token` out.
const TokenEnv = "AIRESERVE_MCP_TOKEN"

// BaseURLEnv overrides the gateway address, for UAT or a local stand-in.
const BaseURLEnv = "AIRESERVE_BASE_URL"

// Version is the provider's own version, stamped into the User-Agent; set by
// the build (`-ldflags "-X .../internal/admin.Version=1.2.3"`).
var Version = "dev"

func userAgent() string { return "terraform-provider-aireserve/" + Version }

// Client calls /v1/admin as one management token, held directly or
// exchanged from the pipeline's OIDC token (see federation.go).
type Client struct {
	baseURL  string
	token    string
	fed      *federated
	http     *http.Client
	schemaMu sync.Mutex
	inputs   map[string]map[string]json.RawMessage
	// OnConfirm, when set, is told the consent line of every high-stakes
	// operation the client confirms on the caller's behalf (see Call).
	OnConfirm func(ctx context.Context, op, summary, note string)
}

// confirmTokenField is the body field the confirmed retry carries, beside
// the operation's own input.
const confirmTokenField = "confirmToken"

// New returns a client for baseURL (trailing slash stripped) with token.
func New(baseURL, token string) *Client {
	return &Client{
		baseURL: strings.TrimRight(baseURL, "/"),
		token:   token,
		http: &http.Client{
			Timeout: 120 * time.Second,
			// Both token exchanges and admin operations can carry write-only
			// values. Only send them to the configured gateway.
			CheckRedirect: func(*http.Request, []*http.Request) error { return http.ErrUseLastResponse },
		},
	}
}

// RequireInputs checks the deployed operation schema before sending fields
// an older server could silently discard. Cache names per configured client,
// never globally: the catalog depends on the token's admin and scopes.
func (c *Client) RequireInputs(ctx context.Context, op string, fields []string) error {
	c.schemaMu.Lock()
	defer c.schemaMu.Unlock()
	if c.inputs == nil {
		res, err := c.request(ctx, http.MethodGet, "ops", nil)
		if err != nil {
			return fmt.Errorf("check admin capabilities: %w", err)
		}
		defer res.Body.Close()
		var catalog struct {
			Ops []struct {
				ID          string `json:"id"`
				InputSchema struct {
					Properties map[string]json.RawMessage `json:"properties"`
				} `json:"inputSchema"`
			} `json:"ops"`
		}
		if res.StatusCode != http.StatusOK || json.NewDecoder(io.LimitReader(res.Body, 8<<20)).Decode(&catalog) != nil {
			return fmt.Errorf("could not verify the admin operation catalog (HTTP %d); operation not sent", res.StatusCode)
		}
		c.inputs = make(map[string]map[string]json.RawMessage, len(catalog.Ops))
		for _, entry := range catalog.Ops {
			c.inputs[entry.ID] = entry.InputSchema.Properties
		}
	}
	for _, field := range fields {
		if _, ok := c.inputs[op][field]; !ok {
			return fmt.Errorf("the admin API does not advertise %s.%s to this token; check the server version and permissions. Operation not sent", op, field)
		}
	}
	return nil
}

// Outcome is the executed envelope: status "executed", with ok, the human
// message, the read payload in Data and, on a create, the one-time Secret.
type Outcome struct {
	Status  string          `json:"status"`
	OK      bool            `json:"ok"`
	Summary string          `json:"summary"`
	Message string          `json:"message"`
	Code    string          `json:"code,omitempty"`
	Data    json.RawMessage `json:"data,omitempty"`
	Secret  string          `json:"secret,omitempty"`
}

// Error is any answer that is not `ok: true`: a refusal (status "refused",
// with the server's code), an executed failure (status "executed", ok false)
// or a transport-level status with no envelope.
type Error struct {
	Op         string
	HTTPStatus int
	Status     string
	Code       string
	Message    string
}

func (e *Error) Error() string {
	if e.Code != "" {
		return fmt.Sprintf("%s: %s (%s, HTTP %d)", e.Op, e.Message, e.Code, e.HTTPStatus)
	}
	return fmt.Sprintf("%s: %s (HTTP %d)", e.Op, e.Message, e.HTTPStatus)
}

// IsNotFound reports whether err is the server saying the id named nothing
// in the organization: an executed outcome with `code: not_found` (HTTP 404).
// A Read that sees it drops the resource from state.
func IsNotFound(err error) bool {
	var e *Error
	return errors.As(err, &e) && e.HTTPStatus == http.StatusNotFound && e.Status == "executed" && e.Code == "not_found"
}

// envelope is every body the door answers with: the executed outcome, a
// refusal (`error`), or the 428 the high-stakes operations answer first.
type envelope struct {
	Outcome
	Error        string `json:"error"`
	ConfirmNote  string `json:"confirmNote"`
	ConfirmToken string `json:"confirmToken"`
}

// answer is one HTTP exchange with the door, decoded.
type answer struct {
	status     int
	retryAfter string
	envelope
}

// The catalog and operations use the same credential. A 401 on an exchanged
// token can mean early expiry: refresh it and replay the same bytes once.
func (c *Client) request(ctx context.Context, method, op string, body []byte) (*http.Response, error) {
	for retry := false; ; retry = true {
		token, err := c.bearer(ctx)
		if err != nil {
			return nil, err
		}
		req, err := http.NewRequestWithContext(ctx, method, c.baseURL+"/v1/admin/"+op, bytes.NewReader(body))
		if err != nil {
			return nil, fmt.Errorf("build request: %w", err)
		}
		req.Header.Set("Authorization", "Bearer "+token)
		if method == http.MethodPost {
			req.Header.Set("Content-Type", "application/json")
		}
		req.Header.Set("Accept", "application/json")
		req.Header.Set("User-Agent", userAgent())
		res, err := c.http.Do(req)
		if err != nil || res.StatusCode != http.StatusUnauthorized || c.fed == nil || retry {
			return res, err
		}
		res.Body.Close()
		c.forget(token)
	}
}

func (c *Client) post(ctx context.Context, op string, body []byte) (*answer, error) {
	res, err := c.request(ctx, http.MethodPost, op, body)
	if err != nil {
		return nil, fmt.Errorf("%s: %w", op, err)
	}
	defer res.Body.Close()
	if res.StatusCode >= 300 && res.StatusCode < 400 {
		return nil, &Error{Op: op, HTTPStatus: res.StatusCode, Message: "unexpected redirect from the admin API"}
	}
	raw, err := io.ReadAll(io.LimitReader(res.Body, 8<<20))
	if err != nil {
		return nil, fmt.Errorf("%s: read response: %w", op, err)
	}

	a := &answer{status: res.StatusCode, retryAfter: res.Header.Get("Retry-After")}
	if len(bytes.TrimSpace(raw)) > 0 {
		if err := json.Unmarshal(raw, &a.envelope); err != nil {
			// A truncated create response may contain a freshly minted secret.
			return nil, &Error{Op: op, HTTPStatus: res.StatusCode, Message: "unexpected response: invalid JSON"}
		}
	}
	if a.status == http.StatusNotFound && a.Status == "executed" {
		// Only explicit ok:false can retire a resource. An omitted or null ok
		// decodes to the zero value in Outcome just like false.
		var result struct {
			OK *bool `json:"ok"`
		}
		if json.Unmarshal(raw, &result) != nil || result.OK == nil || *result.OK {
			return nil, &Error{Op: op, HTTPStatus: a.status, Message: "unexpected not-found response"}
		}
	}
	return a, nil
}

// Call runs one operation with input as the JSON body and decodes `data`
// into out when out is non-nil. A non-ok answer is returned as *Error.
//
// High-stakes operations (minting or revoking a key, adding or removing a
// trace export destination, deleting a team) never run on a bare call: the
// door answers HTTP 428 with the consent line and a signed confirmToken, and
// executes only when the same body is repeated with that token. Unattended
// automation performs both legs itself, so Call does: it hands the consent
// line to OnConfirm (the provider logs it) and repeats the request at once.
// Nothing is executed before the server has described what will happen.
func (c *Client) Call(ctx context.Context, op string, input any, out any) (*Outcome, error) {
	body, err := json.Marshal(input)
	if err != nil {
		return nil, fmt.Errorf("%s: encode input: %w", op, err)
	}
	// Older deployments silently discard unknown fields. Even a read or a
	// delete would then address the default workspace's credential. Check the
	// actual top-level input here, including callers that bypass provider.call.
	var scope struct {
		WorkspaceID json.RawMessage `json:"workspaceId"`
	}
	if err := json.Unmarshal(body, &scope); err != nil {
		return nil, fmt.Errorf("%s: expected an operation input object", op)
	}
	if scope.WorkspaceID != nil {
		var id string
		if json.Unmarshal(scope.WorkspaceID, &id) != nil || id == "" {
			return nil, fmt.Errorf("%s: workspaceId must be a nonempty string or omitted", op)
		}
		if err := c.RequireInputs(ctx, op, []string{"workspaceId"}); err != nil {
			return nil, err
		}
	}
	a, err := c.post(ctx, op, body)
	if err != nil {
		return nil, err
	}
	if a.Status == "needs_confirmation" {
		if a.status != http.StatusPreconditionRequired || strings.TrimSpace(a.ConfirmToken) == "" || a.Summary == "" {
			return nil, &Error{Op: op, HTTPStatus: a.status, Status: a.Status, Message: "invalid confirmation proposal"}
		}
		if c.OnConfirm != nil {
			c.OnConfirm(ctx, op, a.Summary, a.ConfirmNote)
		}
		confirmed, err := withConfirmToken(body, a.ConfirmToken)
		if err != nil {
			return nil, fmt.Errorf("%s: %w", op, err)
		}
		if a, err = c.post(ctx, op, confirmed); err != nil {
			return nil, err
		}
		if a.Status == "needs_confirmation" {
			return nil, &Error{Op: op, HTTPStatus: a.status, Status: a.Status, Message: "the server asked for confirmation again after the confirmed retry"}
		}
	}
	return a.outcome(op, out)
}

// withConfirmToken returns body with the confirmation token beside the
// operation's input. The input must be a JSON object, as every operation's is.
func withConfirmToken(body []byte, token string) ([]byte, error) {
	var fields map[string]json.RawMessage
	if err := json.Unmarshal(body, &fields); err != nil {
		return nil, fmt.Errorf("input must be a JSON object to be confirmed: %w", err)
	}
	if fields == nil {
		fields = map[string]json.RawMessage{}
	}
	quoted, err := json.Marshal(token)
	if err != nil {
		return nil, err
	}
	fields[confirmTokenField] = quoted
	return json.Marshal(fields)
}

// outcome turns the answer into the executed Outcome, or the *Error for
// anything that is not `ok: true`.
func (a *answer) outcome(op string, out any) (*Outcome, error) {
	switch a.Status {
	case "executed":
		if !a.OK {
			return nil, &Error{Op: op, HTTPStatus: a.status, Status: "executed", Code: a.Code, Message: a.Message}
		}
	case "refused", "error":
		return nil, &Error{Op: op, HTTPStatus: a.status, Status: a.Status, Code: a.Code, Message: a.Error}
	default:
		// 401 and 429 come from the authenticator with an OAuth-shaped body.
		msg := a.Error
		if msg == "" {
			msg = http.StatusText(a.status)
		}
		if a.status == http.StatusTooManyRequests && a.retryAfter != "" {
			msg += " (retry after " + a.retryAfter + "s)"
		}
		return nil, &Error{Op: op, HTTPStatus: a.status, Message: msg}
	}

	if out != nil && len(a.Data) > 0 {
		if err := json.Unmarshal(a.Data, out); err != nil {
			return nil, fmt.Errorf("%s: decode data: %w", op, err)
		}
	}
	outcome := a.Outcome
	return &outcome, nil
}
