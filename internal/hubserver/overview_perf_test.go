package hubserver

import (
	"context"
	"encoding/json"
	"fmt"
	"io"
	"log/slog"
	"net/http"
	"net/http/httptest"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/myco-ai/myco/internal/api"
	"github.com/myco-ai/myco/internal/app"
	"github.com/myco-ai/myco/internal/domain"
	"github.com/myco-ai/myco/internal/infra/sqlite"
	"github.com/myco-ai/myco/internal/perf"
	"github.com/myco-ai/myco/internal/testutil"
)

func overviewFleet(t testing.TB, n int) (*Hub, *perf.Timings, string) {
	t.Helper()
	path := filepath.Join(t.TempDir(), "hub.db")
	db, err := sqlite.Open(path)
	if err != nil {
		t.Fatal(err)
	}
	repo := sqlite.NewAgentRepo(db)
	now := time.Now().UTC()
	models := make([]domain.RuntimeModel, 100)
	for i := range models {
		models[i] = domain.RuntimeModel{ID: fmt.Sprintf("model-%03d", i), Name: strings.Repeat("demo ", 8), Efforts: []string{"low", "medium", "high"}}
	}
	tools, _ := json.Marshal(map[string]any{"skills": []map[string]string{{"name": "demo", "description": strings.Repeat("inventory ", 1000)}}})
	for i := 0; i < n; i++ {
		a := &domain.Agent{ID: fmt.Sprintf("agent-%03d", i), Name: domain.AgentName(fmt.Sprintf("demo-%03d", i)), TokenHash: fmt.Sprintf("unusable-hash-%03d", i), CreatedAt: now, LastSeenAt: now, Binding: domain.Binding{Harness: "codex", Environment: "demo-mac"}, Delivery: domain.Delivery{Mode: domain.DeliveryPull}, Runtime: domain.Runtime{CLI: "codex", Model: "model-000", Models: domain.EncodeModels(models), Tools: string(tools)}}
		if err = repo.Create(context.Background(), a); err != nil {
			db.Close()
			t.Fatal(err)
		}
	}
	if err = db.Close(); err != nil {
		t.Fatal(err)
	}
	timings := perf.NewTimings()
	h, err := Build(Options{DBPath: path, AdminToken: "overview-test-admin", Policy: app.DefaultMessagePolicy(), OfficialDir: testutil.OfficialDir(t), OnlineWindow: time.Minute, Log: slog.New(slog.NewTextHandler(io.Discard, nil)), Perf: timings})
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() {
		if err := h.Close(); err != nil {
			t.Error(err)
		}
	})
	return h, timings, path
}

func fleetReads(timings *perf.Timings) int64 {
	var count int64
	for _, s := range timings.Statements.Report(5*time.Minute, 0) {
		if strings.HasPrefix(s.Name, "AgentRepo.List: SELECT agents #") {
			count += s.Count
		}
	}
	return count
}

func TestOverviewReadsFleetOnceAndRefreshesNextRequest(t *testing.T) {
	h, timings, path := overviewFleet(t, 3)
	get := func() api.Overview {
		t.Helper()
		before := fleetReads(timings)
		r := httptest.NewRequest(http.MethodGet, "/v1/overview?recent=1", nil)
		r.Header.Set("Authorization", "Bearer overview-test-admin")
		w := httptest.NewRecorder()
		h.Handler.ServeHTTP(w, r)
		if w.Code != http.StatusOK {
			t.Fatalf("overview status %d", w.Code)
		}
		if got := fleetReads(timings) - before; got != 1 {
			t.Errorf("fleet reads per overview = %d, want 1", got)
		}
		var out api.Overview
		if err := json.Unmarshal(w.Body.Bytes(), &out); err != nil {
			t.Fatal(err)
		}
		if len(out.Agents) != 3 || len(out.Machines) != 1 || len(out.Machines[0].Agents) != 3 {
			t.Fatalf("incomplete fleet or machine view: agents=%d machines=%d", len(out.Agents), len(out.Machines))
		}
		return out
	}
	first := get()
	if first.Agents[0].Agent.Description != "" {
		t.Fatal("unexpected fixture")
	}
	// A request-local snapshot must not become a cross-request cache. Profile
	// and visibility edits must be reflected without a TTL or invalidation race.
	db, err := sqlite.Open(path)
	if err != nil {
		t.Fatal(err)
	}
	_, err = db.Exec(`UPDATE agents SET description='updated' WHERE name='demo-000'`)
	closeErr := db.Close()
	if err != nil {
		t.Fatal(err)
	}
	if closeErr != nil {
		t.Fatal(closeErr)
	}
	second := get()
	if second.Agents[0].Agent.Description != "updated" {
		t.Fatal("overview reused a stale fleet snapshot")
	}
}

func BenchmarkOverviewFleet120(b *testing.B) {
	h, _, _ := overviewFleet(b, 120)
	r := httptest.NewRequest(http.MethodGet, "/v1/overview?recent=1", nil)
	r.Header.Set("Authorization", "Bearer overview-test-admin")
	b.ReportAllocs()
	b.ResetTimer()
	for b.Loop() {
		w := httptest.NewRecorder()
		h.Handler.ServeHTTP(w, r)
		if w.Code != http.StatusOK {
			b.Fatalf("overview status %d", w.Code)
		}
	}
}
