package cli

import (
	"bytes"
	"encoding/json"
	"fmt"
	"io"
	"os"
	"slices"
	"strings"

	"github.com/myco-ai/myco/internal/api"
	. "github.com/myco-ai/myco/internal/cli/cmdkit"
	"github.com/myco-ai/myco/internal/client"
	"github.com/myco-ai/myco/internal/config"
)

func mcpCommands() *Command {
	root := &Command{Name: "mcp", Summary: "Workspace MCP tools: definitions on the Hub, credentials on each computer"}
	for _, action := range []string{"list", "add", "remove", "enable", "disable", "login", "logout", "test"} {
		op := action
		cmd := &Command{Name: op, Summary: map[string]string{"list": "List definitions (and optional target computer status)", "add": "Add a secret-free server definition from JSON", "remove": "Remove a definition or project override", "enable": "Enable an MCP tool in this scope", "disable": "Disable an MCP tool in this scope", "login": "Sign in through the target runner, or save a local key/OAuth client secret", "logout": "Remove this computer's MCP credentials and attempt revocation", "test": "Initialize and list tools without invoking any tool"}[op], Mutating: op != "list", Args: "[name]"}
		cmd.Flags = []Flag{{Name: "name", Kind: String, Help: "Server name (or use the positional name)"}, {Name: "project", Kind: String, Help: "Project overrides (default: workspace)"}, {Name: "machine", Kind: String, Help: "Target computer id or name (login/logout/test default to this computer)"}, {Name: "admin-token-file", Kind: String, Help: "File containing an admin/member token"}}
		if op == "add" || op == "login" {
			cmd.Flags = append(cmd.Flags, Flag{Name: "file", Kind: String, Help: "JSON file, '-' for stdin; add: public definition including OAuth client ID, login: LOCAL header/env values or OAuth client_secret (save only, then login without --file)"})
		}
		if op == "login" {
			cmd.Flags = append(cmd.Flags, Flag{Name: "flow-id", Kind: String, Help: "One-use flow id returned by login"}, Flag{Name: "redirect-file", Kind: String, Help: "File containing the full browser redirect URL, '-' for stdin (never pass codes in argv)"})
		}
		if op == "list" {
			cmd.Flags = append(cmd.Flags, Flag{Name: "dry-run", Kind: Bool, Help: "Read definitions without side effects"})
		}
		cmd.Run = handler(func(e *env) error { return e.runMCP(op) })
		root.Add(cmd)
	}
	return root
}
func mcpInput(e *env, path string) ([]byte, error) {
	var r io.Reader = e.in.Stdin
	var f *os.File
	var err error
	if path != "-" {
		f, err = os.Open(path)
		if err != nil {
			return nil, errorf("invalid_argument", ExitUsage, "check the local file", "cannot read MCP input file")
		}
		defer f.Close()
		r = f
	}
	b, err := io.ReadAll(io.LimitReader(r, 65537))
	if err != nil || len(b) > 65536 {
		return nil, errorf("invalid_argument", ExitUsage, "use a JSON file under 64 KiB", "invalid MCP input")
	}
	return b, nil
}
func (e *env) mcpMachine(c *client.Client) (string, error) {
	ref := e.in.String("machine")
	if ref == "" {
		if m, err := config.LoadMachine(e.defaultPath); err == nil && m != nil {
			for _, membership := range m.Hubs() {
				if strings.TrimRight(membership.Hub, "/") == strings.TrimRight(e.cfg.Hub, "/") {
					ref = membership.Machine
					break
				}
			}
		}
	}
	list, err := c.Machines(e.in.Ctx)
	if err != nil {
		return "", err
	}
	list = slices.DeleteFunc(list, func(m api.Machine) bool { return m.Legacy })
	if ref == "" && len(list) == 1 {
		return list[0].ID, nil
	}
	for _, m := range list {
		if m.ID == ref || m.Name == ref {
			return m.ID, nil
		}
	}
	return "", errorf("not_found", ExitNotFound, "choose --machine from myco machine list", "MCP target computer not found")
}
func (e *env) runMCP(op string) error {
	name := e.in.String("name")
	if len(e.in.Args) > 1 || name != "" && len(e.in.Args) > 0 {
		return errorf("invalid_argument", ExitUsage, "use one server name", "give a single MCP server name")
	}
	if len(e.in.Args) == 1 {
		name = e.in.Args[0]
	}
	if name == "" && op != "list" && op != "add" {
		return errorf("invalid_argument", ExitUsage, "give a server name", "MCP server name is required")
	}
	if op == "list" && name != "" {
		return errorf("invalid_argument", ExitUsage, "use myco mcp list without a server name", "list does not take a server name")
	}
	if op == "login" && (e.in.String("file") != "" && (e.in.String("redirect-file") != "" || e.in.String("flow-id") != "") || e.in.String("flow-id") != "" && e.in.String("redirect-file") == "") {
		return errorf("invalid_argument", ExitUsage, "use either --file for a local key or --flow-id with --redirect-file for OAuth", "conflicting MCP login inputs")
	}
	project := e.in.String("project")
	dry := e.in.Bool("dry-run")
	var c *client.Client
	var err error
	if e.in.String("admin-token-file") != "" || project == "" && (op == "add" || op == "remove" || op == "enable" || op == "disable") {
		c, err = e.adminClient()
	} else {
		c, err = e.projectClient()
	}
	if err != nil {
		return err
	}
	print := func(v any) error {
		return e.p.Print(v, func(w io.Writer) { b, _ := json.MarshalIndent(v, "", "  "); fmt.Fprintln(w, string(b)) })
	}
	if op == "list" {
		var v any
		if project != "" {
			v, err = c.ProjectMCP(e.in.Ctx, project)
		} else {
			v, err = c.MCPServers(e.in.Ctx)
		}
		if err != nil {
			return err
		}
		if e.in.String("machine") != "" {
			admin, e2 := e.adminClient()
			if e2 != nil {
				return e2
			}
			id, e2 := e.mcpMachine(admin)
			if e2 != nil {
				return e2
			}
			st, e2 := admin.MachineMCP(e.in.Ctx, id)
			if e2 != nil {
				return e2
			}
			v = map[string]any{"definitions": v, "machine": st}
		}
		return print(v)
	}
	if op == "add" || op == "remove" || op == "enable" || op == "disable" {
		var def api.MCPDefinition
		if op == "add" {
			if e.in.String("file") == "" {
				return errorf("invalid_argument", ExitUsage, "pass --file definition.json (no secrets)", "a definition file is required")
			}
			raw, e2 := mcpInput(e, e.in.String("file"))
			if e2 != nil {
				return e2
			}
			dec := json.NewDecoder(bytes.NewReader(raw))
			dec.DisallowUnknownFields()
			if dec.Decode(&def) != nil {
				return errorf("invalid_argument", ExitUsage, "use a secret-free MCP definition", "invalid MCP definition JSON")
			}
			if name != "" {
				def.Name = name
			}
			name = def.Name
		} else if op != "remove" {
			def, err = mcpDefinition(e.in.Ctx, c, project, name)
			if err != nil {
				return err
			}
			on := op == "enable"
			def.Enabled = &on
		}
		if project != "" {
			over, e2 := c.ProjectMCP(e.in.Ctx, project)
			if e2 != nil {
				return e2
			}
			if op == "remove" {
				delete(over, name)
			} else if op == "add" {
				over[name] = def
			} else {
				on := op == "enable"
				x := over[name]
				x.Enabled = &on
				over[name] = x
			}
			err = c.PutProjectMCP(e.in.Ctx, project, over, dry)
		} else if op == "remove" {
			err = c.RemoveMCPServer(e.in.Ctx, name, dry)
		} else {
			_, err = c.PutMCPServer(e.in.Ctx, def, dry)
		}
		if err != nil {
			return err
		}
		if dry {
			return e.dryRun(map[string]any{"action": "mcp_" + op, "name": name, "project": project})
		}
		return print(map[string]any{"name": name, "project": project, "action": op, "ok": true})
	}
	if dry {
		return e.dryRun(map[string]any{"action": "mcp_" + op, "name": name, "project": project, "machine": e.in.String("machine")})
	}
	if op == "login" && e.in.String("file") != "" {
		if e.in.String("machine") != "" {
			return errorf("invalid_argument", ExitUsage, "run this command locally on the target computer", "key files cannot be sent through the Hub")
		}
		d, e2 := mcpDefinition(e.in.Ctx, c, project, name)
		if e2 != nil {
			return e2
		}
		raw, e2 := mcpInput(e, e.in.String("file"))
		if e2 != nil {
			return e2
		}
		if e2 = saveMCPKey(localMCPManager(), e.cfg.Hub, d, raw); e2 != nil {
			return errorf("invalid_state", ExitConflict, "check the local key file and credential store", "cannot save MCP key")
		}
		status := "ok"
		if d.Auth == "oauth" {
			status = "needs_sign_in"
		}
		return print(map[string]any{"name": name, "status": status})
	}
	admin, err := e.adminClient()
	if err != nil {
		return err
	}
	machine, err := e.mcpMachine(admin)
	if err != nil {
		return err
	}
	req := api.MCPMachineRequest{Name: name, Project: project, Action: op}
	if op == "login" && e.in.String("redirect-file") != "" {
		raw, e2 := mcpInput(e, e.in.String("redirect-file"))
		if e2 != nil {
			return e2
		}
		req.Redirect = strings.TrimSpace(string(raw))
		req.FlowID = e.in.String("flow-id")
		req.Action = "complete"
		if req.FlowID == "" {
			return errorf("invalid_argument", ExitUsage, "pass --flow-id from the login response", "flow id required")
		}
	}
	result, err := admin.MCPMachineAction(e.in.Ctx, machine, req, false)
	if err != nil {
		return err
	}
	return print(result)
}
