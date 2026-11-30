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
