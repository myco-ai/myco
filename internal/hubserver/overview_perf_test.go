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

func statementCount(timings *perf.Timings, prefix string) int64 {
	var count int64
	for _, s := range timings.Statements.Report(5*time.Minute, 0) {
		if strings.HasPrefix(s.Name, prefix) {
			count += s.Count
		}
	}
	return count
}

// An App (a console token) polls the overview and the project list every
// few seconds. What it may see of each agent (its account, its quota, its
// resume link) depends on who it is: that is worked out once per request,
// not by looking its token and member up again for every agent.
func TestAppReadsAuthenticateOncePerRequest(t *testing.T) {
	h, timings, _ := overviewFleet(t, 12)
	do := func(method, path, token, body string) *httptest.ResponseRecorder {
		t.Helper()
		r := httptest.NewRequest(method, path, strings.NewReader(body))
		r.Header.Set("Authorization", "Bearer "+token)
		w := httptest.NewRecorder()
		h.Handler.ServeHTTP(w, r)
		if w.Code >= 300 {
			t.Fatalf("%s %s: %d %s", method, path, w.Code, w.Body)
		}
		return w
	}
	var tok api.CreateConsoleTokenResponse
	if err := json.Unmarshal(do("POST", "/v1/console/tokens", "overview-test-admin", `{"name":"app"}`).Body.Bytes(), &tok); err != nil {
		t.Fatal(err)
	}
	do("POST", "/v1/projects", tok.Token, `{"name":"web"}`)
	for i := 0; i < 12; i++ {
		do("PUT", fmt.Sprintf("/v1/projects/web/members/demo-%03d", i), tok.Token, `{}`)
	}
	for _, path := range []string{"/v1/overview?recent=5", "/v1/projects"} {
		tokens, members := statementCount(timings, "ConsoleTokenRepo.GetByTokenHash"), statementCount(timings, "MemberRepo.Get:")
		do("GET", path, tok.Token, "")
		if got := statementCount(timings, "ConsoleTokenRepo.GetByTokenHash") - tokens; got != 1 {
			t.Errorf("%s: console token looked up %d times, want 1", path, got)
		}
		if got := statementCount(timings, "MemberRepo.Get:") - members; got > 2 {
			t.Errorf("%s: member read %d times for 12 agents", path, got)
		}
	}
}
