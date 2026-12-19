package codex

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"runtime"
	"strings"
	"testing"
	"time"

	"github.com/myco-ai/myco/internal/harness"
	"github.com/myco-ai/myco/internal/mcp"
	"github.com/myco-ai/myco/internal/processwatch"
)

func nativeFixture(t *testing.T, mode string) (*codex, harness.Request, string) {
	t.Helper()
	if runtime.GOOS != "darwin" && runtime.GOOS != "linux" {
		t.Skip("native environment reuse is not enabled on this platform")
	}
	c, req, path := fakeCodex(t, mode)
	// These fixtures exercise native thread routing, not CLI discovery. A
	// race-instrumented Go subprocess can take longer than the production
	// version-probe budget on a busy developer Mac. Qualify the known fake
	// directly; the dedicated probe test below clears this fixture cache.
	st, err := os.Stat(c.opts.Binary)
	if err != nil {
		t.Fatal(err)
	}
	c.nativeVersions.Store(fmt.Sprintf("%s:%d:%d", c.opts.Binary, st.Size(), st.ModTime().UnixNano()), true)
	req.Access = harness.AccessWorkspace
	req.Env = append(req.Env, "MYCO_CODEX_NATIVE_REUSE=1")
	return c, req, path
}

func TestNativeTaskEnvironmentClosedBeforeResume(t *testing.T) {
	for _, mode := range []string{"", "closed-before-response"} {
		t.Run(mode, func(t *testing.T) {
			c, req, path := nativeFixture(t, mode)
			req.MCP = []mcp.Server{{Env: map[string]string{"MYCO_MESSAGE_ID": "fixture-message", "MCP_API_KEY": "fixture-secret"}}}
			req.MCP[0].Definition.Name = "fixture"
			req.MCP[0].Definition.Command = "unused"
			a, err := c.Run(context.Background(), req)
			if err != nil {
				t.Fatal(err)
			}
			req.SessionID = a.SessionID
			req.Env = append(req.Env, "MYCO_MESSAGE_ID=second-message", "MYCO_THREAD_ID=second-thread")
			req.MCP[0].Env["MYCO_MESSAGE_ID"] = "second-message"
			if _, err = c.Run(context.Background(), req); err != nil {
				t.Fatal(err)
			}
			counts := map[string]int{}
			var values []string
			var methods []string
			for _, x := range readFakeLog(t, path) {
				counts[x.Method]++
				methods = append(methods, x.Method)
				if x.Method == "process" && x.Message != "" {
					t.Fatal("root inherited task id")
				}
				if x.Method == "tool_env" {
					var env map[string]string
					_ = json.Unmarshal(x.Params, &env)
					values = append(values, env["MYCO_MESSAGE_ID"])
					if env["USER_SETTING"] != "preserved" {
						t.Fatal("user shell environment setting lost")
					}
					if env["MYCO_RUN_CONTEXT"] != "" {
						t.Fatal("context bridge enabled")
					}
				}
				if x.Method == "thread/resume" {
					var p struct{ Config map[string]any }
					_ = json.Unmarshal(x.Params, &p)
					if p.Config["mcp_servers.fixture.env.MYCO_MESSAGE_ID"] != "second-message" {
						t.Fatal("MCP retained task env")
					}
				}
			}
			if counts["process"] != 1 || counts["thread/unsubscribe"] != 1 || counts["thread/resume"] != 1 || strings.Join(values, ",") != "fixture-message,second-message" {
				t.Fatalf("%v %v", counts, values)
			}
			if mode == "" && !strings.Contains(strings.Join(methods, ","), "thread/unsubscribe,closed,thread/resume") {
				t.Fatal(methods)
			}
		})
	}
}

func TestNativePreDispatchFailureUsesColdEnvironment(t *testing.T) {
	c, req, path := nativeFixture(t, "unload-error")
	a, err := c.Run(context.Background(), req)
	if err != nil {
		t.Fatal(err)
	}
	req.SessionID = a.SessionID
	req.Env = append(req.Env, "MYCO_MESSAGE_ID=second-message")
	if _, err = c.Run(context.Background(), req); err != nil {
		t.Fatal(err)
	}
	count := 0
	cold := false
	for _, x := range readFakeLog(t, path) {
		if x.Method == "turn/start" {
			count++
		}
		if x.Method == "process" && x.Message == "second-message" {
			cold = true
		}
	}
	if count != 2 || !cold {
		t.Fatalf("turns %d cold %v", count, cold)
	}
}

func TestNativeNoReplayAfterDispatch(t *testing.T) {
	for _, mode := range []string{"ambiguous", "busy-after-dispatch"} {
		t.Run(mode, func(t *testing.T) {
			c, req, path := nativeFixture(t, mode)
			_, err := c.Run(context.Background(), req)
			if err == nil {
				t.Fatal("missing failure")
			}
			if errors.Is(err, harness.ErrSessionBusy) {
				t.Fatal("post-dispatch error authorized a runner replay")
			}
			count := 0
			for _, x := range readFakeLog(t, path) {
				if x.Method == "turn/start" {
					count++
				}
				if x.Method == "exec" {
					t.Fatal("replayed")
				}
			}
			if count != 1 {
				t.Fatal(count)
			}
		})
	}
}

func TestNativeCloseRequiresFreshMatchingNotification(t *testing.T) {
	// The event cursor is connection-local; old or unrelated closes do not
	// authorize resuming a thread whose last rollout writer is still alive.
	s := &appServer{loaded: map[string]string{"target": ""}, closedAt: map[string]uint64{}, lifecycle: make(chan struct{}), subscriptions: map[string]*serverSubscription{}}
	s.receive(rpcMessage{Method: "thread/closed", Params: json.RawMessage(`{"threadId":"target"}`)})
	cursor := s.eventCursor
	s.receive(rpcMessage{Method: "thread/closed", Params: json.RawMessage(`{"threadId":"other"}`)})
	if s.closedAt["target"] > cursor {
		t.Fatal("stale close advanced target barrier")
	}
	s.receive(rpcMessage{Method: "thread/closed", Params: json.RawMessage(`{"threadId":"target"}`)})
	if s.closedAt["target"] <= cursor {
		t.Fatal("fresh close lost")
	}
}

func TestNativeBusyProcessSpillsWithoutBlockingOrCrossCancellation(t *testing.T) {
	c, req, path := nativeFixture(t, "")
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
	defer cancel()
	done := make(chan error, 1)
	go func() { _, err := c.Run(ctx, req); done <- err }()
	select {
	case <-seen:
	case <-time.After(5 * time.Second):
		t.Fatal("no first delta")
	}
	other := req
	other.Prompt = "hello"
	other.OnEvent = nil
	runctx, stop := context.WithTimeout(context.Background(), 3*time.Second)
	defer stop()
	if _, err := c.Run(runctx, other); err != nil {
		t.Fatal(err)
	}
	cancel()
	<-done
	count := 0
	for _, x := range readFakeLog(t, path) {
		if x.Method == "process" {
			count++
		}
	}
	if count != 2 {
		t.Fatal(count)
	}
}

func TestNativePolicyKeepsUnprovenCombinationsCold(t *testing.T) {
	c, req, _ := fakeCodex(t, "")
	for _, access := range []harness.Access{harness.AccessDefault, harness.AccessReadonly} {
		req.Access = access
		cfg, err := c.serverConfig(context.Background(), req)
		if err != nil || cfg.nativeEnv {
			t.Fatalf("%s %v", access, err)
		}
	}
	// Every other MYCO_* variable, credentials and extra read roots remain in
	// the key. Only the exact seven routing names move to the thread.
	req.Access = harness.AccessFull
	a, _ := c.serverConfig(context.Background(), req)
	req.Env = append(req.Env, "MYCO_TOKEN=different")
	b, _ := c.serverConfig(context.Background(), req)
	if a.key == b.key {
		t.Fatal("token not isolated")
	}
	req.ExtraDirs = []string{os.TempDir()}
	d, _ := c.serverConfig(context.Background(), req)
	if b.key == d.key {
		t.Fatal("extra directories not isolated")
	}
}

func TestNativeBackgroundChildKeepsOriginalTaskAfterNextTurn(t *testing.T) {
	c, req, path := nativeFixture(t, "")
	out := filepath.Join(req.Workdir, "background.txt")
	req.Env = append(req.Env, "TEST_CODEX_BACKGROUND="+out)
	req.Prompt = "background"
	first, err := c.Run(context.Background(), req)
	if err != nil {
		t.Fatal(err)
	}
	deadline := time.Now().Add(5 * time.Second)
	for {
		if _, e := os.Stat(out + ".ready"); e == nil {
			break
		}
		if time.Now().After(deadline) {
			t.Fatal("background child did not launch")
		}
		time.Sleep(time.Millisecond)
	}
	req.SessionID = first.SessionID
	req.Prompt = "second"
	req.Env = append(req.Env, "MYCO_MESSAGE_ID=second-message")
	req.OnTiming = func(stage string) {
		if stage == "app_server_turn_start" {
			if e := os.WriteFile(out+".gate", nil, 0600); e != nil {
				t.Error(e)
			}
		}
	}
	if _, err = c.Run(context.Background(), req); err != nil {
		t.Fatal(err)
	}
	for {
		b, e := os.ReadFile(out)
		if e == nil {
			if string(b) != "fixture-message" {
				t.Fatalf("old child adopted %q", b)
			}
			break
		}
		if time.Now().After(deadline) {
			t.Fatal("background child did not finish")
		}
		time.Sleep(time.Millisecond)
	}
	count := 0
	for _, x := range readFakeLog(t, path) {
		if x.Method == "process" {
			count++
		}
	}
	if count != 1 {
		t.Fatalf("not reused: %d", count)
	}
}

func TestNativeCloseTimeoutFallsBackBeforeDispatch(t *testing.T) {
	old := serverUnloadTimeout
	serverUnloadTimeout = 50 * time.Millisecond
	t.Cleanup(func() { serverUnloadTimeout = old })
	c, req, path := nativeFixture(t, "unload-timeout")
	a, e := c.Run(context.Background(), req)
	if e != nil {
		t.Fatal(e)
	}
	req.SessionID = a.SessionID
	req.Env = append(req.Env, "MYCO_MESSAGE_ID=second-message")
	if _, e = c.Run(context.Background(), req); e != nil {
		t.Fatal(e)
	}
	var turns, processes int
	for _, x := range readFakeLog(t, path) {
		if x.Method == "turn/start" {
			turns++
		}
		if x.Method == "process" {
			processes++
		}
	}
	if turns != 2 || processes != 2 {
		t.Fatalf("turns=%d processes=%d", turns, processes)
	}
}

func TestNativePoolKeepsOwnerAndCredentialBoundaries(t *testing.T) {
	c, req, _ := nativeFixture(t, "")
	owner := processwatch.Owner{Workspace: "workspace", Member: "member", Agent: "agent", Session: "session"}
	cfg := func(owner processwatch.Owner) serverConfig {
		v, e := c.serverConfig(processwatch.WithOwner(context.Background(), nil, owner), req)
		if e != nil {
			t.Fatal(e)
		}
		return v
	}
	a := cfg(owner)
	owner.Session = "other-session"
	if a.key == cfg(owner).key {
		t.Fatal("different processwatch owner shares")
	}
	owner.Session = "session"
	req.Env = append(req.Env, "MYCO_MESSAGE_ID=another", "MYCO_THREAD_ID=another", "MYCO_FROM=another", "MYCO_MESSAGE_TYPE=another", "MYCO_PROJECT=another")
	if a.key != cfg(owner).key {
		t.Fatal("per-task routing still changes launch key")
	}
	auth := filepath.Join(req.Workdir, "auth.json")
	if e := os.WriteFile(auth, []byte("first"), 0600); e != nil {
		t.Fatal(e)
	}
	b := cfg(owner)
	st, e := os.Stat(auth)
	if e != nil {
		t.Fatal(e)
	}
	if e = os.WriteFile(auth, []byte("other"), 0600); e != nil {
		t.Fatal(e)
	}
	if e = os.Chtimes(auth, st.ModTime(), st.ModTime()); e != nil {
		t.Fatal(e)
	}
	if b.key == cfg(owner).key {
		t.Fatal("auth content changed without invalidating transport")
	}
}

func TestNativeForkUsesColdRealEnvironment(t *testing.T) {
	c, req, path := nativeFixture(t, "")
	a, e := c.Run(context.Background(), req)
	if e != nil {
		t.Fatal(e)
	}
	req.SessionID = a.SessionID
	req.Fork = true
	req.Env = append(req.Env, "MYCO_MESSAGE_ID=fork-message")
	b, e := c.Run(context.Background(), req)
	if e != nil || b.SessionID == a.SessionID {
		t.Fatalf("fork %+v %v", b, e)
	}
	counts := map[string]int{}
	for _, x := range readFakeLog(t, path) {
		counts[x.Method]++
		if x.Method == "thread/fork" && x.Message != "fork-message" {
			t.Fatal("fork lost immutable real environment")
		}
	}
	if counts["process"] != 2 || counts["thread/fork"] != 1 || counts["exec"] != 0 {
		t.Fatal(counts)
	}
}

func TestCertifiedNativeVersionMatrix(t *testing.T) {
	for _, tt := range []struct {
		platform, version string
		want              bool
	}{
		{"darwin", "0.166.0", true}, {"darwin", "0.167.0", false}, {"darwin", "0.173.0", true},
		{"linux", "0.166.0", false}, {"linux", "0.167.0", true}, {"linux", "0.173.0", true},
		{"windows", "0.173.0", false}, {"darwin", "0.174.0", false}, {"darwin", "0.173.0-alpha.1", false},
	} {
		if got := certifiedNativeVersion(tt.platform, []byte("codex-cli "+tt.version+"\n")); got != tt.want {
			t.Errorf("%s %s = %v", tt.platform, tt.version, got)
		}
	}
}

func TestRestrictedEnvironmentPolicyFallsBackBeforeThreadStart(t *testing.T) {
	for _, policy := range []string{"none", "core", "exclude", "include", "set-routing"} {
		t.Run(policy, func(t *testing.T) {
			c, req, path := nativeFixture(t, "")
			req.Env = append(req.Env, "TEST_CODEX_POLICY="+policy)
			a, e := c.Run(context.Background(), req)
			if e != nil {
				t.Fatal(e)
			}
			req.SessionID = a.SessionID
			req.Env = append(req.Env, "MYCO_MESSAGE_ID=second-message")
			if _, e = c.Run(context.Background(), req); e != nil {
				t.Fatal(e)
			}
			var emptyRoots int
			var values []string
			for _, x := range readFakeLog(t, path) {
				if x.Method == "process" && x.Message == "" {
					emptyRoots++
				}
				if x.Method == "thread/start" || x.Method == "thread/resume" {
					if x.Message == "" {
						t.Fatal("filtered policy ran on native root")
					}
				}
				if x.Method == "tool_env" {
					var env map[string]string
					_ = json.Unmarshal(x.Params, &env)
					values = append(values, env["MYCO_MESSAGE_ID"])
				}
			}
			if emptyRoots != 1 || strings.Join(values, ",") != "fixture-message,second-message" {
				t.Fatalf("roots=%d values=%v", emptyRoots, values)
			}
		})
	}
}

func TestNativeReuseCanBeDisabledForTaskAwareHooks(t *testing.T) {
	c, req, path := nativeFixture(t, "")
	req.Env = append(req.Env, "MYCO_CODEX_NATIVE_REUSE=0")
	a, e := c.Run(context.Background(), req)
	if e != nil {
		t.Fatal(e)
	}
	req.SessionID = a.SessionID
	req.Env = append(req.Env, "MYCO_MESSAGE_ID=second-message")
	if _, e = c.Run(context.Background(), req); e != nil {
		t.Fatal(e)
	}
	roots := 0
	for _, x := range readFakeLog(t, path) {
		if x.Method == "process" {
			roots++
			if x.Message == "" {
				t.Fatal("opt-out still launches without task environment")
			}
		}
	}
	if roots != 2 {
		t.Fatal(roots)
	}
}

func TestNativeVersionProbeFailureIsRetryable(t *testing.T) {
	c, req, _ := nativeFixture(t, "")
	c.nativeVersions.Clear()
	gate := filepath.Join(req.Workdir, "version-ready")
	t.Setenv("TEST_CODEX_VERSION_READY", gate)
	if c.nativeEnvironmentSupported(context.Background(), c.opts.Binary, req.Access) {
		t.Fatal("failed probe accepted")
	}
	if e := os.WriteFile(gate, nil, 0600); e != nil {
		t.Fatal(e)
	}
	if !c.nativeEnvironmentSupported(context.Background(), c.opts.Binary, req.Access) {
		t.Fatal("transient failure cached")
	}
}

func TestNativeRelativeLauncherIsNotQualifiedFromAnotherDirectory(t *testing.T) {
	c, req, _ := nativeFixture(t, "")
	binary, e := os.Executable()
	if e != nil {
		t.Fatal(e)
	}
	cwd, e := os.Getwd()
	if e != nil {
		t.Fatal(e)
	}
	relative, e := filepath.Rel(cwd, binary)
	if e != nil {
		t.Fatal(e)
	}
	if c.nativeEnvironmentSupported(context.Background(), relative, req.Access) {
		t.Fatal("relative launcher qualified in the caller directory instead of the run directory")
	}
}
