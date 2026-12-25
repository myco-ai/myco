package cli

import (
	"context"
	"encoding/json"
	"fmt"
	"io"
	"os"
	"path"
	"path/filepath"
	"runtime"
	"strings"
	"time"

	"github.com/myco-ai/myco/internal/api"
	. "github.com/myco-ai/myco/internal/cli/cmdkit"
	"github.com/myco-ai/myco/internal/client"
	"github.com/myco-ai/myco/internal/config"
	"github.com/myco-ai/myco/internal/harness"
)

// A project's coordinator organises the work and hands code changes to
// members. Claude Code runs this hook before file edits and Bash: in a
// coordinator's session it refuses edits inside a code repository and git
// commit/push there, and says whom to hand the work to. Documentation
// folders (MYCO_COORDINATOR_WRITABLE) stay writable; the project's owner
// can lift the limits for a while (myco project coordinator unlock).

const coordinatorGuardArgs = "agent runtime coordinator-guard"

// EnvCoordinatorGuard names the project a runner's turn coordinates: the
// runner sets it, and the hook then knows the role without asking.
const EnvCoordinatorGuard = "MYCO_COORDINATOR_GUARD"

// EnvCoordinatorWritable replaces the default writable paths: comma
// separated, each a folder relative to a repository's root (docs/design),
// a repository's folder name or pattern (*-harness), or an absolute path.
const EnvCoordinatorWritable = "MYCO_COORDINATOR_WRITABLE"

// defaultCoordinatorWritable: notes, context and design documents, and
// harness repositories, are the coordinator's own to write.
var defaultCoordinatorWritable = []string{"docs/design", "notes", "context", "harness", "*harness*", "*-notes"}

// committingGit are git subcommands that make or publish commits.
var committingGit = map[string]bool{"commit": true, "push": true, "merge": true, "rebase": true, "cherry-pick": true, "revert": true, "am": true}

func coordinatorGuardCommand() *Command {
	return &Command{
		Name:     "coordinator-guard",
		Summary:  "Claude Code hook: keep a project coordinator from changing code itself",
		Mutating: true,
		Long: `Claude Code runs it before Edit, MultiEdit, Write, NotebookEdit and Bash, with the hook's JSON
on stdin. In the session of a project's coordinator it refuses edits to files inside a git
repository and git commit, push, merge, rebase, cherry-pick, revert and am there, and tells the
coordinator to hand the work to a member (with myco agent pick candidates). Bash file writes are
recognised by redirection (>, >>) and tee only.

Writable for coordinators: folders docs/design, notes, context and harness in any repository,
and repositories named *harness* or *-notes. MYCO_COORDINATOR_WRITABLE replaces that list (comma
separated: a folder relative to a repository's root, a repository's folder name or pattern, or
an absolute path).

The project's owner lifts the limits for a while with myco project coordinator unlock; the hook
asks the hub before it refuses. A runner sets the hook up for the coordinator's turns by itself
(MYCO_COORDINATOR_GUARD names the project). For a session that joined with myco join (Claude
Code in the cloud), myco join and myco inbox wait set it up in ~/.claude/settings.json; it then
asks the hub which projects the session's agent coordinates, and lets everything through when it
cannot tell. --install sets it up; --uninstall removes it (and myco join will not add it again
until --install); --dry-run shows what would change.`,
		Examples: []string{
			"myco agent runtime coordinator-guard --install",
			"myco agent runtime coordinator-guard --uninstall --dry-run",
		},
		Flags: []Flag{
			{Name: "install", Kind: Bool, Help: "Set the hook up in ~/.claude/settings.json"},
			{Name: "uninstall", Kind: Bool, Help: "Remove the hook from ~/.claude/settings.json"},
		},
		Run: handler(func(e *env) error {
			install, uninstall := e.in.Bool("install"), e.in.Bool("uninstall")
			if !install && !uninstall {
				if e.in.Bool("dry-run") {
					return e.dryRun(map[string]any{"action": "coordinator_guard_event", "changed": false})
				}
				e.coordinatorGuard()
				return nil
			}
			if install && uninstall {
				return errorf("invalid_argument", ExitUsage, "pass one of --install or --uninstall", "--install and --uninstall are mutually exclusive")
			}
			res, err := coordinatorGuardApply(config.Dir(e.defaultPath), e.in.Getenv, uninstall, true, e.in.Bool("dry-run"))
			if err != nil {
				return err
			}
			if e.in.Bool("dry-run") {
				return e.dryRun(map[string]any{"action": map[bool]string{false: "coordinator_guard_install", true: "coordinator_guard_uninstall"}[uninstall],
					"path": res.Path, "command": res.Command, "changed": res.Changed})
			}
			return e.p.Print(map[string]any{"path": res.Path, "command": res.Command, "changed": res.Changed}, func(w io.Writer) {
				switch {
				case !res.Changed:
					fmt.Fprintf(w, "the hook in %s is already as asked\n", res.Path)
				case uninstall:
					fmt.Fprintf(w, "removed myco's coordinator guard from %s (myco join will not add it again)\n", res.Path)
				default:
					fmt.Fprintf(w, "coordinator guard set in %s: %s\n", res.Path, res.Command)
				}
			})
		}),
	}
}

// coordinatorGuardCommandLine never fails the hook, even with myco gone.
func coordinatorGuardCommandLine() string {
	cmd := mycoCommandLine(coordinatorGuardArgs)
	if runtime.GOOS != "windows" {
		cmd += " 2>/dev/null || true"
	}
	return cmd
}

func isCoordinatorGuardHook(cmd string) bool { return strings.Contains(cmd, coordinatorGuardArgs) }

func coordinatorGuardOffPath(dir string) string {
	return filepath.Join(dir, "state", "coordinator-guard-off")
}

// coordinatorGuardApply puts the hook in Claude Code's settings (or takes
// it out), as askingHooksApply does for the asking hooks.
func coordinatorGuardApply(dir string, getenv func(string) string, uninstall, explicit, dry bool) (askingHooksResult, error) {
	path := statusLineSettingsPath(getenv)
	res := askingHooksResult{Path: path, Command: coordinatorGuardCommandLine()}
	off := coordinatorGuardOffPath(dir)
	if !uninstall && !explicit {
		if _, err := os.Stat(off); err == nil {
			return res, nil
		}
	}
	var add []claudeHookGroup
	if !uninstall {
		add = []claudeHookGroup{{Event: "PreToolUse", Matcher: harness.GuardToolMatcher, Command: res.Command, Timeout: 20}}
	}
	changed, err := mergeClaudeHooks(path, isCoordinatorGuardHook, add, dry)
	res.Changed = changed
	if err != nil || dry {
		return res, err
	}
	if uninstall {
		if err := os.MkdirAll(filepath.Dir(off), 0o700); err != nil {
			return res, err
		}
		return res, os.WriteFile(off, []byte("removed with myco agent runtime coordinator-guard --uninstall\n"), 0o600)
	}
	if explicit {
		os.Remove(off)
	}
	return res, nil
}

// guardPayload is the part of Claude Code's PreToolUse JSON the guard reads.
type guardPayload struct {
	Event     string `json:"hook_event_name"`
	Tool      string `json:"tool_name"`
	SessionID string `json:"session_id"`
	Cwd       string `json:"cwd"`
	ToolInput struct {
		FilePath     string `json:"file_path"`
		NotebookPath string `json:"notebook_path"`
		Command      string `json:"command"`
	} `json:"tool_input"`
}

// coordinatorWritable is the list of writable paths for coordinators.
func coordinatorWritable(getenv func(string) string) []string {
	raw := strings.TrimSpace(getenv(EnvCoordinatorWritable))
	if raw == "" {
		return defaultCoordinatorWritable
	}
	var out []string
	for _, p := range strings.Split(raw, ",") {
		if p = strings.TrimSpace(p); p != "" {
			out = append(out, p)
		}
	}
	return out
}

// repoRoot is the root of the git work tree holding p ("" if none): the
// nearest folder up from p with a .git entry.
func repoRoot(p string) string {
	dir := filepath.Clean(p)
	if fi, err := os.Stat(dir); err != nil || !fi.IsDir() {
		dir = filepath.Dir(dir)
	}
	for {
		if _, err := os.Lstat(filepath.Join(dir, ".git")); err == nil {
			if real, err := filepath.EvalSymlinks(dir); err == nil {
				return real
			}
			return dir
		}
		parent := filepath.Dir(dir)
		if parent == dir {
			return ""
		}
		dir = parent
	}
}

// guardRealPath resolves symlinks in the part of p that exists.
func guardRealPath(p string) string {
	p = filepath.Clean(p)
	rest := ""
	for cur := p; ; {
		if real, err := filepath.EvalSymlinks(cur); err == nil {
			return filepath.Join(real, rest)
		}
		parent := filepath.Dir(cur)
		if parent == cur {
			return p
		}
		rest = filepath.Join(filepath.Base(cur), rest)
		cur = parent
	}
}

func hasGlob(s string) bool { return strings.ContainsAny(s, "*?[") }

// repoWritable reports whether the whole repository at root is writable.
func repoWritable(root string, writable []string) bool {
	base := filepath.Base(root)
	for _, w := range writable {
		if filepath.IsAbs(w) {
			if within(root, filepath.Clean(w)) {
				return true
			}
			continue
		}
		w = strings.Trim(filepath.ToSlash(w), "/")
		if strings.Contains(w, "/") {
			continue
		}
		if ok, _ := path.Match(w, base); ok {
			return true
		}
	}
	return false
}

// within reports whether p is base or inside it.
func within(p, base string) bool {
	rel, err := filepath.Rel(base, p)
	return err == nil && rel != ".." && !strings.HasPrefix(rel, ".."+string(filepath.Separator))
}

// guardedFile reports whether writing file p is refused for a coordinator,
// and the repository it is in.
func guardedFile(p string, writable []string) (string, bool) {
	p = guardRealPath(p)
	root := repoRoot(p)
	if root == "" || repoWritable(root, writable) {
		return root, false
	}
	rel, err := filepath.Rel(root, p)
	if err != nil {
		return root, true
	}
	rel = filepath.ToSlash(rel)
	for _, w := range writable {
		if filepath.IsAbs(w) {
			if within(p, filepath.Clean(w)) {
				return root, false
			}
			continue
		}
		w = strings.Trim(filepath.ToSlash(w), "/")
		if w == "" || hasGlob(w) {
			continue
		}
		if rel == w || strings.HasPrefix(rel, w+"/") {
			return root, false
		}
	}
	return root, true
}

// guardedRepo reports whether committing in dir is refused, and its
// repository.
func guardedRepo(dir string, writable []string) (string, bool) {
	root := repoRoot(guardRealPath(dir))
	return root, root != "" && !repoWritable(root, writable)
}

// shellWords splits a shell command into segments of words: ; & | ( )
// and newlines end a segment, a redirection (>, >>, &>, 2>) is the word
// ">". Quotes group; a backslash escapes only a character the shell treats
// specially; nothing is expanded.
func shellWords(cmd string) [][]string {
	var segs [][]string
	var words []string
	var cur strings.Builder
	inWord := false
	flush := func() {
		if inWord {
			words = append(words, cur.String())
			cur.Reset()
			inWord = false
		}
	}
	endSeg := func() {
		flush()
		if len(words) > 0 {
			segs = append(segs, words)
			words = nil
		}
	}
	rs := []rune(cmd)
	for i := 0; i < len(rs); i++ {
		r := rs[i]
		switch {
		case r == '\\' && i+1 < len(rs) && strings.ContainsRune(" \t\n\\'\"$`;&|<>()", rs[i+1]):
			// An escape; any other backslash is literal (a Windows path).
			i++
			cur.WriteRune(rs[i])
			inWord = true
		case r == '\'' || r == '"':
			j := i + 1
			for j < len(rs) && rs[j] != r {
				if r == '"' && rs[j] == '\\' && j+1 < len(rs) {
					j++
				}
				cur.WriteRune(rs[j])
				j++
			}
			i = j
			inWord = true
		case r == '>':
			// "2>" and "&>": the descriptor is part of the operator.
			if s := cur.String(); inWord && (s == "&" || strings.Trim(s, "0123456789") == "") {
				cur.Reset()
				inWord = false
			}
			flush()
			for i+1 < len(rs) && (rs[i+1] == '>' || rs[i+1] == '|') {
				i++
			}
			words = append(words, ">")
		case r == ';' || r == '&' || r == '|' || r == '\n' || r == '(' || r == ')':
			if r == '&' && i+1 < len(rs) && rs[i+1] == '>' {
				cur.WriteRune(r)
				inWord = true
				continue
			}
			endSeg()
		case r == ' ' || r == '\t' || r == '\r':
			flush()
		default:
			cur.WriteRune(r)
			inWord = true
		}
	}
	endSeg()
	return segs
}

// shellTargets are what a Bash command writes, as far as can be told
// without running it: files it redirects into or tees to, and the
// folders of committing git commands.
func shellTargets(cmd, cwd, home string) (files, gitDirs []string) {
	dir := cwd
	resolve := func(p, base string) string {
		if p == "~" || strings.HasPrefix(p, "~/") {
			p = filepath.Join(home, strings.TrimPrefix(p, "~"))
		}
		if !filepath.IsAbs(p) {
			p = filepath.Join(base, p)
		}
		return filepath.Clean(p)
	}
	unknown := func(p string) bool { return p == "" || strings.ContainsAny(p, "$`") }
	for _, w := range shellWords(cmd) {
		for i := 0; i+1 < len(w); i++ {
			if w[i] == ">" && !strings.HasPrefix(w[i+1], "&") && !unknown(w[i+1]) {
				files = append(files, resolve(w[i+1], dir))
			}
		}
		// The command itself: skip VAR=value and wrappers.
		k := 0
		for k < len(w) && (strings.Contains(w[k], "=") && !strings.HasPrefix(w[k], "=") || w[k] == "env" || w[k] == "sudo" || w[k] == "command" || w[k] == "exec" || w[k] == "nohup" || w[k] == "time") {
			k++
		}
		if k >= len(w) {
			continue
		}
		name, args := filepath.Base(w[k]), w[k+1:]
		switch name {
		case "cd":
			if len(args) > 0 && !unknown(args[0]) && args[0] != "-" {
				dir = resolve(args[0], dir)
			} else if len(args) == 0 && home != "" {
				dir = home
			}
		case "tee":
			for _, a := range args {
				if a == ">" {
					break
				}
				if !strings.HasPrefix(a, "-") && !unknown(a) {
					files = append(files, resolve(a, dir))
				}
			}
		case "git", "git.exe":
			at := dir
			for i := 0; i < len(args); i++ {
				a := args[i]
				switch {
				case a == "-C" && i+1 < len(args):
					if !unknown(args[i+1]) {
						at = resolve(args[i+1], at)
					}
					i++
				case strings.HasPrefix(a, "--work-tree="):
					if v := strings.TrimPrefix(a, "--work-tree="); !unknown(v) {
						at = resolve(v, at)
					}
				case a == "-c" || a == "--git-dir" || a == "--work-tree" || a == "--namespace":
					if a == "--work-tree" && i+1 < len(args) && !unknown(args[i+1]) {
						at = resolve(args[i+1], at)
					}
					i++
				case strings.HasPrefix(a, "-"):
				default:
					if committingGit[a] {
						gitDirs = append(gitDirs, at)
					}
					i = len(args)
				}
			}
		}
	}
	return files, gitDirs
}

// guardCheck says what a tool call would change that a coordinator may
// not ("" if nothing): the file or repository, for the refusal.
func guardCheck(p guardPayload, writable []string, home string) string {
	cwd := p.Cwd
	if cwd == "" {
		cwd, _ = os.Getwd()
	}
	abs := func(f string) string {
		if !filepath.IsAbs(f) {
			f = filepath.Join(cwd, f)
		}
		return filepath.Clean(f)
	}
	switch p.Tool {
	case "Edit", "MultiEdit", "Write", "NotebookEdit":
		f := p.ToolInput.FilePath
		if f == "" {
			f = p.ToolInput.NotebookPath
		}
		if f == "" {
			return ""
		}
		if root, refused := guardedFile(abs(f), writable); refused {
			return fmt.Sprintf("%s %s (in the repository at %s)", p.Tool, abs(f), root)
		}
	case "Bash":
		files, dirs := shellTargets(p.ToolInput.Command, cwd, home)
		for _, d := range dirs {
			if root, refused := guardedRepo(d, writable); refused {
				return fmt.Sprintf("git commit/push in the repository at %s", root)
			}
		}
		for _, f := range files {
			if root, refused := guardedFile(f, writable); refused {
				return fmt.Sprintf("writing %s from Bash (in the repository at %s)", f, root)
			}
		}
	}
	return ""
}

// guardReason is what the coordinator reads when a change is refused.
func guardReason(project, self, what string, writable []string, picks []api.AgentPick) string {
	var b strings.Builder
	fmt.Fprintf(&b, "myco refused %s. You coordinate project %s, and coordinators do not change the code themselves: hand this to a member.\n", what, project)
	fmt.Fprintf(&b, "Find one: myco agent pick --project %s --strict (add --skill <module>), then: myco message send --to <member> --project %s --type task --body \"...\"\n", project, project)
	var names []string
	for _, p := range picks {
		if p.Name == self {
			continue
		}
		s := p.Name
		if p.Reason != "" {
			s += " (" + p.Reason + ")"
		}
		names = append(names, s)
	}
	if len(names) > 0 {
		fmt.Fprintf(&b, "Candidates now: %s.\n", strings.Join(names, "; "))
	}
	fmt.Fprintf(&b, "You may still write: %s. If you really must change it yourself, ask the project's owner to run: myco project coordinator unlock --name %s --agent %s --for 30m", strings.Join(writable, ", "), project, orDefault(self, "<you>"))
	return b.String()
}

// guardNotCoordinatorTTL: how long a session's "not a coordinator" answer
// is kept, so ordinary members' edits ask the hub at most this often.
const guardNotCoordinatorTTL = 5 * time.Minute

func guardCachePath(dir, session string) string {
	return filepath.Join(dir, "state", "coordinator-guard", askingMarkerUnsafe.ReplaceAllString(session, "_"))
}

// coordinatorGuard is the hook: silent when the call may go ahead, Claude
// Code's deny decision with the reason when not. It never fails the call
// for its own errors, except in a runner's coordinator turn, where the
// role is known and only the owner's unlock lets a change through.
func (e *env) coordinatorGuard() {
	b, _ := io.ReadAll(io.LimitReader(e.in.Stdin, 1<<20))
	var p guardPayload
	if json.Unmarshal(b, &p) != nil || (p.Event != "" && p.Event != "PreToolUse") {
		return
	}
	getenv := e.in.Getenv
	project := strings.TrimSpace(getenv(EnvCoordinatorGuard))
	if project == "" && getenv("MYCO_RUNNER_HOLD") == "1" {
		return // a runner's turn it did not mark: not a coordinator's
	}
	writable := coordinatorWritable(getenv)
	what := guardCheck(p, writable, getenv("HOME"))
	if what == "" {
		return
	}
	ctx, cancel := context.WithTimeout(e.in.Ctx, 8*time.Second)
	defer cancel()
	now := time.Now()
	if project != "" {
		// A runner's coordinator turn: its own profile (MYCO_CONFIG).
		var c *client.Client
		var err error
		if e.cfg != nil && e.cfg.Hub != "" && e.cfg.Token != "" {
			c, err = client.New(e.cfg.Hub, e.cfg.Token)
		} else {
			err = fmt.Errorf("no agent profile")
		}
		self := ""
		if e.cfg != nil {
			self = e.cfg.Agent
		}
		if err == nil {
			g, gerr := c.CoordinatorGuard(ctx)
			if gerr == nil && g.Unlocked(project, now) {
				return
			}
			if gerr == nil && g.Agent != "" {
				self = g.Agent
			}
		}
		e.guardDeny(ctx, c, project, self, what, writable)
		return
	}
	session := detectBinding(getenv).SessionID
	if session == "" {
		session = strings.TrimSpace(p.SessionID)
	}
	if session == "" {
		return
	}
	cache := guardCachePath(config.Dir(e.defaultPath), session)
	if fi, err := os.Stat(cache); err == nil && now.Sub(fi.ModTime()) < guardNotCoordinatorTTL {
		return
	}
	member := true
	for _, pr := range e.sessionHookProfiles(session) {
		c, err := client.New(pr.Config.Hub, pr.Config.Token)
		if err != nil {
			continue
		}
		g, err := c.CoordinatorGuard(ctx)
		if err != nil {
			member = false // cannot tell: let it through, ask again next time
			continue
		}
		if !g.Coordinates("") {
			continue
		}
		member = false
		if g.Unlocked("", now) {
			continue
		}
		e.guardDeny(ctx, c, g.Projects[0].Project, g.Agent, what, writable)
		return
	}
	if member {
		if os.MkdirAll(filepath.Dir(cache), 0o700) == nil {
			_ = os.WriteFile(cache, []byte("not a coordinator\n"), 0o600)
		}
	}
}

// guardDeny prints Claude Code's deny decision, with candidates from the
// hub when it answers in time.
func (e *env) guardDeny(ctx context.Context, c *client.Client, project, self, what string, writable []string) {
	var picks []api.AgentPick
	if c != nil {
		pctx, cancel := context.WithTimeout(ctx, 4*time.Second)
		// Members ready now first; anyone in the project when none is.
		for _, strict := range []bool{true, false} {
			if out, err := c.PickAgents(pctx, client.AgentPickFilter{Project: project, Count: 4, Strict: strict}); err == nil && len(out.Candidates) > 0 && !(len(out.Candidates) == 1 && out.Candidates[0].Name == self) {
				picks = out.Candidates
				break
			}
		}
		cancel()
	}
	out := map[string]any{"hookSpecificOutput": map[string]any{
		"hookEventName":            "PreToolUse",
		"permissionDecision":       "deny",
		"permissionDecisionReason": guardReason(project, self, what, writable, picks),
	}}
	b, _ := json.Marshal(out)
	fmt.Fprintln(e.in.Stdout, string(b))
}
