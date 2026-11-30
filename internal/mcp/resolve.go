package mcp

import (
	"context"
	"sort"
	"strings"
	"time"

	"github.com/myco-ai/myco/internal/domain"
)

// Server is resolved only inside the runner; no JSON representation includes secrets.
type Server struct {
	Definition domain.MCPDefinition
	Headers    map[string]string `json:"-"`
	Env        map[string]string `json:"-"`
}

func (s Server) String() string   { return "MCP server " + s.Definition.Name }
func (s Server) GoString() string { return s.String() }

// Status is the only credential-related state reported to the Hub.
type Status struct {
	Name   string `json:"name"`
	Status string `json:"status"`
	Reason string `json:"reason,omitempty"`
}

func Effective(workspace []domain.MCPDefinition, project map[string]domain.MCPDefinition) []domain.MCPDefinition {
	all := map[string]domain.MCPDefinition{}
	for _, d := range workspace {
		all[d.Name] = d
	}
	for name, d := range project {
		if d.Transport == "" {
			base, ok := all[name]
			if ok {
				base.Enabled = d.Enabled
				all[name] = base
			}
		} else {
			d.Name = name
			all[name] = d
		}
	}
	out := make([]domain.MCPDefinition, 0, len(all))
	for _, d := range all {
		if d.IsEnabled() {
			out = append(out, d)
		}
	}
	sort.Slice(out, func(i, j int) bool { return out[i].Name < out[j].Name })
	return out
}
func (m *Manager) Resolve(ctx context.Context, hub string, defs []domain.MCPDefinition, own map[string]bool) ([]Server, []Status) {
	out := []Server{}
	states := []Status{}
	for _, d := range defs {
		if !d.IsEnabled() {
			continue
		}
		st := Status{Name: d.Name, Status: "ok"}
		if d.Validate(false) != nil {
			continue
		}
		if own[d.Name] {
			states = append(states, Status{Name: d.Name, Status: "ok", Reason: "agent_config_wins"})
			continue
		}
		s := Server{Definition: d, Headers: map[string]string{}, Env: map[string]string{}}
		if d.Auth == "oauth" && (d.ClientIDRequired || d.ClientSecretRequired) && d.ClientID == "" {
			states = append(states, Status{Name: d.Name, Status: "needs_key"})
			continue
		}
		if d.Auth != "none" {
			c, err := m.Store.Get(hub, d.Name)
			if err != nil || c.Binding != Binding(d) {
				st.Status = "needs_key"
				if d.Auth == "oauth" {
					st.Status = "needs_sign_in"
					if d.ClientSecretRequired {
						st.Status = "needs_key"
					}
				}
				states = append(states, st)
				continue
			}
			switch d.Auth {
			case "oauth":
				// Serialize refreshes so a rotating refresh token is never consumed twice.
				m.refreshMu.Lock()
				if latest, e := m.Store.Get(hub, d.Name); e == nil {
					c = latest
				} else {
					err = e
					c = Credential{}
				}
				if c.Binding != Binding(d) || c.AccessToken == "" {
					err = ErrMissing
				} else if !c.ExpiresAt.IsZero() && !c.ExpiresAt.After(m.now().Add(5*time.Minute)) {
					c, err = m.refresh(ctx, hub, d, c)
				}
				m.refreshMu.Unlock()
				if err != nil || c.AccessToken == "" || !c.ExpiresAt.IsZero() && !c.ExpiresAt.After(m.now()) {
					st.Status = "expired"
					if c.AccessToken == "" && err == ErrMissing {
						st.Status = "needs_sign_in"
						if d.ClientSecretRequired && c.ClientSecret == "" {
							st.Status = "needs_key"
						}
					}
					states = append(states, st)
					continue
				}
				s.Headers["Authorization"] = "Bearer " + c.AccessToken
			case "header":
				if c.Header == "" || strings.ContainsAny(c.Header, "\r\n\x00") {
					st.Status = "needs_key"
				} else {
					s.Headers[d.Header] = c.Header
				}
			case "env":
				for _, k := range d.Env {
					v, ok := c.Env[k]
					if !ok || strings.ContainsRune(v, 0) {
						st.Status = "needs_key"
						break
					}
					s.Env[k] = v
				}
			}
		}
		states = append(states, st)
		if st.Status == "ok" {
			out = append(out, s)
		}
	}
	return out, states
}
func SecretValues(servers []Server) []string {
	out := []string{}
	for _, s := range servers {
		for _, v := range s.Headers {
			out = append(out, v)
			if t, ok := strings.CutPrefix(v, "Bearer "); ok {
				out = append(out, t)
			}
		}
		for _, v := range s.Env {
			out = append(out, v)
		}
	}
	return out
}
func Redact(text string, values []string) string {
	for _, v := range values {
		if v != "" {
			text = strings.ReplaceAll(text, v, "[redacted]")
		}
	}
	return text
}
