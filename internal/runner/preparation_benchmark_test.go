package runner

import (
	"bytes"
	"context"
	"encoding/json"
	"log/slog"
	"strings"
	"testing"
	"time"

	"github.com/myco-ai/myco/internal/api"
	"github.com/myco-ai/myco/internal/harness"
)

type latencyHub struct {
	*fakeHub
	delay time.Duration
}

func (h *latencyHub) pause(ctx context.Context) error {
	select {
	case <-time.After(h.delay):
		return nil
	case <-ctx.Done():
		return ctx.Err()
	}
}
func (h *latencyHub) Ack(ctx context.Context, id string) error {
	if err := h.pause(ctx); err != nil {
		return err
	}
	return h.fakeHub.Ack(ctx, id)
}
func (h *latencyHub) Me(ctx context.Context) (*api.Agent, error) { return &api.Agent{}, h.pause(ctx) }
func (h *latencyHub) MeSuperagent(ctx context.Context) (*api.MeSuperagent, error) {
	return &api.MeSuperagent{}, h.pause(ctx)
}
func (h *latencyHub) GetProject(ctx context.Context, _ string, _ bool) (*api.Project, error) {
	return &api.Project{Name: "demo"}, h.pause(ctx)
}
func (h *latencyHub) MCPServers(ctx context.Context) (*api.MCPDefinitions, error) {
	return &api.MCPDefinitions{}, h.pause(ctx)
}
func (h *latencyHub) ProjectMCP(ctx context.Context, _ string) (api.ProjectMCP, error) {
	return api.ProjectMCP{}, h.pause(ctx)
}
func (h *latencyHub) ReportMCPStatus(ctx context.Context, _ []api.MCPConnectionStatus) error {
	return h.pause(ctx)
}

// Each read simulates the same 150ms remote-Hub RTT; no CLI/model/network is
// involved. Report stage times separately from post-run result delivery.
func BenchmarkRunPreparation(b *testing.B) {
	home := b.TempDir()
	for _, k := range []string{"HOME", "USERPROFILE", "CLAUDE_CONFIG_DIR", "CODEX_HOME"} {
		b.Setenv(k, home)
	}

	for _, d := range []time.Duration{0, 150 * time.Millisecond} {
		b.Run(d.String(), func(b *testing.B) {
			totals := map[string]int64{}
			for i := 0; i < b.N; i++ {
				var logs bytes.Buffer
				m := api.Message{ID: "task", Type: "task", From: "sender", ThreadID: "thread", Project: "demo"}
				h := &latencyHub{fakeHub: newFakeHub(m), delay: d}
				cli := mcpHarness{fakeHarness{fn: func(req harness.Request) (harness.Result, error) {
					req.OnTiming("process_started")
					return harness.Result{SessionID: "session", Output: "done"}, nil
				}}}
				r := New(h, cli, NewMemorySessions(), nil, Options{Trace: TraceOff}, slog.New(slog.NewJSONHandler(&logs, nil)))
				r.handle(context.Background(), m)
				for _, line := range strings.Split(strings.TrimSpace(logs.String()), "\n") {
					var ev struct {
						Stage   string `json:"stage"`
						Elapsed int64  `json:"elapsed_ms"`
					}
					_ = json.Unmarshal([]byte(line), &ev)
					if ev.Stage != "" {
						totals[ev.Stage] += ev.Elapsed
					}
				}
			}
			for _, stage := range []string{"ack_done", "slot_acquired", "context_ready", "settings_fetch_done", "provider_resolved", "request_ready", "process_started"} {
				b.ReportMetric(float64(totals[stage])/float64(b.N), stage+"_ms")
			}
		})
	}
}

// The serial adapter models Run doing cold transport startup after prompt work.
// Both cases include 150ms Hub reads, 100ms rendering and 100ms initialization.
type unpreparedHarness struct{ harness.Harness }

func (unpreparedHarness) UnifiedMCP() {}

func BenchmarkHarnessPreparation(b *testing.B) {
	home := b.TempDir()
	for _, k := range []string{"HOME", "USERPROFILE", "CLAUDE_CONFIG_DIR", "CODEX_HOME"} {
		b.Setenv(k, home)
	}
	for _, parallel := range []bool{false, true} {
		name := "serial"
		if parallel {
			name = "parallel"
		}
		b.Run(name, func(b *testing.B) {
			totals := map[string]int64{}
			for i := 0; i < b.N; i++ {
				var logs bytes.Buffer
				ready := false
				cli := preparingHarness{prepare: func(context.Context, harness.Request) error {
					time.Sleep(100 * time.Millisecond)
					ready = true
					return nil
				}, run: func(_ context.Context, req harness.Request) (harness.Result, error) {
					if !ready {
						time.Sleep(100 * time.Millisecond)
					}
					req.OnTiming("process_started")
					return harness.Result{Output: "done"}, nil
				}}
				var h harness.Harness = cli
				if !parallel {
					h = unpreparedHarness{cli}
				}
				prompt := preparingPrompt{build: func() string { time.Sleep(100 * time.Millisecond); return "task" }}
				msg := api.Message{ID: "task", Type: "task", Project: "demo"}
				hub := &latencyHub{fakeHub: newFakeHub(msg), delay: 150 * time.Millisecond}
				r := New(hub, h, NewMemorySessions(), prompt, Options{Trace: TraceOff}, slog.New(slog.NewJSONHandler(&logs, nil)))
				r.handle(context.Background(), msg)
				for _, line := range strings.Split(logs.String(), "\n") {
					var ev struct {
						Stage   string `json:"stage"`
						Elapsed int64  `json:"elapsed_ms"`
					}
					_ = json.Unmarshal([]byte(line), &ev)
					if ev.Stage != "" {
						totals[ev.Stage] += ev.Elapsed
					}
				}
			}
			for _, stage := range []string{"ack_done", "slot_acquired", "context_ready", "settings_fetch_done", "provider_resolved", "transport_prepare_started", "transport_prepared", "request_ready", "process_started"} {
				b.ReportMetric(float64(totals[stage])/float64(b.N), stage+"_ms")
			}
		})
	}
}
