// Package connectcf implements the Connect control-plane port. Only this server
// adapter has the account token. No endpoint, origin URL, zone, or resource ID
// comes from a public request.
package connectcf

import (
	"bytes"
	"context"
	"encoding/json"
	"fmt"
	"io"
	"net/http"
	"net/url"
	"strconv"
	"strings"
	"time"

	"github.com/myco-ai/myco/internal/domain"
)

type Provider struct {
	account, zone, token, base string
	client                     *http.Client
}

func New(account, zone, token string) (*Provider, error) {
	validID := func(s string) bool {
		if len(s) != 32 {
			return false
		}
		for _, c := range s {
			if !(c >= '0' && c <= '9' || c >= 'a' && c <= 'f') {
				return false
			}
		}
		return true
	}
	if !validID(account) || !validID(zone) || strings.TrimSpace(token) == "" {
		return nil, fmt.Errorf("Connect requires Cloudflare account ID, zone ID, and a private API token")
	}
	return &Provider{account: account, zone: zone, token: strings.TrimSpace(token), base: "https://api.cloudflare.com/client/v4", client: &http.Client{Timeout: 12 * time.Second, CheckRedirect: func(*http.Request, []*http.Request) error { return http.ErrUseLastResponse }}}, nil
}

// NewWithClient supports an explicitly supplied transport (for offline API
// contract tests); the production endpoint and redirect policy stay fixed.
func NewWithClient(account, zone, token string, c *http.Client) (*Provider, error) {
	p, err := New(account, zone, token)
	if err != nil {
		return nil, err
	}
	if c != nil {
		copy := *c
		if copy.Timeout == 0 {
			copy.Timeout = 12 * time.Second
		}
		copy.CheckRedirect = func(*http.Request, []*http.Request) error { return http.ErrUseLastResponse }
		p.client = &copy
	}
	return p, nil
}

func (p *Provider) accountPath(s string) string { return "/accounts/" + p.account + "/cfd_tunnel" + s }
func (p *Provider) zonePath(s string) string    { return "/zones/" + p.zone + s }

// Error bodies and transport errors are intentionally not returned: providers
// may echo a credential, request body, or an origin address in those strings.
type pageInfo struct {
	TotalCount int `json:"total_count"`
}

func (p *Provider) call(ctx context.Context, method, path string, in, out any, missingOK bool) error {
	return p.callPage(ctx, method, path, in, out, missingOK, nil)
}
func (p *Provider) callPage(ctx context.Context, method, path string, in, out any, missingOK bool, page *pageInfo) error {
	var b []byte
	var err error
	if in != nil {
		b, err = json.Marshal(in)
		if err != nil {
			return domain.Errf(domain.CodeInternal, "invalid Connect provider request")
		}
	}
	req, err := http.NewRequestWithContext(ctx, method, p.base+path, bytes.NewReader(b))
	if err != nil {
		return domain.Errf(domain.CodeInternal, "invalid Connect provider endpoint")
	}
	req.Header.Set("Authorization", "Bearer "+p.token)
	req.Header.Set("Content-Type", "application/json")
	resp, err := p.client.Do(req)
	if err != nil {
		return domain.Errf(domain.CodeInternal, "Cloudflare Connect request unavailable").WithSuggestion("retry; the service operator can check Cloudflare connectivity")
	}
	defer resp.Body.Close()
	if missingOK && resp.StatusCode == 404 {
		return nil
	}
	if resp.StatusCode < 200 || resp.StatusCode >= 300 {
		return domain.Errf(domain.CodeInternal, "Cloudflare Connect request rejected (HTTP %d)", resp.StatusCode).WithSuggestion("the service operator must check Cloudflare permissions and capacity")
	}
	var env struct {
		Success bool            `json:"success"`
		Result  json.RawMessage `json:"result"`
		Info    pageInfo        `json:"result_info"`
	}
	err = json.NewDecoder(io.LimitReader(resp.Body, 2<<20)).Decode(&env)
	if err != nil || !env.Success {
		return domain.Errf(domain.CodeInternal, "Cloudflare Connect response was not successful")
	}
	if out != nil && json.Unmarshal(env.Result, out) != nil {
		return domain.Errf(domain.CodeInternal, "Cloudflare Connect response was invalid")
	}
	if page != nil {
		*page = env.Info
	}
	return nil
}
func (p *Provider) Capacity(ctx context.Context) (domain.ConnectCapacity, error) {
	var cap domain.ConnectCapacity
	// Count bounded pages; never assume an oversized per_page is honored.
	for page := 1; page <= 10; page++ {
		var rows []struct {
			ID string `json:"id"`
		}
		var info pageInfo
		path := p.accountPath("?is_deleted=false&per_page=100&page=" + strconv.Itoa(page))
		if err := p.callPage(ctx, "GET", path, nil, &rows, false, &info); err != nil {
			return cap, err
		}
		cap.Tunnels += len(rows)
		if info.TotalCount > 0 {
			cap.Tunnels = info.TotalCount
			break
		}
		if len(rows) < 100 {
			break
		}
	}
	var q struct {
		Quota *int `json:"record_quota"`
		Used  int  `json:"record_usage"`
	}
	if err := p.call(ctx, "GET", p.zonePath("/dns_records/usage"), nil, &q, false); err != nil {
		return cap, err
	}
	if q.Quota == nil {
		if err := p.call(ctx, "GET", "/accounts/"+p.account+"/dns_records/usage", nil, &q, false); err != nil {
			return cap, err
		}
	}
	if q.Quota == nil || *q.Quota <= 0 {
		return cap, domain.Errf(domain.CodeInternal, "Cloudflare DNS record quota is unknown")
	}
	cap.DNSUsed = q.Used
	cap.DNSQuota = *q.Quota
	return cap, nil
}
func (p *Provider) NameExists(ctx context.Context, hostname string) (bool, error) {
	var rows []struct {
		ID string `json:"id"`
	}
	err := p.call(ctx, "GET", p.zonePath("/dns_records?name="+url.QueryEscape(hostname)+"&per_page=1"), nil, &rows, false)
	return len(rows) > 0, err
}
func (p *Provider) FindTunnel(ctx context.Context, name string) (string, error) {
	var rows []struct {
		ID   string `json:"id"`
		Name string `json:"name"`
	}
	err := p.call(ctx, "GET", p.accountPath("?is_deleted=false&name="+url.QueryEscape(name)), nil, &rows, false)
	if err != nil {
		return "", err
	}
	for _, r := range rows {
		if r.Name == name {
			return r.ID, nil
		}
	}
	return "", nil
}
func (p *Provider) CreateTunnel(ctx context.Context, name string) (string, error) {
	id, err := p.FindTunnel(ctx, name)
	if err != nil || id != "" {
		return id, err
	}
	var r struct {
		ID string `json:"id"`
	}
	err = p.call(ctx, "POST", p.accountPath(""), map[string]any{"name": name, "config_src": "cloudflare"}, &r, false)
	if err == nil && r.ID == "" {
		err = domain.Errf(domain.CodeInternal, "Cloudflare returned no Connect tunnel ID")
	}
	return r.ID, err
}
func (p *Provider) Configure(ctx context.Context, id, hostname string, port int) error {
	if port < 1 || port > 65535 {
		return domain.Errf(domain.CodeInvalidArgument, "invalid Hub port")
	}
	return p.call(ctx, "PUT", p.accountPath("/"+url.PathEscape(id)+"/configurations"), map[string]any{"config": map[string]any{"ingress": []any{map[string]any{"hostname": hostname, "service": "http://127.0.0.1:" + strconv.Itoa(port)}, map[string]any{"service": "http_status:404"}}}}, nil, false)
}
func (p *Provider) FindDNS(ctx context.Context, hostname, tunnel string) (string, error) {
	var rows []struct {
		ID, Type, Name, Content string
		Proxied                 bool
	}
	if err := p.call(ctx, "GET", p.zonePath("/dns_records?name="+url.QueryEscape(hostname)), nil, &rows, false); err != nil {
		return "", err
	}
	for _, r := range rows {
		if r.Name == hostname {
			if r.Type == "CNAME" && r.Content == tunnel+".cfargotunnel.com" && r.Proxied {
				return r.ID, nil
			}
			return "", domain.Errf(domain.CodeConflict, "Connect hostname has an unrelated DNS record")
		}
	}
	return "", nil
}
func (p *Provider) CreateDNS(ctx context.Context, hostname, tunnel string) (string, error) {
	id, err := p.FindDNS(ctx, hostname, tunnel)
	if err != nil || id != "" {
		return id, err
	}
	var r struct {
		ID string `json:"id"`
	}
	err = p.call(ctx, "POST", p.zonePath("/dns_records"), map[string]any{"type": "CNAME", "name": hostname, "content": tunnel + ".cfargotunnel.com", "proxied": true, "ttl": 1}, &r, false)
	if err == nil && r.ID == "" {
		err = domain.Errf(domain.CodeInternal, "Cloudflare returned no Connect DNS ID")
	}
	return r.ID, err
}
func (p *Provider) DeleteDNS(ctx context.Context, id string) error {
	return p.call(ctx, "DELETE", p.zonePath("/dns_records/"+url.PathEscape(id)), nil, nil, true)
}
func (p *Provider) DeleteTunnel(ctx context.Context, id string) error {
	path := p.accountPath("/" + url.PathEscape(id))
	if err := p.call(ctx, "DELETE", path+"/connections", nil, nil, true); err != nil {
		return err
	}
	return p.call(ctx, "DELETE", path, nil, nil, true)
}
func (p *Provider) Token(ctx context.Context, id string) (string, error) {
	var token string
	err := p.call(ctx, "GET", p.accountPath("/"+url.PathEscape(id)+"/token"), nil, &token, false)
	if err == nil && token == "" {
		err = domain.Errf(domain.CodeInternal, "Cloudflare returned no Connect run token")
	}
	return token, err
}

var _ domain.ConnectProvider = (*Provider)(nil)
