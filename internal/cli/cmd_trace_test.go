package cli

import (
	"context"
	"encoding/json"
	"io"
	"log/slog"
	"os"
	"path/filepath"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/myco-ai/myco/internal/api"
	"github.com/myco-ai/myco/internal/cli/cmdkit"
	"github.com/myco-ai/myco/internal/client"
	"github.com/myco-ai/myco/internal/config"
)

type followHub struct {
	mu     sync.Mutex
	events []api.TraceEvent
	to     []string // the task of each event
	open   bool
	closed map[string]bool // tasks closed although open is set
	last   int
}

func (h *followHub) PostTrace(_ context.Context, id string, events []api.TraceEvent) error {
	h.mu.Lock()
	defer h.mu.Unlock()
	h.events = append(h.events, events...)
	for range events {
		h.to = append(h.to, id)
	}
	return nil
}

func (h *followHub) TaskOpen(_ context.Context, id string) (bool, int, bool, error) {
	h.mu.Lock()
	defer h.mu.Unlock()
	return h.open && !h.closed[id], h.last, false, nil
}

func (h *followHub) close(id string) {
	h.mu.Lock()
	defer h.mu.Unlock()
	if h.closed == nil {
		h.closed = map[string]bool{}
	}
	h.closed[id] = true
}

func (h *followHub) tasks() []string {
	h.mu.Lock()
	defer h.mu.Unlock()
	return append([]string(nil), h.to...)
}

func (h *followHub) kinds() []string {
	h.mu.Lock()
	defer h.mu.Unlock()
	var out []string
	for _, ev := range h.events {
		out = append(out, ev.Kind)
	}
	return out
}

// Lines as Claude Code writes them to its session file.
const (
	sessionOld      = `{"type":"assistant","message":{"content":[{"type":"text","text":"before the task"}]}}`
	sessionThinking = `{"type":"assistant","message":{"content":[{"type":"thinking","thinking":"read the handler first"}]}}`
	sessionTool     = `{"type":"assistant","message":{"content":[{"type":"tool_use","id":"t1","name":"Bash","input":{"command":"go test ./..."}}]}}`
	sessionResult   = `{"type":"user","message":{"content":[{"type":"tool_result","tool_use_id":"t1","content":"ok"}]}}`
)

func TestFollowTraceUploadsNewSessionLines(t *testing.T) {
	dir := t.TempDir()
	file := filepath.Join(dir, "session.jsonl")
	if err := os.WriteFile(file, []byte(sessionOld+"\n"), 0o600); err != nil {
		t.Fatal(err)
	}
	e := &env{cfg: &config.Config{Agent: "me"}, defaultPath: filepath.Join(dir, "config.yaml")}
	hub := &followHub{open: true, last: 4}
	done := make(chan int, 1)
	go func() {
		n, err := e.followTrace(context.Background(), hub, "t1", file, followLimits{total: time.Minute}, false, slog.New(slog.NewTextHandler(io.Discard, nil)))
		if err != nil {
			t.Error(err)
		}
		done <- n
	}()
	// Written after it started, the second line in two pieces.
	time.Sleep(200 * time.Millisecond)
	f, _ := os.OpenFile(file, os.O_APPEND|os.O_WRONLY, 0o600)
	f.WriteString(sessionThinking + "\n" + sessionTool[:40])
	f.Sync()
	time.Sleep(1500 * time.Millisecond)
	f.WriteString(sessionTool[40:] + "\n" + sessionResult + "\n")
	f.Close()
	deadline := time.Now().Add(5 * time.Second)
	for len(hub.kinds()) < 3 && time.Now().Before(deadline) {
		time.Sleep(100 * time.Millisecond)
	}
	if got := strings.Join(hub.kinds(), ","); got != "thinking,tool,tool_result" {
		t.Fatalf("steps uploaded: %s (the line from before the task must not be)", got)
	}
	hub.mu.Lock()
	first := hub.events[0].Seq
	hub.mu.Unlock()
	if first != 5 {
		t.Fatalf("steps continue after the hub's last one (4), got seq %d", first)
	}
	// Another task takes over this session: the follower stops.
	if err := os.WriteFile(e.followMarker(), []byte("t2"), 0o600); err != nil {
		t.Fatal(err)
	}
	select {
	case n := <-done:
		if n != 3 {
			t.Fatalf("steps: %d", n)
		}
	case <-time.After(followCheckEvery + 5*time.Second):
		t.Fatal("the follower did not stop when another task took over")
	}
}

func TestStartFollowerOnlyForSessionsWithoutARunner(t *testing.T) {
	e := &env{cfg: &config.Config{Agent: "me"}, defaultPath: filepath.Join(t.TempDir(), "config.yaml")}
	for name, env := range map[string]map[string]string{
		"under a runner": {"MYCO_MESSAGE_ID": "msg_1", "CLAUDE_CODE_SESSION_ID": "s"},
		"turned off":     {"MYCO_NO_TRACE_FOLLOW": "1", "CLAUDE_CODE_SESSION_ID": "s"},
		"no session":     {},
	} {
		e.in = invocationWithEnv(env)
		if got := e.startFollower("t1"); got != "" {
			t.Fatalf("%s: started a follower for %s", name, got)
		}
	}
}

func invocationWithEnv(env map[string]string) *cmdkit.Invocation {
	return &cmdkit.Invocation{Getenv: func(k string) string { return env[k] }}
}

func TestStepsOfPicksTheCLIByFile(t *testing.T) {
	codexLine := []byte(`{"type":"response_item","payload":{"type":"message","role":"assistant","content":[{"type":"output_text","text":"hi"}]}}`)
	if evs := stepsOf("/x/.codex/sessions/2026/11/14/rollout-2026-11-14T08-00-00-t.jsonl")(codexLine); len(evs) != 1 || evs[0].Text != "hi" {
		t.Fatalf("codex: %+v", evs)
	}
	if evs := stepsOf("/x/.claude/projects/p/s.jsonl")([]byte(sessionThinking)); len(evs) != 1 || evs[0].Kind != "thinking" {
		t.Fatalf("claude: %+v", evs)
	}
}

func discardLog() *slog.Logger { return slog.New(slog.NewTextHandler(io.Discard, nil)) }

func appendLine(t *testing.T, file, line string) {
	t.Helper()
	f, err := os.OpenFile(file, os.O_APPEND|os.O_WRONLY, 0o600)
	if err != nil {
		t.Fatal(err)
	}
	defer f.Close()
	if _, err := f.WriteString(line + "\n"); err != nil {
		t.Fatal(err)
	}
}

func waitUntil(t *testing.T, what string, ok func() bool) {
	t.Helper()
	deadline := time.Now().Add(10 * time.Second)
	for !ok() {
		if time.Now().After(deadline) {
			t.Fatalf("timed out waiting: %s", what)
		}
		time.Sleep(50 * time.Millisecond)
	}
}

func fastFollowChecks(t *testing.T) {
	check, beat, alive := followCheckEvery, followBeat, followAlive
	followCheckEvery, followBeat, followAlive = 200*time.Millisecond, 100*time.Millisecond, 400*time.Millisecond
	t.Cleanup(func() { followCheckEvery, followBeat, followAlive = check, beat, alive })
}

// A coordinator holds task A, acks a small task B (the follower moves to B),
// and B is answered: the follower goes back to A, which is still open.
func TestFollowTraceGoesBackToTheTaskItLeft(t *testing.T) {
	fastFollowChecks(t)
	dir := t.TempDir()
	file := filepath.Join(dir, "session.jsonl")
	if err := os.WriteFile(file, nil, 0o600); err != nil {
		t.Fatal(err)
	}
	e := &env{cfg: &config.Config{Agent: "me"}, defaultPath: filepath.Join(dir, "config.yaml")}
	marker := e.followMarker()
	_ = os.MkdirAll(filepath.Dir(marker), 0o700)
	if err := os.WriteFile(marker, []byte("A"), 0o600); err != nil { // A was followed before
		t.Fatal(err)
	}
	hub := &followHub{open: true}
	done := make(chan int, 1)
	go func() {
		n, _ := e.followTrace(context.Background(), hub, "B", file, followLimits{}, false, discardLog())
		done <- n
	}()
	waitUntil(t, "B takes over", func() bool { b, _ := os.ReadFile(marker); return string(b) == "B" })
	if got := readFollowStack(marker); len(got) != 1 || got[0] != "A" {
		t.Fatalf("task to go back to: %v", got)
	}
	appendLine(t, file, sessionThinking)
	waitUntil(t, "a step for B", func() bool { return len(hub.tasks()) == 1 })
	hub.close("B")
	waitUntil(t, "back to A", func() bool { b, _ := os.ReadFile(marker); return string(b) == "A" })
	appendLine(t, file, sessionTool)
	waitUntil(t, "a step for A", func() bool { return len(hub.tasks()) == 2 })
	if got := strings.Join(hub.tasks(), ","); got != "B,A" {
		t.Fatalf("steps went to %s", got)
	}
	if got := readFollowStack(marker); len(got) != 0 {
		t.Fatalf("A is current, nothing left to go back to: %v", got)
	}
	// A closes too, with nothing left: the follower stops.
	hub.close("A")
	select {
	case n := <-done:
		if n != 2 {
			t.Fatalf("steps: %d", n)
		}
	case <-time.After(5 * time.Second):
		t.Fatal("the follower did not stop once every task it followed closed")
	}
}

// A task left for another that has closed since is not gone back to.
func TestFollowTraceSkipsClosedTasksWhenGoingBack(t *testing.T) {
	fastFollowChecks(t)
	dir := t.TempDir()
	file := filepath.Join(dir, "session.jsonl")
	_ = os.WriteFile(file, nil, 0o600)
	e := &env{cfg: &config.Config{Agent: "me"}, defaultPath: filepath.Join(dir, "config.yaml")}
	marker := e.followMarker()
	_ = os.MkdirAll(filepath.Dir(marker), 0o700)
	_ = os.WriteFile(marker, []byte("C"), 0o600)
	writeFollowStack(marker, []string{"A"})
	hub := &followHub{open: true, closed: map[string]bool{"C": true}}
	done := make(chan struct{})
	go func() {
		_, _ = e.followTrace(context.Background(), hub, "B", file, followLimits{}, false, discardLog())
		close(done)
	}()
	waitUntil(t, "B takes over", func() bool { b, _ := os.ReadFile(marker); return string(b) == "B" })
	if got := strings.Join(readFollowStack(marker), ","); got != "C,A" {
		t.Fatalf("stack: %s", got)
	}
	hub.close("B")
	waitUntil(t, "back to A past closed C", func() bool { b, _ := os.ReadFile(marker); return string(b) == "A" })
	hub.close("A")
	select {
	case <-done:
	case <-time.After(5 * time.Second):
		t.Fatal("the follower did not stop")
	}
}

// With no overall limit, a follower stops once the session file stays the
// same for the idle limit: the session has ended.
func TestFollowTraceStopsWhenTheSessionGoesQuiet(t *testing.T) {
	dir := t.TempDir()
	file := filepath.Join(dir, "session.jsonl")
	_ = os.WriteFile(file, nil, 0o600)
	e := &env{cfg: &config.Config{Agent: "me"}, defaultPath: filepath.Join(dir, "config.yaml")}
	done := make(chan struct{})
	go func() {
		_, _ = e.followTrace(context.Background(), &followHub{open: true}, "t1", file, followLimits{idle: 1500 * time.Millisecond}, false, discardLog())
		close(done)
	}()
	time.Sleep(700 * time.Millisecond)
	appendLine(t, file, sessionThinking) // growth pushes the idle stop back
	select {
	case <-done:
		t.Fatal("stopped although the session file grew")
	case <-time.After(1200 * time.Millisecond):
	}
	select {
	case <-done:
	case <-time.After(5 * time.Second):
		t.Fatal("the follower did not stop once the session went quiet")
	}
}

func TestFollowingNowNeedsAFreshMarkerForTheTask(t *testing.T) {
	fastFollowChecks(t)
	e := &env{cfg: &config.Config{Agent: "me"}, defaultPath: filepath.Join(t.TempDir(), "config.yaml")}
	if e.followingNow("A") {
		t.Fatal("no marker")
	}
	marker := e.followMarker()
	_ = os.MkdirAll(filepath.Dir(marker), 0o700)
	_ = os.WriteFile(marker, []byte("A"), 0o600)
	if !e.followingNow("A") || e.followingNow("B") {
		t.Fatal("a fresh marker names the task followed")
	}
	old := time.Now().Add(-time.Minute)
	_ = os.Chtimes(marker, old, old)
	if e.followingNow("A") {
		t.Fatal("a stale marker: its follower has stopped")
	}
}

// A steer delivered for a task the session holds starts a follower for it
// once; not for a task it never acked, not under a runner, not when
// turned off.
func TestResumeFollowersOnSteer(t *testing.T) {
	hub := newHub(t)
	dir := t.TempDir()
	alicePath := filepath.Join(dir, "alice.yaml")
	alice := &harnessT{t, map[string]string{"MYCO_HUB": hub, "MYCO_ADMIN_TOKEN": "admin-token-123456", "MYCO_CONFIG": alicePath}}
	bob := &harnessT{t, map[string]string{"MYCO_HUB": hub, "MYCO_ADMIN_TOKEN": "admin-token-123456", "MYCO_CONFIG": filepath.Join(dir, "bob.yaml")}}
	if code, _, e := alice.run("agent", "register", "--name", "alice"); code != 0 {
		t.Fatalf("register alice: %s", e)
	}
	if code, _, e := bob.run("agent", "register", "--name", "bob"); code != 0 {
		t.Fatalf("register bob: %s", e)
	}
	send := func(body string) string {
		code, out, e := bob.run("message", "send", "--to", "alice", "--body", body, "--format", "json")
		if code != 0 {
			t.Fatalf("send: %s", e)
		}
		var m struct {
			ID      string `json:"id"`
			Message struct {
				ID string `json:"id"`
			} `json:"message"`
		}
		_ = json.Unmarshal([]byte(out), &m)
		if m.ID == "" {
			m.ID = m.Message.ID
		}
		if m.ID == "" {
			t.Fatalf("no id in %s", out)
		}
		return m.ID
	}
	held, unacked := send("big job"), send("not started")
	if code, _, e := alice.run("inbox", "pull"); code != 0 {
		t.Fatalf("pull: %s", e)
	}
	for _, verb := range []string{"ack", "hold"} {
		if code, _, e := alice.run("message", verb, "--id", held, "--format", "json"); code != 0 {
			t.Fatalf("%s: %s", verb, e)
		}
	}
	for _, id := range []string{held, unacked} {
		if code, _, e := bob.run("message", "steer", "--id", id, "--body", "also this"); code != 0 {
			t.Fatalf("steer: %s", e)
		}
	}
	cfg, err := config.Load(alicePath)
	if err != nil {
		t.Fatal(err)
	}
	c, err := client.New(hub, cfg.Token)
	if err != nil {
		t.Fatal(err)
	}
	msgs, err := c.Pull(context.Background(), 10, 0)
	if err != nil {
		t.Fatal(err)
	}
	steers := 0
	for _, m := range msgs {
		if m.Type == "steer" {
			steers++
		}
	}
	if steers != 2 {
		t.Fatalf("steers pulled: %d of %+v", steers, msgs)
	}

	file := filepath.Join(dir, "session.jsonl")
	var launched []string
	findSessionFile, launchFollower = func(func(string) string) string { return file }, func(e *env, id, _ string) bool {
		launched = append(launched, id)
		return true
	}
	t.Cleanup(func() { findSessionFile, launchFollower = sessionFile, (*env).launchFollower })

	e := &env{cfg: cfg, cfgPath: alicePath, defaultPath: filepath.Join(dir, "config.yaml")}
	for name, vars := range map[string]map[string]string{
		"under a runner": {"MYCO_MESSAGE_ID": "msg_1"},
		"turned off":     {"MYCO_NO_TRACE_FOLLOW": "1"},
	} {
		e.in = invocationWithEnv(vars)
		if got := e.resumeFollowers(context.Background(), c, msgs); len(got) != 0 || len(launched) != 0 {
			t.Fatalf("%s: followed %v, launched %v", name, got, launched)
		}
	}
	e.in = invocationWithEnv(map[string]string{})
	if got := e.resumeFollowers(context.Background(), c, msgs); len(got) != 1 || got[0] != held || len(launched) != 1 {
		t.Fatalf("followed %v, launched %v (want only the held task %s)", got, launched, held)
	}
	// Its follower is running now (a fresh marker): not started again.
	marker := e.followMarker()
	_ = os.MkdirAll(filepath.Dir(marker), 0o700)
	_ = os.WriteFile(marker, []byte(held), 0o600)
	if got := e.resumeFollowers(context.Background(), c, msgs); len(got) != 1 || len(launched) != 1 {
		t.Fatalf("followed %v, launched %v: a second follower", got, launched)
	}
}
