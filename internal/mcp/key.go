package mcp

import (
	"github.com/myco-ai/myco/internal/domain"
	"strings"
)

// SetKey is for local CLI/console handlers only. Never expose its values through
// a Hub route, an application iframe, a message or a process argument.
func (m *Manager) SetKey(hub string, d domain.MCPDefinition, header string, env map[string]string) error {
	if d.Validate(false) != nil || d.Auth != "header" && d.Auth != "env" {
		return ErrStore
	}
	if d.Auth == "header" && (header == "" || len(header) > 32768 || strings.ContainsAny(header, "\r\n\x00") || len(env) > 0) {
		return ErrStore
	}
	if d.Auth == "env" {
		if header != "" || len(env) != len(d.Env) {
			return ErrStore
		}
		total := 0
		for _, k := range d.Env {
			v, ok := env[k]
			total += len(v)
			if !ok || strings.ContainsRune(v, 0) || total > 32768 {
				return ErrStore
			}
		}
	}
	m.refreshMu.Lock()
	defer m.refreshMu.Unlock()
	if m.Store.Set(hub, d.Name, Credential{Binding: Binding(d), Header: header, Env: env}) != nil {
		return ErrStore
	}
	m.changed(hub, Status{Name: d.Name, Status: "ok"})
	return nil
}

// SetOAuthClient is a local-only entry point for a pre-registered client's secret.
// The public client ID must be saved in the definition first. Saving the secret
// starts a new sign-in; none of these credentials is injected into an agent.
func (m *Manager) SetOAuthClient(hub string, d domain.MCPDefinition, secret string) error {
	if d.Validate(false) != nil || d.Auth != "oauth" || d.ClientID == "" || secret == "" || len(secret) > 32768 || strings.ContainsAny(secret, "\r\n\x00") {
		return ErrStore
	}
	m.refreshMu.Lock()
	defer m.refreshMu.Unlock()
	c := Credential{Binding: Binding(d), ClientID: d.ClientID, ClientSecret: secret}
	if m.Store.Set(hub, d.Name, c) != nil {
		return ErrStore
	}
	m.mu.Lock()
	for id, p := range m.flows {
		if p.hub == hub && p.definition.Name == d.Name {
			delete(m.flows, id)
			p.stop()
		}
	}
	m.mu.Unlock()
	m.changed(hub, Status{Name: d.Name, Status: "needs_sign_in"})
	return nil
}
