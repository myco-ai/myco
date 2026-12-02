package mcp

import (
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"errors"
	"os"
	"sort"
	"strconv"
	"strings"
)

// ClaudeFile creates a private per-turn overlay; never use strict-mcp-config.
func ClaudeFile(servers []Server) (string, func(), error) {
	configs := map[string]any{}
	for _, s := range servers {
		d := s.Definition
		if d.Transport == "http" {
			configs[d.Name] = map[string]any{"type": "http", "url": d.URL, "headers": s.Headers}
		} else {
			configs[d.Name] = map[string]any{"type": "stdio", "command": d.Command, "args": append([]string{}, d.Args...), "env": s.Env}
		}
	}
	b, e := json.Marshal(map[string]any{"mcpServers": configs})
	if e != nil {
		return "", nil, errors.New("cannot prepare MCP overlay")
	}
	f, e := os.CreateTemp("", "myco-mcp-*.json")
	if e != nil {
		return "", nil, errors.New("cannot prepare MCP overlay")
	}
	clean := func() { _ = os.Remove(f.Name()) }
	if _, e = f.Write(b); e != nil {
		f.Close()
		clean()
		return "", nil, errors.New("cannot prepare MCP overlay")
	}
	if f.Close() != nil {
		clean()
		return "", nil, errors.New("cannot prepare MCP overlay")
	}
	return f.Name(), clean, nil
}
func envPrefix(name string) string {
	sum := sha256.Sum256([]byte(name))
	return "MYCO_MCP_" + strings.ToUpper(strings.ReplaceAll(name, "-", "_")) + "_" + strings.ToUpper(hex.EncodeToString(sum[:4]))
}

// CodexArgs uses only environment REFERENCES in argv, including custom headers.
func CodexArgs(servers []Server) (args, env []string, err error) {
	vars := map[string]string{}
	// A CLI process has one environment for all stdio servers. Reject conflicts
	// (including Windows case folding) rather than giving a service another key.
	folded := map[string]string{}
	put := func(k, v string) bool {
		fold := strings.ToUpper(k)
		if old, ok := folded[fold]; ok && old != v {
			return false
		}
		folded[fold] = v
		vars[k] = v
		return true
	}
	conflict := func() ([]string, []string, error) {
		return nil, nil, errors.New("MCP environment names conflict; use separate names for these services")
	}
	add := func(k, v string) { args = append(args, "-c", k+"="+v) }
	for _, s := range servers {
		d := s.Definition
		p := "mcp_servers." + d.Name + "."
		if d.Transport == "http" {
			add(p+"url", strconv.Quote(d.URL))
			headers := []string{}
			for _, k := range sortedKeys(s.Headers) {
				v := s.Headers[k]
				if strings.EqualFold(k, "Authorization") && strings.HasPrefix(v, "Bearer ") {
					key := envPrefix(d.Name) + "_TOKEN"
					if !put(key, strings.TrimPrefix(v, "Bearer ")) {
						return conflict()
					}
					add(p+"bearer_token_env_var", strconv.Quote(key))
				} else {
					key := envPrefix(d.Name) + "_HEADER_" + strconv.Itoa(len(vars))
					if !put(key, v) {
						return conflict()
					}
					headers = append(headers, strconv.Quote(k)+"="+strconv.Quote(key))
				}
			}
			if len(headers) > 0 {
				// Codex splits override keys on dots; quote header names in a TOML
				// value instead, so punctuation is preserved without literal quotes.
				add(p+"env_http_headers", "{"+strings.Join(headers, ",")+"}")
			}
		} else {
			add(p+"command", strconv.Quote(d.Command))
			b, _ := json.Marshal(append([]string{}, d.Args...))
			add(p+"args", string(b))
			names := sortedKeys(s.Env)
			for _, k := range names {
				if !put(k, s.Env[k]) {
					return conflict()
				}
			}
			b, _ = json.Marshal(names)
			add(p+"env_vars", string(b))
		}
	}
	for _, k := range sortedKeys(vars) {
		env = append(env, k+"="+vars[k])
	}
	return args, env, nil
}
func sortedKeys[V any](v map[string]V) []string {
	keys := make([]string, 0, len(v))
	for k := range v {
		keys = append(keys, k)
	}
	sort.Strings(keys)
	return keys
}

// ACPServers keeps HTTP credentials in the protocol pipe, gated on HTTP capability.
func ACPServers(servers []Server, httpCap bool) []any {
	out := []any{}
	for _, s := range servers {
		d := s.Definition
		if d.Transport == "http" {
			if !httpCap {
				continue
			}
			headers := []map[string]string{}
			for _, k := range sortedKeys(s.Headers) {
				headers = append(headers, map[string]string{"name": k, "value": s.Headers[k]})
			}
			out = append(out, map[string]any{"type": "http", "name": d.Name, "url": d.URL, "headers": headers})
		} else {
			env := []map[string]string{}
			for _, k := range sortedKeys(s.Env) {
				env = append(env, map[string]string{"name": k, "value": s.Env[k]})
			}
			out = append(out, map[string]any{"name": d.Name, "command": d.Command, "args": append([]string{}, d.Args...), "env": env})
		}
	}
	return out
}
