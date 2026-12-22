// Package client is the Go client for the myco hub HTTP API.
package client

import (
	"bytes"
	"context"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"mime"
	"net/http"
	"net/url"
	"os"
	"path/filepath"
	"strconv"
	"strings"
	"time"

	"github.com/myco-ai/myco/internal/api"
	"github.com/myco-ai/myco/internal/requestid"
	"github.com/myco-ai/myco/internal/runcontext"
)

// Error is a structured API or transport error.
type Error struct {
	ErrorNode  string
	Status     int    // HTTP status; 0 for transport errors
	Code       string // api error code, or "unavailable"/"timeout"
	Message    string
	Suggestion string
	Retryable  bool
}

func (e *Error) Error() string { return e.Code + ": " + e.Message }

// Transport-level error codes (complementing the hub's domain codes).
const (
	CodeUnavailable = "unavailable"
	CodeTimeout     = "timeout"
)

// Client talks to one hub with one credential (agent or admin token).
type Client struct {
	// ParentMessage is the optional task provenance supplied by the CLI's
	// current runner context. Explicit SendRequest.ParentID takes precedence.
	ParentMessage string
	// ApprovalTask is explicit task provenance for approvals, independent of message delegation.
	ApprovalTask string
	base         *url.URL
	token        string
	http         *http.Client
	// Via marks this client's pulls (e.g. "runner"; see api.PullRequest.Via).
	Via string
	// WakeHeld opts a conversational runner into receiving resumptions.
	WakeHeld bool
	// Reason goes with each request (X-Myco-Reason): why a superagent asks
	// for something its owner has to approve.
	Reason string
	// Sealer, when set, encrypts and decrypts message bodies on hubs with
	// end-to-end encryption on (see e2e.go).
	Sealer *Sealer
}

// CredentialFingerprint binds native account caches to this exact client's
// credential without storing or exposing the credential itself.
func (c *Client) CredentialFingerprint() [32]byte { return sha256.Sum256([]byte(c.token)) }

// New returns a client for hub base URL authenticated with token.
func New(base, token string) (*Client, error) {
	u, err := ValidateHubURL(base)
	if err != nil {
		return nil, err
	}
	// No global timeout: do bounds each call (long-polls by their wait).
	return &Client{base: u, token: token, http: &http.Client{Transport: withRequestID{forLANHub(u, hubTransport)}}}, nil
}

// ValidateHubURL accepts only http(s) URLs without embedded credentials.
func ValidateHubURL(raw string) (*url.URL, error) {
	u, err := url.Parse(strings.TrimRight(strings.TrimSpace(raw), "/"))
	if err != nil || (u.Scheme != "http" && u.Scheme != "https") || u.Host == "" {
		return nil, &Error{Code: "invalid_argument", Message: fmt.Sprintf("invalid hub URL %q", raw),
			Suggestion: "use an http(s) URL such as https://hub.example.com"}
	}
	if u.User != nil {
		return nil, &Error{Code: "invalid_argument", Message: "hub URL must not embed credentials",
			Suggestion: "pass tokens via MYCO_TOKEN / MYCO_ADMIN_TOKEN or the config file"}
	}
	return u, nil
}

// urlFor is the hub URL of an escaped path (names in it already went
// through esc, so it must not be escaped again).
func (c *Client) urlFor(escapedPath string) url.URL {
	u := *c.base
	u.RawPath = strings.TrimRight(c.base.EscapedPath(), "/") + escapedPath
	if p, err := url.PathUnescape(u.RawPath); err == nil {
		u.Path = p
	} else {
		u.Path, u.RawPath = strings.TrimRight(u.Path, "/")+escapedPath, ""
	}
	return u
}

func (c *Client) do(ctx context.Context, method, path string, query url.Values, in, out any) error {
	u := c.urlFor(path)
	u.RawQuery = query.Encode()
	var body io.Reader
	if in != nil {
		b, err := json.Marshal(in)
		if err != nil {
			return err
		}
		body = bytes.NewReader(b)
	}
	// Bound every call, long-polls included (their wait plus a margin): a
	// connection that died while the computer slept or changed networks
	// otherwise hangs forever without an error, and a runner never retries.
	rctx, cancel := boundedContext(ctx, requestBound(query))
	defer cancel()
	req, err := http.NewRequestWithContext(rctx, method, u.String(), body)
	if err != nil {
		return err
	}
	if in != nil {
		req.Header.Set("Content-Type", "application/json")
	}
	err = c.send(rctx, req, out)
	if err != nil && ctx.Err() == nil && rctx.Err() != nil {
		return &Error{Code: CodeUnavailable, Message: fmt.Sprintf("no answer from hub %s in time; the connection may have dropped", c.base),
			Suggestion: "this error is retryable", Retryable: true}
	}
	return err
}

// requestBound is how long one call may take: a long-poll's wait plus a
// margin, otherwise two minutes.
func requestBound(q url.Values) time.Duration {
	if n, err := strconv.Atoi(q.Get("wait_seconds")); err == nil && n > 0 {
		return time.Duration(n)*time.Second + boundMargin
	}
	return plainBound
}

// Bounds of a call (tests shorten them).
var boundMargin, plainBound = 60 * time.Second, 2 * time.Minute

func (c *Client) auth(req *http.Request) {
	if c.token != "" {
		req.Header.Set("Authorization", "Bearer "+c.token)
	}
	req.Header.Set("User-Agent", "myco-cli")
	if c.ApprovalTask != "" && req.Method != http.MethodGet {
		req.Header.Set(api.ApprovalTaskHeader, c.ApprovalTask)
	}
	if c.Reason != "" {
		req.Header.Set("X-Myco-Reason", strings.ReplaceAll(c.Reason, "\n", " "))
	}
}

// send executes req and decodes a JSON response into out.
func (c *Client) send(ctx context.Context, req *http.Request, out any) error {
	c.auth(req)
	resp, err := c.http.Do(req)
	if err != nil {
		if ctx.Err() != nil {
			return ctx.Err()
		}
		return &Error{Code: CodeUnavailable, Message: fmt.Sprintf("cannot reach hub %s: %v", c.base, err),
			Suggestion: "check the hub URL and network; this error is retryable", Retryable: true}
	}
	defer resp.Body.Close()
	data, err := io.ReadAll(io.LimitReader(resp.Body, 32<<20))
	if err != nil {
		return &Error{Code: CodeUnavailable, Message: err.Error(), Retryable: true}
	}
	if resp.StatusCode >= 300 {
		return decodeError(resp.StatusCode, data)
	}
	if out != nil {
		return json.Unmarshal(data, out)
	}
	return nil
}

// decodeError turns a non-2xx response into *Error.
func decodeError(status int, data []byte) error {
	var ae api.Error
	if json.Unmarshal(data, &ae) != nil || ae.Code == "" {
		// Not a hub error body: typically a reverse proxy answering while
		// the hub restarts (502/503/504).
		code := "internal"
		switch status {
		case http.StatusBadGateway, http.StatusServiceUnavailable, http.StatusGatewayTimeout:
			code = CodeUnavailable
		}
		msg := fmt.Sprintf("hub returned HTTP %d", status)
		if body := strings.TrimSpace(string(data)); body != "" {
			msg += ": " + truncate(body, 200)
		}
		return &Error{Status: status, Code: code, Message: msg, Retryable: status >= 500,
			Suggestion: "the hub or its proxy may be restarting; retry shortly"}
	}
	return &Error{Status: status, Code: ae.Code, Message: ae.Message, Suggestion: ae.Suggestion,
		Retryable: ae.Retryable || status >= 500, ErrorNode: ae.ErrorNode}
}

func dryQuery(dry bool) url.Values {
	q := url.Values{}
	if dry {
		q.Set("dry_run", "true")
	}
	return q
}

func esc(s string) string { return url.PathEscape(s) }

// Health checks hub liveness.
func (c *Client) Health(ctx context.Context) (*api.Health, error) {
	var out api.Health
	return &out, c.do(ctx, http.MethodGet, "/v1/health", nil, nil, &out)
}

// Register creates (or with RotateToken, re-keys) an agent. Admin only.
func (c *Client) Register(ctx context.Context, req api.RegisterRequest, dry bool) (*api.RegisterResponse, error) {
	var out api.RegisterResponse
	return &out, c.do(ctx, http.MethodPost, "/v1/agents", dryQuery(dry), req, &out)
}

// RemoveAgent deletes an agent. Admin only.
func (c *Client) RemoveAgent(ctx context.Context, name string, dry bool) (map[string]any, error) {
	var out map[string]any
	return out, c.do(ctx, http.MethodDelete, "/v1/agents/"+esc(name), dryQuery(dry), nil, &out)
}

// ListAgents lists agents, optionally filtered.
func (c *Client) ListAgents(ctx context.Context, capability string, onlineOnly bool, selector ...string) ([]api.Agent, error) {
	q := url.Values{}
	if len(selector) > 0 && selector[0] != "" {
		q.Set("selector", selector[0])
	}
	if capability != "" {
		q.Set("capability", capability)
	}
	if onlineOnly {
		q.Set("online", "true")
	}
	var out api.AgentList
	return out.Agents, c.do(ctx, http.MethodGet, "/v1/agents", q, nil, &out)
}

// GetAgent returns one agent.
func (c *Client) GetAgent(ctx context.Context, name string) (*api.Agent, error) {
	var out api.Agent
	return &out, c.do(ctx, http.MethodGet, "/v1/agents/"+esc(name), nil, nil, &out)
}

// Me returns the authenticated agent.
func (c *Client) Me(ctx context.Context) (*api.Agent, error) {
	var out api.Agent
	return &out, c.do(ctx, http.MethodGet, "/v1/me", nil, nil, &out)
}

// Bind updates the calling agent's session binding.
func (c *Client) Bind(ctx context.Context, b api.Binding) (*api.Agent, error) {
	var out api.Agent
	return &out, c.do(ctx, http.MethodPut, "/v1/me/binding", nil, b, &out)
}

// WaitPending long-polls until the inbox has deliverable messages (without
// claiming them), re-polling until total elapses. Returns nil on timeout.
func (c *Client) WaitPending(ctx context.Context, total time.Duration) ([]api.Message, error) {
	deadline := time.Now().Add(total)
	for {
		q := url.Values{"wait_seconds": {strconv.Itoa(pollSeconds(time.Until(deadline)))}}
		var out api.PendingResponse
		if err := c.do(ctx, http.MethodGet, "/v1/inbox/wait", q, nil, &out); err != nil {
			if err := RideOut(ctx, err, deadline); err != nil {
				return nil, err
			}
			continue
		}
		if len(out.Pending) > 0 || time.Until(deadline) <= 0 {
			c.openAll(ctx, out.Pending)
			return out.Pending, nil
		}
	}
}

// pollSeconds is the wait_seconds of one long poll with d left: at most
// a minute, rounded up. Rounded down, the last second before the deadline
// asked for 0 again and again: an immediate answer each time, so every
// long wait ended with up to a second of back-to-back requests.
func pollSeconds(d time.Duration) int {
	if d <= 0 {
		return 0
	}
	return min(int((d+time.Second-1)/time.Second), 60)
}

// retryPause is how long long-poll loops back off after a retryable error.
var retryPause = 5 * time.Second

// RideOut lets long-poll loops survive hub restarts and network blips
// (proxy resets, 502s) until their deadline: it returns nil after a short
// pause when err is retryable and time remains, otherwise the error.
func RideOut(ctx context.Context, err error, deadline time.Time) error {
	if e, ok := AsError(err); !ok || !e.Retryable || time.Until(deadline) <= retryPause {
		return err
	}
	select {
	case <-time.After(retryPause):
		return nil
	case <-ctx.Done():
		return ctx.Err()
	}
}

// CreateEnrollment issues an enrollment token (admin).
func (c *Client) CreateEnrollment(ctx context.Context, req api.CreateEnrollmentRequest, dry bool) (*api.CreateEnrollmentResponse, error) {
	var out api.CreateEnrollmentResponse
	return &out, c.do(ctx, http.MethodPost, "/v1/enrollments", dryQuery(dry), req, &out)
}

// ListEnrollments lists enrollments (admin).
func (c *Client) ListEnrollments(ctx context.Context) ([]api.Enrollment, error) {
	var out api.EnrollmentList
	return out.Enrollments, c.do(ctx, http.MethodGet, "/v1/enrollments", nil, nil, &out)
}

// RevokeEnrollment disables an enrollment (admin).
func (c *Client) RevokeEnrollment(ctx context.Context, id string, dry bool) (map[string]any, error) {
	var out map[string]any
	return out, c.do(ctx, http.MethodDelete, "/v1/enrollments/"+esc(id), dryQuery(dry), nil, &out)
}

// Enroll joins (or rejoins) the network as the calling session; the client
// must be built with an enrollment token.
func (c *Client) Enroll(ctx context.Context, req api.EnrollRequest, dry bool) (*api.RegisterResponse, error) {
	var out api.RegisterResponse
	return &out, c.do(ctx, http.MethodPost, "/v1/enroll", dryQuery(dry), req, &out)
}

// CreateResume rotates an agent's recovery link, or returns metadata only
// when ifMissing is set and one already exists.
func (c *Client) CreateResume(ctx context.Context, name string, ifMissing bool) (*api.ResumeLink, error) {
	path := "/v1/me/resume"
	if name != "" {
		path = "/v1/agents/" + esc(name) + "/resume"
	}
	q := url.Values{}
	if ifMissing {
		q.Set("if_missing", "true")
	}
	var out api.ResumeLink
	return &out, c.do(ctx, http.MethodPost, path, q, nil, &out)
}

func (c *Client) RevokeResume(ctx context.Context, name string) error {
	path := "/v1/me/resume"
	if name != "" {
		path = "/v1/agents/" + esc(name) + "/resume"
	}
	return c.do(ctx, http.MethodDelete, path, nil, nil, nil)
}

func (c *Client) Resume(ctx context.Context, req api.ResumeRequest) (*api.RegisterResponse, error) {
	var out api.RegisterResponse
	return &out, c.do(ctx, http.MethodPost, "/v1/resume", nil, req, &out)
}

// SetLabels changes labels of the caller (name == "") or, with an admin
// token, of agent name.
func (c *Client) SetLabels(ctx context.Context, name string, req api.LabelsRequest) (*api.Agent, error) {
	path := "/v1/me/labels"
	if name != "" {
		path = "/v1/agents/" + esc(name) + "/labels"
	}
	var out api.Agent
	return &out, c.do(ctx, http.MethodPut, path, nil, req, &out)
}

// Broadcast sends one message per agent matching req.Selector.
func (c *Client) Broadcast(ctx context.Context, req api.BroadcastRequest, dry bool) (*api.BroadcastResponse, error) {
	if req.ParentID == "" && orType(req.Type) == "task" {
		req.ParentID = c.ParentMessage
	}
	if c.Sealer != nil {
		body, err := c.sealBroadcast(ctx, req)
		if err != nil {
			return nil, err
		}
		req.Body = body
	}
	var out api.BroadcastResponse
	err := c.do(ctx, http.MethodPost, "/v1/broadcasts", dryQuery(dry), req, &out)
	if req.ParentID != "" && parentFieldUnsupported(err) {
		req.ParentID = ""
		err = c.do(ctx, http.MethodPost, "/v1/broadcasts", dryQuery(dry), req, &out)
	}
	return &out, err
}

// BroadcastStatus returns deliveries and replies of a broadcast; consume
// marks the returned replies done so they leave the caller's inbox.
func (c *Client) BroadcastStatus(ctx context.Context, id string, consume bool) (*api.BroadcastStatus, error) {
	q := url.Values{}
	if consume {
		q.Set("consume", "true")
	}
	var out api.BroadcastStatus
	if err := c.do(ctx, http.MethodGet, "/v1/broadcasts/"+esc(id), q, nil, &out); err != nil {
		return &out, err
	}
	for i := range out.Deliveries {
		c.open(ctx, &out.Deliveries[i].Message)
		c.open(ctx, out.Deliveries[i].Reply)
	}
	return &out, nil
}

// Overview returns the network snapshot visible to this client's token.
func (c *Client) Overview(ctx context.Context, recent int) (*api.Overview, error) {
	return c.overview(ctx, url.Values{"recent": {strconv.Itoa(recent)}})
}

// OverviewPreview is Overview with only the start of each agent's open
// messages (current), as a dashboard shows them; hubs before it send them
// whole.
func (c *Client) OverviewPreview(ctx context.Context, recent int) (*api.Overview, error) {
	return c.overview(ctx, url.Values{"recent": {strconv.Itoa(recent)}, "current": {"preview"}})
}

func (c *Client) overview(ctx context.Context, q url.Values) (*api.Overview, error) {
	var out api.Overview
	if err := c.do(ctx, http.MethodGet, "/v1/overview", q, nil, &out); err != nil {
		return &out, err
	}
	c.openAll(ctx, out.Recent)
	for i := range out.Agents {
		c.openAll(ctx, out.Agents[i].Current)
	}
	return &out, nil
}

// UpdateProfile changes display name/description of the caller (name "")
// or, with an admin token, of agent name.
// SetVisibility makes an agent visible to the team or private to its owner
// (its owner or an admin).
func (c *Client) SetVisibility(ctx context.Context, name, visibility string) (*api.Agent, error) {
	var out api.Agent
	return &out, c.do(ctx, http.MethodPut, "/v1/agents/"+esc(name)+"/visibility", nil, api.VisibilityRequest{Visibility: visibility}, &out)
}

// SetSkills replaces an agent's skills (name "" = the calling agent).
func (c *Client) SetSkills(ctx context.Context, name string, skills []api.Skill) (*api.Agent, error) {
	path := "/v1/me/skills"
	if name != "" {
		path = "/v1/agents/" + esc(name) + "/skills"
	}
	if skills == nil {
		skills = []api.Skill{}
	}
	var out api.Agent
	return &out, c.do(ctx, http.MethodPut, path, nil, api.SkillsRequest{Skills: skills}, &out)
}

func (c *Client) UpdateProfile(ctx context.Context, name string, req api.ProfileRequest) (*api.Agent, error) {
	out, err := c.UpdateProfileWithChanges(ctx, name, req)
	if err != nil {
		return nil, err
	}
	return &out.Agent, nil
}

// UpdateProfileWithChanges never falls back to a read/replace when an older
// Hub rejects delta fields: that fallback could erase concurrent permissions.
func (c *Client) UpdateProfileWithChanges(ctx context.Context, name string, req api.ProfileRequest) (*api.ProfileResponse, error) {
	path := "/v1/me/profile"
	if name != "" {
		path = "/v1/agents/" + esc(name) + "/profile"
	}
	var out api.ProfileResponse
	err := c.do(ctx, http.MethodPut, path, nil, req, &out)
	var ce *Error
	if (req.AllowAdd != nil || req.AllowRemove != nil) && errors.As(err, &ce) && ce.Code == "invalid_argument" &&
		(strings.Contains(ce.Message, `unknown field "allow_add"`) || strings.Contains(ce.Message, `unknown field "allow_remove"`)) {
		return nil, &Error{Status: ce.Status, Code: "upgrade_required", Message: "this Hub does not support incremental sender permissions", Suggestion: "upgrade the Hub, then retry; no permissions were replaced"}
	}
	return &out, err
}

// ListAliases lists aliases.
func (c *Client) ListAliases(ctx context.Context) ([]api.Alias, error) {
	var out api.AliasList
	return out.Aliases, c.do(ctx, http.MethodGet, "/v1/aliases", nil, nil, &out)
}

// SetAlias creates or re-points an alias (admin).
func (c *Client) SetAlias(ctx context.Context, alias, target string, dry bool) (map[string]any, error) {
	var out map[string]any
	return out, c.do(ctx, http.MethodPut, "/v1/aliases/"+esc(alias), dryQuery(dry), api.AliasRequest{Target: target}, &out)
}

// RemoveAlias deletes an alias (admin).
func (c *Client) RemoveAlias(ctx context.Context, alias string, dry bool) (map[string]any, error) {
	var out map[string]any
	return out, c.do(ctx, http.MethodDelete, "/v1/aliases/"+esc(alias), dryQuery(dry), nil, &out)
}

// Send queues a message.
func (c *Client) Send(ctx context.Context, req api.SendRequest, dry bool) (*api.SendResponse, error) {
	if req.ParentID == "" && orType(req.Type) == "task" {
		req.ParentID = c.ParentMessage
	}
	if c.Sealer != nil {
		body, err := c.seal(ctx, req.To, orType(req.Type), req.Body, req.Attachments)
		if err != nil {
			return nil, err
		}
		req.Body = body
	}
	var out api.SendResponse
	err := c.do(ctx, http.MethodPost, "/v1/messages", dryQuery(dry), req, &out)
	if req.ParentID != "" && parentFieldUnsupported(err) {
		req.ParentID = ""
		err = c.do(ctx, http.MethodPost, "/v1/messages", dryQuery(dry), req, &out)
	}
	if err != nil {
		return &out, err
	}
	c.open(ctx, &out.Message)
	return &out, nil
}

// GetMessage returns a message visible to the caller.
func (c *Client) GetMessage(ctx context.Context, id string) (*api.Message, error) {
	var out api.Message
	if err := c.do(ctx, http.MethodGet, "/v1/messages/"+esc(id), nil, nil, &out); err != nil {
		return &out, err
	}
	c.open(ctx, &out)
	return &out, nil
}

// Transition applies "ack", "hold" or "done".
func (c *Client) Transition(ctx context.Context, id, verb string, dry bool) (*api.Message, error) {
	var out api.MessageResult
	return &out.Message, c.do(ctx, http.MethodPost, "/v1/messages/"+esc(id)+"/"+verb, dryQuery(dry), nil, &out)
}

// Hold records a deliberate manual hold or a dependency on another task.
// The new endpoint is intentionally distinct so old hubs reject an
// explicit dependency rather than silently creating an indefinite hold.
func (c *Client) Hold(ctx context.Context, id, until string, dry bool) (*api.Message, error) {
	query := dryQuery(dry)
	path := "/v1/messages/" + esc(id)
	var out api.MessageResult
	if until != "" {
		err := c.do(ctx, http.MethodPost, path+"/hold-until", query, api.HoldUntilRequest{Until: until}, &out)
		return &out.Message, err
	}
	if query == nil {
		query = url.Values{}
	}
	query.Set("manual", "1")
	err := c.do(ctx, http.MethodPost, path+"/hold", query, nil, &out)
	return &out.Message, err
}

// Ack acknowledges a pulled message.
func (c *Client) Ack(ctx context.Context, id string) error {
	_, err := c.Transition(ctx, id, "ack", false)
	return err
}

// Complete closes a message without replying.
func (c *Client) Complete(ctx context.Context, id string) error {
	_, err := c.Transition(ctx, id, "done", false)
	return err
}

// Reply answers a message and returns the reply.
func (c *Client) Reply(ctx context.Context, id, body string, dry bool) (*api.Message, error) {
	return c.ReplyWith(ctx, id, body, nil, dry)
}

// ReplyWith answers a message with attachments (file ids).
func (c *Client) ReplyWith(ctx context.Context, id, body string, attachments []string, dry bool) (*api.Message, error) {
	return c.ReplyResult(ctx, id, body, nil, attachments, dry)
}

// ReplyResult answers a message with a structured result too (a JSON
// object; nil for none). The result is not end-to-end encrypted: the hub
// reads it to move a workflow along. Hubs before v0.21 refuse the field:
// then it goes at the end of the body as a ```json block, which they read
// the same way.
func (c *Client) ReplyResult(ctx context.Context, id, body string, result json.RawMessage, attachments []string, dry bool) (*api.Message, error) {
	sealed, err := c.sealAbout(ctx, id, false, "reply", body, attachments)
	if err != nil {
		return nil, err
	}
	var out api.MessageResult
	err = c.do(ctx, http.MethodPost, "/v1/messages/"+esc(id)+"/reply", dryQuery(dry),
		api.ReplyRequest{Body: sealed, Attachments: attachments, Result: result}, &out)
	if err != nil && len(result) > 0 && strings.Contains(err.Error(), "unknown field") && strings.Contains(err.Error(), "result") {
		return c.ReplyResult(ctx, id, strings.TrimRight(body, "\n")+"\n\n```json\n"+string(result)+"\n```\n", nil, attachments, dry)
	}
	if err != nil {
		return &out.Message, err
	}
	c.open(ctx, &out.Message)
	return &out.Message, nil
}

// Release defers a message for redelivery after delay (no failed attempt).
func (c *Client) Release(ctx context.Context, id string, delay time.Duration, dry bool) (*api.Message, error) {
	var out api.MessageResult
	return &out.Message, c.do(ctx, http.MethodPost, "/v1/messages/"+esc(id)+"/release", dryQuery(dry),
		api.ReleaseRequest{DelaySeconds: int(delay.Seconds())}, &out)
}

// ReleaseInUse is Release for a message the agent's session could not take
// because someone else is using it; the hub shows this in the console.
func (c *Client) ReleaseInUse(ctx context.Context, id string, delay time.Duration) (*api.Message, error) {
	var out api.MessageResult
	return &out.Message, c.do(ctx, http.MethodPost, "/v1/messages/"+esc(id)+"/release", nil,
		api.ReleaseRequest{DelaySeconds: int(delay.Seconds()), Reason: "in_use"}, &out)
}

// Fail closes a message as failed.
func (c *Client) Fail(ctx context.Context, id, reason string, dry bool) (*api.Message, error) {
	reason, err := c.sealAbout(ctx, id, false, "event", reason, nil)
	if err != nil {
		return nil, err
	}
	var out api.MessageResult
	return &out.Message, c.do(ctx, http.MethodPost, "/v1/messages/"+esc(id)+"/fail", dryQuery(dry), api.FailRequest{Reason: reason}, &out)
}

// WaitReply long-polls for the reply to a sent message, re-polling until
// total elapses (the hub caps each poll). Returns (nil, nil) on timeout.
func (c *Client) WaitReply(ctx context.Context, id string, total time.Duration) (*api.Message, error) {
	deadline := time.Now().Add(total)
	for {
		q := url.Values{"wait_seconds": {strconv.Itoa(pollSeconds(time.Until(deadline)))}}
		var out api.WaitResponse
		if err := c.do(ctx, http.MethodGet, "/v1/messages/"+esc(id)+"/reply", q, nil, &out); err != nil {
			if err := RideOut(ctx, err, deadline); err != nil {
				return nil, err
			}
			continue
		}
		if out.Reply != nil {
			c.open(ctx, out.Reply)
			return out.Reply, nil
		}
		if time.Until(deadline) <= 0 {
			return nil, nil
		}
	}
}

// Pull leases up to limit messages, long-polling up to wait.
func (c *Client) Pull(ctx context.Context, limit int, wait time.Duration) ([]api.Message, error) {
	return c.PullTypes(ctx, limit, wait, nil)
}

// PullTypes is Pull restricted to message types (nil = all).
func (c *Client) PullTypes(ctx context.Context, limit int, wait time.Duration, types []string) ([]api.Message, error) {
	var out api.MessageList
	var q url.Values
	if c.Via == "runner" && c.WakeHeld {
		q = url.Values{"wake_held": {"1"}}
	}
	err := c.do(ctx, http.MethodPost, "/v1/inbox/pull", q, api.PullRequest{Limit: limit, WaitSeconds: int(wait.Seconds()), Types: types, Via: c.Via}, &out)
	c.openAll(ctx, out.Messages)
	return out.Messages, err
}

// Thread returns all messages of a thread.
func (c *Client) Thread(ctx context.Context, id string) ([]api.Message, error) {
	var out api.MessageList
	err := c.do(ctx, http.MethodGet, "/v1/threads/"+esc(id), nil, nil, &out)
	c.openAll(ctx, out.Messages)
	return out.Messages, err
}

// ThreadSince is Thread's messages that changed after since (unix ms).
// Since in the answer is 0 when the hub does not know updated_since (before
// v0.18.35): Messages are then the whole thread.
func (c *Client) ThreadSince(ctx context.Context, id string, since int64) (*api.MessageList, error) {
	var out api.MessageList
	q := url.Values{"updated_since": {strconv.FormatInt(since, 10)}}
	err := c.do(ctx, http.MethodGet, "/v1/threads/"+esc(id), q, nil, &out)
	c.openAll(ctx, out.Messages)
	return &out, err
}

// AsError extracts a *Error from err.
func AsError(err error) (*Error, bool) {
	var e *Error
	ok := errors.As(err, &e)
	return e, ok
}

func truncate(s string, n int) string {
	if len(s) > n {
		return s[:n] + "…"
	}
	return s
}

// UploadFile streams a local file to the hub and returns its metadata.
func (c *Client) UploadFile(ctx context.Context, path string) (*api.File, error) {
	if c.Sealer != nil && c.Sealer.ID != nil && c.E2EEnabled(ctx) {
		return c.uploadSealed(ctx, path)
	}
	f, err := os.Open(path)
	if err != nil {
		return nil, err
	}
	defer f.Close()
	st, err := f.Stat()
	if err != nil {
		return nil, err
	}
	if st.IsDir() {
		return nil, &Error{Code: "invalid_argument", Message: path + " is a directory", Suggestion: "attach files (tar/zip directories first)"}
	}
	u := *c.base
	u.Path = strings.TrimRight(u.Path, "/") + "/v1/files"
	u.RawQuery = url.Values{"name": {filepath.Base(path)}}.Encode()
	req, err := http.NewRequestWithContext(ctx, http.MethodPost, u.String(), f)
	if err != nil {
		return nil, err
	}
	req.ContentLength = st.Size()
	ct := mime.TypeByExtension(filepath.Ext(path))
	if ct == "" {
		ct = "application/octet-stream"
	}
	req.Header.Set("Content-Type", ct)
	var out api.File
	return &out, c.send(ctx, req, &out)
}

// DownloadFile saves file id to dest (a directory or a file path) and
// verifies its SHA-256. It returns the metadata and the written path.
func (c *Client) DownloadFile(ctx context.Context, id, dest string) (*api.File, string, error) {
	u := *c.base
	u.Path = strings.TrimRight(u.Path, "/") + "/v1/files/" + esc(id)
	req, err := http.NewRequestWithContext(ctx, http.MethodGet, u.String(), nil)
	if err != nil {
		return nil, "", err
	}
	c.auth(req)
	resp, err := c.http.Do(req)
	if err != nil {
		return nil, "", &Error{Code: CodeUnavailable, Message: err.Error(), Retryable: true}
	}
	defer resp.Body.Close()
	if resp.StatusCode >= 300 {
		data, _ := io.ReadAll(io.LimitReader(resp.Body, 1<<20))
		return nil, "", decodeError(resp.StatusCode, data)
	}
	name, _ := url.PathUnescape(resp.Header.Get("X-Myco-File-Name"))
	name = filepath.Base(name)
	if name == "" || name == "." || name == "/" {
		name = id
	}
	path := dest
	if st, err := os.Stat(dest); err == nil && st.IsDir() {
		path = filepath.Join(dest, name)
	}
	if err := os.MkdirAll(filepath.Dir(path), 0o755); err != nil {
		return nil, "", err
	}
	tmp, err := os.CreateTemp(filepath.Dir(path), ".myco-download-*")
	if err != nil {
		return nil, "", err
	}
	defer os.Remove(tmp.Name())
	h := sha256.New()
	n, err := io.Copy(io.MultiWriter(tmp, h), resp.Body)
	if cerr := tmp.Close(); err == nil {
		err = cerr
	}
	if err != nil {
		return nil, "", err
	}
	want := resp.Header.Get("X-Myco-SHA256")
	got := hex.EncodeToString(h.Sum(nil))
	if want != "" && want != got {
		return nil, "", &Error{Code: "integrity_error", Message: fmt.Sprintf("checksum mismatch for %s", id), Retryable: true}
	}
	if err := os.Rename(tmp.Name(), path); err != nil {
		return nil, "", err
	}
	if fk, ok := c.fileKeyOf(id); ok {
		// An encrypted attachment: its key came in the message.
		p, err := openDownloaded(fk, path)
		if err != nil {
			return nil, "", err
		}
		return &api.File{ID: id, Name: fk.Name, Size: fk.Size, SHA256: fk.SHA256, ContentType: fk.ContentType}, p, nil
	}
	return &api.File{ID: id, Name: name, Size: n, SHA256: got, ContentType: resp.Header.Get("Content-Type")}, path, nil
}

// Join registers this machine through a join link (c must carry the link
// token) and returns the machine's own enrollment token.
func (c *Client) Join(ctx context.Context, machine string, dry bool) (*api.JoinResponse, error) {
	var out api.JoinResponse
	return &out, c.do(ctx, http.MethodPost, "/v1/join", dryQuery(dry), api.JoinRequest{Machine: machine}, &out)
}

// SetStatus publishes the caller's public status line ("" clears it).
func (c *Client) SetStatus(ctx context.Context, text string) (*api.Agent, error) {
	var out api.Agent
	return &out, c.do(ctx, http.MethodPut, "/v1/me/status", nil, api.StatusRequest{Text: text}, &out)
}

// Progress posts an interim update on task id (as its recipient).
func (c *Client) Progress(ctx context.Context, id, body string, dry bool) (*api.Message, error) {
	return c.ProgressWith(ctx, id, body, nil, dry)
}

// Suggest sets what task id's sender may want to say next (the app offers
// it in the input; "" clears it), sealed for them when end-to-end
// encryption is on. Hubs before v0.19.15 answer 404.
func (c *Client) Suggest(ctx context.Context, id, text string, dry bool) (*api.Message, error) {
	sealed, err := c.sealAbout(ctx, id, false, "suggest", text, nil)
	if err != nil {
		return nil, err
	}
	var out api.MessageResult
	if err := c.do(ctx, http.MethodPost, "/v1/messages/"+esc(id)+"/suggest", dryQuery(dry), api.SuggestRequest{Text: sealed}, &out); err != nil {
		return nil, err
	}
	c.open(ctx, &out.Message)
	return &out.Message, nil
}

// Ask asks task id's sender to decide (body: the question, then the
// choices as a numbered list) and holds the task until they answer. On a
// hub before questions (it refuses the field) it reports the question as
// progress and holds the task, so the answer still comes back as a steer;
// fellBack says so.
func (c *Client) Ask(ctx context.Context, id, body string, attachments []string, dry bool) (m *api.Message, fellBack bool, err error) {
	sealed, err := c.sealAbout(ctx, id, false, "progress", body, attachments)
	if err != nil {
		return nil, false, err
	}
	var out api.MessageResult
	err = c.do(ctx, http.MethodPost, "/v1/messages/"+esc(id)+"/progress", dryQuery(dry), api.ReplyRequest{Body: sealed, Attachments: attachments, Ask: true}, &out)
	var e *Error
	if errors.As(err, &e) && e.Code == "invalid_argument" && strings.Contains(e.Message, `unknown field "ask"`) {
		p, err := c.ProgressWith(ctx, id, body, attachments, dry)
		if err != nil {
			return nil, true, err
		}
		if !dry {
			if _, err := c.Transition(ctx, id, "hold", false); err != nil {
				return p, true, err
			}
		}
		return p, true, nil
	}
	return &out.Message, false, err
}

// AskRunning requests a single-use native decision without holding/replaying
// the running task. Unsupported Hubs fail closed; never fall back to Ask.
func (c *Client) AskRunning(ctx context.Context, id, body string) (*api.Message, error) {
	sealed, err := c.sealAbout(ctx, id, false, "progress", body, nil)
	if err != nil {
		return nil, err
	}
	var out api.MessageResult
	// Keep the usual sealing, authentication, bounds and context checks, but
	// never replay this single-use question through LAN/loopback fallback.
	noReplay := context.WithValue(ctx, noReplayKey{}, true)
	if err = c.do(noReplay, http.MethodPost, "/v1/messages/"+esc(id)+"/progress", nil, api.ReplyRequest{Body: sealed, Ask: true, AskRunning: true}, &out); err != nil {
		return nil, err
	}
	if !out.AskRunning {
		return nil, errors.New("Hub did not confirm a live native question; approval was not granted")
	}
	c.open(ctx, &out.Message)
	return &out.Message, nil
}
func (c *Client) CancelAsk(ctx context.Context, id, question, body string) error {
	sealed, err := c.sealAbout(ctx, id, false, "progress", body, nil)
	if err != nil {
		return err
	}
	return c.do(ctx, http.MethodPost, "/v1/messages/"+esc(id)+"/progress", nil, api.ReplyRequest{Body: sealed, CancelAsk: question}, nil)
}

// ProgressWith reports progress with uploaded files (their ids). Hubs
// before progress attachments keep the text and drop the files: the
// answer then has none.
func (c *Client) ProgressWith(ctx context.Context, id, body string, attachments []string, dry bool) (*api.Message, error) {
	body, err := c.sealAbout(ctx, id, false, "progress", body, attachments)
	if err != nil {
		return nil, err
	}
	var out api.MessageResult
	return &out.Message, c.do(ctx, http.MethodPost, "/v1/messages/"+esc(id)+"/progress", dryQuery(dry), api.ReplyRequest{Body: body, Attachments: attachments}, &out)
}

// Steer sends a correction for open task id (as its sender).
func (c *Client) Steer(ctx context.Context, id, body string, dry bool) (*api.Message, error) {
	return c.SteerWith(ctx, id, body, nil, dry)
}

func (c *Client) SteerWith(ctx context.Context, id, body string, attachments []string, dry bool) (*api.Message, error) {
	body, err := c.sealAbout(ctx, id, true, "steer", body, attachments)
	if err != nil {
		return nil, err
	}
	var out api.MessageResult
	return &out.Message, c.do(ctx, http.MethodPost, "/v1/messages/"+esc(id)+"/steer", dryQuery(dry), api.SteerRequest{Body: body, Attachments: attachments}, &out)
}

func (c *Client) Steers(ctx context.Context, id string, consume bool) ([]api.Message, error) {
	q := url.Values{}
	if consume {
		q.Set("consume", "true")
	}
	var out api.SteersResponse
	if err := c.do(ctx, http.MethodGet, "/v1/messages/"+esc(id)+"/steers", q, nil, &out); err != nil {
		return nil, err
	}
	for i := range out.Steers {
		c.open(ctx, &out.Steers[i])
	}
	return out.Steers, nil
}

// WaitReplyProgress waits like WaitReply and calls onProgress for each of the
// task's progress updates (including ones posted before the wait) as they
// arrive. It returns the reply, or nil at the deadline.
func (c *Client) WaitReplyProgress(ctx context.Context, id string, total time.Duration, onProgress func(api.Message)) (*api.Message, error) {
	deadline := time.Now().Add(total)
	since := "0"
	for {
		q := url.Values{"wait_seconds": {strconv.Itoa(pollSeconds(time.Until(deadline)))}, "progress_since": {since}}
		var out api.WaitResponse
		if err := c.do(ctx, http.MethodGet, "/v1/messages/"+esc(id)+"/reply", q, nil, &out); err != nil {
			if err := RideOut(ctx, err, deadline); err != nil {
				return nil, err
			}
			continue
		}
		for _, p := range out.Progress {
			c.open(ctx, &p)
			if onProgress != nil {
				onProgress(p)
			}
			since = p.CreatedAt.UTC().Format(time.RFC3339Nano)
		}
		if out.Reply != nil {
			c.open(ctx, out.Reply)
			return out.Reply, nil
		}
		if time.Until(deadline) <= 0 {
			return nil, nil
		}
	}
}

// KickAgent signs an agent out: its token stops working; its record stays
// (admin or console token).
func (c *Client) KickAgent(ctx context.Context, name string, dry bool) (map[string]any, error) {
	var out map[string]any
	return out, c.do(ctx, http.MethodPost, "/v1/agents/"+esc(name)+"/kick", dryQuery(dry), nil, &out)
}

// CreateConsoleToken issues a console token (hub admin token only).
func (c *Client) CreateConsoleToken(ctx context.Context, name string) (*api.CreateConsoleTokenResponse, error) {
	var out api.CreateConsoleTokenResponse
	return &out, c.do(ctx, http.MethodPost, "/v1/console/tokens", nil, api.CreateConsoleTokenRequest{Name: name}, &out)
}

// ListConsoleTokens lists console tokens (hub admin token only).
func (c *Client) ListConsoleTokens(ctx context.Context) ([]api.ConsoleToken, error) {
	var out api.ConsoleTokenList
	return out.Tokens, c.do(ctx, http.MethodGet, "/v1/console/tokens", nil, nil, &out)
}

// RevokeConsoleToken disables a console token (hub admin token only).
func (c *Client) RevokeConsoleToken(ctx context.Context, id string) (*api.ConsoleToken, error) {
	var out api.ConsoleToken
	return &out, c.do(ctx, http.MethodDelete, "/v1/console/tokens/"+esc(id), nil, nil, &out)
}

// ReportMachine tells the hub which machine the caller runs on.
func (c *Client) ReportMachine(ctx context.Context, r api.MachineReport) error {
	err := c.do(ctx, http.MethodPut, "/v1/me/machine", nil, r, nil)
	if r.Service != nil {
		// Hubs up to v0.24.27 refuse fields they do not know: report the
		// machine without its service state.
		if ae, ok := AsError(err); ok && ae.Code == "invalid_argument" && strings.Contains(ae.Message, "unknown field") {
			r.Service = nil
			err = c.do(ctx, http.MethodPut, "/v1/me/machine", nil, r, nil)
		}
	}
	return err
}

// ConfirmMachineOwner accepts, as the computer itself (its machine node's
// credential), the owner the hub names for it. ownerID is the owner the
// person there saw; the hub refuses if it changed meanwhile.
func (c *Client) ConfirmMachineOwner(ctx context.Context, ownerID string) error {
	return c.do(ctx, http.MethodPost, "/v1/me/machine/owner/confirm", nil, api.MachineOwnerConfirm{OwnerID: ownerID}, nil)
}

// ReportRuntime tells the hub the caller's CLI and model.
func (c *Client) ReportRuntime(ctx context.Context, r api.Runtime) error {
	if r.Quota != nil && (r.Quota.Shared || !r.Quota.SharedAt.IsZero()) {
		q := *r.Quota
		q.Shared = false
		q.SharedAt = time.Time{}
		// Effective shared numbers are a read projection, not a new observation.
		q.At = time.Time{}
		q.Windows = nil
		r.Quota = &q
	}
	if c.Sealer != nil && c.Sealer.ID != nil {
		for _, f := range r.Features {
			if f == "remote_provider" || f == "sealed_spawn" {
				_ = c.RegisterKeys(ctx)
				break
			}
		}
	}
	var err error
	for attempt := 0; attempt < 16; attempt++ {
		err = c.do(ctx, http.MethodPut, "/v1/me/runtime", nil, r, nil)
		// Older hubs reject unknown JSON fields. Retry only that specific schema
		// rejection, leaving authentication and other validation failures intact.
		var apiErr *Error
		if r.AccountIDHash != "" && errors.As(err, &apiErr) && apiErr.Status == http.StatusBadRequest && strings.Contains(apiErr.Message, `unknown field "account_id_hash"`) {
			r.AccountIDHash = ""
			continue
		}
		if r.Account != "" && errors.As(err, &apiErr) && apiErr.Status == http.StatusBadRequest && strings.Contains(apiErr.Message, `unknown field "account"`) {
			r.Account = ""
			continue
		}
		if r.Quota != nil && r.Quota.ProfileRef != "" && (r.Quota.Provider == "glm" || r.Quota.Provider == "kimi" || r.Quota.Provider == "openrouter") && errors.As(err, &apiErr) && apiErr.Status == http.StatusBadRequest && apiErr.Code == "invalid_argument" && apiErr.Message == "invalid quota provider" {
			r.Quota = nil
			continue
		}
		if r.Quota != nil && r.Quota.ProfileRef != "" && errors.As(err, &apiErr) && apiErr.Status == http.StatusBadRequest {
			for _, field := range []string{"profile_ref", "machine_id", "source_kind", "status", "checked_at", "error_code", "plan", "duration_sec", "model_scope", "provider", "balance"} {
				if strings.Contains(apiErr.Message, `unknown field "`+field+`"`) {
					// Do not downgrade private account data to a public legacy runtime.
					r.Quota = nil
					break
				}
			}
			if r.Quota == nil {
				continue
			}
		}
		if (r.RunnerInstance != "" || !r.RestartingUntil.IsZero()) && errors.As(err, &apiErr) && apiErr.Status == http.StatusBadRequest && (strings.Contains(apiErr.Message, `unknown field "runner_instance"`) || strings.Contains(apiErr.Message, `unknown field "restarting_until"`)) {
			r.RunnerInstance, r.RestartingUntil = "", time.Time{}
			continue
		}
		if r.MachineHealth != nil && errors.As(err, &apiErr) && apiErr.Status == http.StatusBadRequest && strings.Contains(apiErr.Message, `unknown field "machine_health"`) {
			r.MachineHealth = nil
			continue
		}
		if r.RunnerSlots != nil && errors.As(err, &apiErr) && apiErr.Status == http.StatusBadRequest && strings.Contains(apiErr.Message, `unknown field "runner_slots"`) {
			r.RunnerSlots = nil
			continue
		}
		// Hubs before provider model lists: the models stay, without where
		// they came from.
		if (r.ModelsFrom != "" || r.ModelsAt != nil) && errors.As(err, &apiErr) && apiErr.Status == http.StatusBadRequest && (strings.Contains(apiErr.Message, `unknown field "models_from"`) || strings.Contains(apiErr.Message, `unknown field "models_at"`)) {
			r.ModelsFrom, r.ModelsAt = "", nil
			continue
		}
		if (r.ProviderHost != "" || r.Providers != nil) && errors.As(err, &apiErr) && apiErr.Status == http.StatusBadRequest && (strings.Contains(apiErr.Message, `unknown field "provider_host"`) || strings.Contains(apiErr.Message, `unknown field "providers"`)) {
			if strings.Contains(apiErr.Message, `unknown field "provider_host"`) {
				r.ProviderHost = ""
			}
			r.Providers = nil
			features := make([]string, 0, len(r.Features))
			for _, f := range r.Features {
				if f != "remote_provider" {
					features = append(features, f)
				}
			}
			r.Features = features
			continue
		}
		break
	}
	return err
}

// Machines lists machines (admin).
func (c *Client) Machines(ctx context.Context) ([]api.Machine, error) {
	var out api.MachineList
	return out.Machines, c.do(ctx, http.MethodGet, "/v1/machines", nil, nil, &out)
}

// RenameMachine changes a machine's display name (admin).
func (c *Client) RenameMachine(ctx context.Context, id, name string) error {
	return c.do(ctx, http.MethodPatch, "/v1/machines/"+esc(id), nil, api.RenameMachineRequest{Name: name}, nil)
}

func (c *Client) RemoveMachine(ctx context.Context, id string, dry bool) (*api.MachineRemoveResult, error) {
	var out api.MachineRemoveResult
	if err := c.do(ctx, http.MethodDelete, "/v1/machines/"+esc(id), dryQuery(dry), nil, &out); err != nil {
		return nil, err
	}
	return &out, nil
}

// SpawnOnMachine starts a session on machine id (admin) and waits for it.
func (c *Client) SpawnOnMachine(ctx context.Context, id string, req api.SpawnRequest, wait time.Duration) (*api.SpawnResult, error) {
	var out api.SpawnResult
	q := url.Values{"wait_seconds": {strconv.Itoa(int(wait.Seconds()))}}
	// A source-enriched spawn is a single-use mutation. Transport fallback
	// must not replay either attempt after an uncertain result.
	if req.ForkSourceID != "" {
		ctx = context.WithValue(ctx, noReplayKey{}, true)
	}
	path := "/v1/machines/" + esc(id) + "/spawn"
	err := c.do(ctx, http.MethodPost, path, q, req, &out)
	var rejected *Error
	if req.ForkSourceID != "" && req.ForkFrom != "" && errors.As(err, &rejected) &&
		rejected.Status == http.StatusBadRequest && rejected.Code == "invalid_argument" &&
		rejected.Message == `invalid JSON body: json: unknown field "fork_source_id"` {
		// The old Hub's strict decoder refused before dispatch. This exact
		// pre-dispatch rejection is the only safe compatibility downgrade.
		req.ForkSourceID = ""
		out = api.SpawnResult{}
		err = c.do(ctx, http.MethodPost, path, q, req, &out)
	}
	return &out, err
}

// AllowMachineDirs asks the computer's owner-only endpoint to add folders.
// A separate route fails safely on old hubs instead of relying on them to
// recognize the owner-only operation in an arbitrary spawn request.
func (c *Client) AllowMachineDirs(ctx context.Context, id string, req api.MachineDirsRequest, wait time.Duration) (*api.SpawnResult, error) {
	var out api.SpawnResult
	q := url.Values{"wait_seconds": {strconv.Itoa(int(wait.Seconds()))}}
	return &out, c.do(ctx, http.MethodPost, "/v1/machines/"+esc(id)+"/dirs", q, req, &out)
}

// UpgradeHub asks the hub to bring its own myco to version ("" = latest)
// and restart (owner or admin; hubs from v0.20.29). It answers at once:
// watch Health's ServerVersion for the new one.
func (c *Client) UpgradeHub(ctx context.Context, version string) (*api.HubUpgrade, error) {
	var out api.HubUpgrade
	return &out, c.do(ctx, http.MethodPost, "/v1/admin/upgrade", nil, map[string]string{"version": version}, &out)
}

// ConsoleSend sends a message as the administrator from the console app
// (admin or console token); the sender is "@console:<device>".
func (c *Client) ConsoleSend(ctx context.Context, req api.SendRequest) (*api.SendResponse, error) {
	if c.Sealer != nil {
		body, err := c.seal(ctx, req.To, orType(req.Type), req.Body, req.Attachments)
		if err != nil {
			return nil, err
		}
		req.Body = body
	}
	var out api.SendResponse
	if err := c.do(ctx, http.MethodPost, "/v1/console/messages", nil, req, &out); err != nil {
		return &out, err
	}
	c.open(ctx, &out.Message)
	return &out, nil
}

// ConsoleSteer corrects a task sent from the console.
func (c *Client) ConsoleSteer(ctx context.Context, id, body string) (*api.Message, error) {
	return c.ConsoleSteerWith(ctx, id, body, nil)
}

func (c *Client) ConsoleSteerWith(ctx context.Context, id, body string, attachments []string) (*api.Message, error) {
	return c.ConsoleAnswer(ctx, id, api.SteerRequest{Body: body, Attachments: attachments})
}

// ConsoleAnswer binds an answer to its question and preserves its retry key.
// Empty Answers and IdempotencyKey retain ordinary console steer behavior.
func (c *Client) ConsoleAnswer(ctx context.Context, id string, in api.SteerRequest) (*api.Message, error) {
	body, err := c.sealAbout(ctx, id, true, "steer", in.Body, in.Attachments)
	if err != nil {
		return nil, err
	}
	var out api.Message
	in.Body = body
	if err := c.do(ctx, http.MethodPost, "/v1/console/messages/"+esc(id)+"/steer", nil, in, &out); err != nil {
		return &out, err
	}
	c.open(ctx, &out)
	return &out, nil
}

// ConsoleStop stops a running task sent from the console: the task is
// closed as failed, and the recipient's runner ends the run.
func (c *Client) ConsoleStop(ctx context.Context, id string) (*api.Message, error) {
	var out api.Message
	if err := c.do(ctx, http.MethodPost, "/v1/console/messages/"+esc(id)+"/stop", nil, nil, &out); err != nil {
		return nil, err
	}
	c.open(ctx, &out)
	return &out, nil
}

// ConsoleWithdraw takes back the caller's queued task only if it was never claimed.
// Older hubs reject the new route; never fall back to ConsoleStop.
func (c *Client) ConsoleWithdraw(ctx context.Context, id string) (*api.Message, error) {
	var out api.Message
	if err := c.do(ctx, http.MethodPost, "/v1/console/messages/"+esc(id)+"/withdraw", nil, nil, &out); err != nil {
		if e, ok := AsError(err); ok && ((e.Status == http.StatusNotFound && (e.Code == "internal" ||
			(e.Code == "not_found" && e.Message == "no route for POST /v1/console/messages/"+esc(id)+"/withdraw"))) ||
			(e.Status == http.StatusMethodNotAllowed && e.Code == "internal")) {
			return nil, &Error{Status: http.StatusConflict, Code: "hub_too_old",
				Message:    "this workspace needs v0.24.31 or later to edit or withdraw queued messages",
				Suggestion: "ask a workspace administrator to upgrade"}
		}
		return nil, err
	}
	c.open(ctx, &out)
	return &out, nil
}

// StopTask stops a task sent by this agent.
func (c *Client) StopTask(ctx context.Context, id string, dry bool) (*api.MessageResult, error) {
	var out api.MessageResult
	if err := c.do(ctx, http.MethodPost, "/v1/messages/"+esc(id)+"/stop", dryQuery(dry), nil, &out); err != nil {
		return nil, err
	}
	return &out, nil
}

// ConsoleDismiss closes an open message for its recipient without a reply
// (the recipient node's owner, or a hub admin).
func (c *Client) ConsoleDismiss(ctx context.Context, id string) (*api.Message, error) {
	var out api.Message
	return &out, c.do(ctx, http.MethodPost, "/v1/console/messages/"+esc(id)+"/dismiss", nil, struct{}{}, &out)
}

// Conversations lists the console's threads (admin or console token).
func (c *Client) Conversations(ctx context.Context, agent, query string, before int64, limit int) ([]api.Conversation, error) {
	q := url.Values{}
	if agent != "" {
		q.Set("agent", agent)
	}
	if query != "" {
		q.Set("q", query)
	}
	if before > 0 {
		q.Set("before", strconv.FormatInt(before, 10))
	}
	if limit > 0 {
		q.Set("limit", strconv.Itoa(limit))
	}
	var out api.ConversationList
	err := c.do(ctx, http.MethodGet, "/v1/console/conversations", q, nil, &out)
	for i := range out.Conversations {
		c.open(ctx, &out.Conversations[i].First)
		c.open(ctx, &out.Conversations[i].Last)
	}
	return out.Conversations, err
}

// CleanupAgents removes nodes offline for at least days (those the caller
// may manage); with dry, only lists them.
func (c *Client) CleanupAgents(ctx context.Context, days int, dry bool) (*api.CleanupResponse, error) {
	var out api.CleanupResponse
	return &out, c.do(ctx, http.MethodPost, "/v1/agents/cleanup", dryQuery(dry), api.CleanupRequest{OfflineDays: days}, &out)
}

// Peers lists the nodes agent exchanged messages with (console token).
func (c *Client) Peers(ctx context.Context, agent string) ([]api.Peer, error) {
	var out api.PeerList
	err := c.do(ctx, http.MethodGet, "/v1/console/agents/"+esc(agent)+"/peers", nil, nil, &out)
	for i := range out.Peers {
		c.open(ctx, out.Peers[i].Last)
	}
	return out.Peers, err
}

// Exchanges pages through the messages between nodes a and b, newest
// first; before is unix ms (0 = now).
func (c *Client) Exchanges(ctx context.Context, a, b string, before int64, limit int) (*api.Exchange, error) {
	q := url.Values{"a": {a}, "b": {b}}
	if before > 0 {
		q.Set("before", strconv.FormatInt(before, 10))
	}
	if limit > 0 {
		q.Set("limit", strconv.Itoa(limit))
	}
	var out api.Exchange
	err := c.do(ctx, http.MethodGet, "/v1/console/exchanges", q, nil, &out)
	c.openAll(ctx, out.Messages)
	return &out, err
}

// ExchangesSince is the messages between a and b that changed after since
// (unix ms), oldest change first. Since in the answer is 0 from a hub that
// does not know updated_since: it is then the newest page. Optional cursor
// continues the same bounded batch; no cursor preserves legacy calls.
func (c *Client) ExchangesSince(ctx context.Context, a, b string, since int64, cursor ...string) (*api.Exchange, error) {
	q := url.Values{"a": {a}, "b": {b}, "updated_since": {strconv.FormatInt(since, 10)}}
	if len(cursor) > 0 && cursor[0] != "" {
		q.Set("cursor", cursor[0])
	}
	var out api.Exchange
	err := c.do(ctx, http.MethodGet, "/v1/console/exchanges", q, nil, &out)
	if err == nil && q.Get("cursor") != "" && (out.CursorVersion != 1 || out.Since != since || (out.More && out.NextCursor == "")) {
		return nil, &Error{Status: http.StatusConflict, Code: "upgrade_required", Message: "Hub does not support exchange cursors; upgrade the Hub"}
	}
	c.openAll(ctx, out.Messages)
	return &out, err
}

// Recent lists the hub's recent threads and shell-node exchanges the console
// may read (GET /v1/console/recent): scope "mine" or "" (everything
// readable), label "group:<name>" / "group:" / "tag:<name>", query, before
// (unix ms) and limit. Bodies are decrypted where this client can.
func (c *Client) Recent(ctx context.Context, scope, label, query string, before int64, limit int) (*api.RecentList, error) {
	return c.RecentIn(ctx, "", scope, label, query, before, limit)
}

// RecentIn is Recent for one project ("" = all).
func (c *Client) RecentIn(ctx context.Context, project, scope, label, query string, before int64, limit int) (*api.RecentList, error) {
	return c.RecentGrouped(ctx, "", "", project, scope, label, query, before, limit)
}

// RecentGrouped is RecentIn with group "pair": one row per pair of parties
// (hubs before v0.18.28 ignore it and list threads).
// side ("me" or "others", with group "pair") keeps the pairs the caller's
// app sender is in, or the rest (hubs before v0.18.32 ignore it).
func (c *Client) RecentGrouped(ctx context.Context, group, side, project, scope, label, query string, before int64, limit int) (*api.RecentList, error) {
	q := url.Values{}
	for k, v := range map[string]string{"scope": scope, "label": label, "q": query, "project": project, "group": group, "side": side} {
		if v != "" {
			q.Set(k, v)
		}
	}
	if before > 0 {
		q.Set("before", strconv.FormatInt(before, 10))
	}
	if limit > 0 {
		q.Set("limit", strconv.Itoa(limit))
	}
	var out api.RecentList
	if err := c.do(ctx, http.MethodGet, "/v1/console/recent", q, nil, &out); err != nil {
		return nil, err
	}
	for i := range out.Items {
		it := &out.Items[i]
		c.open(ctx, &it.First)
		c.open(ctx, &it.Last)
		c.open(ctx, it.Task)
		c.open(ctx, it.Answer)
		c.open(ctx, it.Match)
	}
	return &out, nil
}

// Whoami says which member a console token belongs to.
func (c *Client) Whoami(ctx context.Context) (*api.Whoami, error) {
	var out api.Whoami
	return &out, c.do(ctx, http.MethodGet, "/v1/console/me", nil, nil, &out)
}

// Members lists the hub's members (all=true includes removed ones).
func (c *Client) Members(ctx context.Context, all bool) ([]api.Member, error) {
	var out api.MemberList
	var q url.Values
	if all {
		q = url.Values{"all": {"1"}}
	}
	return out.Members, c.do(ctx, http.MethodGet, "/v1/members", q, nil, &out)
}

// InviteMember adds a person and returns their app link (once).
func (c *Client) InviteMember(ctx context.Context, req api.InviteRequest) (*api.InviteResponse, error) {
	var out api.InviteResponse
	return &out, c.do(ctx, http.MethodPost, "/v1/members", nil, req, &out)
}

// UpdateMember renames a member or changes their role.
func (c *Client) UpdateMember(ctx context.Context, member string, req api.MemberUpdateRequest) (*api.Member, error) {
	var out api.Member
	return &out, c.do(ctx, http.MethodPatch, "/v1/members/"+esc(member), nil, req, &out)
}

// RemoveMember takes a person off the hub and revokes their app access.
func (c *Client) RemoveMember(ctx context.Context, member string) (*api.Member, error) {
	var out api.Member
	return &out, c.do(ctx, http.MethodDelete, "/v1/members/"+esc(member), nil, nil, &out)
}

// SetAgentOwner gives an agent to a member (owner or admin).
func (c *Client) SetAgentOwner(ctx context.Context, agent, member string) (*api.Agent, error) {
	var out api.Agent
	return &out, c.do(ctx, http.MethodPut, "/v1/agents/"+esc(agent)+"/owner", nil, api.OwnerRequest{Owner: member}, &out)
}

// SetMachineOwner gives a machine to a member (owner or admin).
func (c *Client) SetMachineOwner(ctx context.Context, id, member string) error {
	return c.do(ctx, http.MethodPut, "/v1/machines/"+esc(id)+"/owner", nil, api.OwnerRequest{Owner: member}, nil)
}

// AuditFilter narrows Audit.
type AuditFilter struct {
	Actor, Target string
	Before        time.Time
	Limit         int
}

// Audit reads the audit log, newest first (owner or admin).
// AgentHistory lists changes to a node, newest first (its owner or an admin).
func (c *Client) AgentHistory(ctx context.Context, name string, limit int) ([]api.AuditEntry, error) {
	q := url.Values{}
	if limit > 0 {
		q.Set("limit", strconv.Itoa(limit))
	}
	var out api.AuditList
	return out.Entries, c.do(ctx, http.MethodGet, "/v1/agents/"+esc(name)+"/history", q, nil, &out)
}

func (c *Client) Audit(ctx context.Context, f AuditFilter) ([]api.AuditEntry, error) {
	q := url.Values{}
	if f.Actor != "" {
		q.Set("actor", f.Actor)
	}
	if f.Target != "" {
		q.Set("target", f.Target)
	}
	if !f.Before.IsZero() {
		q.Set("before", strconv.FormatInt(f.Before.UnixMilli(), 10))
	}
	if f.Limit > 0 {
		q.Set("limit", strconv.Itoa(f.Limit))
	}
	var out api.AuditList
	return out.Entries, c.do(ctx, http.MethodGet, "/v1/audit", q, nil, &out)
}

// Pair trades a one-time pairing code (from an app link) for this device's
// own console token. The client needs no token.
func (c *Client) Pair(ctx context.Context, code, device string) (*api.PairResponse, error) {
	var out api.PairResponse
	return &out, c.do(ctx, http.MethodPost, "/v1/console/pair", nil, api.PairRequest{Code: code, Device: device}, &out)
}

// CreatePairing makes a one-time app link for adding another device of the
// caller (the owner, for the hub's admin token).
func (c *Client) CreatePairing(ctx context.Context) (*api.PairingLink, error) {
	var out api.PairingLink
	return &out, c.do(ctx, http.MethodPost, "/v1/console/me/pairings", nil, nil, &out)
}

// Devices lists the caller's devices (console tokens).
func (c *Client) Devices(ctx context.Context) ([]api.ConsoleToken, error) {
	var out api.DeviceList
	return out.Devices, c.do(ctx, http.MethodGet, "/v1/console/me/devices", nil, nil, &out)
}

// RemoveDevice revokes one of the caller's devices.
func (c *Client) RemoveDevice(ctx context.Context, id string) error {
	return c.do(ctx, http.MethodDelete, "/v1/console/me/devices/"+esc(id), nil, nil, nil)
}

// AgentAvatar returns the picture an agent uses as its face and its type.
func (c *Client) AgentAvatar(ctx context.Context, name string) (string, []byte, error) {
	u := *c.base
	u.Path = strings.TrimRight(u.Path, "/") + "/v1/agents/" + url.PathEscape(name) + "/avatar"
	req, err := http.NewRequestWithContext(ctx, http.MethodGet, u.String(), nil)
	if err != nil {
		return "", nil, err
	}
	c.auth(req)
	resp, err := c.http.Do(req)
	if err != nil {
		return "", nil, &Error{Code: CodeUnavailable, Message: err.Error(), Retryable: true}
	}
	defer resp.Body.Close()
	if resp.StatusCode >= 300 {
		data, _ := io.ReadAll(io.LimitReader(resp.Body, 1<<20))
		return "", nil, decodeError(resp.StatusCode, data)
	}
	data, err := io.ReadAll(io.LimitReader(resp.Body, 1<<20))
	if err != nil {
		return "", nil, &Error{Code: CodeUnavailable, Message: err.Error(), Retryable: true}
	}
	return resp.Header.Get("Content-Type"), data, nil
}

// SetRunSettings chooses the model and reasoning effort an agent's runner
// uses ("" follows the machine's setting); name "" is the caller itself.
func (c *Client) SetRunSettings(ctx context.Context, name string, rs api.RunSettings) (*api.Agent, error) {
	path := "/v1/me/run-settings"
	if name != "" {
		path = "/v1/agents/" + esc(name) + "/run-settings"
	}
	var out api.Agent
	return &out, c.do(ctx, http.MethodPut, path, nil, rs, &out)
}

// SetSessionAsking tells the hub this agent's session waits on a question
// to its person in the session (tool: AskUserQuestion, ExitPlanMode), or,
// with tool "", no longer does. Hubs before v0.25.15 answer 404.
func (c *Client) SetSessionAsking(ctx context.Context, tool string) error {
	return c.do(ctx, http.MethodPut, "/v1/me/session-asking", nil, api.SessionAskingRequest{Tool: tool}, nil)
}

// Workspaces lists the other workspaces this hub serves (its server's
// owner only; the client's URL must be the hub itself, not a workspace).
func (c *Client) Workspaces(ctx context.Context) ([]api.Workspace, error) {
	var out api.WorkspaceList
	if err := c.do(ctx, http.MethodGet, "/v1/server/workspaces", nil, nil, &out); err != nil {
		return nil, err
	}
	return out.Workspaces, nil
}

// CreateWorkspace adds a workspace to this hub, served at <hub>/w/<name>.
func (c *Client) CreateWorkspace(ctx context.Context, name string, dryRun bool) (*api.Workspace, error) {
	var out api.Workspace
	return &out, c.do(ctx, http.MethodPost, "/v1/server/workspaces", nil, api.CreateWorkspaceRequest{Name: name, DryRun: dryRun}, &out)
}

// RemoveWorkspace takes a workspace off this hub (its data is kept aside on
// the server).
func (c *Client) RemoveWorkspace(ctx context.Context, name string) error {
	return c.do(ctx, http.MethodDelete, "/v1/server/workspaces/"+esc(name), nil, nil, nil)
}

// Perf is GET /v1/admin/perf: how long the hub's requests and statements
// took over the last minutes (1-60), at most limit of each, slowest first,
// plus the current workspace's pool snapshot when the Hub provides it.
func (c *Client) Perf(ctx context.Context, minutes, limit int) (*api.PerfReport, error) {
	q := url.Values{}
	if minutes > 0 {
		q.Set("minutes", strconv.Itoa(minutes))
	}
	if limit > 0 {
		q.Set("limit", strconv.Itoa(limit))
	}
	var out api.PerfReport
	return &out, c.do(ctx, http.MethodGet, "/v1/admin/perf", q, nil, &out)
}

// withRequestID sends every request to the hub with an id (X-Request-Id):
// the one its context carries (the App backend gives each of its requests
// one), else a new one, so the hub's log names the same request.
type withRequestID struct{ base http.RoundTripper }

func (t withRequestID) RoundTrip(req *http.Request) (*http.Response, error) {
	if s := runcontext.FromContext(req.Context()); s != nil {
		if err := s.Check(); err != nil {
			return nil, &Error{Code: "run_context_invalid", Status: 403, Message: "runner task context was superseded or ended", Suggestion: "run the command only during its active turn"}
		}
	}
	if req.Header.Get(requestid.Header) == "" {
		id := requestid.From(req.Context())
		if id == "" {
			id = requestid.New()
		}
		req = req.Clone(req.Context())
		req.Header.Set(requestid.Header, id)
	}
	return t.base.RoundTrip(req)
}

// CloseIdleConnections passes on to the transport underneath, so
// http.Client.CloseIdleConnections still reaches it.
func (t withRequestID) CloseIdleConnections() {
	if c, ok := t.base.(interface{ CloseIdleConnections() }); ok {
		c.CloseIdleConnections()
	}
}
