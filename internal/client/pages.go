package client

import (
	"bytes"
	"context"
	"crypto/tls"
	"encoding/json"
	"io"
	"net"
	"net/http"
	"net/url"
	"strconv"
	"strings"

	"github.com/coder/websocket"

	"github.com/myco-ai/myco/internal/api"
)

// PageInput says what a publish is: a new page (Name, Project) or a new
// version of one (Page).
type PageInput struct {
	Page    string
	Name    string
	Project string
	Entry   string
}

// PublishPage uploads a zip of a page's files (from v0.19.24).
func (c *Client) PublishPage(ctx context.Context, in PageInput, zip io.Reader, size int64) (*api.Page, error) {
	path := "/v1/pages"
	if in.Page != "" {
		path = "/v1/pages/" + esc(in.Page) + "/versions"
	}
	u := c.urlFor(path)
	q := url.Values{}
	for k, v := range map[string]string{"name": in.Name, "project": in.Project, "entry": in.Entry} {
		if v != "" {
			q.Set(k, v)
		}
	}
	u.RawQuery = q.Encode()
	req, err := http.NewRequestWithContext(ctx, http.MethodPost, u.String(), zip)
	if err != nil {
		return nil, err
	}
	if size >= 0 {
		req.ContentLength = size
	}
	req.Header.Set("Content-Type", "application/zip")
	var out api.Page
	return &out, c.send(ctx, req, &out)
}

// Pages lists the pages the caller may see (of one project, if given).
func (c *Client) Pages(ctx context.Context, project string) ([]api.Page, error) {
	return c.PagesWhere(ctx, PageFilter{Project: project})
}

// PageFilter narrows a page list: one project's, and/or those made from a
// template (its id tp_… or its app id, such as myco/read-later).
type PageFilter struct {
	Project  string
	Template string
}

// PagesWhere lists the pages the caller may see that match f. Hubs before
// v0.24.19 ignore the template filter, so it is applied here as well.
func (c *Client) PagesWhere(ctx context.Context, f PageFilter) ([]api.Page, error) {
	q := url.Values{}
	if f.Project != "" {
		q.Set("project", f.Project)
	}
	if f.Template != "" {
		q.Set("template", f.Template)
	}
	var out api.PageList
	if err := c.do(ctx, http.MethodGet, "/v1/pages", q, nil, &out); err != nil {
		return nil, err
	}
	if f.Template == "" {
		return out.Pages, nil
	}
	kept := []api.Page{}
	for _, p := range out.Pages {
		if PageMadeFrom(p, f.Template) {
			kept = append(kept, p)
		}
	}
	return kept, nil
}

// PageMadeFrom reports whether a page was made from a template, by its id
// or its app id, ignoring case.
func PageMadeFrom(p api.Page, template string) bool {
	t := p.Template
	return t != nil && template != "" && (strings.EqualFold(t.ID, template) || strings.EqualFold(t.Slug, template))
}

// SetPageHandler chooses the agent that handles a page's work ("" for
// none; hubs from v0.24.19). Only a person who manages the page may.
func (c *Client) SetPageHandler(ctx context.Context, id, agent string) (*api.Page, error) {
	var out api.Page
	return &out, c.do(ctx, http.MethodPatch, "/v1/pages/"+esc(id), nil, api.PageUpdate{Handler: &agent}, &out)
}

// SaveReadLater saves a link to the caller's read-later page (hubs from
// v0.24.19).
func (c *Client) SaveReadLater(ctx context.Context, in api.ReadLaterSave) (*api.ReadLaterSaved, error) {
	var out api.ReadLaterSaved
	return &out, c.do(ctx, http.MethodPost, "/v1/read-later", nil, in, &out)
}

// Page returns a page and its versions.
func (c *Client) Page(ctx context.Context, id string) (*api.Page, error) {
	var out api.Page
	return &out, c.do(ctx, http.MethodGet, "/v1/pages/"+esc(id), nil, nil, &out)
}

// UpgradePage gives a page made from an app the app's newest version (its
// records stay; hubs from v0.20.7).
func (c *Client) UpgradePage(ctx context.Context, id string) (*api.Page, error) {
	var out api.Page
	return &out, c.do(ctx, http.MethodPost, "/v1/pages/"+esc(id)+"/upgrade", nil, nil, &out)
}

// SetPageEditors says who may change a page's records and shared state:
// "everyone" who sees it, or "managers" (hubs from v0.22.2).
func (c *Client) SetPageEditors(ctx context.Context, id, editors string) (*api.Page, error) {
	var out api.Page
	return &out, c.do(ctx, http.MethodPatch, "/v1/pages/"+esc(id), nil, api.PageUpdate{Editors: &editors}, &out)
}

// DeletePage removes a page and its versions.
func (c *Client) DeletePage(ctx context.Context, id string) error {
	return c.do(ctx, http.MethodDelete, "/v1/pages/"+esc(id), nil, nil, nil)
}

// OpenPageFile streams one file of a page's version ("latest" or a number;
// an empty path is its entry file); the caller closes it.
func (c *Client) OpenPageFile(ctx context.Context, id, version, path string, hdr http.Header) (*http.Response, error) {
	if version == "" {
		version = "latest"
	}
	u := c.urlFor("/v1/pages/" + esc(id) + "/v/" + esc(version) + "/" + escPath(path))
	req, err := http.NewRequestWithContext(ctx, http.MethodGet, u.String(), nil)
	if err != nil {
		return nil, err
	}
	for k, vs := range hdr {
		for _, v := range vs {
			req.Header.Add(k, v)
		}
	}
	c.auth(req)
	resp, err := c.http.Do(req)
	if err != nil {
		return nil, &Error{Code: CodeUnavailable, Message: err.Error(), Retryable: true}
	}
	if resp.StatusCode >= 300 && resp.StatusCode != http.StatusNotModified {
		defer resp.Body.Close()
		data, _ := io.ReadAll(io.LimitReader(resp.Body, 1<<20))
		return nil, decodeError(resp.StatusCode, data)
	}
	return resp, nil
}

// escPath escapes each part of a slash-separated path.
func escPath(p string) string {
	parts := strings.Split(p, "/")
	for i, s := range parts {
		parts[i] = url.PathEscape(s)
	}
	return strings.Join(parts, "/")
}

// PageState reads a page's shared state.
func (c *Client) PageState(ctx context.Context, id string) (*api.PageState, error) {
	var out api.PageState
	return &out, c.do(ctx, http.MethodGet, "/v1/pages/"+esc(id)+"/state", nil, nil, &out)
}

// PutPageState writes a page's shared state, based on version ifVersion.
// When someone wrote first it returns the latest with a conflict error.
func (c *Client) PutPageState(ctx context.Context, id string, state json.RawMessage, ifVersion int) (*api.PageState, error) {
	b, err := json.Marshal(api.PageStateRequest{State: state, IfVersion: ifVersion})
	if err != nil {
		return nil, err
	}
	u := c.urlFor("/v1/pages/" + esc(id) + "/state")
	req, err := http.NewRequestWithContext(ctx, http.MethodPut, u.String(), bytes.NewReader(b))
	if err != nil {
		return nil, err
	}
	req.Header.Set("Content-Type", "application/json")
	c.auth(req)
	resp, err := c.http.Do(req)
	if err != nil {
		return nil, &Error{Code: CodeUnavailable, Message: err.Error(), Retryable: true}
	}
	defer resp.Body.Close()
	data, _ := io.ReadAll(io.LimitReader(resp.Body, 2<<20))
	if resp.StatusCode == http.StatusConflict {
		var cf api.PageStateConflict
		if json.Unmarshal(data, &cf) == nil {
			return &cf.Latest, decodeError(resp.StatusCode, data)
		}
	}
	if resp.StatusCode >= 300 {
		return nil, decodeError(resp.StatusCode, data)
	}
	var out api.PageState
	return &out, json.Unmarshal(data, &out)
}

// LiveInput says what `myco page serve` forwards: a new live page, or one
// of its own again (Page), and the port on this computer.
type LiveInput struct {
	Page    string
	Name    string
	Project string
	Port    int
}

// PublishLivePage makes (or takes up again) a live page: a server on this
// computer, forwarded while a tunnel is open (from v0.19.24).
func (c *Client) PublishLivePage(ctx context.Context, in LiveInput) (*api.Page, error) {
	q := url.Values{"port": {strconv.Itoa(in.Port)}}
	for k, v := range map[string]string{"name": in.Name, "project": in.Project, "page": in.Page} {
		if v != "" {
			q.Set(k, v)
		}
	}
	var out api.Page
	return &out, c.do(ctx, http.MethodPost, "/v1/pages/live", q, nil, &out)
}

// tunnelTransport is HTTP/1.1 only: a WebSocket and a forwarded upgrade
// need it.
var tunnelTransport = func() *http.Transport {
	t := newTransport(0, 0)
	t.HTTP2 = nil
	t.ForceAttemptHTTP2 = false
	t.TLSNextProto = map[string]func(string, *tls.Conn) http.RoundTripper{}
	p := new(http.Protocols)
	p.SetHTTP1(true)
	t.Protocols = p
	// Not offered in the TLS handshake either: a server (Caddy in front of
	// the hub) that is offered HTTP/2 answers in it.
	if t.TLSClientConfig != nil {
		c := t.TLSClientConfig.Clone()
		c.NextProtos = []string{"http/1.1"}
		t.TLSClientConfig = c
	} else {
		t.TLSClientConfig = &tls.Config{NextProtos: []string{"http/1.1"}}
	}
	return t
}()

// TunnelTransport is the transport for what goes through a live page's
// tunnel (the App forwarding a page to the hub): HTTP/1.1, so upgrades
// (a dev server's hot reload WebSocket) pass.
func TunnelTransport() http.RoundTripper { return tunnelTransport }

// DialPageTunnel opens the tunnel of a live page this agent forwards: a
// connection on which the hub opens a stream for each connection to the
// page's server. It lasts until ctx ends or the hub closes it.
func (c *Client) DialPageTunnel(ctx context.Context, id string) (net.Conn, error) {
	u := c.urlFor("/v1/pages/" + esc(id) + "/tunnel")
	hdr := http.Header{}
	if c.token != "" {
		hdr.Set("Authorization", "Bearer "+c.token)
	}
	ws, res, err := websocket.Dial(ctx, u.String(), &websocket.DialOptions{HTTPHeader: hdr, HTTPClient: &http.Client{Transport: tunnelTransport}})
	if err != nil {
		if res != nil && res.Body != nil {
			data, _ := io.ReadAll(io.LimitReader(res.Body, 1<<20))
			res.Body.Close()
			if res.StatusCode >= 400 {
				return nil, decodeError(res.StatusCode, data)
			}
		}
		return nil, &Error{Code: CodeUnavailable, Message: err.Error(), Retryable: true}
	}
	ws.SetReadLimit(64 << 20)
	return websocket.NetConn(ctx, ws, websocket.MessageBinary), nil
}
