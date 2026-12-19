package codex

import (
	"bufio"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/myco-ai/myco/internal/harness"
)

// A native Go test subprocess speaks the protocol on stdio. No shell, account,
// actual Codex, network, MCP installation or model request is involved.
func TestMain(m *testing.M) {
	if len(os.Args) > 1 && os.Args[1] == "background-environment-child" {
		_ = os.WriteFile(os.Args[2]+".ready", []byte("ready"), 0600)
		deadline := time.Now().Add(10 * time.Second)
		for time.Now().Before(deadline) {
			if _, err := os.Stat(os.Args[2] + ".gate"); err == nil {
				if err := os.WriteFile(os.Args[2]+".tmp", []byte(os.Getenv("MYCO_MESSAGE_ID")), 0600); err != nil {
					os.Exit(2)
				}
				if err := os.Rename(os.Args[2]+".tmp", os.Args[2]); err != nil {
					os.Exit(2)
				}
				os.Exit(0)
			}
			time.Sleep(time.Millisecond)
		}
		os.Exit(1)
	}
	if len(os.Args) > 1 && os.Args[1] == "--version" {
		if gate := os.Getenv("TEST_CODEX_VERSION_READY"); gate != "" {
			if _, err := os.Stat(gate); err != nil {
				os.Exit(1)
			}
		}
		fmt.Println("codex-cli 0.173.0")
		os.Exit(0)
	}
	if len(os.Args) > 1 && (os.Args[1] == "app-server" || os.Args[1] == "exec") {
		fakeAppServer()
		os.Exit(0)
	}
	os.Exit(m.Run())
}
func fakeAppServer() {
	if len(os.Args) > 4 && os.Args[2] == "generate-json-schema" {
		dir := os.Args[4]
		_ = os.MkdirAll(filepath.Join(dir, "v2"), 0700)
		_ = os.WriteFile(filepath.Join(dir, "v2", "ThreadForkParams.json"), []byte(`{"properties":{"ephemeral":{"type":"boolean"}}}`), 0600)
		return
	}

	mode := os.Getenv("TEST_CODEX_MODE")
	log := func(method string, params json.RawMessage) {
		if path := os.Getenv("TEST_CODEX_LOG"); path != "" {
			f, e := os.OpenFile(path, os.O_CREATE|os.O_WRONLY|os.O_APPEND, 0600)
			if e == nil {
				b, _ := json.Marshal(map[string]any{"method": method, "params": params, "message": os.Getenv("MYCO_MESSAGE_ID"), "token": os.Getenv("MYCO_TOKEN")})
				_, _ = f.Write(append(b, '\n'))
				f.Close()
			}
		}
	}
	if os.Args[1] == "exec" {
		log("exec", nil)
		fmt.Println(`{"type":"thread.started","thread_id":"exec-session"}`)
		fmt.Println(`{"type":"item.completed","item":{"type":"agent_message","text":"exec fallback"}}`)
		return
	}
	log("process", nil)
	if mode == "old" {
		return
	}
	var writeMu sync.Mutex
	send := func(x any) { writeMu.Lock(); defer writeMu.Unlock(); _ = json.NewEncoder(os.Stdout).Encode(x) }
	response := func(id json.RawMessage, x any) { send(map[string]any{"id": id, "result": x}) }
	notify := func(method string, p any) { send(map[string]any{"method": method, "params": p}) }
	var mu sync.Mutex
	count := 0
	turns := map[string]int{}
	stops := map[string]chan struct{}{}
	loadedEnv := map[string]map[string]string{}
	closing := map[string]bool{}
	sc := bufio.NewScanner(os.Stdin)
	sc.Buffer(make([]byte, 4096), 16<<20)
	for sc.Scan() {
		var msg rpcMessage
		if json.Unmarshal(sc.Bytes(), &msg) != nil {
			continue
		}
		if len(msg.ID) > 0 && msg.Method == "" {
			log("answer", msg.Result)
			if mode == "native-approval" {
				notify("item/completed", map[string]any{"threadId": "thread-1", "turnId": "turn-1", "item": map[string]any{"id": "done", "type": "agentMessage", "text": "continued after decision"}})
				notify("turn/completed", map[string]any{"threadId": "thread-1", "turn": map[string]any{"id": "turn-1", "status": "completed"}})
			}
			continue
		}
		log(msg.Method, msg.Params)
		var p struct {
			ThreadID string                     `json:"threadId"`
			Cwd      string                     `json:"cwd"`
			Config   map[string]json.RawMessage `json:"config"`
			Input    []struct{ Text string }    `json:"input"`
		}
		_ = json.Unmarshal(msg.Params, &p)
		switch msg.Method {
		case "initialize":
			if gate := os.Getenv("TEST_CODEX_INIT_GATE"); gate != "" {
				for {
					if _, err := os.Stat(gate); err == nil {
						break
					}
					time.Sleep(time.Millisecond)
				}
			}
			response(msg.ID, map[string]any{"userAgent": "fake-codex"})
		case "initialized":
		case "config/read":
			policy := map[string]any{"set": map[string]string{"USER_SETTING": "preserved"}}
			switch os.Getenv("TEST_CODEX_POLICY") {
			case "none", "core":
				policy["inherit"] = os.Getenv("TEST_CODEX_POLICY")
			case "exclude":
				policy["exclude"] = []string{"MYCO_*"}
			case "include":
				policy["include_only"] = []string{"PATH"}
			case "set-routing":
				policy["set"] = map[string]string{"MYCO_MESSAGE_ID": "user-policy"}
			}
			config := map[string]any{"shell_environment_policy": policy}
			if os.Getenv("TEST_CODEX_MANAGED_ASIDE") == "1" {
				config["mcp_servers"] = map[string]any{"managed": map[string]any{"command": "never"}}
			}
			if summary := os.Getenv("TEST_CODEX_SUMMARY"); summary != "" {
				config["model_reasoning_summary"] = summary
			}
			response(msg.ID, map[string]any{"config": config})
		case "thread/unsubscribe":
			if mode == "unload-timeout" {
				response(msg.ID, map[string]any{})
				continue
			}
			if mode == "unload-error" {
				send(map[string]any{"id": msg.ID, "error": rpcFailure{Code: -32600, Message: "cannot close"}})
				continue
			}
			mu.Lock()
			closing[p.ThreadID] = true
			mu.Unlock()
			if mode == "closed-before-response" {
				mu.Lock()
				delete(loadedEnv, p.ThreadID)
				delete(closing, p.ThreadID)
				mu.Unlock()
				notify("thread/closed", map[string]any{"threadId": p.ThreadID})
				response(msg.ID, map[string]any{})
			} else {
				response(msg.ID, map[string]any{})
				go func(id string) {
					time.Sleep(30 * time.Millisecond)
					mu.Lock()
					delete(loadedEnv, id)
					delete(closing, id)
					mu.Unlock()
					log("closed", json.RawMessage(fmt.Sprintf(`{"threadId":%q}`, id)))
					notify("thread/closed", map[string]any{"threadId": id})
				}(p.ThreadID)
			}
		case "thread/start", "thread/fork", "thread/resume":
			mu.Lock()
			if closing[p.ThreadID] {
				mu.Unlock()
				send(map[string]any{"id": msg.ID, "error": rpcFailure{Code: -32600, Message: "thread is closing"}})
				continue
			}
			id := p.ThreadID
			if msg.Method != "thread/resume" {
				count++
				id = fmt.Sprintf("thread-%d-%d", os.Getpid(), count)
				if mode == "native-approval" {
					id = "thread-1"
				}
			}
			if loadedEnv[id] == nil {
				var env map[string]string
				_ = json.Unmarshal(p.Config["shell_environment_policy.set"], &env)
				if env == nil {
					env = map[string]string{"MYCO_MESSAGE_ID": os.Getenv("MYCO_MESSAGE_ID")}
				}
				loadedEnv[id] = env
			}
			mu.Unlock()
			if mode == "slow-resume" && msg.Method == "thread/resume" {
				time.Sleep(500 * time.Millisecond)
			}
			path := filepath.Join(os.Getenv("CODEX_HOME"), "sessions", "2026", "12", "01", "rollout-test-"+id+".jsonl")
			response(msg.ID, map[string]any{"thread": map[string]any{"id": id, "path": path}, "model": "fixture-model"})
		case "turn/start":
			mu.Lock()
			envData, _ := json.Marshal(loadedEnv[p.ThreadID])
			mu.Unlock()
			log("tool_env", envData)
			if mode == "ambiguous" {
				os.Exit(0)
			}
			if mode == "busy-after-dispatch" {
				send(map[string]any{"id": msg.ID, "error": rpcFailure{Code: -32600, Message: "thread already has an active writer"}})
				continue
			}
			mu.Lock()
			turns[p.ThreadID]++
			n := turns[p.ThreadID]
			stop := make(chan struct{})
			stops[p.ThreadID] = stop
			mu.Unlock()
			turnID := fmt.Sprintf("turn-%d", n)
			response(msg.ID, map[string]any{"turn": map[string]any{"id": turnID, "status": "inProgress"}})
			if mode == "native-approval" {
				send(map[string]any{"id": "native-1", "method": "item/commandExecution/requestApproval", "params": map[string]any{"threadId": p.ThreadID, "turnId": turnID, "itemId": "command-1", "command": "echo fixture", "cwd": p.Cwd, "reason": "retry outside sandbox", "availableDecisions": []string{"accept", "decline"}, "proposedExecpolicyAmendment": []string{"echo"}}})
				continue
			}
			text := ""
			if len(p.Input) > 0 {
				text = p.Input[0].Text
			}
			if text == "background" {
				binary, _ := os.Executable()
				child := exec.Command(binary, "background-environment-child", os.Getenv("TEST_CODEX_BACKGROUND"))
				child.Env = os.Environ()
				mu.Lock()
				for k, v := range loadedEnv[p.ThreadID] {
					child.Env = append(child.Env, k+"="+v)
				}
				mu.Unlock()
				if child.Start() == nil {
					go func() { _ = child.Wait() }()
				}
			}
			go func(thread, tid, prompt string, n int, stop chan struct{}) {
				base := func(extra map[string]any) map[string]any {
					x := map[string]any{"threadId": thread, "turnId": tid}
					for k, v := range extra {
						x[k] = v
					}
					return x
				}
				notify("item/reasoning/summaryTextDelta", base(map[string]any{"itemId": "r", "summaryIndex": 0, "delta": "thinking now"}))
				notify("item/completed", base(map[string]any{"item": map[string]any{"id": "r", "type": "reasoning", "summary": []string{"thinking now"}}}))
				notify("item/agentMessage/delta", base(map[string]any{"itemId": "m", "delta": "hello "}))
				if prompt == "wait" {
					select {
					case <-stop:
						notify("turn/completed", map[string]any{"threadId": thread, "turn": map[string]any{"id": tid, "status": "interrupted"}})
						return
					case <-time.After(10 * time.Second):
						return
					}
				}
				if prompt == "gated" {
					for {
						if _, e := os.Stat(os.Getenv("TEST_CODEX_RELEASE")); e == nil {
							break
						}
						select {
						case <-stop:
							return
						case <-time.After(5 * time.Millisecond):
						}
					}
				}
				if prompt == "crash" {
					os.Exit(0)
				}
				if prompt == "approval" {
					send(map[string]any{"id": "approval-1", "method": "item/commandExecution/requestApproval", "params": base(map[string]any{"itemId": "tool"})})
				}
				notify("item/started", base(map[string]any{"item": map[string]any{"id": "tool", "type": "commandExecution", "command": "echo fixture", "status": "inProgress"}}))
				notify("item/completed", base(map[string]any{"item": map[string]any{"id": "tool", "type": "commandExecution", "command": "echo fixture", "status": "completed", "exitCode": 0, "aggregatedOutput": "fixture"}}))
				notify("item/agentMessage/delta", base(map[string]any{"itemId": "m", "delta": "world"}))
				notify("item/completed", base(map[string]any{"item": map[string]any{"id": "m", "type": "agentMessage", "phase": "final_answer", "text": "hello world"}}))
				usage := map[string]int{"inputTokens": 100 * n, "cachedInputTokens": 20 * n, "outputTokens": 10 * n}
				notify("thread/tokenUsage/updated", base(map[string]any{"tokenUsage": map[string]any{"total": usage, "last": usage}}))
				path := filepath.Join(os.Getenv("CODEX_HOME"), "sessions", "2026", "12", "01", "rollout-test-"+thread+".jsonl")
				_ = os.MkdirAll(filepath.Dir(path), 0700)
				_ = os.WriteFile(path, []byte(fmt.Sprintf(`{"type":"event_msg","payload":{"type":"token_count","info":{"total_token_usage":{"input_tokens":%d,"cached_input_tokens":%d,"output_tokens":%d}}}}`, 100*n, 20*n, 10*n)+"\n"), 0600)
				notify("turn/completed", map[string]any{"threadId": thread, "turn": map[string]any{"id": tid, "status": "completed"}})
			}(p.ThreadID, turnID, text, n, stop)
		case "turn/interrupt":
			mu.Lock()
			ch := stops[p.ThreadID]
			if ch != nil {
				close(ch)
				delete(stops, p.ThreadID)
			}
			mu.Unlock()
			response(msg.ID, map[string]any{})
		default:
			send(map[string]any{"id": msg.ID, "error": rpcFailure{Code: -32601, Message: "not implemented"}})
		}
	}
	if delay, err := time.ParseDuration(os.Getenv("TEST_CODEX_RETIRE_DELAY")); err == nil {
		time.Sleep(delay)
	}
	log("retired", nil)

}
func fakeCodex(t *testing.T, mode string) (*codex, harness.Request, string) {
	t.Helper()
	dir := t.TempDir()
	bin, e := os.Executable()
	if e != nil {
		t.Fatal(e)
	}
	h, e := New(harness.Options{Binary: bin})
	if e != nil {
		t.Fatal(e)
	}
	c := h.(*codex)
	t.Cleanup(c.Close)
	log := filepath.Join(dir, "rpc.jsonl")
	return c, harness.Request{Workdir: dir, Prompt: "hello", Env: []string{"HOME=" + dir, "CODEX_HOME=" + dir, "TEST_CODEX_LOG=" + log, "TEST_CODEX_MODE=" + mode, "MYCO_MESSAGE_ID=fixture-message", "MYCO_TOKEN=fixture-token"}}, log
}
func readFakeLog(t *testing.T, path string) []struct {
	Method         string
	Params         json.RawMessage
	Message, Token string
} {
	t.Helper()
	b, e := os.ReadFile(path)
	if e != nil {
		t.Fatal(e)
	}
	var out []struct {
		Method         string
		Params         json.RawMessage
		Message, Token string
	}
	for _, line := range strings.Split(strings.TrimSpace(string(b)), "\n") {
		var x struct {
			Method         string
			Params         json.RawMessage
			Message, Token string
		}
		if e = json.Unmarshal([]byte(line), &x); e != nil {
			t.Fatal(e)
		}
		out = append(out, x)
	}
	return out
}
func TestAppServerDeltasBeforeCompletionAndReuse(t *testing.T) {
	c, req, path := fakeCodex(t, "")
	req.Prompt = "gated"
	release := filepath.Join(t.TempDir(), "release")
	req.Env = append(req.Env, "TEST_CODEX_RELEASE="+release)
	first := make(chan struct{}, 1)
	done := make(chan struct{})
	var events []harness.Event
	var result harness.Result
	var runErr error
	req.OnEvent = func(e harness.Event) {
		events = append(events, e)
		if e.Kind == "delta" && e.Stream == "text" {
			select {
			case first <- struct{}{}:
			default:
			}
		}
	}
	ctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
	defer cancel()
	go func() { result, runErr = c.Run(ctx, req); close(done) }()
	select {
	case <-first:
	case <-ctx.Done():
		t.Fatal("no live text before completion")
	}
	select {
	case <-done:
		t.Fatal("run completed before fixture release")
	default:
	}
	if e := os.WriteFile(release, []byte("ok"), 0600); e != nil {
		t.Fatal(e)
	}
	<-done
	if runErr != nil || result.Output != "hello world" || result.SessionID == "" {
		t.Fatalf("%+v %v", result, runErr)
	}
	req.SessionID = result.SessionID
	req.Prompt = "second"
	req.OnEvent = nil
	var stages []string
	req.OnTiming = func(s string) { stages = append(stages, s) }
	if _, e := c.Run(ctx, req); e != nil {
		t.Fatal(e)
	}
	counts := map[string]int{}
	for _, x := range readFakeLog(t, path) {
		counts[x.Method]++
	}
	if counts["process"] != 1 || counts["turn/start"] != 2 || counts["thread/resume"] != 0 {
		t.Fatal(counts)
	}
	if !strings.Contains(strings.Join(stages, ","), "app_server_reused") || strings.Contains(strings.Join(stages, ","), "process_started") {
		t.Fatal(stages)
	}
	var delta, thinking, tool, usage bool
	for _, e := range events {
		delta = delta || e.Kind == "delta" && e.Stream == "text"
		thinking = thinking || e.Kind == "delta" && e.Stream == "thinking"
		tool = tool || e.Kind == "tool"
		usage = usage || e.Kind == "usage" && e.InputTokens == 100 && e.OutputTokens == 10 && e.CacheReadTokens == 20
	}
	if !delta || !thinking || !tool || !usage {
		t.Fatal(events)
	}
}
func TestAppServerEnvironmentIsolationAndFork(t *testing.T) {
	c, req, path := fakeCodex(t, "")
	a, e := c.Run(context.Background(), req)
	if e != nil {
		t.Fatal(e)
	}
	req.SessionID = a.SessionID
	req.Fork = true
	req.Env = append(req.Env, "MYCO_MESSAGE_ID=second-message", "MYCO_TOKEN=second-token")
	req.Workdir = t.TempDir()
	b, e := c.Run(context.Background(), req)
	if e != nil || b.SessionID == a.SessionID {
		t.Fatalf("%+v %v", b, e)
	}
	n := 0
	for _, x := range readFakeLog(t, path) {
		if x.Method == "process" {
			n++
		}
		if x.Method == "thread/fork" && (x.Message != "second-message" || x.Token != "second-token") {
			t.Fatal("stale identity/context")
		}
	}
	if n != 2 {
		t.Fatalf("processes %d", n)
	}
}
func TestAppServerInterruptDoesNotReplayAndCanResume(t *testing.T) {
	c, req, path := fakeCodex(t, "")
	req.Prompt = "wait"
	seen := make(chan struct{}, 1)
	req.OnEvent = func(e harness.Event) {
		if e.Kind == "delta" {
			select {
			case seen <- struct{}{}:
			default:
			}
		}
	}
	ctx, cancel := context.WithCancel(context.Background())
	finished := make(chan struct{})
	var res harness.Result
	var err error
	go func() { res, err = c.Run(ctx, req); close(finished) }()
	select {
	case <-seen:
	case <-time.After(5 * time.Second):
		t.Fatal("no delta")
	}
	cancel()
	<-finished
	if !errors.Is(err, context.Canceled) || res.SessionID == "" {
		t.Fatalf("%+v %v", res, err)
	}
	req.Prompt = "continue"
	req.SessionID = res.SessionID
	req.OnEvent = nil
	if _, e := c.Run(context.Background(), req); e != nil {
		t.Fatal(e)
	}
	methods := map[string]int{}
	for _, x := range readFakeLog(t, path) {
		methods[x.Method]++
	}
	if methods["turn/interrupt"] != 1 || methods["process"] != 1 || methods["exec"] != 0 {
		t.Fatal(methods)
	}
}
func TestAppServerFallbackOnlyBeforeDispatch(t *testing.T) {
	for _, mode := range []string{"old", "ambiguous", "crash"} {
		t.Run(mode, func(t *testing.T) {
			c, req, path := fakeCodex(t, mode)
			if mode == "crash" {
				req.Prompt = "crash"
			}
			res, e := c.Run(context.Background(), req)
			counts := map[string]int{}
			for _, x := range readFakeLog(t, path) {
				counts[x.Method]++
			}
			if mode == "old" {
				if e != nil || res.Output != "exec fallback" || counts["exec"] != 1 {
					t.Fatalf("%+v %v %v", res, e, counts)
				}
			} else if e == nil || counts["exec"] != 0 {
				t.Fatalf("ambiguous dispatch replayed: %+v %v %v", res, e, counts)
			}
		})
	}
}
func TestAppServerPrepareUsesSameProcess(t *testing.T) {
	c, req, path := fakeCodex(t, "")
	if e := c.Prepare(context.Background(), req); e != nil {
		t.Fatal(e)
	}
	if _, e := c.Run(context.Background(), req); e != nil {
		t.Fatal(e)
	}
	n := 0
	for _, x := range readFakeLog(t, path) {
		if x.Method == "process" {
			n++
		}
	}
	if n != 1 {
		t.Fatal(n)
	}
}

func TestAppServerIndependentThreadsDoNotBlock(t *testing.T) {
	c, req, _ := fakeCodex(t, "")
	req.Prompt = "gated"
	release := filepath.Join(t.TempDir(), "release")
	req.Env = append(req.Env, "TEST_CODEX_RELEASE="+release)
	seen := make(chan struct{}, 1)
	req.OnEvent = func(e harness.Event) {
		if e.Kind == "delta" {
			select {
			case seen <- struct{}{}:
			default:
			}
		}
	}
	ctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
	defer cancel()
	finished := make(chan error, 1)
	go func() { _, e := c.Run(ctx, req); finished <- e }()
	select {
	case <-seen:
	case <-ctx.Done():
		t.Fatal(ctx.Err())
	}
	other := req
	other.Prompt = "another conversation"
	other.OnEvent = nil
	result, e := c.Run(ctx, other)
	if e != nil || result.Output != "hello world" {
		t.Fatalf("other thread blocked: %+v %v", result, e)
	}
	if e = os.WriteFile(release, []byte("release"), 0600); e != nil {
		t.Fatal(e)
	}
	if e = <-finished; e != nil {
		t.Fatal(e)
	}
}
func TestAppServerSameThreadOrder(t *testing.T) {
	c, req, path := fakeCodex(t, "")
	initial, e := c.Run(context.Background(), req)
	if e != nil {
		t.Fatal(e)
	}
	req.SessionID = initial.SessionID
	req.Prompt = "wait"
	seen := make(chan struct{}, 1)
	req.OnEvent = func(e harness.Event) {
		if e.Kind == "delta" {
			select {
			case seen <- struct{}{}:
			default:
			}
		}
	}
	ctx, cancel := context.WithCancel(context.Background())
	finished := make(chan struct{})
	go func() { _, _ = c.Run(ctx, req); close(finished) }()
	select {
	case <-seen:
	case <-time.After(5 * time.Second):
		t.Fatal("first turn did not start")
	}
	other := req
	other.OnEvent = nil
	other.Prompt = "must wait"
	short, stop := context.WithTimeout(context.Background(), 50*time.Millisecond)
	defer stop()
	if _, e = c.Run(short, other); !errors.Is(e, context.DeadlineExceeded) {
		t.Fatal(e)
	}
	cancel()
	<-finished
	n := 0
	for _, x := range readFakeLog(t, path) {
		if x.Method == "turn/start" {
			n++
		}
	}
	if n != 2 {
		t.Fatalf("overlapping same-thread turn dispatched: %d", n)
	}
}
func TestAppServerApprovalsStayWithinAccess(t *testing.T) {
	for _, access := range []harness.Access{harness.AccessReadonly, harness.AccessWorkspace, harness.AccessFull} {
		t.Run(string(access), func(t *testing.T) {
			c, req, path := fakeCodex(t, "")
			req.Access = access
			req.ExtraDirs = []string{filepath.Join(req.Workdir, "attachments-readonly")}
			req.Prompt = "approval"
			if _, e := c.Run(context.Background(), req); e != nil {
				t.Fatal(e)
			}
			// The helper logs the approval response before the next request barrier.
			if e := c.Prepare(context.Background(), req); e != nil {
				t.Fatal(e)
			}
			s, release, e := c.acquireServer(context.Background(), req)
			if e != nil {
				t.Fatal(e)
			}
			defer release()
			var init json.RawMessage
			_ = s.call(context.Background(), "initialize", map[string]any{}, &init)
			found := false
			for _, x := range readFakeLog(t, path) {
				if x.Method == "turn/start" && access == harness.AccessWorkspace {
					var p struct {
						SandboxPolicy struct{ WritableRoots []string } `json:"sandboxPolicy"`
					}
					if e := json.Unmarshal(x.Params, &p); e != nil {
						t.Fatal(e)
					}
					if len(p.SandboxPolicy.WritableRoots) != 0 {
						t.Fatal("readable attachments became writable", p.SandboxPolicy.WritableRoots)
					}
				}
				if x.Method == "answer" {
					found = true
					var p struct{ Decision string }
					_ = json.Unmarshal(x.Params, &p)
					want := "decline"
					if access == harness.AccessFull {
						want = "accept"
					}
					if p.Decision != want {
						t.Fatal(p.Decision, want)
					}
				}
			}
			if !found {
				t.Fatal("no approval reply")
			}
		})
	}
}
func TestAppServerConfigModelAndProviderRebuild(t *testing.T) {
	c, req, path := fakeCodex(t, "")
	ctx := context.Background()
	run := func() {
		t.Helper()
		if _, e := c.Run(ctx, req); e != nil {
			t.Fatal(e)
		}
	}
	run()
	req.Model = "other-model"
	req.Effort = "high"
	run()
	req.Provider = &harness.ProviderSettings{ConfigArgs: []string{"-c", `model_provider="fixture"`}, Env: map[string]string{"PROVIDER_API_KEY": "first-private"}}
	run()
	req.Provider.Env["PROVIDER_API_KEY"] = "second-private"
	run()
	if e := os.WriteFile(filepath.Join(req.Workdir, "config.toml"), []byte("model = 'changed'\n"), 0600); e != nil {
		t.Fatal(e)
	}
	run()
	n := 0
	for _, x := range readFakeLog(t, path) {
		if x.Method == "process" {
			n++
		}
		if strings.Contains(string(x.Params), "private") {
			t.Fatal("provider credential leaked into RPC")
		}
	}
	if n != 5 {
		t.Fatal(n)
	}
}
func TestAppServerTurnUsageIsIncremental(t *testing.T) {
	c, req, _ := fakeCodex(t, "")
	var usage []harness.Event
	req.OnEvent = func(e harness.Event) {
		if e.Kind == "usage" {
			usage = append(usage, e)
		}
	}
	a, e := c.Run(context.Background(), req)
	if e != nil {
		t.Fatal(e)
	}
	req.SessionID = a.SessionID
	if _, e = c.Run(context.Background(), req); e != nil {
		t.Fatal(e)
	}
	if len(usage) != 2 {
		t.Fatal(usage)
	}
	for _, u := range usage {
		if u.Model != "fixture-model" || u.InputTokens != 100 || u.CacheReadTokens != 20 || u.OutputTokens != 10 {
			t.Fatal(u)
		}
	}
}
func TestDeltaRedactorAcrossChunks(t *testing.T) {
	r := newDeltaRedactor([]string{"private-token"})
	var text string
	for _, chunk := range []string{"hello pri", "vate-", "token world"} {
		text += r.delta("text/block", chunk)
	}
	if text != "hello [redacted] world" {
		t.Fatal(text)
	}
	if got := r.delta("other", "immediate visible text"); got != "immediate visible text" {
		t.Fatal(got)
	}
}

func TestAppServerIdleAndCrashRestart(t *testing.T) {
	c, req, path := fakeCodex(t, "")
	ctx := context.Background()
	if err := c.Prepare(ctx, req); err != nil {
		t.Fatal(err)
	}
	c.mu.Lock()
	var s *appServer
	for _, entry := range c.servers {
		s = entry.server
		entry.idle.Reset(time.Millisecond)
	}
	c.mu.Unlock()
	select {
	case <-s.done:
	case <-time.After(3 * time.Second):
		t.Fatal("idle server not retired")
	}
	req.Prompt = "crash"
	if _, err := c.Run(ctx, req); err == nil {
		t.Fatal("crash succeeded")
	}
	req.Prompt = "normal"
	if _, err := c.Run(ctx, req); err != nil {
		t.Fatal(err)
	}
	count := 0
	for _, x := range readFakeLog(t, path) {
		if x.Method == "process" {
			count++
		}
	}
	if count != 3 {
		t.Fatalf("expected idle and crash restart: %d", count)
	}
}

func TestServerRunErrorPreservesCancellation(t *testing.T) {
	for _, cause := range []error{context.Canceled, context.DeadlineExceeded} {
		if !errors.Is(serverRunError(cause, "", func(s string) string { return s }), cause) {
			t.Fatal("cancellation lost")
		}
	}
}

func TestAppServerEnvironmentChangeWaitsForWriter(t *testing.T) {
	c, req, path := fakeCodex(t, "")
	req.Env = append(req.Env, "TEST_CODEX_RETIRE_DELAY=50ms")
	result, err := c.Run(context.Background(), req)
	if err != nil {
		t.Fatal(err)
	}
	req.SessionID = result.SessionID
	req.Env = append(req.Env, "MYCO_MESSAGE_ID=replacement")
	cancelled, cancel := context.WithCancel(context.Background())
	cancel()
	if err := c.Prepare(cancelled, req); !errors.Is(err, context.Canceled) {
		t.Fatal(err)
	}
	if _, err = c.Run(context.Background(), req); err != nil {
		t.Fatal(err)
	}
	retired := false
	for _, event := range readFakeLog(t, path) {
		if event.Method == "retired" {
			retired = true
		}
		if event.Method == "thread/resume" && !retired {
			t.Fatal("resumed before the previous process released its writer")
		}
	}
}

func TestAppServerCancelledPrepareDoesNotCancelJoiningRun(t *testing.T) {
	c, req, _ := fakeCodex(t, "")
	gate := filepath.Join(req.Workdir, "initialize-release")
	req.Env = append(req.Env, "TEST_CODEX_INIT_GATE="+gate)
	prepCtx, cancel := context.WithCancel(context.Background())
	defer cancel()
	prep := make(chan error, 1)
	go func() { prep <- c.Prepare(prepCtx, req) }()
	cfg, err := c.serverConfig(context.Background(), req)
	if err != nil {
		t.Fatal(err)
	}
	deadline := time.Now().Add(5 * time.Second)
	waitUsers := func(n int) {
		t.Helper()
		for time.Now().Before(deadline) {
			c.mu.Lock()
			e := c.servers[cfg.key]
			joined := e != nil && e.users == n
			c.mu.Unlock()
			if joined {
				return
			}
			time.Sleep(time.Millisecond)
		}
		t.Fatal("caller did not join initialization")
	}
	waitUsers(1)
	run := make(chan error, 1)
	runCtx, stop := context.WithTimeout(context.Background(), 10*time.Second)
	defer stop()
	go func() { _, e := c.Run(runCtx, req); run <- e }()
	waitUsers(2)
	cancel()
	if err := <-prep; !errors.Is(err, context.Canceled) {
		t.Fatal(err)
	}
	if err := os.WriteFile(gate, nil, 0600); err != nil {
		t.Fatal(err)
	}
	if err := <-run; err != nil {
		t.Fatal(err)
	}
}

func TestAppServerInitialPreparationCoalescesWithReservedRun(t *testing.T) {
	c, req, path := fakeCodex(t, "")
	gate := filepath.Join(req.Workdir, "initialization-ready")
	req.Env = append(req.Env, "TEST_CODEX_INIT_GATE="+gate)
	ctx, cancel := context.WithTimeout(context.Background(), 10*time.Second)
	defer cancel()
	first := make(chan error, 1)
	go func() { first <- c.Prepare(ctx, req) }()
	cfg, e := c.serverConfig(ctx, req)
	if e != nil {
		t.Fatal(e)
	}
	wait := func(n int) {
		t.Helper()
		for {
			c.mu.Lock()
			entry := c.servers[cfg.key]
			ok := entry != nil && entry.users == n
			c.mu.Unlock()
			if ok {
				return
			}
			select {
			case <-ctx.Done():
				t.Fatalf("did not coalesce %d users", n)
			case <-time.After(time.Millisecond):
			}
		}
	}
	wait(1)
	run := make(chan error, 1)
	go func() { _, e := c.Run(ctx, req); run <- e }()
	wait(2)
	second := make(chan error, 1)
	go func() { second <- c.Prepare(ctx, req) }()
	wait(3)
	if e = os.WriteFile(gate, nil, 0600); e != nil {
		t.Fatal(e)
	}
	for _, done := range []chan error{first, run, second} {
		if e := <-done; e != nil {
			t.Fatal(e)
		}
	}
	roots := 0
	for _, x := range readFakeLog(t, path) {
		if x.Method == "process" {
			roots++
		}
	}
	if roots != 1 {
		t.Fatalf("duplicate initial transports: %d", roots)
	}
}

func TestAppServerRunJoinsInitializingPreparedSpill(t *testing.T) {
	c, req, path := fakeCodex(t, "")
	gate := filepath.Join(req.Workdir, "spill-initialization-ready")
	if e := os.WriteFile(gate, nil, 0600); e != nil {
		t.Fatal(e)
	}
	req.Env = append(req.Env, "TEST_CODEX_INIT_GATE="+gate)
	req.Prompt = "wait"
	seen := make(chan struct{}, 1)
	req.OnEvent = func(e harness.Event) {
		if e.Kind == "delta" {
			select {
			case seen <- struct{}{}:
			default:
			}
		}
	}
	ctx, cancel := context.WithTimeout(context.Background(), 10*time.Second)
	defer cancel()
	firstCtx, stopFirst := context.WithCancel(ctx)
	defer stopFirst()
	first := make(chan error, 1)
	go func() { _, e := c.Run(firstCtx, req); first <- e }()
	select {
	case <-seen:
	case <-ctx.Done():
		t.Fatal(ctx.Err())
	}
	if e := os.Remove(gate); e != nil {
		t.Fatal(e)
	}
	other := req
	other.Prompt = "hello"
	other.OnEvent = nil
	prepared := make(chan error, 1)
	go func() { prepared <- c.Prepare(ctx, other) }()
	cfg, e := c.serverConfig(ctx, other)
	if e != nil {
		t.Fatal(e)
	}
	wait := func(n int) {
		t.Helper()
		for {
			c.mu.Lock()
			entry := c.servers[cfg.key+"/1"]
			ok := entry != nil && entry.users == n
			c.mu.Unlock()
			if ok {
				return
			}
			select {
			case <-ctx.Done():
				t.Fatalf("prepared spill did not get %d users", n)
			case <-time.After(time.Millisecond):
			}
		}
	}
	wait(1)
	second := make(chan error, 1)
	go func() { _, e := c.Run(ctx, other); second <- e }()
	wait(2)
	if e = os.WriteFile(gate, nil, 0600); e != nil {
		t.Fatal(e)
	}
	if e = <-prepared; e != nil {
		t.Fatal(e)
	}
	if e = <-second; e != nil {
		t.Fatal(e)
	}
	stopFirst()
	if e = <-first; !errors.Is(e, context.Canceled) {
		t.Fatal(e)
	}
	roots := 0
	for _, x := range readFakeLog(t, path) {
		if x.Method == "process" {
			roots++
		}
	}
	if roots != 2 {
		t.Fatalf("prepared spill duplicated: %d processes", roots)
	}
}
