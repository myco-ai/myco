package httpapi

import (
	"bytes"
	"context"
	"database/sql"
	"encoding/base64"
	"encoding/json"
	"fmt"
	"net/http/httptest"
	"net/url"
	"path/filepath"
	"testing"
	"time"

	"github.com/myco-ai/myco/internal/api"
	"github.com/myco-ai/myco/internal/app"
	"github.com/myco-ai/myco/internal/domain"
	"github.com/myco-ai/myco/internal/infra/sqlite"
)

type historyRig struct {
	t      *testing.T
	db     *sql.DB
	s      *Server
	agents *sqlite.AgentRepo
	repo   *sqlite.ForkHistoryRepo
	at     time.Time
}

func newHistoryRig(t *testing.T) *historyRig {
	t.Helper()
	db, err := sqlite.Open(filepath.Join(t.TempDir(), "hub.db"))
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { db.Close() })
	ar := sqlite.NewAgentRepo(db)
	svc := app.NewAgentService(ar, nil, nil, app.SystemClock{}, time.Minute, nil)
	s := New(svc, nil, nil, "admin", nil)
	repo := sqlite.NewForkHistoryRepo(db)
	s.SetForkHistory(repo)
	s.SetHidden(app.NewHiddenService(sqlite.NewSettingRepo(db)))
	mr := sqlite.NewMachineRepo(db)
	err = mr.Create(context.Background(), &domain.Machine{ID: "machine", Owner: "owner", CreatedAt: time.Now(), FingerprintHash: "fingerprint"})
	if err != nil {
		t.Fatal(err)
	}
	s.machines = app.NewMachineService(mr, ar, nil, nil, app.SystemClock{}, time.Minute)
	r := &historyRig{t: t, db: db, s: s, agents: ar, repo: repo, at: time.Now().UTC().Truncate(time.Millisecond).Add(-time.Minute)}
	r.agent("source", "source-id")
	r.agent("copy", "copy-id")
	return r
}
func (r *historyRig) agent(name, id string) *domain.Agent {
	r.t.Helper()
	a := &domain.Agent{ID: id, Name: domain.AgentName(name), DisplayName: "snapshot", Owner: "owner", TokenHash: id, MachineID: "machine", CreatedAt: r.at.Add(-time.Hour), Binding: domain.Binding{Harness: "claude", SessionID: "session"}}
	if err := r.agents.Create(context.Background(), a); err != nil {
		r.t.Fatal(err)
	}
	if err := r.agents.SetMachine(context.Background(), a.Name, a.MachineID); err != nil {
		r.t.Fatal(err)
	}
	return a
}
func (r *historyRig) provenance(source bool) {
	f := domain.ForkHistory{TargetID: "copy-id", MachineID: "machine", CopiedAt: r.at.Add(time.Second)}
	if source {
		f.SourceID = "source-id"
		f.SourceName = "source"
		f.SourceDisplayName = "original label"
	}
	if err := r.repo.Create(context.Background(), f); err != nil {
		r.t.Fatal(err)
	}
}
func (r *historyRig) msg(id string, from, to domain.AgentName, at time.Time) {
	r.t.Helper()
	m := &domain.Message{ID: id, From: from, To: to, Type: domain.TypeNote, Status: domain.StatusDone, Body: id, ThreadID: id, CreatedAt: at, UpdatedAt: at}
	if err := sqlite.NewMessageRepo(r.db).Create(context.Background(), m); err != nil {
		r.t.Fatal(err)
	}
}
func (r *historyRig) read(name, cursor string, limit int, viewer *domain.Agent) (api.ForkHistory, int) {
	r.t.Helper()
	req := httptest.NewRequest("GET", fmt.Sprintf("/unused?limit=%d&cursor=%s", limit, url.QueryEscape(cursor)), nil)
	req.SetPathValue("name", name)
	req.Header.Set("Authorization", "Bearer admin")
	if viewer != nil {
		req = req.WithContext(context.WithValue(req.Context(), callerAgentKey{}, viewer))
	}
	w := httptest.NewRecorder()
	r.s.consoleForkHistory(w, req)
	var out api.ForkHistory
	if w.Code == 200 {
		if err := json.Unmarshal(w.Body.Bytes(), &out); err != nil {
			r.t.Fatal(err)
		}
	}
	return out, w.Code
}
func assertUnavailableHistory(t *testing.T, out api.ForkHistory, code int) {
	t.Helper()
	if code != 200 || !out.IsCopy || out.Source != nil || out.CopiedAt != nil || len(out.Messages) != 0 || out.More || out.NextCursor != "" {
		t.Fatalf("source leaked or unexpected result: %d %+v", code, out)
	}
}
func TestForkHistoryStablePaginationAndCutoff(t *testing.T) {
	r := newHistoryRig(t)
	r.provenance(true)
	for i := 0; i < 7; i++ {
		r.msg(fmt.Sprintf("m%d", i), "source", "@console:admin", r.at)
	}
	r.msg("other-person", "source", "@console:other", r.at)
	r.msg("other-agent", "peer", "source", r.at)
	r.msg("boundary", "source", "@console:admin", r.at.Add(time.Second))
	r.msg("later", "source", "@console:admin", r.at.Add(2*time.Second))
	r.msg("before-agent-existed", "source", "@console:admin", r.at.Add(-2*time.Hour))
	_, err := r.s.hidden.Update(context.Background(), "d:admin", []string{"m4"}, nil)
	if err != nil {
		t.Fatal(err)
	}
	cursor := ""
	seen := map[string]bool{}
	for page := 0; page < 4; page++ {
		out, code := r.read("copy", cursor, 2, nil)
		if code != 200 || !out.IsCopy || out.Source == nil || out.Source.DisplayName != "original label" {
			t.Fatalf("%d %+v", code, out)
		}
		for i, m := range out.Messages {
			if seen[m.ID] || m.ID == "m4" || len(m.ID) != 2 {
				t.Fatalf("unexpected/duplicate row %+v", m)
			}
			if i > 0 && out.Messages[i-1].ID >= m.ID {
				t.Fatal("page is not ordered")
			}
			seen[m.ID] = true
		}
		if !out.More {
			break
		}
		if out.NextCursor == "" || out.NextCursor == cursor {
			t.Fatal("cursor did not advance")
		}
		cursor = out.NextCursor
	}
	if len(seen) != 6 {
		t.Fatal(seen)
	}
	// Each page rechecks hidden state and permission, not just cursor validity.
	out, _ := r.read("copy", "", 2, nil)
	_, err = r.s.hidden.Update(context.Background(), "d:admin", []string{"m3"}, nil)
	if err != nil {
		t.Fatal(err)
	}
	next, code := r.read("copy", out.NextCursor, 200, nil)
	if code != 200 {
		t.Fatal(code)
	}
	for _, m := range next.Messages {
		if m.ID == "m3" {
			t.Fatal("newly hidden row leaked")
		}
	}
}
func TestForkHistoryUnavailableSourceAndPendingIdentity(t *testing.T) {
	for _, mode := range []string{"pending", "wrong-machine", "private-source", "deleted-source", "renamed-address", "reused-address", "private-copy"} {
		t.Run(mode, func(t *testing.T) {
			r := newHistoryRig(t)
			r.provenance(true)
			r.msg("old", "source", "@console:admin", r.at)
			var viewer *domain.Agent
			switch mode {
			case "pending":
				r.agents.SetMachine(context.Background(), "copy", "")
			case "wrong-machine":
				r.agents.SetMachine(context.Background(), "copy", "elsewhere")
			case "private-source":
				a, _ := r.agents.Get(context.Background(), "source")
				a.Visibility = domain.VisibilityPrivate
				r.agents.Save(context.Background(), a)
				viewer = &domain.Agent{Name: "viewer", Owner: "other"}
			case "renamed-address":
				r.db.Exec(`UPDATE agents SET name='renamed-source' WHERE id='source-id'`)
			case "deleted-source":
				r.agents.Delete(context.Background(), "source")
			case "reused-address":
				r.agents.Delete(context.Background(), "source")
				r.agent("source", "replacement")
			case "private-copy":
				a, _ := r.agents.Get(context.Background(), "copy")
				a.Visibility = domain.VisibilityPrivate
				r.agents.Save(context.Background(), a)
				viewer = &domain.Agent{Name: "viewer", Owner: "other"}
			}
			out, code := r.read("copy", "", 50, viewer)
			if mode == "private-copy" {
				if code != 404 {
					t.Fatal(code)
				}
				return
			}
			assertUnavailableHistory(t, out, code)
		})
	}
}
func TestForkHistoryUnknownImportAndSessionChange(t *testing.T) {
	r := newHistoryRig(t)
	out, code := r.read("copy", "", 50, nil)
	if code != 200 || out.IsCopy || len(out.Messages) != 0 {
		t.Fatal(code, out)
	}
	r.provenance(false)
	out, code = r.read("copy", "", 50, nil)
	assertUnavailableHistory(t, out, code)
	r2 := newHistoryRig(t)
	r2.provenance(true)
	a, _ := r2.agents.Get(context.Background(), "copy")
	a.Binding.SessionID = "real-native-session"
	r2.agents.Save(context.Background(), a)
	src, _ := r2.agents.Get(context.Background(), "source")
	src.DisplayName = "renamed display"
	r2.agents.Save(context.Background(), src)
	out, code = r2.read("copy", "", 50, nil)
	if code != 200 || out.Source == nil || out.Source.DisplayName != "original label" || len(out.Messages) != 0 {
		t.Fatal(code, out)
	}
}
func TestForkHistoryCursorScopeAndImmutableRecord(t *testing.T) {
	r := newHistoryRig(t)
	r.provenance(true)
	r.msg("m1", "source", "@console:admin", r.at)
	r.msg("m2", "source", "@console:admin", r.at)
	out, _ := r.read("copy", "", 1, nil)
	b, _ := base64.RawURLEncoding.DecodeString(out.NextCursor)
	var c forkHistoryCursor
	json.Unmarshal(b, &c)
	for _, mode := range []string{"copy", "viewer", "cutoff"} {
		bad := c
		switch mode {
		case "copy":
			bad.Target = "another-id"
		case "viewer":
			bad.Viewer = "@console:someone"
		case "cutoff":
			bad.Before = r.at.Add(time.Hour).UnixMilli()
		}
		b, _ := json.Marshal(bad)
		_, code := r.read("copy", base64.RawURLEncoding.EncodeToString(b), 1, nil)
		if code != 400 {
			t.Fatal(mode, code)
		}
	}
	if err := r.repo.Create(context.Background(), domain.ForkHistory{TargetID: "copy-id", MachineID: "elsewhere"}); err == nil {
		t.Fatal("provenance overwritten")
	}
	f, _ := r.repo.Get(context.Background(), "copy-id")
	if f.SourceID != "source-id" {
		t.Fatal(f)
	}
}

func TestForkHistorySpawnSourceProofAndPendingTarget(t *testing.T) {
	r := newHistoryRig(t)
	ctx := context.Background()
	req := httptest.NewRequest("POST", "/unused", nil)
	req.SetPathValue("id", "machine")
	good := api.SpawnRequest{CLI: "claude", ForkFrom: "session", ForkSourceID: "source-id"}
	p, err := r.s.prepareForkHistory(req, good)
	if err != nil || p.provenance.SourceID != "source-id" {
		t.Fatal(p, err)
	}
	for _, mode := range []string{"id", "machine", "cli", "session", "without-fork", "private"} {
		t.Run(mode, func(t *testing.T) {
			rr := newHistoryRig(t)
			in := good
			request := req.Clone(ctx)
			switch mode {
			case "id":
				in.ForkSourceID = "invented"
			case "machine":
				rr.agents.SetMachine(ctx, "source", "another-machine")
			case "cli":
				in.CLI = "codex"
			case "session":
				in.ForkFrom = "other-session"
			case "without-fork":
				in.ForkFrom = ""
			case "private":
				a, _ := rr.agents.Get(ctx, "source")
				a.Visibility = domain.VisibilityPrivate
				rr.agents.Save(ctx, a)
				request = request.WithContext(context.WithValue(ctx, callerAgentKey{}, &domain.Agent{Name: "peer", Owner: "someone"}))
			}
			if _, err := rr.s.prepareForkHistory(request, in); err == nil {
				t.Fatal("unverified source accepted")
			}
		})
	}
	// Existing targets cannot be relabelled by a machine response, even if fresh.
	existing, _ := r.agents.Get(ctx, "copy")
	existing.CreatedAt = p.provenance.CopiedAt
	r.db.Exec(`UPDATE agents SET created_at=? WHERE id=?`, existing.CreatedAt.UnixMilli(), existing.ID)
	res := api.SpawnResult{Agent: "copy", SessionID: "session", CLI: "claude"}
	if err := r.s.recordForkHistory(req, good, res, p); err == nil {
		t.Fatal("existing identity accepted")
	}
	fresh := r.agent("new-copy", "new-copy-id")
	r.db.Exec(`UPDATE agents SET created_at=? WHERE id=?`, p.provenance.CopiedAt.UnixMilli(), fresh.ID)
	if err := r.agents.SetMachine(ctx, fresh.Name, ""); err != nil {
		t.Fatal(err)
	}
	res.Agent = "new-copy"
	if err := r.s.recordForkHistory(req, good, res, p); err != nil {
		t.Fatal(err)
	}
	out, code := r.read("new-copy", "", 50, nil)
	assertUnavailableHistory(t, out, code)
	if err := r.agents.SetMachine(ctx, fresh.Name, "machine"); err != nil {
		t.Fatal(err)
	}
	fresh, _ = r.agents.Get(ctx, fresh.Name)
	fresh.Binding.SessionID = "actual-native-id"
	r.agents.Save(ctx, fresh)
	out, code = r.read("new-copy", "", 50, nil)
	if code != 200 || out.Source == nil || !out.IsCopy {
		t.Fatal(code, out)
	}
}

func TestForkHistorySpawnPreservesMachineDefaultCLI(t *testing.T) {
	for _, cli := range []string{"", "  "} {
		for _, sourceID := range []string{"", "source-id"} {
			t.Run(fmt.Sprintf("cli=%q/source=%q", cli, sourceID), func(t *testing.T) {
				r := newHistoryRig(t)
				ctx := context.Background()
				req := httptest.NewRequest("POST", "/", nil)
				req.SetPathValue("id", "machine")
				in := api.SpawnRequest{CLI: cli, ForkFrom: "session", ForkSourceID: sourceID}
				p, err := r.s.prepareForkHistory(req, in)
				if err != nil {
					t.Fatal("default-CLI copy rejected before dispatch", err)
				}
				// The established machine contract resolves an omitted CLI to
				// Claude. A successful copy reply must remain successful.
				a := r.agent("new-copy", "new-copy-id")
				_, err = r.db.ExecContext(ctx, `UPDATE agents SET created_at=? WHERE id=?`, p.provenance.CopiedAt.UnixMilli(), a.ID)
				if err != nil {
					t.Fatal(err)
				}
				res := api.SpawnResult{Agent: string(a.Name), CLI: "claude", SessionID: "session"}
				if err := r.s.recordForkHistory(req, in, res, p); err != nil {
					t.Fatal("default-CLI copy rejected after dispatch", err)
				}
				out, code := r.read("new-copy", "", 50, nil)
				if sourceID == "" {
					assertUnavailableHistory(t, out, code)
				} else if code != 200 || !out.IsCopy || out.Source == nil || out.Source.Name != "source" {
					t.Fatal(code, out)
				}
			})
		}
	}
}

func TestForkHistorySpawnRejectsWrongNewIdentity(t *testing.T) {
	for _, mode := range []string{"owner", "session", "machine", "cli", "missing-session", "old", "storage-failure"} {
		t.Run(mode, func(t *testing.T) {
			r := newHistoryRig(t)
			ctx := context.Background()
			req := httptest.NewRequest("POST", "/", nil)
			req.SetPathValue("id", "machine")
			in := api.SpawnRequest{CLI: "claude", ForkFrom: "session", ForkSourceID: "source-id"}
			p, err := r.s.prepareForkHistory(req, in)
			if err != nil {
				t.Fatal(err)
			}
			a := r.agent("new-copy", "new-id")
			a.CreatedAt = p.provenance.CopiedAt
			r.db.Exec(`UPDATE agents SET created_at=? WHERE id=?`, a.CreatedAt.UnixMilli(), a.ID)
			res := api.SpawnResult{Agent: string(a.Name), CLI: "claude", SessionID: "session"}
			switch mode {
			case "owner":
				a.Owner = "other"
			case "session":
				res.SessionID = "wrong"
			case "machine":
				r.agents.SetMachine(ctx, a.Name, "another")
			case "cli":
				a.Binding.Harness = "codex"
			case "missing-session":
				res.SessionID = ""
			case "old":
				r.db.Exec(`UPDATE agents SET created_at=1 WHERE id=?`, a.ID)
			case "storage-failure":
				r.db.Exec(`DROP TABLE agent_fork_history`)
			}
			r.agents.Save(ctx, a)
			if err := r.s.recordForkHistory(req, in, res, p); err == nil {
				t.Fatal("invalid target or failed persistence accepted")
			}
		})
	}
}

func TestForkHistoryHTTPAuthorizationAndUnknownHub(t *testing.T) {
	r := newHistoryRig(t)
	r.provenance(true)
	for _, token := range []string{"", "admin"} {
		req := httptest.NewRequest("GET", "/v1/console/agents/copy/fork-history", nil)
		if token != "" {
			req.Header.Set("Authorization", "Bearer "+token)
		}
		w := httptest.NewRecorder()
		r.s.ServeHTTP(w, req)
		want := 200
		if token == "" {
			want = 401
		}
		if w.Code != want {
			t.Fatal(w.Code, w.Body.String())
		}
	}
	r.s.SetForkHistory(nil)
	out, code := r.read("copy", "", 50, nil)
	if code != 404 || out.IsCopy {
		t.Fatal(code, out)
	}
}

func TestForkHistorySourceIDNeverReachesOldMachineDecoder(t *testing.T) {
	in := api.SpawnRequest{CLI: "claude", Dir: "/work", ForkFrom: "native-session", ForkSourceID: "source-id"}
	b := machineSpawnBody(in)
	var fields map[string]json.RawMessage
	if err := json.Unmarshal(b, &fields); err != nil {
		t.Fatal(err)
	}
	if _, ok := fields["fork_source_id"]; ok {
		t.Fatal("Hub-only ID leaked to old machine", string(b))
	}
	var old struct {
		CLI      string `json:"cli"`
		Dir      string `json:"dir"`
		ForkFrom string `json:"fork_from"`
	}
	dec := json.NewDecoder(bytes.NewReader(b))
	dec.DisallowUnknownFields()
	if err := dec.Decode(&old); err != nil {
		t.Fatal(err)
	}
	if old.ForkFrom != in.ForkFrom || in.ForkSourceID != "source-id" {
		t.Fatal("copy marker or original provenance input changed")
	}
}

type historySourceFailureRepo struct {
	domain.AgentRepository
	code domain.ErrorCode
}

func (r historySourceFailureRepo) Get(ctx context.Context, name domain.AgentName) (*domain.Agent, error) {
	if name == "source" {
		return nil, domain.Errf(r.code, "sensitive recorded source identity")
	}
	return r.AgentRepository.Get(ctx, name)
}
func TestForkHistorySourceResolverErrorsNeverRevealIdentity(t *testing.T) {
	for _, code := range []domain.ErrorCode{domain.CodeInvalidArgument, domain.CodePermissionDenied, domain.CodeInternal} {
		t.Run(string(code), func(t *testing.T) {
			r := newHistoryRig(t)
			r.provenance(true)
			r.s.agents = app.NewAgentService(historySourceFailureRepo{r.agents, code}, nil, nil, app.SystemClock{}, time.Minute, nil)
			req := httptest.NewRequest("GET", "/", nil)
			req.SetPathValue("name", "copy")
			w := httptest.NewRecorder()
			r.s.consoleForkHistory(w, req)
			if bytes.Contains(w.Body.Bytes(), []byte("sensitive")) || bytes.Contains(w.Body.Bytes(), []byte("source-id")) {
				t.Fatal("source error leaked identity", w.Body.String())
			}
			want := 200
			if code == domain.CodeInternal {
				want = 500
			}
			if w.Code != want {
				t.Fatal(w.Code, w.Body.String())
			}
		})
	}
}
