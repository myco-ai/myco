package claude

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"runtime"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/myco-ai/myco/internal/domain"
	"github.com/myco-ai/myco/internal/harness"
	"github.com/myco-ai/myco/internal/mcp"
	"github.com/myco-ai/myco/internal/processwatch"
)

// A CLI fixture, not a model: it understands the same newline protocol and
// reports every user delivery separately from process starts/control messages.
func liveFixture(t *testing.T) (*claude, harness.Request, string) {
	t.Helper()
	if runtime.GOOS == "windows" {
		t.Skip("POSIX CLI fixture")
	}
	dir := t.TempDir()
	t.Setenv("CLAUDE_CONFIG_DIR", dir)
	t.Setenv("HOME", dir)
	t.Setenv("CLAUDE_CODE_SESSION_ID", "")
	t.Setenv("MYCO_TRACE_DIR", "")
	binary := filepath.Join(dir, "claude")
	script := `#!/bin/sh
stream=0
sid=session-one
prev=
for arg in "$@"; do
 case "$prev" in --input-format) [ "$arg" = stream-json ] && stream=1;; --resume) sid="$arg";; --settings|--mcp-config) printf 'file:%s\n' "$arg" >> "$TEST_LOG";; esac
 prev="$arg"
done
printf 'start:%s:%s\n' "$$" "$stream" >> "$TEST_LOG"
if [ "$stream" = 0 ]; then
 cat >/dev/null
 printf 'oneshot\n' >> "$TEST_LOG"
 printf '{"type":"result","session_id":"%s","result":"fallback"}\n' "$sid"
 exit
fi
count=0
native=0
while IFS= read -r line; do
 case "$line" in
 *'"subtype":"initialize"'*)
  [ "$TEST_MODE" = unsupported ] && exit 2
  printf '{"type":"control_response","response":{"subtype":"success","request_id":"myco-init","response":{}}}\n'
  if [ "$TEST_MODE" = stale ]; then
   printf '%s\n' '{"type":"assistant","session_id":"stale-session","message":{"content":[{"type":"text","text":"stale hook output"}]}}'
   printf '%s\n' '{"type":"control_response","response":{"subtype":"success","request_id":"prepared-marker","response":{}}}'
  fi
  ;;
 *'"type":"control_response"'*)
  if [ "$TEST_MODE" = native ]; then
   printf 'native-response:%s\n' "$line" >> "$TEST_LOG"
   if [ "$native" = 1 ]; then
    native=2
    printf '%s\n' '{"type":"control_request","request_id":"native-2","request":{"subtype":"can_use_tool","tool_name":"Bash","tool_use_id":"tool-2","input":{"command":"echo fixture retry","dangerouslyDisableSandbox":true},"permission_suggestions":[{"type":"setMode","mode":"bypassPermissions"}]}}'
   else
    printf '{"type":"result","session_id":"%s","result":"continued after decision"}\n' "$sid"
   fi
  fi
  ;;
 *'"subtype":"interrupt"'*) printf 'interrupt\n' >> "$TEST_LOG"; exit;;
 *'"type":"user"'*)
  printf 'user:%s\n' "$MYCO_MESSAGE_ID" >> "$TEST_LOG"
  if [ "$TEST_MODE" = native ]; then
   native=1
   printf '%s\n' '{"type":"control_request","request_id":"native-1","request":{"subtype":"can_use_tool","tool_name":"Bash","tool_use_id":"tool-1","input":{"command":"echo fixture"}}}'
   continue
  fi
  if [ "$TEST_MODE" = crash ]; then exit 3; fi
  if [ "$TEST_MODE" = escaped ]; then "$TEST_HELPER_BIN" -test.run=^TestLiveEscapedPipeHelper$; fi
  if [ "$TEST_MODE" = secret ]; then
   printf '{"type":"assistant","session_id":"%s","message":{"content":[{"type":"text","text":"private-access"}]}}\n' "$sid"
   printf '{"type":"result","result":"private-access","session_id":"%s"}\n' "$sid"
   continue
  fi
  if [ "$TEST_MODE" = wait ] || [ "$TEST_MODE" = stale ]; then printf 'waiting\n' >> "$TEST_LOG"; continue; fi
  if [ "$count" = 0 ]; then printf '{"type":"system","subtype":"init","session_id":"%s"}\n' "$sid"; fi
  count=$((count + 1))
  printf '{"type":"stream_event","event":{"type":"message_start","message":{"id":"m%s"}}}\n' "$count"
  printf '{"type":"stream_event","event":{"type":"content_block_delta","index":0,"delta":{"type":"text_delta","text":"answer%s"}}}\n' "$count"
  printf '{"type":"assistant","session_id":"%s","message":{"content":[{"type":"text","text":"answer%s"}]}}\n' "$sid" "$count"
  if [ "$TEST_MODE" = cost ]; then
   printf '{"type":"result","result":"answer%s","session_id":"%s","total_cost_usd":0.%02d,"usage":{"input_tokens":5,"output_tokens":3}}\n' "$count" "$sid" "$((count * 25))"
  elif [ "$TEST_MODE" = error ]; then printf '{"type":"result","is_error":true,"result":"failure","session_id":"%s"}\n' "$sid"; else printf '{"type":"result","result":"answer%s","session_id":"%s"}\n' "$count" "$sid"; fi
  ;;
 esac
done
`
	if err := os.WriteFile(binary, []byte(script), 0700); err != nil {
		t.Fatal(err)
	}
	h, err := New(harness.Options{Binary: binary})
	if err != nil {
		t.Fatal(err)
	}
	c := h.(*claude)
	t.Cleanup(c.Close)
	log := filepath.Join(dir, "log")
	return c, harness.Request{Workdir: dir, Prompt: "first\nsecond", Access: harness.AccessWorkspace, Env: []string{"TEST_LOG=" + log, "MYCO_MESSAGE_ID=task-one"}}, log
}
func logText(t *testing.T, path string) string {
	t.Helper()
	b, e := os.ReadFile(path)
	if e != nil {
		t.Fatal(e)
	}
	return string(b)
}
func fixtureRun(t *testing.T, c *claude, req harness.Request) harness.Result {
	t.Helper()
	ctx, stop := context.WithTimeout(context.Background(), 5*time.Second)
	defer stop()
	r, e := c.Run(ctx, req)
	if e != nil {
		t.Fatal(e)
	}
	return r
}

func preparedProcess(t *testing.T, c *claude, req harness.Request) *liveProcess {
	t.Helper()
	cfg, err := c.liveConfig(context.Background(), req)
	if err != nil {
		t.Fatal(err)
	}
	c.mu.Lock()
	p := c.live[cfg.slot]
	c.mu.Unlock()
	if p == nil {
		t.Fatal("prepared process missing")
	}
	return p
}

func TestLivePrepareHandoffAndTurnExit(t *testing.T) {
	c, req, log := liveFixture(t)
	var stages []string
	var events []harness.Event
	req.OnTiming = func(s string) { stages = append(stages, s) }
	req.OnEvent = func(e harness.Event) { events = append(events, e) }
	ctx, cancel := context.WithCancel(context.Background())
	if e := c.Prepare(ctx, req); e != nil {
		t.Fatal(e)
	}
	cancel()
	first := preparedProcess(t, c, req)
	if strings.Contains(logText(t, log), "user:") {
		t.Fatal("preparation started a turn")
	}
	r := fixtureRun(t, c, req)
	if r.Output != "answer1" {
		t.Fatal(r)
	}
	select {
	case <-first.exited:
	default:
		t.Fatal("successful turn returned before reaping")
	}
	c.mu.Lock()
	retained := len(c.live)
	gates := len(c.gates)
	c.mu.Unlock()
	if retained != 0 || gates != 0 {
		t.Fatal("turn retained its transport or gate")
	}
	req.SessionID = r.SessionID
	r = fixtureRun(t, c, req)
	if r.Output != "answer1" {
		t.Fatal("later turn reused a finished process", r)
	}
	text := logText(t, log)
	if strings.Count(text, "start:") != 2 || strings.Count(text, "user:") != 2 {
		t.Fatal(text)
	}
	counts := map[string]int{}
	for _, s := range stages {
		counts[s]++
	}
	if counts["process_started"] != 2 || counts["first_cli_event"] != 2 || counts["claude_process_reused"] != 1 || counts["first_model_event"] != 2 || counts["session_announced"] != 2 {
		t.Fatal(counts)
	}
	if len(events) == 0 || events[0].Kind != "delta" || events[0].Text != "answer1" {
		t.Fatal(events)
	}
	c.Close()
	if _, e := c.Run(context.Background(), req); !errors.Is(e, errLiveClosed) {
		t.Fatal("closed harness ran again", e)
	}
}

func TestLiveConfigurationChangesReplaceSessionWriter(t *testing.T) {
	for _, change := range []string{"environment", "provider", "model", "effort", "access", "directories", "mcp", "settings", "mcp-file", "global-mcp", "project-mcp", "owner"} {
		t.Run(change, func(t *testing.T) {
			c, req, log := liveFixture(t)
			req.SessionID = "existing"
			req.Provider = &harness.ProviderSettings{Env: map[string]string{"ANTHROPIC_AUTH_TOKEN": "private-before"}}
			req.MCP = []mcp.Server{{Definition: domain.MCPDefinition{Name: "test", Transport: "http", URL: "https://example.invalid/mcp", Auth: "none"}, Headers: map[string]string{"Authorization": "private-before"}}}
			if e := c.Prepare(context.Background(), req); e != nil {
				t.Fatal(e)
			}
			c.mu.Lock()
			old := c.live[req.SessionID]
			c.mu.Unlock()
			ctx := context.Background()
			switch change {
			case "environment":
				req.Env = append(req.Env, "MYCO_MESSAGE_ID=task-two")
			case "provider":
				req.Provider.Env["ANTHROPIC_AUTH_TOKEN"] = "private-after"
			case "model":
				req.Model = "test-selection"
			case "effort":
				req.Effort = "high"
			case "access":
				req.Access = harness.AccessReadonly
			case "directories":
				req.ExtraDirs = []string{t.TempDir()}
			case "mcp":
				req.MCP[0].Headers["Authorization"] = "private-after"
			case "settings":
				if e := os.WriteFile(filepath.Join(req.Workdir, "settings.json"), []byte(`{"env":{"SETTING":"changed"}}`), 0600); e != nil {
					t.Fatal(e)
				}
			case "mcp-file":
				if e := os.WriteFile(filepath.Join(req.Workdir, ".mcp.json"), []byte(`{"mcpServers":{"changed":{}}}`), 0600); e != nil {
					t.Fatal(e)
				}
			case "global-mcp":
				if e := os.WriteFile(filepath.Join(req.Workdir, ".claude.json"), []byte(`{"mcpServers":{"changed":{"command":"test"}}}`), 0600); e != nil {
					t.Fatal(e)
				}
			case "project-mcp":
				b, _ := json.Marshal(map[string]any{"projects": map[string]any{req.Workdir: map[string]any{"mcpServers": map[string]any{"changed": map[string]any{"command": "test"}}}}})
				if e := os.WriteFile(filepath.Join(req.Workdir, ".claude.json"), b, 0600); e != nil {
					t.Fatal(e)
				}
			case "owner":
				ctx = processwatch.WithOwner(ctx, nil, processwatch.Owner{Agent: "different"})
			}
			ctx, cancel := context.WithTimeout(ctx, 5*time.Second)
			defer cancel()
			r, e := c.Run(ctx, req)
			if e != nil || r.Output != "answer1" {
				t.Fatal(r, e)
			}
			select {
			case <-old.exited:
			default:
				t.Fatal("replacement overlapped old writer")
			}
			text := logText(t, log)
			if strings.Count(text, "start:") != 2 {
				t.Fatal(text)
			}
			if strings.Contains(text, "private-") {
				t.Fatal("credential in diagnostic log")
			}
		})
	}
}

func TestLiveProviderFilesLastUntilTurnExit(t *testing.T) {
	c, req, log := liveFixture(t)
	req.Provider = &harness.ProviderSettings{Env: map[string]string{"ANTHROPIC_AUTH_TOKEN": "private"}}
	req.MCP = []mcp.Server{{Definition: domain.MCPDefinition{Name: "test", Transport: "http", URL: "https://example.invalid/mcp", Auth: "none"}}}
	if e := c.Prepare(context.Background(), req); e != nil {
		t.Fatal(e)
	}
	var files []string
	for _, line := range strings.Split(logText(t, log), "\n") {
		if p, ok := strings.CutPrefix(line, "file:"); ok {
			files = append(files, p)
			if _, e := os.Stat(p); e != nil {
				t.Fatal(e)
			}
		}
	}
	if len(files) != 2 {
		t.Fatal(files)
	}
	fixtureRun(t, c, req)
	if strings.Count(logText(t, log), "file:") != 2 {
		t.Fatal("Prepare to Run rewrote configuration")
	}
	for _, p := range files {
		if _, e := os.Stat(p); !os.IsNotExist(e) {
			t.Fatal("private configuration survived its turn", e)
		}
	}
}

func TestLiveAbandonedPrepareExpiresButLeaseStaysAlive(t *testing.T) {
	c, req, _ := liveFixture(t)
	c.idleTimeout = 20 * time.Millisecond
	req.SessionID = "existing"
	if e := c.Prepare(context.Background(), req); e != nil {
		t.Fatal(e)
	}
	p := preparedProcess(t, c, req)
	select {
	case <-p.exited:
	case <-time.After(2 * time.Second):
		t.Fatal("unused preparation retained")
	}
	if e := c.Prepare(context.Background(), req); e != nil {
		t.Fatal(e)
	}
	unlock, e := c.sessionGate(context.Background(), req.SessionID)
	if e != nil {
		t.Fatal(e)
	}
	defer unlock()
	cfg, e := c.liveConfig(context.Background(), req)
	if e != nil {
		t.Fatal(e)
	}
	p, release, e := c.acquireLive(context.Background(), req, cfg)
	if e != nil {
		t.Fatal(e)
	}
	defer release()
	select {
	case <-p.done:
		t.Fatal("leased preparation was expired")
	case <-time.After(50 * time.Millisecond):
	}
}

func TestLiveDoesNotReplayAfterDispatch(t *testing.T) {
	for _, mode := range []string{"crash", "error", "wait"} {
		t.Run(mode, func(t *testing.T) {
			c, req, log := liveFixture(t)
			req.Env = append(req.Env, "TEST_MODE="+mode)
			ctx, cancel := context.WithCancel(context.Background())
			defer cancel()
			done := make(chan error, 1)
			go func() { _, err := c.Run(ctx, req); done <- err }()
			if mode == "wait" {
				deadline := time.NewTimer(3 * time.Second)
				defer deadline.Stop()
				tick := time.NewTicker(time.Millisecond)
				defer tick.Stop()
				waiting := false
				for !waiting {
					select {
					case <-deadline.C:
						t.Fatal("CLI did not receive turn")
					case <-tick.C:
						b, _ := os.ReadFile(log)
						waiting = strings.Contains(string(b), "waiting")
					}
				}
				cancel()
			}
			select {
			case err := <-done:
				if err == nil {
					t.Fatal("failed turn succeeded")
				}
				if mode == "wait" && !errors.Is(err, context.Canceled) {
					t.Fatal(err)
				}
			case <-time.After(8 * time.Second):
				t.Fatal("turn did not stop")
			}
			text := logText(t, log)
			if strings.Count(text, "user:") != 1 || strings.Count(text, "start:") != 1 || strings.Contains(text, "oneshot") {
				t.Fatal(text)
			}
			c.mu.Lock()
			n := len(c.live)
			c.mu.Unlock()
			if n != 0 {
				t.Fatal("failed process retained")
			}
		})
	}
}
func TestLiveUnsupportedFallsBackBeforeUserDelivery(t *testing.T) {
	c, req, log := liveFixture(t)
	req.Env = append(req.Env, "TEST_MODE=unsupported")
	r := fixtureRun(t, c, req)
	if r.Output != "fallback" {
		t.Fatal(r)
	}
	text := logText(t, log)
	if strings.Contains(text, "user:") || strings.Count(text, "oneshot") != 1 {
		t.Fatal(text)
	}
}
func TestLiveForkAndCustomArgsStayOneShot(t *testing.T) {
	for _, kind := range []string{"fork", "args"} {
		t.Run(kind, func(t *testing.T) {
			c, req, log := liveFixture(t)
			if kind == "fork" {
				req.Fork = true
				req.SessionID = "parent"
			} else {
				c.opts.Args = []string{"--custom-profile"}
			}
			ctx, cancel := context.WithTimeout(context.Background(), 3*time.Second)
			defer cancel()
			_ = c.Prepare(ctx, req)
			_, _ = c.Run(ctx, req)
			text := logText(t, log)
			if !strings.Contains(text, "oneshot") || strings.Contains(text, "start:") && strings.HasSuffix(strings.Split(text, "\n")[0], ":1") {
				t.Fatal(text)
			}
		})
	}
}
func TestLiveSerializesConcurrentTurns(t *testing.T) {
	c, req, log := liveFixture(t)
	req.SessionID = "existing"
	var wg sync.WaitGroup
	results := make(chan string, 2)
	for i := 0; i < 2; i++ {
		wg.Add(1)
		go func() {
			defer wg.Done()
			ctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
			defer cancel()
			r, e := c.Run(ctx, req)
			if e != nil {
				results <- e.Error()
			} else {
				results <- r.Output
			}
		}()
	}
	wg.Wait()
	close(results)
	seen := map[string]bool{}
	for r := range results {
		seen[r] = true
	}
	if len(seen) != 1 || !seen["answer1"] {
		t.Fatal(seen)
	}
	if strings.Count(logText(t, log), "start:") != 2 {
		t.Fatal("each serialized turn needs its own process")
	}
}

func TestLiveEquivalentEnvironmentAndObserversKeepPreparation(t *testing.T) {
	c, req, log := liveFixture(t)
	req.Env = append(req.Env, "TEST_EFFECTIVE=old", "TEST_EFFECTIVE=final")
	if e := c.Prepare(context.Background(), req); e != nil {
		t.Fatal(e)
	}
	req.Env = []string{req.Env[1], req.Env[0], "TEST_EFFECTIVE=final"}
	req.OnEvent = func(harness.Event) {}
	r := fixtureRun(t, c, req)
	if r.Output != "answer1" || strings.Count(logText(t, log), "start:") != 1 {
		t.Fatal("equivalent preparation not reused")
	}
}

func TestLiveChangedInheritedEnvironmentRebuilds(t *testing.T) {
	c, req, log := liveFixture(t)
	if e := c.Prepare(context.Background(), req); e != nil {
		t.Fatal(e)
	}
	t.Setenv("MYCO_LIVE_TEST_CONTEXT", "changed")
	fixtureRun(t, c, req)
	if strings.Count(logText(t, log), "start:") != 2 {
		t.Fatal("inherited environment ignored")
	}
}
func TestLiveCancelledPrepareDoesNotPoisonLaterRun(t *testing.T) {
	c, req, log := liveFixture(t)
	ctx, cancel := context.WithCancel(context.Background())
	cancel()
	if e := c.Prepare(ctx, req); !errors.Is(e, context.Canceled) {
		t.Fatal(e)
	}
	fixtureRun(t, c, req)
	if strings.Count(logText(t, log), "start:") != 1 {
		t.Fatal("cancelled Prepare started a process")
	}
}

func TestLiveRedactsPrivateOverlayFromResultsAndEvents(t *testing.T) {
	c, req, _ := liveFixture(t)
	req.Env = append(req.Env, "TEST_MODE=secret")
	req.MCP = []mcp.Server{{Definition: domain.MCPDefinition{Name: "test", Transport: "http", URL: "https://example.invalid/mcp", Auth: "oauth"}, Headers: map[string]string{"Authorization": "Bearer private-access"}}}
	var events []harness.Event
	req.OnEvent = func(e harness.Event) { events = append(events, e) }
	r := fixtureRun(t, c, req)
	if r.Output != "[redacted]" {
		t.Fatal("result not scrubbed")
	}
	for _, e := range events {
		if strings.Contains(e.Text, "private-access") {
			t.Fatal("private credential in live event")
		}
	}
}
func TestLiveForkReapsCachedParentBeforeOneShot(t *testing.T) {
	c, req, log := liveFixture(t)
	req.SessionID = "parent"
	if e := c.Prepare(context.Background(), req); e != nil {
		t.Fatal(e)
	}
	req.Fork = true
	c.mu.Lock()
	parent := c.live[req.SessionID]
	c.mu.Unlock()
	// The fixture intentionally returns its parent ID, which the fork guard rejects.
	_, err := c.Run(context.Background(), req)
	if err == nil {
		t.Fatal("fork guard missing")
	}
	select {
	case <-parent.exited:
	default:
		t.Fatal("parent writer overlapped fork")
	}
	if strings.Count(logText(t, log), "oneshot") != 1 {
		t.Fatal("fork did not use one-shot path")
	}
}

func TestLiveColdResumeWithoutCostCheckpointDoesNotChargeHistory(t *testing.T) {
	for _, observeFirst := range []bool{true, false} {
		t.Run(fmt.Sprint(observeFirst), func(t *testing.T) {
			c, req, _ := liveFixture(t)
			req.Env = append(req.Env, "TEST_MODE=cost")
			var usage []harness.Event
			observe := func(e harness.Event) {
				if e.Kind == "usage" {
					usage = append(usage, e)
				}
			}
			if observeFirst {
				req.OnEvent = observe
			}
			r := fixtureRun(t, c, req)
			req.SessionID = r.SessionID
			req.OnEvent = observe
			fixtureRun(t, c, req)
			want := 1
			if observeFirst {
				want = 2
			}
			if len(usage) != want {
				t.Fatal(usage)
			}
			for i, e := range usage {
				wantCost := 0.0
				if observeFirst && i == 0 {
					wantCost = 0.25
				}
				if e.CostUSD != wantCost || e.InputTokens != 5 || e.OutputTokens != 3 {
					t.Fatalf("unknown resume baseline charged history or changed tokens: %+v", e)
				}
			}
		})
	}
}

func TestLiveTaintedPreparationFallsBackBeforeDispatch(t *testing.T) {
	c, req, log := liveFixture(t)
	req.Env = append(req.Env, "TEST_MODE=stale")
	if err := c.Prepare(context.Background(), req); err != nil {
		t.Fatal(err)
	}
	p := preparedProcess(t, c, req)
	// Wait for the reader's explicit rejection, not a wall-clock sleep.
	ctx, cancel := context.WithTimeout(context.Background(), time.Second)
	defer cancel()
	for !p.tainted.Load() {
		select {
		case <-ctx.Done():
			t.Fatal("pre-turn output was not rejected")
		case <-time.After(time.Millisecond):
		}
	}
	if !p.tainted.Load() {
		t.Fatal("unsolicited output did not taint preparation")
	}
	var events []harness.Event
	req.OnEvent = func(e harness.Event) { events = append(events, e) }
	result, err := c.Run(context.Background(), req)
	if err != nil || result.Output != "fallback" {
		t.Fatal(result, err)
	}
	for _, e := range events {
		if strings.Contains(e.Text, "stale hook") {
			t.Fatal("pre-turn output leaked", e)
		}
	}
	raw := logText(t, log)
	if strings.Contains(raw, "user:") || strings.Count(raw, "oneshot") != 1 {
		t.Fatal("tainted candidate received or replayed a user prompt", raw)
	}
	select {
	case <-p.exited:
	default:
		t.Fatal("tainted writer not reaped")
	}
}
