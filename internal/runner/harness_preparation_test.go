package runner

import (
	"bytes"
	"context"
	"errors"
	"log/slog"
	"reflect"
	"strings"
	"testing"
	"time"

	"github.com/myco-ai/myco/internal/api"
	"github.com/myco-ai/myco/internal/harness"
	"github.com/myco-ai/myco/internal/mcp"
	"github.com/myco-ai/myco/internal/processwatch"
)

type preparingHarness struct {
	prepare func(context.Context, harness.Request) error
	run     func(context.Context, harness.Request) (harness.Result, error)
}

func (preparingHarness) Name() string     { return "claude" }
func (preparingHarness) UnifiedMCP()      {}
func (preparingHarness) AppliesProvider() {}
func (h preparingHarness) Prepare(ctx context.Context, req harness.Request) error {
	return h.prepare(ctx, req)
}
func (h preparingHarness) Run(ctx context.Context, req harness.Request) (harness.Result, error) {
	return h.run(ctx, req)
}

type preparingPrompt struct{ build func() string }

func (p preparingPrompt) Build(string, api.Message, []LocalFile) string { return p.build() }

type preparingHub struct{ *mcpTestHub }

func (h preparingHub) Me(context.Context) (*api.Agent, error) {
	yes := true
	return &api.Agent{RunSettings: &api.RunSettings{Model: "chosen-model", Effort: "high", Access: "workspace", MCPTools: &yes}}, nil
}

func TestHarnessPreparationOverlapsPromptWithFinalConfiguration(t *testing.T) {
	home := t.TempDir()
	for _, key := range []string{"HOME", "USERPROFILE", "CLAUDE_CONFIG_DIR", "CODEX_HOME"} {
		t.Setenv(key, home)
	}
	ctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
	defer cancel()
	started, prompted, release := make(chan struct{}), make(chan struct{}), make(chan struct{})
	prepared := make(chan harness.Request, 1)
	var logs bytes.Buffer
	var prepareOwner processwatch.Owner
	var prepareManager *processwatch.Manager
	var ran bool
	h := preparingHarness{
		prepare: func(ctx context.Context, req harness.Request) error {
			prepareManager, prepareOwner = processwatch.FromContext(ctx)
			if req.OnTiming == nil {
				t.Error("preparation process start is not timed")
			} else {
				req.OnTiming("process_started")
			}
			prepared <- req
			close(started)
			select {
			case <-release:
				return errors.New("transport unavailable: Run owns fallback")
			case <-ctx.Done():
				return ctx.Err()
			}
		},
		run: func(ctx context.Context, req harness.Request) (harness.Result, error) {
			old := <-prepared
			manager, owner := processwatch.FromContext(ctx)
			if owner != prepareOwner || manager != prepareManager || owner.Agent != "worker" || owner.Workspace != "demo" || owner.Member != "owner" {
				t.Error("preparation lost process ownership")
			}
			if !reflect.DeepEqual(old.Env, req.Env) || !reflect.DeepEqual(old.Provider, req.Provider) || !reflect.DeepEqual(old.MCP, req.MCP) || old.Model != req.Model || old.Effort != req.Effort || old.Access != req.Access || old.Workdir != req.Workdir || !reflect.DeepEqual(old.ExtraDirs, req.ExtraDirs) {
				t.Error("Prepare did not receive final transport configuration")
			}
			if len(req.MCP) != 1 || req.Model != "chosen-model" || req.Effort != "high" || req.Access != "workspace" || req.Provider == nil || !req.MCPTools || req.Provider.Env["MODEL_SETTING"] != "applied" {
				t.Error("incomplete prepared settings")
			}
			for _, env := range []string{"MYCO_MESSAGE_ID=first", "MYCO_THREAD_ID=thread", "MYCO_PROJECT=demo", "MYCO_FROM=sender", "MYCO_RUNNER_HOLD=1", "MYCO_PRIVATE_CONTEXT=preserved"} {
				if !strings.Contains(strings.Join(req.Env, "\n"), env) {
					t.Errorf("missing context %s", env)
				}
			}
			if !strings.Contains(req.Prompt, "rendered task") {
				t.Error("prompt lost")
			}
			ran = true
			return harness.Result{Output: "done"}, nil
		},
	}
	p := preparingPrompt{build: func() string {
		select {
		case <-started:
		case <-ctx.Done():
			t.Error("Prepare did not overlap prompt")
		}
		close(prompted)
		return "rendered task"
	}}
	msg := api.Message{ID: "first", ThreadID: "thread", Type: "task", Project: "demo", From: "sender"}
	hub := preparingHub{&mcpTestHub{fakeHub: newFakeHub(msg), defs: []api.MCPDefinition{{Name: "tracker", Transport: "http", URL: "https://example.com/mcp", Auth: "none"}}}}
	r := New(hub, h, NewMemorySessions(), p, Options{Self: "worker", MaxAccess: harness.AccessFull, ProcessWorkspace: "demo", ProcessMember: "owner", Workdir: home, Trace: TraceOff, MCP: mcp.NewManager(noMCPKeys{}), Env: []string{"MYCO_PRIVATE_CONTEXT=preserved"}, Provider: func() *harness.ProviderSettings { return &harness.ProviderSettings{} }, ModelEnv: func(string) map[string]string { return map[string]string{"MODEL_SETTING": "applied"} }}, slog.New(slog.NewJSONHandler(&logs, nil)))
	done := make(chan struct{})
	go func() { defer close(done); r.handle(ctx, msg) }()
	select {
	case <-prompted:
	case <-ctx.Done():
		t.Fatal("prompt and Prepare did not overlap")
	}
	select {
	case <-done:
		t.Fatal("Run passed unfinished Prepare")
	default:
	}
	close(release)
	select {
	case <-done:
	case <-ctx.Done():
		t.Fatal("preparation was not joined")
	}
	text := logs.String()
	startedAt, readyAt := strings.Index(text, `"stage":"process_started"`), strings.Index(text, `"stage":"request_ready"`)
	if startedAt < 0 || readyAt < 0 || startedAt >= readyAt {
		t.Error("preparation process timing is missing or too late")
	}
	if !ran {
		t.Fatal("Prepare error prevented Run fallback")
	}
}

func TestHarnessPreparationCancellationIsJoined(t *testing.T) {
	ctx, cancel := context.WithCancel(context.Background())
	started, exited := make(chan struct{}), make(chan struct{})
	h := preparingHarness{prepare: func(ctx context.Context, _ harness.Request) error {
		close(started)
		<-ctx.Done()
		close(exited)
		return ctx.Err()
	}}
	wait := prepareHarness(ctx, h, harness.Request{})
	<-started
	cancel()
	wait()
	select {
	case <-exited:
	default:
		t.Fatal("preparation outlived canceled turn")
	}
}
