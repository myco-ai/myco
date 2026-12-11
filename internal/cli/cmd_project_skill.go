package cli

import (
	"fmt"
	"io/fs"
	"os"
	"path/filepath"
	"strings"

	"github.com/myco-ai/myco/internal/api"
	"github.com/myco-ai/myco/internal/app"
	. "github.com/myco-ai/myco/internal/cli/cmdkit"
	"github.com/myco-ai/myco/internal/client"
	"gopkg.in/yaml.v3"
)

func projectSkillCommands() *Command {
	name := Flag{Name: "name", Kind: String, Required: true, Help: "Project name"}
	digest := Flag{Name: "sha256", Kind: String, Required: true, Help: "Exact SHA256 reviewed by the person approving this version"}
	cred := Flag{Name: "admin-token-file", Kind: String, Help: "Personal console token file (a raw Hub administrator token cannot publish skills)"}
	list := &Command{Name: "list", Summary: "List project skill revisions, approvals and per-agent delivery receipts", Flags: []Flag{name, cred}, Run: handler(func(e *env) error {
		c, err := e.projectSkillClient()
		if err != nil {
			return err
		}
		out, err := c.ProjectSkills(e.in.Ctx, e.in.String("name"))
		if err != nil {
			return err
		}
		return e.projectSkillOutput(out)
	})}
	propose := &Command{Name: "propose", Mutating: true, Summary: "Propose an immutable text skill directory for human review", Flags: []Flag{name, cred, {Name: "dir", Kind: String, Required: true, Help: "Directory with SKILL.md and .md/.txt references only"}, {Name: "source", Kind: String, Required: true, Help: "Provenance (description or pinned URL; never fetched by the Hub)"}}, Run: handler(func(e *env) error {
		in, err := readProjectSkill(e.in.String("dir"), e.in.String("source"))
		if err != nil {
			return err
		}
		c, err := e.projectSkillClient()
		if err != nil {
			return err
		}
		out, err := c.ProposeProjectSkill(e.in.Ctx, e.in.String("name"), in, e.in.Bool("dry-run"))
		if err != nil {
			return err
		}
		return e.projectSkillOutput(out)
	})}
	commands := []*Command{list, propose}
	for _, action := range []string{"submit", "publish", "disable", "delete"} {
		commands = append(commands, &Command{Name: action, Mutating: true, Summary: action + " an exact project skill revision (publication, disable and delete require a direct human owner or maintainer)", Flags: []Flag{name, cred, digest, {Name: "id", Kind: String, Required: true, Help: "Immutable skill revision ID"}}, Run: handler(func(e *env) error {
			c, err := e.projectSkillClient()
			if err != nil {
				return err
			}
			out, err := c.ActProjectSkill(e.in.Ctx, e.in.String("name"), e.in.String("id"), api.ProjectSkillAction{Action: action, SHA256: e.in.String("sha256")}, e.in.Bool("dry-run"))
			if err != nil {
				return err
			}
			return e.projectSkillOutput(out)
		})})
	}
	for _, allow := range []bool{true, false} {
		action := "approve"
		if !allow {
			action = "revoke"
		}
		commands = append(commands, &Command{Name: action, Mutating: true, Summary: action + " a published digest on a computer as its confirmed human owner", Flags: []Flag{name, cred, digest, {Name: "machine", Kind: String, Required: true, Help: "Computer ID (must be online and support project skills)"}}, Run: handler(func(e *env) error {
			c, err := e.projectSkillClient()
			if err != nil {
				return err
			}
			err = c.ConsentProjectSkill(e.in.Ctx, e.in.String("name"), e.in.String("machine"), api.ProjectSkillConsentRequest{SHA256: e.in.String("sha256"), Allow: allow}, e.in.Bool("dry-run"))
			if err != nil {
				return err
			}
			return e.projectSkillOutput(map[string]bool{"allowed": allow})
		})})
	}
	commands = append(commands, &Command{Name: "maintainers", Mutating: true, Summary: "Replace authorized human maintainers (direct human project owner only)", Flags: []Flag{name, cred, {Name: "members", Kind: String, Help: "Comma-separated active human member IDs; empty revokes all"}}, Run: handler(func(e *env) error {
		var ids []string
		if raw := e.in.String("members"); raw != "" {
			ids = strings.Split(raw, ",")
		}
		c, err := e.projectSkillClient()
		if err != nil {
			return err
		}
		if err = c.SetProjectSkillMaintainers(e.in.Ctx, e.in.String("name"), ids, e.in.Bool("dry-run")); err != nil {
			return err
		}
		return e.projectSkillOutput(map[string]any{"members": ids})
	})})
	return (&Command{Name: "skill", Summary: "Text-only project skills: propose, review, authorize a computer and inspect delivery"}).Add(commands...)
}
func readProjectSkill(dir, source string) (api.ProjectSkillContent, error) {
	in := api.ProjectSkillContent{Source: source, Files: map[string]string{}}
	total := 0
	err := filepath.WalkDir(dir, func(p string, d fs.DirEntry, err error) error {
		if err != nil {
			return err
		}
		if d.Type()&os.ModeSymlink != 0 {
			return fmt.Errorf("skill packages may not contain symbolic links")
		}
		if d.IsDir() {
			return nil
		}
		info, err := d.Info()
		if err != nil {
			return err
		}
		if !info.Mode().IsRegular() || info.Size() > 64<<10 || len(in.Files) >= 32 {
			return fmt.Errorf("skill package exceeds text limits")
		}
		total += int(info.Size())
		if total > 128<<10 {
			return fmt.Errorf("skill package exceeds text limits")
		}
		rel, err := filepath.Rel(dir, p)
		if err != nil {
			return err
		}
		b, err := os.ReadFile(p)
		if err != nil {
			return err
		}
		in.Files[filepath.ToSlash(rel)] = string(b)
		return nil
	})
	if err != nil {
		return in, err
	}
	body := strings.ReplaceAll(in.Files["SKILL.md"], "\r\n", "\n")
	if !strings.HasPrefix(body, "---\n") {
		return in, fmt.Errorf("SKILL.md requires name and description frontmatter")
	}
	end := strings.Index(body[4:], "\n---\n")
	if end < 0 {
		return in, fmt.Errorf("SKILL.md frontmatter is incomplete")
	}
	var meta struct {
		Name        string `yaml:"name"`
		Description string `yaml:"description"`
	}
	if err = yaml.Unmarshal([]byte(body[4:4+end]), &meta); err != nil {
		return in, fmt.Errorf("invalid skill frontmatter")
	}
	in.Name = meta.Name
	in.Summary = meta.Description
	if err = app.ValidateProjectSkill(in); err != nil {
		return in, err
	}
	return in, nil
}

func (e *env) projectSkillClient() (*client.Client, error) {
	if e.in.String("admin-token-file") != "" {
		return e.adminClient()
	}
	return e.projectClient()
}

func (e *env) projectSkillOutput(out any) error {
	if e.in.Bool("dry-run") {
		return e.dryRun(out)
	}
	return e.p.Print(out, nil)
}
