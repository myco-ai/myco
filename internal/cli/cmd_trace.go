package cli

import (
	"bufio"
	"context"
	"fmt"
	"io"
	"log/slog"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"time"

	"github.com/myco-ai/myco/internal/api"
	. "github.com/myco-ai/myco/internal/cli/cmdkit"
	"github.com/myco-ai/myco/internal/client"
	"github.com/myco-ai/myco/internal/config"
	"github.com/myco-ai/myco/internal/harness"
	"github.com/myco-ai/myco/internal/harness/claude"
	"github.com/myco-ai/myco/internal/harness/codex"
	"github.com/myco-ai/myco/internal/runner"
)

// A session that receives with inbox wait is not started by a runner, so
// nothing reports what it does while it works on a task. Its agent CLI
// writes every step to a session file anyway (Claude Code:
// ~/.claude/projects/<project>/<session>.jsonl); myco trace follow reads the
// new lines of that file and uploads them as the task's steps, the same live
// view a runner gives. myco message ack starts it in the background, and so
// does a steer delivered for a task the session holds or works on (inbox
// pull, inbox wait): a session that lives on one held task gets steers, not
// new tasks, and must not go dark after its first follower ends.
//
// A follower follows the session's current task. It stops when that task
// closes (and no task it took over from is still open), when another task
// takes over the session, or when the session file has not grown for
// --idle (the session has ended). A task taken over is remembered; when the
// task that took over closes, the follower goes back to it if it is still
// open (a coordinator acks a small task while it holds a big one).

// followCheckEvery is how often a follower asks the hub whether its task is
// still open. Whether another task took over the session is read from a
// local file every second.
var followCheckEvery = 15 * time.Second

// followBeat is how often a follower touches its marker file to say it is
// alive; one not touched for followAlive has stopped.
var (
	followBeat  = 10 * time.Second
	followAlive = 4 * followBeat
)

// followStackMax caps the tasks remembered to go back to.
const followStackMax = 8

func traceCommands() *Command {
	follow := &Command{
		Name:    "follow",
		Summary: "Upload what this session does to a task as its steps, from the session's own file",
		Long: `For a session that receives with myco inbox wait (no runner reports its steps): reads the new
lines of the session file its agent CLI writes (Claude Code from CLAUDE_CODE_SESSION_ID, Codex
from CODEX_THREAD_ID)
and uploads them to the task, so its sender sees thoughts, commands and results live, as for a
runner. myco message ack starts it in the background, and so does a steer that myco inbox pull or
myco inbox wait delivers for a task this session acked or holds (unless one already follows it);
you rarely run it yourself.
It follows the session's current task: when another task is acked in this session it moves to
that one, and when that one is answered or failed it goes back to the task it left if that is
still open. It stops when its task is answered or failed with none to go back to, when the
session file has not grown for --idle (the session has ended), or after --for if set
(MYCO_TRACE_FOLLOW_FOR; default: no limit). Set MYCO_NO_TRACE_FOLLOW=1 to turn the automatic
start off. Sessions a runner wakes never start one: the runner reports their steps.`,
		Examples: []string{"myco trace follow --id msg_abc123"},
		Flags: []Flag{
			{Name: "id", Kind: String, Required: true, Help: "The task (acked by this agent)"},
			{Name: "file", Kind: String, Help: "The session file (default: found from the session)"},
			{Name: "for", Kind: Duration, Default: "0s", Env: "MYCO_TRACE_FOLLOW_FOR", Help: "Stop after this long (0: no limit; it still stops when its task closes or the session goes quiet)"},
			{Name: "idle", Kind: Duration, Default: "2h", Help: "Stop when the session file has not grown for this long (0: never)"},
			{Name: "from-start", Kind: Bool, Help: "Read the file from its start, not from its current end"},
		},
		Run: handler(func(e *env) error {
			if err := e.in.Require("id"); err != nil {
				return err
			}
			id := e.in.String("id")
			file := e.in.String("file")
			if file == "" {
				file = sessionFile(e.in.Getenv)
			}
			if file == "" {
				return errorf("not_found", ExitNotFound, "pass --file, or run it inside a Claude Code or Codex session", "no session file found for this session")
			}
			if e.in.Bool("dry-run") {
				return e.dryRun(map[string]any{"action": "trace_follow", "task": id, "file": file})
			}
			c, err := e.agentClient()
			if err != nil {
				return err
			}
			n, err := e.followTrace(e.in.Ctx, &hubTask{c: c}, id, file, followLimits{total: e.in.Duration("for"), idle: e.in.Duration("idle")}, e.in.Bool("from-start"), slog.New(slog.NewTextHandler(e.in.Stderr, nil)))
			if err != nil {
				return err
			}
			return e.p.Print(map[string]any{"task": id, "file": file, "steps": n}, func(w io.Writer) {
				fmt.Fprintf(w, "followed %s: %d steps uploaded\n", id, n)
			})
		}),
	}
	return (&Command{Name: "trace", Summary: "A task's steps, as its sender sees them live"}).Add(follow)
}

// sessionFile is this session's file, "" if the agent CLI keeps none we
// read: Claude Code (CLAUDE_CODE_SESSION_ID) or Codex (CODEX_THREAD_ID).
func sessionFile(getenv func(string) string) string {
	if getenv == nil {
		return ""
	}
	if f := claude.TranscriptPath(getenv("CLAUDE_CODE_SESSION_ID")); f != "" {
		return f
	}
	return codex.TranscriptPath(getenv("CODEX_THREAD_ID"))
}

// stepsOf picks how to read a session file's lines: a Codex rollout file,
// else Claude Code's.
func stepsOf(file string) func([]byte) []harness.Event {
	if strings.HasPrefix(filepath.Base(file), "rollout-") {
		return codex.TranscriptEvents
	}
	return claude.TranscriptEvents
}

// tracePoster is what a follower needs from the hub.
type tracePoster interface {
	runner.TraceUploader
	TaskOpen(ctx context.Context, id string) (open bool, lastStep int, e2e bool, err error)
}

// hubTask is tracePoster over a hub client.
type hubTask struct {
	c       *client.Client
	counted map[string]bool
}

func (h *hubTask) PostTrace(ctx context.Context, id string, events []api.TraceEvent) error {
	return h.c.PostTrace(ctx, id, events)
}

// TaskOpen says whether the task is still open; the first call for a task
// also says the last step the hub has for it (a follower started again, or
// going back to a task, continues after it).
func (h *hubTask) TaskOpen(ctx context.Context, id string) (bool, int, bool, error) {
	m, err := h.c.GetMessage(ctx, id)
	if err != nil {
		return false, 0, false, err
	}
	open := m.Status == "queued" || m.Status == "delivered" || m.Status == "acked" || m.Status == "held"
	last := 0
	if !h.counted[id] {
		if h.counted == nil {
			h.counted = map[string]bool{}
		}
		h.counted[id] = true
		if t, err := h.c.Trace(ctx, id, 0); err == nil {
			for _, ev := range t.Events {
				last = max(last, ev.Seq)
			}
		}
	}
	return open, last, m.E2E, nil
}

// followLimits bound a follower: total is the longest it runs (0: no
// limit), idle how long the session file may stay the same before it stops
// (0: no limit).
type followLimits struct {
	total, idle time.Duration
}

// followTrace uploads the session's new steps to task id until it closes
// (then it goes back to a task it took over from that is still open),
// another task takes over this session, the context ends, the session file
// stays the same for lim.idle, or lim.total passes.
func (e *env) followTrace(ctx context.Context, c tracePoster, id, file string, lim followLimits, fromStart bool, log *slog.Logger) (int, error) {
	open, after, e2e, err := c.TaskOpen(ctx, id)
	if err != nil {
		return 0, err
	}
	if !open || e2e { // closed already, or its content must not reach the hub
		return 0, nil
	}
	f, err := os.Open(file)
	if err != nil {
		return 0, err
	}
	defer f.Close()
	offset := int64(0)
	if !fromStart {
		if offset, err = f.Seek(0, io.SeekEnd); err != nil {
			return 0, err
		}
	}
	marker := e.followMarker()
	e.takeOverFollow(id)
	parse := stepsOf(file)
	tr := runner.NewTracer(ctx, c, id, runner.TraceFull, after, log)
	defer func() { tr.Close() }()

	// (turns it wakes for only to keep listening are left out)
	var gate turnGate
	steps := 0
	now := time.Now()
	var end time.Time
	if lim.total > 0 {
		end = now.Add(lim.total)
	}
	tick := time.NewTicker(time.Second)
	defer tick.Stop()
	lastCheck, lastBeat, lastGrowth := now, now, now
	var partial []byte
	for {
		// The new complete lines since offset.
		if _, err := f.Seek(offset, io.SeekStart); err == nil {
			r := bufio.NewReaderSize(f, 1<<20)
			for {
				line, err := r.ReadBytes('\n')
				offset += int64(len(line))
				if len(line) > 0 {
					lastGrowth = time.Now()
				}
				if err != nil { // no newline yet: keep it for the next read
					partial = append(partial, line...)
					break
				}
				if len(partial) > 0 {
					line = append(partial, line...)
					partial = nil
				}
				for _, ev := range parse(line) {
					for _, ev := range gate.add(ev) {
						tr.Add(ev)
						steps++
					}
				}
			}
		}
		if !end.IsZero() && time.Now().After(end) {
			return steps, nil
		}
		if lim.idle > 0 && time.Since(lastGrowth) > lim.idle {
			return steps, nil // the session has ended or stopped
		}
		if marker != "" {
			if b, err := os.ReadFile(marker); err == nil && strings.TrimSpace(string(b)) != id {
				return steps, nil // another task took over this session
			}
			if time.Since(lastBeat) >= followBeat {
				lastBeat = time.Now()
				_ = os.Chtimes(marker, lastBeat, lastBeat)
			}
		}
		if time.Since(lastCheck) >= followCheckEvery {
			lastCheck = time.Now()
			if open, _, _, err := c.TaskOpen(ctx, id); err == nil && !open {
				next, nextAfter := e.followBack(ctx, c)
				if next == "" {
					return steps, nil
				}
				// Back to the task this one took over from: the same file
				// and place in it, the steps now go to that task.
				tr.Close()
				log.Info("trace follow: back to the task left for another", "from", id, "to", next)
				id = next
				tr = runner.NewTracer(ctx, c, id, runner.TraceFull, nextAfter, log)
			}
		}
		select {
		case <-ctx.Done():
			return steps, nil
		case <-tick.C:
		}
	}
}

// takeOverFollow makes id the session's current task: the task followed
// until now, if another, is remembered to go back to.
func (e *env) takeOverFollow(id string) {
	marker := e.followMarker()
	if marker == "" {
		return
	}
	_ = os.MkdirAll(filepath.Dir(marker), 0o700)
	stack := readFollowStack(marker)
	if b, err := os.ReadFile(marker); err == nil {
		if prev := strings.TrimSpace(string(b)); prev != "" && prev != id {
			stack = append([]string{prev}, stack...)
		}
	}
	writeFollowStack(marker, without(stack, id))
	_ = os.WriteFile(marker, []byte(id), 0o600)
}

// followBack picks the newest task left for another that is still open and
// makes it the current one; "" when there is none. Tasks found closed are
// forgotten.
func (e *env) followBack(ctx context.Context, c tracePoster) (string, int) {
	marker := e.followMarker()
	if marker == "" {
		return "", 0
	}
	stack := readFollowStack(marker)
	for len(stack) > 0 {
		next := stack[0]
		stack = stack[1:]
		open, after, e2e, err := c.TaskOpen(ctx, next)
		if err != nil || !open || e2e {
			continue
		}
		writeFollowStack(marker, stack)
		_ = os.WriteFile(marker, []byte(next), 0o600)
		return next, after
	}
	writeFollowStack(marker, nil)
	return "", 0
}

// readFollowStack reads the tasks to go back to, newest first. They are kept
// next to the marker, not in it: a follower of an older version compares
// the whole marker with its task.
func readFollowStack(marker string) []string {
	b, err := os.ReadFile(marker + ".prev")
	if err != nil {
		return nil
	}
	var out []string
	for _, l := range strings.Split(string(b), "\n") {
		if l = strings.TrimSpace(l); l != "" {
			out = append(out, l)
		}
	}
	return out
}

func writeFollowStack(marker string, stack []string) {
	seen := map[string]bool{}
	var keep []string
	for _, id := range stack {
		if !seen[id] && len(keep) < followStackMax {
			seen[id] = true
			keep = append(keep, id)
		}
	}
	if len(keep) == 0 {
		_ = os.Remove(marker + ".prev")
		return
	}
	_ = os.WriteFile(marker+".prev", []byte(strings.Join(keep, "\n")+"\n"), 0o600)
}

func without(ids []string, id string) []string {
	out := ids[:0:0]
	for _, x := range ids {
		if x != id {
			out = append(out, x)
		}
	}
	return out
}

// followingNow says whether a follower of this session is alive and
// follows task id now.
func (e *env) followingNow(id string) bool {
	marker := e.followMarker()
	if marker == "" {
		return false
	}
	st, err := os.Stat(marker)
	if err != nil || time.Since(st.ModTime()) > followAlive {
		return false
	}
	b, err := os.ReadFile(marker)
	return err == nil && strings.TrimSpace(string(b)) == id
}

// followMarker names the task this agent's session works on now.
func (e *env) followMarker() string {
	if e.cfg == nil || e.cfg.Agent == "" {
		return ""
	}
	return filepath.Join(config.Dir(e.defaultPath), "state", e.cfg.Agent+".following")
}

// followerFile is the session file a follower would read, "" when none is
// started: a runner reports this run's steps itself, it is turned off, or
// the CLI keeps no file we read.
func (e *env) followerFile() string {
	g := e.in.Getenv
	if g == nil || g("MYCO_MESSAGE_ID") != "" || g("MYCO_NO_TRACE_FOLLOW") == "1" {
		return ""
	}
	return findSessionFile(g)
}

// findSessionFile and launchFollower are replaced in tests.
var (
	findSessionFile = sessionFile
	launchFollower  = (*env).launchFollower
)

// resumeFollowers starts a follower for each task a delivered steer is
// for, when this session acked or holds that task and none follows it
// now: a session that stays on one held task (a coordinator) gets steers,
// not new tasks, and its work on them would show nowhere. It returns the
// tasks now followed. Best effort, like the start on ack.
func (e *env) resumeFollowers(ctx context.Context, c *client.Client, msgs []api.Message) []string {
	if e.followerFile() == "" {
		return nil
	}
	var out []string
	seen := map[string]bool{}
	for _, m := range msgs {
		if m.Type != "steer" || m.ReplyTo == "" || seen[m.ReplyTo] {
			continue
		}
		seen[m.ReplyTo] = true
		if e.followingNow(m.ReplyTo) {
			out = append(out, m.ReplyTo)
			continue
		}
		t, err := c.GetMessage(ctx, m.ReplyTo)
		if err != nil || t.Type != "task" || t.E2E || (t.Status != "acked" && t.Status != "held") {
			continue
		}
		if e.cfg != nil && e.cfg.Agent != "" && t.To != e.cfg.Agent {
			continue
		}
		if e.startFollower(t.ID) != "" {
			out = append(out, t.ID)
		}
	}
	return out
}

// startFollower runs `myco trace follow` for task id in the background, for
// a session no runner reports. Best effort: an ack never fails because of it.
func (e *env) startFollower(id string) string {
	file := e.followerFile()
	if file == "" {
		return ""
	}
	if e.followingNow(id) {
		return file // already followed: one follower per task
	}
	if !launchFollower(e, id, file) {
		return ""
	}
	return file
}

// launchFollower starts `myco trace follow` for id in the background.
func (e *env) launchFollower(id, file string) bool {
	bin, err := os.Executable()
	if err != nil {
		return false
	}
	cmd := exec.Command(bin, "trace", "follow", "--id", id, "--file", file, "--format", "json")
	cmd.Env = append(os.Environ(), "MYCO_CONFIG="+e.cfgPath)
	if logPath := filepath.Join(config.Dir(e.defaultPath), "logs", "trace-follow.log"); os.MkdirAll(filepath.Dir(logPath), 0o700) == nil {
		if lf, err := os.OpenFile(logPath, os.O_CREATE|os.O_APPEND|os.O_WRONLY, 0o600); err == nil {
			cmd.Stdout, cmd.Stderr = lf, lf
			defer lf.Close()
		}
	}
	detachProcess(cmd)
	if err := cmd.Start(); err != nil {
		return false
	}
	_ = cmd.Process.Release()
	return true
}
