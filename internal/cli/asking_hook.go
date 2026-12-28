package cli

import (
	"bytes"
	"context"
	"encoding/json"
	"fmt"
	"io"
	"os"
	"path/filepath"
	"regexp"
	"runtime"
	"slices"
	"strings"
	"time"

	. "github.com/myco-ai/myco/internal/cli/cmdkit"
	"github.com/myco-ai/myco/internal/client"
	"github.com/myco-ai/myco/internal/config"
	"github.com/myco-ai/myco/internal/runcontext"
)

// askingTools are Claude Code's tools that stop a session until its person
// answers in the session itself.
var askingTools = []string{"AskUserQuestion", "ExitPlanMode"}

// askingHookEvents are the hook events myco installs, and the matcher of
// each ("" for none).
var askingHookEvents = []struct{ event, matcher string }{
	{"PreToolUse", "AskUserQuestion|ExitPlanMode"},
	{"PostToolUse", "AskUserQuestion|ExitPlanMode"},
	{"UserPromptSubmit", ""},
	{"Stop", ""},
}

const askingHookArgs = "agent runtime asking-hook"

func askingHookCommand() *Command {
	return &Command{
		Name:     "asking-hook",
		Summary:  "Claude Code hook: route task questions through myco, report other session prompts",
		Mutating: true,
		Long: `For an unambiguous active myco task sent by the agent's owner in the App, this hook routes
AskUserQuestion and ExitPlanMode to that task's myco question. It waits at most 45 seconds for
an answer bound to that exact question, then returns Claude Code's updatedInput once. A timeout or
unsupported context denies the native dialog and tells Claude how to continue asynchronously.
It never grants permissions from a peer's answer, or changes tool/sandbox permission settings.

Claude Code runs it with the hook's JSON on stdin (PreToolUse and PostToolUse for those two tools,
UserPromptSubmit and Stop to clear it). Outside a task it keeps reporting session-only prompts
for this session's identities, with a four-second network deadline. Non-tool events stay silent.

On Stop it also reports this session's usage limits (at most every five minutes): what the
status line or transcript already has, and, for a claude.ai cloud session whose quota the hub
has not had for 30 minutes, it asks Claude once (at most every 40 minutes; never on the Stop that
follows) to pipe that turn's rate_limit_event to myco agent runtime quota before it stops. Only
usage numbers, times and statuses are sent. In a claude.ai cloud session, confirm in /hooks that
this hook is listed under Stop: the cloud host may not load ~/.claude/settings.json hooks.

myco join sets it up in ~/.claude/settings.json for Claude Code sessions, next to the hooks already
there. --install sets it up; --uninstall removes it (and myco join will not add it again until
--install); --dry-run shows what would change.`,
		Examples: []string{
			"myco agent runtime asking-hook --install",
			"myco agent runtime asking-hook --uninstall --dry-run",
		},
		Flags: []Flag{
			{Name: "install", Kind: Bool, Help: "Set the hooks up in ~/.claude/settings.json"},
			{Name: "uninstall", Kind: Bool, Help: "Remove myco's hooks from ~/.claude/settings.json"},
			{Name: "wait", Kind: String, Default: "45s", Help: "Maximum task-answer wait (positive duration, at most 45s)"},
		},
		Run: handler(func(e *env) error {
			install, uninstall := e.in.Bool("install"), e.in.Bool("uninstall")
			if !install && !uninstall {
				if e.in.Bool("dry-run") {
					return e.dryRun(map[string]any{"action": "asking_hook_event", "changed": false})
				}
				e.askingHook()
				return nil
			}
			if install && uninstall {
				return errorf("invalid_argument", ExitUsage, "pass one of --install or --uninstall", "--install and --uninstall are mutually exclusive")
			}
			dir := config.Dir(e.defaultPath)
			res, err := askingHooksApply(dir, e.in.Getenv, uninstall, true, e.in.Bool("dry-run"))
			if err != nil {
				return err
			}
			if e.in.Bool("dry-run") {
				return e.dryRun(map[string]any{"action": map[bool]string{false: "asking_hook_install", true: "asking_hook_uninstall"}[uninstall],
					"path": res.Path, "command": res.Command, "changed": res.Changed})
			}
			return e.p.Print(map[string]any{"path": res.Path, "command": res.Command, "changed": res.Changed}, func(w io.Writer) {
				switch {
				case !res.Changed:
					fmt.Fprintf(w, "the hooks in %s are already as asked\n", res.Path)
				case uninstall:
					fmt.Fprintf(w, "removed myco's asking hooks from %s (myco join will not add them again)\n", res.Path)
				default:
					fmt.Fprintf(w, "asking hooks set in %s: %s\n", res.Path, res.Command)
				}
			})
		}),
	}
}

// askingHookPayload is the part of Claude Code's hook JSON the hook reads.
type askingHookPayload struct {
	Event     string          `json:"hook_event_name"`
	Tool      string          `json:"tool_name"`
	SessionID string          `json:"session_id"`
	ToolUseID string          `json:"tool_use_id"`
	AgentID   string          `json:"agent_id"`
	ToolInput json.RawMessage `json:"tool_input"`
	// StopHookActive: this Stop follows one a hook blocked.
	StopHookActive bool `json:"stop_hook_active"`
}

// askingHookAction is what an event means: set the question's tool, clear
// it, or nothing (ok false).
func askingHookAction(p askingHookPayload) (tool string, ok bool) {
	switch p.Event {
	case "PreToolUse":
		if slices.Contains(askingTools, p.Tool) {
			return p.Tool, true
		}
	case "PostToolUse":
		if slices.Contains(askingTools, p.Tool) {
			return "", true
		}
	case "UserPromptSubmit", "Stop":
		return "", true
	}
	return "", false
}

// askingHook emits Claude Code decision JSON only for task dialogs. The
// legacy session-state observer stays silent and best effort.
func (e *env) askingHook() {
	b, _ := io.ReadAll(io.LimitReader(e.in.Stdin, 1<<20))
	var p askingHookPayload
	if json.Unmarshal(b, &p) != nil {
		return
	}
	tool, ok := askingHookAction(p)
	if !ok {
		return
	}
	// This session's own identities only: never a profile that merely
	// happens to be alone on this computer.
	session := detectBinding(e.in.Getenv).SessionID
	if session == "" {
		session = strings.TrimSpace(p.SessionID)
	}
	if session == "" {
		return
	}
	if p.Event == "Stop" {
		// After the asking state is cleared: report this session's quota
		// (stop_quota.go), which may ask Claude to report it first.
		defer e.stopQuota(p, session, e.in.Stdout, time.Now())
	}
	marker := askingMarkerPath(config.Dir(e.defaultPath), session)
	if tool == "" {
		// Most turns end with nothing to clear: no network then.
		if _, err := os.Stat(marker); err != nil {
			return
		}
	}
	live := e.sessionHookProfiles(session)
	if len(live) == 0 {
		os.Remove(marker)
		return
	}
	// A task-bound dialog with missing input must be denied by the bridge,
	// not fall back to the session-only prompt observer. Unbound sessions
	// still return false from the bridge and keep their existing behavior.
	if p.Event == "PreToolUse" && e.bridgeAskingTool(p, session, live) {
		return
	}
	ctx, cancel := context.WithTimeout(e.in.Ctx, 4*time.Second)
	defer cancel()
	sent := false
	for _, pr := range live {
		c, err := client.New(pr.Config.Hub, pr.Config.Token)
		if err != nil {
			continue
		}
		if c.SetSessionAsking(ctx, tool) == nil {
			sent = true
		}
	}
	if tool != "" && sent {
		if os.MkdirAll(filepath.Dir(marker), 0o700) == nil {
			_ = os.WriteFile(marker, []byte(tool+"\n"), 0o600)
		}
	} else if tool == "" {
		// Cleared, or the hub is out of reach or too old: either way the
		// next turn need not try again (the hub also clears it when the
		// session waits on its inbox).
		os.Remove(marker)
	}
}

var askingMarkerUnsafe = regexp.MustCompile(`[^A-Za-z0-9_.-]`)

// askingMarkerPath is the file that says this session's question was
// reported, so ending a turn costs nothing when there was none.
func askingMarkerPath(dir, session string) string {
	return filepath.Join(dir, "state", "asking", askingMarkerUnsafe.ReplaceAllString(session, "_"))
}

// askingHookOffPath records that the person removed the hooks: myco join
// then leaves them out.
func askingHookOffPath(dir string) string { return filepath.Join(dir, "state", "asking-hook-off") }

// mycoCommandLine is this binary, by its own path, with args, quoted for
// the shell Claude Code runs hooks and status lines in.
func mycoCommandLine(args string) string {
	exe, err := runcontext.Executable(os.Getenv)
	if err != nil || exe == "" {
		exe = "myco"
	}
	if runtime.GOOS == "windows" {
		return `"` + strings.ReplaceAll(exe, `"`, `\"`) + `" ` + args
	}
	if strings.ContainsAny(exe, " \t'\"$`\\!&|;<>()*?[]{}~#") {
		return "'" + strings.ReplaceAll(exe, "'", `'\''`) + "' " + args
	}
	return exe + " " + args
}

// askingHookCommandLine never fails the hook, even with myco gone.
func askingHookCommandLine() string {
	cmd := mycoCommandLine(askingHookArgs)
	if runtime.GOOS != "windows" {
		cmd += " 2>/dev/null || true"
	}
	return cmd
}

func isAskingHook(cmd string) bool { return strings.Contains(cmd, askingHookArgs) }

type askingHooksResult struct {
	Path, Command string
	Changed       bool
}

// askingHooksApply puts myco's asking hooks in Claude Code's settings (or
// takes them out), keeping every other hook and setting as it was.
// explicit: the person asked (--install clears an earlier --uninstall);
// otherwise (myco join) nothing is added after an --uninstall.
func askingHooksApply(dir string, getenv func(string) string, uninstall, explicit, dry bool) (askingHooksResult, error) {
	path := statusLineSettingsPath(getenv)
	res := askingHooksResult{Path: path, Command: askingHookCommandLine()}
	off := askingHookOffPath(dir)
	if !uninstall && !explicit {
		if _, err := os.Stat(off); err == nil {
			return res, nil
		}
	}
	var add []claudeHookGroup
	if !uninstall {
		for _, ev := range askingHookEvents {
			timeout := 10
			if ev.event == "PreToolUse" {
				timeout = 60 // includes the bounded answer wait and setup/read-back
			}
			add = append(add, claudeHookGroup{Event: ev.event, Matcher: ev.matcher, Command: res.Command, Timeout: timeout})
		}
	}
	changed, err := mergeClaudeHooks(path, isAskingHook, add, dry)
	res.Changed = changed
	if err != nil || dry {
		return res, err
	}
	if uninstall {
		if err := os.MkdirAll(filepath.Dir(off), 0o700); err != nil {
			return res, err
		}
		return res, os.WriteFile(off, []byte("removed with myco agent runtime asking-hook --uninstall\n"), 0o600)
	}
	if explicit {
		os.Remove(off)
	}
	return res, nil
}

// claudeHookGroup is one hook myco puts in Claude Code's settings.
type claudeHookGroup struct {
	Event, Matcher, Command string
	Timeout                 int
}

// mergeClaudeHooks takes myco's hooks (ours) out of Claude Code's settings
// at path, wherever they are (an older myco's path, a changed matcher),
// then adds add, keeping every other hook and setting as it was. It
// reports whether the hooks changed; dry writes nothing.
func mergeClaudeHooks(path string, ours func(string) bool, add []claudeHookGroup, dry bool) (bool, error) {
	doc, err := readClaudeSettings(path)
	if err != nil {
		return false, err
	}
	hooks := map[string][]map[string]any{}
	if raw, ok := doc["hooks"]; ok && len(bytes.TrimSpace(raw)) > 0 && string(raw) != "null" {
		if err := json.Unmarshal(raw, &hooks); err != nil {
			return false, errorf("invalid_config", ExitUsage, "fix the hooks in "+path, "cannot read the hooks in %s: %v", path, err)
		}
	}
	before, _ := json.Marshal(hooks)
	for event, groups := range hooks {
		var keep []map[string]any
		for _, g := range groups {
			list, _ := g["hooks"].([]any)
			var rest []any
			for _, h := range list {
				if m, ok := h.(map[string]any); ok {
					if c, _ := m["command"].(string); ours(c) {
						continue
					}
				}
				rest = append(rest, h)
			}
			if len(rest) == 0 && len(list) > 0 {
				continue
			}
			if len(rest) != len(list) {
				g["hooks"] = rest
			}
			keep = append(keep, g)
		}
		if len(keep) == 0 {
			delete(hooks, event)
		} else {
			hooks[event] = keep
		}
	}
	for _, a := range add {
		g := map[string]any{"hooks": []any{map[string]any{"type": "command", "command": a.Command, "timeout": a.Timeout}}}
		if a.Matcher != "" {
			g["matcher"] = a.Matcher
		}
		hooks[a.Event] = append(hooks[a.Event], g)
	}
	after, _ := json.Marshal(hooks)
	changed := !bytes.Equal(before, after)
	if dry || !changed {
		return changed, nil
	}
	if len(hooks) == 0 {
		delete(doc, "hooks")
	} else {
		doc["hooks"] = after
	}
	return changed, writeClaudeSettings(path, doc)
}

// ensureAskingHooks puts the asking hooks back for a Claude Code session
// that joined: a cloud container built afresh has lost ~/.claude, and
// inbox wait is what such a session runs next. Quiet; nothing after
// --uninstall.
func (e *env) ensureAskingHooks() {
	b := detectBinding(e.in.Getenv)
	if (b.Harness != "claude" && b.Harness != "claude-cloud") || len(e.sessionHookProfiles(b.SessionID)) == 0 {
		return
	}
	_, _ = askingHooksApply(config.Dir(e.defaultPath), e.in.Getenv, false, false, false)
	_, _ = coordinatorGuardApply(config.Dir(e.defaultPath), e.in.Getenv, false, false, false)
}

// sessionHookProfiles are the live identities of session: those saved for
// it, and the profile this command was pointed at (MYCO_CONFIG, as in a
// runner's turn) when it is that session's.
func (e *env) sessionHookProfiles(session string) []config.Profile {
	if session == "" {
		return nil
	}
	var out []config.Profile
	ok := func(c *config.Config) bool {
		return c != nil && c.SessionID == session && c.Token != "" && c.Replaced == "" && c.Hub != ""
	}
	for _, pr := range config.SessionProfiles(config.ProfilesDir(e.defaultPath), session) {
		if ok(pr.Config) {
			out = append(out, pr)
		}
	}
	if e.cfgPath != "" && ok(e.cfg) && !slices.ContainsFunc(out, func(p config.Profile) bool { return p.Path == e.cfgPath }) {
		out = append(out, config.Profile{Path: e.cfgPath, Config: e.cfg})
	}
	return out
}
