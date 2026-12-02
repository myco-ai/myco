package agenttools

import (
	"encoding/json"
	"os"
	"path/filepath"
)

// ACP inventory is read-only. Only names and transport metadata survive parsing;
// credentials, arguments and header values never enter the inventory.
func scanACPMCP(cli string, o Options, out *Inventory) {
	getenv := func(k string) string {
		if v, ok := o.Env[k]; ok {
			return v
		}
		return os.Getenv(k)
	}
	var rel, projectRel string
	switch cli {
	case "gemini":
		rel = filepath.Join(".gemini", "settings.json")
	case "qwen":
		rel = filepath.Join(".qwen", "settings.json")
	case "cursor":
		rel = filepath.Join(".cursor", "mcp.json")
	case "kiro":
		rel = filepath.Join(".kiro", "settings", "mcp.json")
	case "antigravity":
		rel = filepath.Join(".gemini", "config", "mcp_config.json")
		projectRel = filepath.Join(".agents", "mcp_config.json")
	}
	if rel != "" {
		for _, scope := range []string{"user", "project"} {
			base, location := o.Home, rel
			if scope == "project" {
				base = o.Project
				if projectRel != "" {
					location = projectRel
				}
			}
			if base == "" {
				continue
			}
			var cfg struct {
				Servers map[string]mcpConfig `json:"mcpServers"`
			}
			if readJSON(filepath.Join(base, location), &cfg, out) {
				appendMCPMap(out, cfg.Servers, scope)
			}
		}
	}
	if cli == "opencode" {
		base := getenv("XDG_CONFIG_HOME")
		if base == "" {
			base = filepath.Join(o.Home, ".config")
		}
		paths := []struct{ path, scope string }{{filepath.Join(base, "opencode", "opencode.json"), "user"}, {filepath.Join(base, "opencode", "opencode.jsonc"), "user"}}
		if o.Project != "" {
			paths = append(paths, struct{ path, scope string }{filepath.Join(o.Project, "opencode.json"), "project"}, struct{ path, scope string }{filepath.Join(o.Project, "opencode.jsonc"), "project"})
		}
		if p := getenv("OPENCODE_CONFIG"); p != "" {
			paths = append(paths, struct{ path, scope string }{p, "user"})
		}
		for _, p := range paths {
			scanOpenCodeMCP(p.path, p.scope, out)
		}
		if raw := getenv("OPENCODE_CONFIG_CONTENT"); raw != "" {
			appendOpenCodeMCP([]byte(raw), "user", out)
		}
	}
}
func scanOpenCodeMCP(path, scope string, out *Inventory) {
	raw, e := os.ReadFile(path)
	if e == nil && len(raw) <= 4<<20 {
		appendOpenCodeMCP(raw, scope, out)
	}
}
func appendOpenCodeMCP(raw []byte, scope string, out *Inventory) {
	var cfg struct {
		MCP map[string]struct {
			Type, URL string
			Command   []string
			Enabled   *bool
		} `json:"mcp"`
	}
	// OpenCode JSONC is common; remove comments outside strings and trailing commas.
	if json.Unmarshal(stripJSONC(raw), &cfg) != nil {
		out.Warnings = append(out.Warnings, "OpenCode MCP configuration cannot be read")
		return
	}
	for name, c := range cfg.MCP {
		m := mcpConfig{URL: c.URL, Enabled: c.Enabled}
		if len(c.Command) > 0 {
			m.Command = c.Command[0]
		}
		appendMCP(out, name, scope, m)
	}
}
func stripJSONC(b []byte) []byte {
	out := make([]byte, 0, len(b))
	quoted, escape := false, false
	for i := 0; i < len(b); i++ {
		c := b[i]
		if quoted {
			out = append(out, c)
			if escape {
				escape = false
			} else if c == '\\' {
				escape = true
			} else if c == '"' {
				quoted = false
			}
			continue
		}
		if c == '"' {
			quoted = true
			out = append(out, c)
			continue
		}
		if c == '/' && i+1 < len(b) {
			if b[i+1] == '/' {
				for i < len(b) && b[i] != '\n' {
					i++
				}
				out = append(out, '\n')
				continue
			}
			if b[i+1] == '*' {
				i += 2
				for i+1 < len(b) && (b[i] != '*' || b[i+1] != '/') {
					i++
				}
				i++
				out = append(out, ' ')
				continue
			}
		}
		out = append(out, c)
	}
	b = out
	out = make([]byte, 0, len(b))
	quoted, escape = false, false
	for i, c := range b {
		if quoted {
			out = append(out, c)
			if escape {
				escape = false
			} else if c == '\\' {
				escape = true
			} else if c == '"' {
				quoted = false
			}
			continue
		}
		if c == '"' {
			quoted = true
		}
		if c == ',' {
			j := i + 1
			for j < len(b) && (b[j] == ' ' || b[j] == '\n' || b[j] == '\r' || b[j] == '\t') {
				j++
			}
			if j < len(b) && (b[j] == '}' || b[j] == ']') {
				continue
			}
		}
		out = append(out, c)
	}
	return out
}
