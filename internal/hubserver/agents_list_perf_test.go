package hubserver

import (
	"context"
	"database/sql"
	"encoding/json"
	"fmt"
	"io"
	"log/slog"
	"net/http"
	"net/http/httptest"
	"path/filepath"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/myco-ai/myco/internal/app"
	"github.com/myco-ai/myco/internal/domain"
	"github.com/myco-ai/myco/internal/infra/sqlite"
	"github.com/myco-ai/myco/internal/perf"
	"github.com/myco-ai/myco/internal/testutil"
)

const listAdmin = "agents-list-test-admin"

// agentsListFleet is a hub with n agents spread over machines, each
// reporting a paid account with a quota profile, as a busy production hub
// has. It returns the hub, its statement timings and an agent token whose
// owner owns every agent and machine (the case that resolves the most).
func agentsListFleet(t testing.TB, n, machines int) (*Hub, *perf.Timings, string) {
	t.Helper()
	path := filepath.Join(t.TempDir(), "hub.db")
	timings := perf.NewTimings()
	h, err := Build(Options{DBPath: path, AdminToken: listAdmin, Policy: app.DefaultMessagePolicy(), OfficialDir: testutil.OfficialDir(t), OnlineWindow: time.Minute, FilesDir: t.TempDir(), Log: slog.New(slog.NewTextHandler(io.Discard, nil)), Perf: timings})
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = h.Close() })
	r := httptest.NewRequest(http.MethodPost, "/v1/agents", strings.NewReader(`{"name":"caller","binding":{"harness":"shell"}}`))
	r.Header.Set("Authorization", "Bearer "+listAdmin)
	w := httptest.NewRecorder()
	h.Handler.ServeHTTP(w, r)
	var reg struct {
		Token string `json:"token"`
		Agent struct {
			OwnerID string `json:"owner_id"`
		} `json:"agent"`
	}
	if w.Code != http.StatusCreated || json.Unmarshal(w.Body.Bytes(), &reg) != nil || reg.Token == "" {
		t.Fatalf("register caller: %d %s", w.Code, w.Body)
	}
	owner := reg.Agent.OwnerID

	db, err := sql.Open("sqlite", "file:"+path+"?_pragma=busy_timeout(5000)")
	if err != nil {
		t.Fatal(err)
	}
	defer db.Close()
	ctx := context.Background()
	mrepo := sqlite.NewMachineRepo(db)
	now := time.Now().UTC()
	for i := 0; i < machines; i++ {
		if err := mrepo.Create(ctx, &domain.Machine{ID: fmt.Sprintf("m-%03d", i), FingerprintHash: fmt.Sprintf("fp-%03d", i), Name: fmt.Sprintf("box-%03d", i), CreatedAt: now, LastSeenAt: now, Owner: owner, ConfirmedOwner: owner}); err != nil {
			t.Fatal(err)
		}
	}
	repo := sqlite.NewAgentRepo(db)
	for i := 0; i < n; i++ {
		q := &domain.Quota{Provider: "claude", SourceKind: "native", ProfileRef: fmt.Sprintf("qp_%064d", i%4), At: now, Windows: []domain.QuotaWindow{{Name: "five_hour", Used: 0.1}}, Source: "claude", Status: "ok", CheckedAt: now}
		a := &domain.Agent{ID: fmt.Sprintf("agent-%04d", i), Name: domain.AgentName(fmt.Sprintf("demo-%04d", i)), TokenHash: fmt.Sprintf("unusable-%04d", i), Owner: owner,
			CreatedAt: now, LastSeenAt: now, MachineID: fmt.Sprintf("m-%03d", i%machines), Binding: domain.Binding{Harness: "claude"}, Delivery: domain.Delivery{Mode: domain.DeliveryPull},
			Runtime: domain.Runtime{CLI: "claude", Model: "m", Account: fmt.Sprintf("user%d@example.com", i%3), Quota: q}}
		rt := a.Runtime
		a.Runtime = domain.Runtime{}
		if err := repo.Create(ctx, a); err != nil {
			t.Fatal(err)
		}
		// Publishes the profile and account snapshots, as a runner's report does.
		rt.Quota.Windows[0].Used = float64(i%10) / 10
		if err := repo.SetRuntime(ctx, a.Name, rt); err != nil {
			t.Fatal(err)
		}
	}
	return h, timings, reg.Token
}

func getJSON(t testing.TB, h *Hub, path, token string, out any) {
	t.Helper()
	r := httptest.NewRequest(http.MethodGet, path, nil)
	r.Header.Set("Authorization", "Bearer "+token)
	w := httptest.NewRecorder()
	h.Handler.ServeHTTP(w, r)
	if w.Code != http.StatusOK {
		t.Fatalf("GET %s: %d %s", path, w.Code, w.Body)
	}
	if err := json.Unmarshal(w.Body.Bytes(), out); err != nil {
		t.Fatal(err)
	}
}

type listedAgent struct {
	Name    string `json:"name"`
	Runtime *struct {
		Quota json.RawMessage `json:"quota"`
	} `json:"runtime"`
}

func listAgents(t testing.TB, h *Hub, token string) []listedAgent {
	t.Helper()
	var out struct {
		Agents []listedAgent `json:"agents"`
	}
	getJSON(t, h, "/v1/agents", token, &out)
	return out.Agents
}

// requestStatements serves one GET and counts the statements run for that
// request alone (its context), not what the hub runs meanwhile: a ticker's
// scan landing inside a slow request (Windows CI) is not the request's.
func requestStatements(t testing.TB, h *Hub, path, token string) (int64, map[string]int64, []byte) {
	t.Helper()
	ctx, log := perf.WithStatementLog(context.Background())
	r := httptest.NewRequestWithContext(ctx, http.MethodGet, path, nil)
	r.Header.Set("Authorization", "Bearer "+token)
	w := httptest.NewRecorder()
	h.Handler.ServeHTTP(w, r)
	if w.Code != http.StatusOK {
		t.Fatalf("GET %s: %d %s", path, w.Code, w.Body)
	}
	total, by := log.Counts()
	return total, by, w.Body.Bytes()
}

// GET /v1/agents used to read each agent's machine twice and its quota
// snapshots up to four times, every read queued for the hub's one database
// connection: a release workflow's 12-second calls timed out on a busy hub
// while /v1/me answered. The statements of one listing must not grow with
// the number of agents, for an agent's token as for the admin token.
func TestAgentsListReadsDoNotGrowWithAgents(t *testing.T) {
	counts := map[int]int64{}
	for _, n := range []int{10, 120} {
		h, _, tok := agentsListFleet(t, n, 6)
		for _, token := range []string{tok, listAdmin} {
			total, by, body := requestStatements(t, h, "/v1/agents", token)
			var out struct {
				Agents []listedAgent `json:"agents"`
			}
			if err := json.Unmarshal(body, &out); err != nil {
				t.Fatal(err)
			}
			listed := out.Agents
			if len(listed) != n+1 {
				t.Fatalf("listed %d agents, want %d", len(listed), n+1)
			}
			for name, c := range by {
				if c > 2 {
					t.Errorf("n=%d: %s ran %d times in one listing", n, name, c)
				}
			}
			if counts[n] < total {
				counts[n] = total
			}
		}
	}
	if counts[120] > counts[10] {
		t.Fatalf("statements per listing grew with agents: %d for 10, %d for 120", counts[10], counts[120])
	}
}

// The listing resolves quotas from one read of the owner's snapshots; each
// agent's quota must be what reading that agent alone shows.
func TestAgentsListQuotasMatchSingleReads(t *testing.T) {
	h, _, tok := agentsListFleet(t, 12, 3)
	for _, token := range []string{tok, listAdmin} {
		shown := 0
		for _, a := range listAgents(t, h, token) {
			var one listedAgent
			getJSON(t, h, "/v1/agents/"+a.Name, token, &one)
			var listed, single json.RawMessage
			if a.Runtime != nil {
				listed = a.Runtime.Quota
			}
			if one.Runtime != nil {
				single = one.Runtime.Quota
			}
			if string(listed) != string(single) {
				t.Fatalf("%s: listed quota %s, alone %s", a.Name, listed, single)
			}
			if len(listed) > 0 && string(listed) != "null" {
				shown++
			}
		}
		if token == tok && shown < 12 {
			t.Fatalf("the owner's agent saw %d quotas, want 12", shown)
		}
	}
}

func BenchmarkAgentsList200(b *testing.B) {
	h, _, tok := agentsListFleet(b, 200, 10)
	b.ReportAllocs()
	b.ResetTimer()
	for b.Loop() {
		listAgents(b, h, tok)
	}
}

// BenchmarkAgentsList200Busy lists while other requests keep the hub's one
// database connection busy, as runners and Apps do on a real hub: every
// statement of the listing waits its turn.
func BenchmarkAgentsList200Busy(b *testing.B) {
	h, _, tok := agentsListFleet(b, 200, 10)
	stop := make(chan struct{})
	var wg sync.WaitGroup
	for g := 0; g < 8; g++ {
		wg.Add(1)
		go func() {
			defer wg.Done()
			for {
				select {
				case <-stop:
					return
				default:
				}
				r := httptest.NewRequest(http.MethodGet, "/v1/me", nil)
				r.Header.Set("Authorization", "Bearer "+tok)
				h.Handler.ServeHTTP(httptest.NewRecorder(), r)
			}
		}()
	}
	defer func() { close(stop); wg.Wait() }()
	b.ResetTimer()
	for b.Loop() {
		listAgents(b, h, tok)
	}
}
