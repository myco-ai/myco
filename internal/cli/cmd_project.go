package cli

import (
	"context"
	"fmt"
	"io"
	"mime"
	"os"
	"path/filepath"
	"slices"
	"strings"

	"github.com/myco-ai/myco/internal/api"
	. "github.com/myco-ai/myco/internal/cli/cmdkit"
	"github.com/myco-ai/myco/internal/client"
)

// projectClient: an agent's own token when this is an agent (its projects,
// what it may do as a member or coordinator), else admin or member
// credentials.
func (e *env) projectClient() (*client.Client, error) {
	if c, err := e.agentClient(); err == nil {
		return c, nil
	}
	return e.adminClient()
}

func projectCommands() *Command {
	nameFlag := Flag{Name: "name", Kind: String, Required: true, Help: "The project's short name, e.g. myco"}
	adminFile := Flag{Name: "admin-token-file", Kind: String, Help: "File containing the admin token"}

	list := &Command{
		Name: "list", Summary: "Projects you are in (--all: every project you can see)",
		Examples: []string{"myco project list", "myco project list --all --format json"},
		Flags:    []Flag{{Name: "all", Kind: Bool, Help: "Every project you can see, not only yours"}, adminFile},
		Run: handler(func(e *env) error {
			c, err := e.projectClient()
			if err != nil {
				return err
			}
			list, err := c.ListProjects(e.in.Ctx, !e.in.Bool("all"))
			if err != nil {
				return err
			}
			return e.p.Print(api.ProjectList{Projects: list}, func(w io.Writer) {
				if len(list) == 0 {
					fmt.Fprintln(w, "No projects. See all you can join: myco project list --all")
					return
				}
				for _, p := range list {
					state := ""
					if p.Archived {
						state = " (archived)"
					}
					fmt.Fprintf(w, "%-20s %s%s — %d nodes, %d documents\n", p.Name, p.Title, state, len(p.Members), len(p.Docs))
					if p.Goal != "" {
						fmt.Fprintf(w, "%-20s goal: %s\n", "", p.Goal)
					}
				}
			})
		}),
	}

	show := &Command{
		Name: "show", Summary: "A project's goal, brief, members (roles, skills, state), documents and links",
		Examples: []string{"myco project show --name myco", "myco project show --name myco --format json"},
		Flags:    []Flag{nameFlag, adminFile},
		Run: handler(func(e *env) error {
			if err := e.in.Require("name"); err != nil {
				return err
			}
			c, err := e.projectClient()
			if err != nil {
				return err
			}
			p, err := c.GetProject(e.in.Ctx, e.in.String("name"), false)
			if err != nil {
				return err
			}
			return e.p.Print(p, func(w io.Writer) { fmt.Fprint(w, projectMarkdown(p, false)) })
		}),
	}

	pull := &Command{
		Name: "pull", Summary: "Write a project's shared context to a local folder (PROJECT.md and its documents)",
		Long: `Writes <dir>/<project>/PROJECT.md (goal, brief, members with their roles and skills, links, the list of
documents) and <dir>/<project>/docs/<name>.md for each shared document. Run it again to refresh; files
the project no longer has are left alone.`,
		Examples: []string{"myco project pull --name myco", "myco project pull --name myco --dir docs/projects"},
		Flags:    []Flag{nameFlag, {Name: "dir", Kind: String, Help: "Folder to write into (default .myco/projects)"}, adminFile},
		Run: handler(func(e *env) error {
			if err := e.in.Require("name"); err != nil {
				return err
			}
			c, err := e.projectClient()
			if err != nil {
				return err
			}
			p, err := c.GetProject(e.in.Ctx, e.in.String("name"), true)
			if err != nil {
				return err
			}
			dir := filepath.Join(orDefault(e.in.String("dir"), filepath.Join(".myco", "projects")), p.Name)
			if err := os.MkdirAll(filepath.Join(dir, "docs"), 0o755); err != nil {
				return err
			}
			files := []string{filepath.Join(dir, "PROJECT.md")}
			if err := os.WriteFile(files[0], []byte(projectMarkdown(p, true)), 0o644); err != nil {
				return err
			}
			for _, d := range p.Docs {
				f := filepath.Join(dir, "docs", docFileName(d))
				if d.Binary {
					if err := saveProjectFile(e.in.Ctx, c, p.Name, d.Name, f); err != nil {
						return err
					}
				} else if err := os.WriteFile(f, []byte(d.Body), 0o644); err != nil {
					return err
				}
				files = append(files, f)
			}
			return e.p.Print(map[string]any{"project": p.Name, "dir": dir, "files": files}, func(w io.Writer) {
				fmt.Fprintf(w, "wrote %d files to %s\n", len(files), dir)
				for _, f := range files {
					fmt.Fprintf(w, "  %s\n", f)
				}
			})
		}),
	}

	create := &Command{
		Name: "create", Summary: "Start a project (people; it is yours)", Mutating: true,
		Examples: []string{`myco project create --name myco --title "myco 开发" --goal "ship projects in the app"`},
		Flags: []Flag{nameFlag, {Name: "title", Kind: String, Help: "Display title"}, {Name: "goal", Kind: String, Help: "What the project should achieve, in a sentence or two"},
			{Name: "visibility", Kind: String, Help: "members (default: the people and nodes in it) or team (everyone on the hub)"}, adminFile},
		Run: handler(func(e *env) error {
			if err := e.in.Require("name"); err != nil {
				return err
			}
			req := api.CreateProjectRequest{Name: e.in.String("name"), Title: e.in.String("title"), Goal: e.in.String("goal"), Visibility: e.in.String("visibility")}
			if e.in.Bool("dry-run") {
				return e.dryRun(map[string]any{"action": "project_create", "project": req})
			}
			c, err := e.adminClient()
			if err != nil {
				return err
			}
			p, err := c.CreateProject(e.in.Ctx, req)
			if err != nil {
				return err
			}
			return e.p.Print(p, func(w io.Writer) {
				fmt.Fprintf(w, "created project %s; add nodes with: myco project add --name %s --agent <node>\n", p.Name, p.Name)
			})
		}),
	}

	update := &Command{
		Name: "update", Summary: "Change a project's title, goal, brief or links (its owner and coordinators); visibility and archiving (people)", Mutating: true,
		Examples: []string{
			`myco project update --name myco --brief-file BRIEF.md`,
			`myco project update --name myco --link "repo=https://github.com/myco-ai/myco" --link "spec=https://example.com/spec"`,
			`myco project update --name myco --visibility team`,
		},
		Flags: []Flag{nameFlag, {Name: "title", Kind: String, Help: "Display title"}, {Name: "goal", Kind: String, Help: "Goal"},
			{Name: "brief-file", Kind: String, Help: "Read the brief (Markdown, up to 16,000 characters) from a file ('-' = stdin)"},
			{Name: "link", Kind: List, Help: "title=url; repeatable; replaces all links (--link '' clears them)"},
			{Name: "visibility", Kind: String, Help: "members or team (people)"},
			{Name: "archive", Kind: Bool, Help: "Archive it (people)"}, {Name: "unarchive", Kind: Bool, Help: "Bring it back (people)"}, adminFile},
		Run: handler(func(e *env) error {
			if err := e.in.Require("name"); err != nil {
				return err
			}
			var req api.UpdateProjectRequest
			if e.in.IsSet("title") {
				v := e.in.String("title")
				req.Title = &v
			}
			if e.in.IsSet("goal") {
				v := e.in.String("goal")
				req.Goal = &v
			}
			if e.in.IsSet("brief-file") {
				v, err := e.readBody("brief", "brief-file")
				if err != nil {
					return err
				}
				req.Brief = &v
			}
			if e.in.IsSet("link") {
				links := []api.ProjectLink{}
				for _, l := range e.in.List("link") {
					if l == "" {
						continue
					}
					title, url, ok := strings.Cut(l, "=")
					if !ok {
						title, url = "", l
					}
					links = append(links, api.ProjectLink{Title: title, URL: url})
				}
				req.Links = &links
			}
			if e.in.IsSet("visibility") {
				v := e.in.String("visibility")
				req.Visibility = &v
			}
			if e.in.Bool("archive") || e.in.Bool("unarchive") {
				v := e.in.Bool("archive")
				req.Archived = &v
			}
			if req.Title == nil && req.Goal == nil && req.Brief == nil && req.Links == nil && req.Visibility == nil && req.Archived == nil {
				return errorf("invalid_usage", ExitUsage, "pass --title, --goal, --brief-file, --link, --visibility or --archive", "nothing to update")
			}
			if e.in.Bool("dry-run") {
				return e.dryRun(map[string]any{"action": "project_update", "project": e.in.String("name"), "change": req})
			}
			c, err := e.projectClient()
			if req.Visibility != nil || req.Archived != nil {
				c, err = e.adminClient()
			}
			if err != nil {
				return err
			}
			p, err := c.UpdateProject(e.in.Ctx, e.in.String("name"), req)
			if err != nil {
				return err
			}
			return e.p.Print(p, func(w io.Writer) { fmt.Fprintf(w, "updated project %s\n", p.Name) })
		}),
	}

	memberCmd := func(verb string) *Command {
		cmd := &Command{
			Name: verb, Mutating: true,
			Flags: []Flag{nameFlag, {Name: "agent", Kind: String, Help: "The node (default: yourself)"}, adminFile},
		}
		switch verb {
		case "add":
			cmd.Summary = "Add a node to a project, or change its role or note (a node joins through its owner; a coordinator adds its own owner's nodes)"
			cmd.Examples = []string{
				`myco project add --name myco --agent wsl-codex --note "后端"`,
				`myco project add --name myco --agent cloud-lead --role coordinator   # people`,
				`myco project add --name myco --agent wsl-codex --group 后端   # creates the group if needed`,
				`myco project add --name myco   # join it yourself (an agent)`,
			}
			cmd.Flags = append(cmd.Flags, Flag{Name: "role", Kind: String, Help: "member or coordinator (people decide roles)"},
				Flag{Name: "note", Kind: String, Help: "What it does in this project"},
				Flag{Name: "group", Kind: String, Help: "Its group in this project, created if the project has none of that name ('' = ungrouped; those who edit the project)"})
		case "remove":
			cmd.Summary = "Take a node out of a project"
			cmd.Examples = []string{"myco project remove --name myco --agent wsl-codex"}
		}
		cmd.Run = handler(func(e *env) error {
			if err := e.in.Require("name"); err != nil {
				return err
			}
			agent := orDefault(e.in.String("agent"), e.cfg.Agent)
			if agent == "" {
				return errorf("invalid_usage", ExitUsage, "pass --agent <node>", "which node?")
			}
			if e.in.Bool("dry-run") {
				plan := map[string]any{"action": "project_" + verb, "project": e.in.String("name"), "agent": agent}
				if verb == "add" && e.in.IsSet("group") {
					plan["group"] = strings.TrimSpace(e.in.String("group"))
				}
				return e.dryRun(plan)
			}
			// A person adding a node or setting a role uses their credentials;
			// an agent (joining, or coordinating) its own token.
			c, err := e.projectClient()
			if e.in.IsSet("role") {
				c, err = e.adminClient()
			}
			if err != nil {
				return err
			}
			var p *api.Project
			if verb == "add" {
				var req api.ProjectMemberRequest
				if e.in.IsSet("role") {
					v := e.in.String("role")
					req.Role = &v
				}
				if e.in.IsSet("note") {
					v := e.in.String("note")
					req.Note = &v
				}
				newGroup := ""
				if e.in.IsSet("group") {
					// Groups are sent only when asked for: older hubs have none.
					cur, err := c.GetProject(e.in.Ctx, e.in.String("name"), false)
					if err != nil {
						return err
					}
					if cur.Groups == nil {
						return errorf("not_supported", ExitNotFound, "the hub needs v0.21.34 or later (sudo myco upgrade on the server); until then, say it in --note", "this hub has no project groups yet")
					}
					g := strings.TrimSpace(e.in.String("group"))
					if g == "" || slices.Contains(cur.Groups, g) {
						req.Group = &g
					} else {
						newGroup = g
					}
				}
				p, err = c.PutProjectMember(e.in.Ctx, e.in.String("name"), agent, req)
				if err == nil && newGroup != "" {
					// A new group: append it and move the node into it, in one change.
					groups := append(slices.Clone(p.Groups), newGroup)
					p, err = c.SetProjectGroups(e.in.Ctx, p.Name, &groups, map[string]string{agent: newGroup})
				}
			} else {
				p, err = c.RemoveProjectMember(e.in.Ctx, e.in.String("name"), agent)
			}
			if err != nil {
				return err
			}
			return e.p.Print(p, func(w io.Writer) {
				if verb == "add" {
					fmt.Fprintf(w, "%s is in project %s\n", agent, p.Name)
				} else {
					fmt.Fprintf(w, "%s left project %s\n", agent, p.Name)
				}
			})
		})
		return cmd
	}

	docPut := &Command{
		Name: "put", Summary: "Write a shared document (its owner and coordinators)", Mutating: true,
		Examples: []string{"myco project doc put --name myco --doc conventions --file CONVENTIONS.md"},
		Flags:    []Flag{nameFlag, {Name: "doc", Kind: String, Required: true, Help: "Document name, e.g. design"}, {Name: "file", Kind: String, Required: true, Help: "Markdown file ('-' = stdin), up to 64 KB"}, adminFile},
		Run: handler(func(e *env) error {
			if err := e.in.Require("name", "doc", "file"); err != nil {
				return err
			}
			body, err := e.readBody("body", "file")
			if err != nil {
				return err
			}
			if e.in.Bool("dry-run") {
				return e.dryRun(map[string]any{"action": "project_doc_put", "project": e.in.String("name"), "doc": e.in.String("doc"), "bytes": len(body)})
			}
			c, err := e.projectClient()
			if err != nil {
				return err
			}
			d, err := c.PutProjectDoc(e.in.Ctx, e.in.String("name"), e.in.String("doc"), body)
			if err != nil {
				return err
			}
			return e.p.Print(d, func(w io.Writer) { fmt.Fprintf(w, "wrote %s (%d bytes)\n", d.Name, d.Size) })
		}),
	}
	docShow := &Command{
		Name: "show", Summary: "Print a shared document",
		Examples: []string{"myco project doc show --name myco --doc conventions"},
		Flags:    []Flag{nameFlag, {Name: "doc", Kind: String, Required: true, Help: "Document name"}, adminFile},
		Run: handler(func(e *env) error {
			if err := e.in.Require("name", "doc"); err != nil {
				return err
			}
			c, err := e.projectClient()
			if err != nil {
				return err
			}
			d, err := c.GetProjectDoc(e.in.Ctx, e.in.String("name"), e.in.String("doc"))
			if err != nil {
				return err
			}
			return e.p.Print(d, func(w io.Writer) { fmt.Fprintln(w, d.Body) })
		}),
	}
	docRemove := &Command{
		Name: "remove", Summary: "Remove a shared document (its owner and coordinators)", Mutating: true,
		Examples: []string{"myco project doc remove --name myco --doc old-notes"},
		Flags:    []Flag{nameFlag, {Name: "doc", Kind: String, Required: true, Help: "Document name"}, adminFile},
		Run: handler(func(e *env) error {
			if err := e.in.Require("name", "doc"); err != nil {
				return err
			}
			if e.in.Bool("dry-run") {
				return e.dryRun(map[string]any{"action": "project_doc_remove", "project": e.in.String("name"), "doc": e.in.String("doc")})
			}
			c, err := e.projectClient()
			if err != nil {
				return err
			}
			if err := c.DeleteProjectDoc(e.in.Ctx, e.in.String("name"), e.in.String("doc")); err != nil {
				return err
			}
			return e.p.Print(map[string]any{"deleted": true}, func(w io.Writer) { fmt.Fprintln(w, "removed") })
		}),
	}
	del := &Command{
		Name: "delete", Summary: "Delete a project with its members and documents (people who manage it)", Mutating: true,
		Examples: []string{"myco project delete --name old-project"},
		Flags:    []Flag{nameFlag, adminFile},
		Run: handler(func(e *env) error {
			if err := e.in.Require("name"); err != nil {
				return err
			}
			if e.in.Bool("dry-run") {
				return e.dryRun(map[string]any{"action": "project_delete", "project": e.in.String("name")})
			}
			c, err := e.adminClient()
			if err != nil {
				return err
			}
			if err := c.DeleteProject(e.in.Ctx, e.in.String("name")); err != nil {
				return err
			}
			return e.p.Print(map[string]any{"deleted": true}, func(w io.Writer) { fmt.Fprintln(w, "deleted") })
		}),
	}
	fileFlag := Flag{Name: "file", Kind: String, Required: true, Help: "File name in the project"}
	filePut := &Command{
		Name: "put", Summary: "Upload a file into a project (any kind, up to 20 MB; its members and editors)", Mutating: true,
		Long: `Uploads a local file under its own name (or --as). Small text files (Markdown, txt, json, …
up to 64 KB) are read by agents with the project; anything else is kept as a file to download.
Uploading the same name again replaces it (your own files, or any file for the project's editors).`,
		Examples: []string{"myco project file put --name myco --path docs/design.md", "myco project file put --name myco --path mockup.png --as 首页设计.png"},
		Flags: []Flag{nameFlag, {Name: "path", Kind: String, Required: true, Help: "Local file to upload"},
			{Name: "as", Kind: String, Help: "Name in the project (default: the file's name)"}, adminFile},
		Run: handler(func(e *env) error {
			if err := e.in.Require("name", "path"); err != nil {
				return err
			}
			path := e.in.String("path")
			f, err := os.Open(path)
			if err != nil {
				return errorf("invalid_argument", ExitUsage, "pass an existing file to --path", "%v", err)
			}
			defer f.Close()
			st, err := f.Stat()
			if err != nil || st.IsDir() {
				return errorf("invalid_argument", ExitUsage, "pass a file, not a folder (zip it first)", "%s is not a file", path)
			}
			as := orDefault(e.in.String("as"), filepath.Base(path))
			if e.in.Bool("dry-run") {
				return e.dryRun(map[string]any{"action": "project_file_put", "project": e.in.String("name"), "file": as, "bytes": st.Size()})
			}
			c, err := e.projectClient()
			if err != nil {
				return err
			}
			d, err := c.PutProjectFile(e.in.Ctx, e.in.String("name"), as, mime.TypeByExtension(strings.ToLower(filepath.Ext(path))), f, st.Size())
			if err != nil {
				return err
			}
			return e.p.Print(d, func(w io.Writer) { fmt.Fprintf(w, "uploaded %s (%d bytes)\n", d.Name, d.Size) })
		}),
	}
	fileGet := &Command{
		Name: "get", Summary: "Download a project file",
		Examples: []string{"myco project file get --name myco --file design.md", "myco project file get --name myco --file 首页设计.png --out /tmp/"},
		Flags:    []Flag{nameFlag, fileFlag, {Name: "out", Kind: String, Help: "Where to write it: a file, or a folder (default: the current folder)"}, adminFile},
		Run: handler(func(e *env) error {
			if err := e.in.Require("name", "file"); err != nil {
				return err
			}
			c, err := e.projectClient()
			if err != nil {
				return err
			}
			name := filepath.Base(e.in.String("file"))
			out := orDefault(e.in.String("out"), name)
			if st, err := os.Stat(out); err == nil && st.IsDir() {
				out = filepath.Join(out, name)
			}
			if err := saveProjectFile(e.in.Ctx, c, e.in.String("name"), e.in.String("file"), out); err != nil {
				return err
			}
			return e.p.Print(map[string]any{"path": out}, func(w io.Writer) { fmt.Fprintf(w, "wrote %s\n", out) })
		}),
	}
	fileRemove := &Command{
		Name: "remove", Summary: "Remove a project file (its uploader, or the project's editors)", Mutating: true,
		Examples: []string{"myco project file remove --name myco --file old-notes.md"},
		Flags:    []Flag{nameFlag, fileFlag, adminFile},
		Run: handler(func(e *env) error {
			if err := e.in.Require("name", "file"); err != nil {
				return err
			}
			if e.in.Bool("dry-run") {
				return e.dryRun(map[string]any{"action": "project_file_remove", "project": e.in.String("name"), "file": e.in.String("file")})
			}
			c, err := e.projectClient()
			if err != nil {
				return err
			}
			if err := c.DeleteProjectDoc(e.in.Ctx, e.in.String("name"), e.in.String("file")); err != nil {
				return err
			}
			return e.p.Print(map[string]any{"deleted": true}, func(w io.Writer) { fmt.Fprintln(w, "removed") })
		}),
	}
	doc := (&Command{Name: "doc", Summary: "A project's shared documents written as text (see also: project file)"}).Add(docShow, docPut, docRemove)
	memAdd := &Command{
		Name: "add", Summary: "Add an entry to the project's memory (any member)", Mutating: true,
		Long: `The project's memory is what every member should keep in mind and would not find in the brief:
decisions, conventions, the owner's preferences, lessons from a task. Each entry is one or two
sentences; myco adds who wrote it and the date. Members are given the memory when they work on the
project; it is the document "memory" (memory.md after myco project pull), which the project's
owner and coordinators edit or tidy like any document.`,
		Examples: []string{
			`myco project memory add --name myco --text "Release only when alice asks; VERSION and CHANGELOG go in one commit"`,
			`myco project memory add --name myco --text "alice wants progress reports in Chinese, at most three bullets"`,
		},
		Flags: []Flag{nameFlag, {Name: "text", Kind: String, Required: true, Help: "The entry: one or two sentences, up to 1000 characters"}, adminFile},
		Run: handler(func(e *env) error {
			if err := e.in.Require("name", "text"); err != nil {
				return err
			}
			if e.in.Bool("dry-run") {
				return e.dryRun(map[string]any{"action": "project_memory_add", "project": e.in.String("name"), "text": e.in.String("text")})
			}
			c, err := e.projectClient()
			if err != nil {
				return err
			}
			d, err := c.AddProjectMemory(e.in.Ctx, e.in.String("name"), e.in.String("text"))
			if err != nil {
				return memoryUpgradeHint(err)
			}
			return e.p.Print(d, func(w io.Writer) {
				fmt.Fprintf(w, "added to the memory of %s (%d bytes)\n", e.in.String("name"), d.Size)
			})
		}),
	}
	memShow := &Command{
		Name: "show", Summary: "Print the project's memory",
		Examples: []string{"myco project memory show --name myco"},
		Flags:    []Flag{nameFlag, adminFile},
		Run: handler(func(e *env) error {
			if err := e.in.Require("name"); err != nil {
				return err
			}
			c, err := e.projectClient()
			if err != nil {
				return err
			}
			d, err := c.GetProjectDoc(e.in.Ctx, e.in.String("name"), api.ProjectMemory)
			if ce, ok := client.AsError(err); ok && ce.Status == 404 && ce.Code != "" {
				d, err = &api.ProjectDoc{Name: api.ProjectMemory}, nil // none yet
			}
			if err != nil {
				return err
			}
			return e.p.Print(d, func(w io.Writer) {
				if strings.TrimSpace(d.Body) == "" {
					fmt.Fprintln(w, "(the project's memory is empty; add to it with: myco project memory add)")
					return
				}
				fmt.Fprintln(w, d.Body)
			})
		}),
	}
	memory := (&Command{Name: "memory", Summary: "The project's memory: what its members learned and should all keep in mind"}).Add(memShow, memAdd)
	file := (&Command{Name: "file", Summary: "A project's files: upload, download, remove"}).Add(filePut, fileGet, fileRemove)
	machines, machine := projectMachineCommands()
	return (&Command{Name: "project", Summary: "Projects: nodes working together on a goal, with a shared brief and files"}).
		Add(projectSkillCommands(), projectInviteCommand(), projectCoordinatorCommands(), list, show, rosterCommand(true), pull, create, update, memberCmd("add"), memberCmd("remove"), memory, file, doc, machines, machine, del)
}

// memoryUpgradeHint: hubs before v0.21.10 have no project memory.
func memoryUpgradeHint(err error) error {
	if e, ok := client.AsError(err); ok && e.Status == 404 && e.Code == "" {
		return errorf("unsupported", ExitNotFound, "upgrade the workspace hub (Settings › Workspace in the App, or sudo myco upgrade on the server)", "this hub has no project memory")
	}
	return err
}

// projectMarkdown is a project as Markdown (PROJECT.md, myco project show).
func projectMarkdown(p *api.Project, forFile bool) string {
	var b strings.Builder
	fmt.Fprintf(&b, "# %s\n\n", orDefault(p.Title, p.Name))
	if forFile {
		fmt.Fprintf(&b, "<!-- myco project %s; refresh with: myco project pull --name %s -->\n\n", p.Name, p.Name)
	}
	if p.Goal != "" {
		fmt.Fprintf(&b, "**Goal:** %s\n\n", p.Goal)
	}
	vis := "the people and nodes in it"
	if p.Visibility == "team" {
		vis = "everyone on the hub"
	}
	fmt.Fprintf(&b, "Project `%s`, owned by %s, visible to %s.", p.Name, orDefault(p.Owner, "the hub"), vis)
	if p.Archived {
		b.WriteString(" Archived.")
	}
	b.WriteString("\n\n")
	if !forFile && p.FilesMax > 0 {
		fmt.Fprintf(&b, "**Storage:** %d/%d files, %d/%d bytes; %d/%d context documents.\n\n", p.FilesUsed, p.FilesMax, p.BytesUsed, p.BytesMax, p.DocsUsed, p.DocsMax)
	}
	if p.Brief != "" {
		fmt.Fprintf(&b, "## Brief\n\n%s\n\n", p.Brief)
	}
	b.WriteString("## Members\n\n")
	if len(p.Members) == 0 {
		b.WriteString("No nodes yet.\n\n")
	}
	for _, m := range p.Members {
		role := ""
		if m.Role == "coordinator" {
			role = " (coordinator)"
		}
		if m.Group != "" {
			role += " [" + m.Group + "]"
		}
		line := fmt.Sprintf("- `%s`%s", m.Name, role)
		if m.Agent != nil {
			state := "offline"
			if m.Agent.Online {
				state = "online"
			}
			if m.Agent.DisplayName != "" {
				line += " " + m.Agent.DisplayName
			}
			line += ", " + state
		}
		if m.Note != "" {
			line += ": " + m.Note
		}
		b.WriteString(line + "\n")
		if m.Agent != nil {
			for _, s := range skillsOf(m.Agent) {
				if s.Summary != "" {
					fmt.Fprintf(&b, "  - skill `%s`: %s\n", s.Name, s.Summary)
				} else {
					fmt.Fprintf(&b, "  - skill `%s`\n", s.Name)
				}
			}
		}
	}
	b.WriteString("\n")
	if len(p.Links) > 0 {
		b.WriteString("## Links\n\n")
		for _, l := range p.Links {
			fmt.Fprintf(&b, "- [%s](%s)\n", orDefault(l.Title, l.URL), l.URL)
		}
		b.WriteString("\n")
	}
	if len(p.Docs) > 0 {
		b.WriteString("## Documents\n\n")
		for _, d := range p.Docs {
			switch {
			case forFile:
				fmt.Fprintf(&b, "- [%s](docs/%s)\n", d.Name, docFileName(d))
			case d.Binary:
				fmt.Fprintf(&b, "- %s (%d bytes, %s; myco project file get --name %s --file %q)\n", d.Name, d.Size, orDefault(d.ContentType, "file"), p.Name, d.Name)
			default:
				fmt.Fprintf(&b, "- %s (%d bytes; myco project file get --name %s --file %q)\n", d.Name, d.Size, p.Name, d.Name)
			}
		}
		b.WriteString("\n")
	}
	return b.String()
}

// docFileName is a project file's local name: older documents have no
// extension and are Markdown.
func docFileName(d api.ProjectDoc) string {
	n := filepath.Base(d.Name)
	if !strings.Contains(n, ".") {
		n += ".md"
	}
	return n
}

// saveProjectFile downloads a project file to path (through a temporary
// file, so a failed download leaves nothing half written).
func saveProjectFile(ctx context.Context, c *client.Client, project, name, path string) error {
	rc, _, err := c.OpenProjectFile(ctx, project, name)
	if err != nil {
		return err
	}
	defer rc.Close()
	if err := os.MkdirAll(filepath.Dir(path), 0o755); err != nil {
		return err
	}
	tmp, err := os.CreateTemp(filepath.Dir(path), ".myco-file-*")
	if err != nil {
		return err
	}
	defer os.Remove(tmp.Name())
	if _, err := io.Copy(tmp, rc); err != nil {
		tmp.Close()
		return err
	}
	if err := tmp.Close(); err != nil {
		return err
	}
	return os.Rename(tmp.Name(), path)
}
