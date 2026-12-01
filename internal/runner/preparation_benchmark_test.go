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
