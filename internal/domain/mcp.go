package domain

import (
	"context"
	"net/url"
	"regexp"
	"strconv"
	"strings"
)

// MCPDefinition contains references to local credentials, never credential values.
// Transport empty is a project-only switch; Enabled nil means enabled.
type MCPDefinition struct {
	Name                 string   `json:"name,omitempty"`
	Title                string   `json:"title,omitempty"`
	Transport            string   `json:"transport,omitempty"`
	URL                  string   `json:"url,omitempty"`
	Command              string   `json:"command,omitempty"`
	Args                 []string `json:"args,omitempty"`
	Auth                 string   `json:"auth,omitempty"`
	Header               string   `json:"header,omitempty"`
	Env                  []string `json:"env,omitempty"`
	Enabled              *bool    `json:"enabled,omitempty"`
	Preset               string   `json:"preset,omitempty"`
	ClientID             string   `json:"client_id,omitempty"`
	ClientIDRequired     bool     `json:"client_id_required,omitempty"`
	ClientSecretRequired bool     `json:"client_secret_required,omitempty"`
	OAuthScopes          []string `json:"oauth_scopes,omitempty"`
	OAuthRedirectURI     string   `json:"oauth_redirect_uri,omitempty"`
}

func (d MCPDefinition) IsEnabled() bool { return d.Enabled == nil || *d.Enabled }

var mcpName = regexp.MustCompile(`^[a-z][a-z0-9_-]{0,47}$`)
var mcpEnv = regexp.MustCompile(`^[A-Za-z_][A-Za-z0-9_]{0,127}$`)
var mcpHeader = regexp.MustCompile("^[!#$%&'*+.^_`|~0-9A-Za-z-]+$")
var mcpScope = regexp.MustCompile(`^[\x21\x23-\x5B\x5D-\x7E]{1,128}$`)

// ValidMCPOAuthRedirect permits only an explicitly registered local callback.
func ValidMCPOAuthRedirect(raw string) bool {
	u, e := url.Parse(raw)
	if e != nil || u.Scheme != "http" || u.User != nil || u.RawQuery != "" || u.Fragment != "" || u.Path == "" || u.RawPath != "" || (u.Hostname() != "localhost" && u.Hostname() != "127.0.0.1" && u.Hostname() != "::1") {
		return false
	}
	p, e := strconv.Atoi(u.Port())
	return e == nil && p > 0 && p <= 65535
}

func ValidMCPName(s string) bool { return mcpName.MatchString(s) && s != "myco" }
func (d MCPDefinition) Validate(toggle bool) error {
	bad := func() error {
		return Errf(CodeInvalidArgument, "invalid MCP definition (use a valid name, transport and credential references only)")
	}
	if !ValidMCPName(d.Name) || len(d.Title) > 128 || len(d.Preset) > 48 {
		return bad()
	}
	if d.Transport == "" && toggle {
		x := d
		x.Name = ""
		x.Enabled = nil
		if x.Title != "" || x.URL != "" || x.Command != "" || len(x.Args) > 0 || x.Auth != "" || x.Header != "" || len(x.Env) > 0 || x.Preset != "" || x.ClientID != "" || x.ClientIDRequired || x.ClientSecretRequired || len(x.OAuthScopes) > 0 || x.OAuthRedirectURI != "" || d.Enabled == nil {
			return bad()
		}
		return nil
	}
	if d.Auth != "none" && d.Auth != "oauth" && d.Auth != "header" && d.Auth != "env" {
		return bad()
	}
	if d.Auth != "oauth" && (d.ClientID != "" || d.ClientIDRequired || d.ClientSecretRequired || len(d.OAuthScopes) > 0 || d.OAuthRedirectURI != "") {
		return bad()
	}
	if len(d.ClientID) > 512 || strings.ContainsAny(d.ClientID, "\r\n\x00") || len(d.OAuthScopes) > 64 || d.OAuthRedirectURI != "" && !ValidMCPOAuthRedirect(d.OAuthRedirectURI) {
		return bad()
	}
	for _, s := range d.OAuthScopes {
		if !mcpScope.MatchString(s) {
			return bad()
		}
	}
	switch d.Transport {
	case "http":
		u, e := url.Parse(d.URL)
		if e != nil || len(d.URL) > 2048 || u.Host == "" || u.User != nil || u.RawQuery != "" || u.Fragment != "" || (u.Scheme != "https" && !(u.Scheme == "http" && (u.Hostname() == "localhost" || u.Hostname() == "127.0.0.1" || u.Hostname() == "::1"))) || d.Command != "" || len(d.Args) > 0 || len(d.Env) > 0 || d.Auth == "env" {
			return bad()
		}
		if d.Auth == "header" {
			if !mcpHeader.MatchString(d.Header) || strings.EqualFold(d.Header, "Host") || strings.EqualFold(d.Header, "Cookie") {
				return bad()
			}
		} else if d.Header != "" {
			return bad()
		}
	case "stdio":
		if d.Command == "" || len(d.Command) > 1024 || strings.ContainsAny(d.Command, "\r\n\x00") || len(d.Args) > 64 || d.URL != "" || d.Header != "" || (d.Auth != "none" && d.Auth != "env") {
			return bad()
		}
		for _, a := range d.Args {
			if len(a) > 4096 || strings.ContainsRune(a, 0) {
				return bad()
			}
		}
		if len(d.Env) > 32 || (d.Auth == "env" && len(d.Env) == 0) {
			return bad()
		}
		for _, k := range d.Env {
			if !mcpEnv.MatchString(k) {
				return bad()
			}
		}
	default:
		return bad()
	}
	return nil
}

type MCPRepository interface {
	Get(context.Context, string) (map[string]MCPDefinition, error)
	Put(context.Context, string, map[string]MCPDefinition) error
	Report(context.Context, string, []MCPConnectionStatus) error
	Status(context.Context, string) ([]MCPConnectionStatus, error)
}

// MCPConnectionStatus is an allowlisted machine observation, never an error body.
type MCPConnectionStatus struct {
	Name   string `json:"name"`
	Status string `json:"status"`
	Reason string `json:"reason,omitempty"`
}
