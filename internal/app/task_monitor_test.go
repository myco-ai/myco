package app_test

import (
	"context"
	"strings"
	"testing"
	"time"

	"github.com/myco-ai/myco/internal/app"
	"github.com/myco-ai/myco/internal/domain"
	"github.com/myco-ai/myco/internal/infra/notify"
	"github.com/myco-ai/myco/internal/infra/security"
	"github.com/myco-ai/myco/internal/infra/sqlite"
)

func TestTaskMonitorBatchesAcrossProjectsAndCancelsResolvedPending(t *testing.T) {
	ctx := context.Background()
	db, err := sqlite.Open(":memory:")
	if err != nil {
		t.Fatal(err)
	}
	defer db.Close()
	clock := &fakeClock{t: time.Date(2026, 1, 1, 12, 0, 0, 0, time.UTC)}
	agents := sqlite.NewAgentRepo(db)
	messages := sqlite.NewMessageRepo(db)
	repo := sqlite.NewTaskMonitorRepo(db)
	for _, name := range []string{"lead", "other", "worker"} {
		if err = agents.Create(ctx, &domain.Agent{ID: name, Name: domain.AgentName(name), TokenHash: name, CreatedAt: clock.t, LastSeenAt: clock.t}); err != nil {
			t.Fatal(err)
		}
	}
	svc := app.NewMessageService(agents, messages, notify.NewMemory(), security.IDs{}, clock, app.DefaultMessagePolicy())
	monitor := func() *app.TaskMonitorService {
		return app.NewTaskMonitorService(repo, nil, svc, nil, security.IDs{}, clock, time.Minute)
	}
	add := func(id, from, project string) {
		t.Helper()
		m, _ := domain.NewMessage(id, domain.AgentName(from), "worker", domain.TypeTask, "private task body", "", "", "", clock.t.Add(-time.Hour))
		m.Project = project
		if err := messages.Create(ctx, m); err != nil {
			t.Fatal(err)
		}
	}
	count := func(who domain.AgentName) (int, string) {
		t.Helper()
		xs, err := messages.ListRecent(ctx, who, 100)
		if err != nil {
			t.Fatal(err)
		}
		n := 0
		var text string
		for _, x := range xs {
			if x.Type == domain.TypeNote {
				n++
				text += x.Body
			}
		}
		return n, text
	}
	add("a", "lead", "one")
	add("b", "lead", "two")
	add("c", "other", "")
	if err = monitor().Tick(ctx); err != nil {
		t.Fatal(err)
	}
	if n, text := count("lead"); n != 1 || !strings.Contains(text, "a to worker") || !strings.Contains(text, "b to worker") || strings.Contains(text, "private task body") {
		t.Fatalf("cross-project batch %d %s", n, text)
	}
	if n, _ := count("other"); n != 1 {
		t.Fatal(n)
	}
	add("later", "lead", "")
	add("still-open", "other", "")
	if err = monitor().Tick(ctx); err != nil {
		t.Fatal(err)
	}
	if n, _ := count("lead"); n != 1 {
		t.Fatal("cooldown reset on service restart", n)
	}
	if _, err = messages.Mutate(ctx, "later", func(m *domain.Message) ([]*domain.Message, error) { m.Status = domain.StatusDone; return nil, nil }); err != nil {
		t.Fatal(err)
	}
	clock.t = clock.t.Add(app.TaskAlertCooldown)
	if err = monitor().Tick(ctx); err != nil {
		t.Fatal(err)
	}
	if n, text := count("lead"); n != 1 || strings.Contains(text, "later") {
		t.Fatalf("resolved pending alert sent %d %s", n, text)
	}
	if n, text := count("other"); n != 2 || strings.Count(text, "c to worker") != 1 {
		t.Fatalf("dedup or delivery %d %s", n, text)
	}
	cancelled, cancel := context.WithCancel(ctx)
	cancel()
	if err = monitor().Tick(cancelled); err == nil {
		t.Fatal("cancelled evaluation succeeded")
	}
}
func TestTaskBoardPermissionsPoliciesAndActiveAt(t *testing.T) {
	ctx := context.Background()
	db, err := sqlite.Open(":memory:")
	if err != nil {
		t.Fatal(err)
	}
	defer db.Close()
	clock := &fakeClock{t: time.Date(2026, 1, 1, 12, 0, 0, 0, time.UTC)}
	agents := sqlite.NewAgentRepo(db)
	projects := sqlite.NewProjectRepo(db)
	messages := sqlite.NewMessageRepo(db)
	repo := sqlite.NewTaskMonitorRepo(db)
	for _, name := range []string{"coord", "member", "worker"} {
		if err = agents.Create(ctx, &domain.Agent{ID: name, Name: domain.AgentName(name), TokenHash: name, Owner: "owner", CreatedAt: clock.t}); err != nil {
			t.Fatal(err)
		}
	}
	p := &domain.Project{ID: "p", Name: "acme", Owner: "owner", Visibility: domain.ProjectTeam, CreatedAt: clock.t, UpdatedAt: clock.t}
	if err = projects.Create(ctx, p); err != nil {
		t.Fatal(err)
	}
	for _, name := range []string{"coord", "member"} {
		role := domain.ProjectRoleMember
		if name == "coord" {
			role = domain.ProjectRoleCoordinator
		}
		if err = projects.PutMember(ctx, &domain.ProjectMember{Project: p.ID, Agent: domain.AgentName(name), Role: role, AddedAt: clock.t}); err != nil {
			t.Fatal(err)
		}
	}
	projectSvc := app.NewProjectService(projects, agents, security.IDs{}, clock)
	m := app.NewTaskMonitorService(repo, projectSvc, nil, nil, security.IDs{}, clock, time.Minute)
	a, _ := agents.Get(ctx, "coord")
	member, _ := agents.Get(ctx, "member")
	by := app.Actor{Agent: a}
	ordinary := app.Actor{Agent: member}
	owner := app.Actor{Member: &domain.Member{ID: "owner", Name: "owner", Role: domain.RoleMember}}
	d := 20 * time.Minute
	if _, err = m.AlertPolicy(ctx, ordinary, "acme", &d, false); !domain.IsCode(err, domain.CodePermissionDenied) {
		t.Fatal("ordinary agent inherited its owner's rights", err)
	}
	if _, err = m.AlertPolicy(ctx, owner, "acme", &d, false); err != nil {
		t.Fatal(err)
	}
	p.Title = "unrelated project edit"
	if err = projects.Save(ctx, p); err != nil {
		t.Fatal(err)
	}
	policy, err := m.AlertPolicy(ctx, by, "acme", nil, false)
	if err != nil || policy.StaleSeconds != 1200 {
		t.Fatal("ordinary project save lost policy", policy, err)
	}
	add := func(id, from string, status domain.Status, at time.Time) {
		t.Helper()
		x, _ := domain.NewMessage(id, domain.AgentName(from), "worker", domain.TypeTask, "private", "", "", "", clock.t.Add(-time.Hour))
		x.Project = p.Name
		x.Status = status
		if err = messages.Create(ctx, x); err != nil {
			t.Fatal(err)
		}
		if err = messages.TouchActive(ctx, id, at); err != nil {
			t.Fatal(err)
		}
	}
	add("fresh", "coord", domain.StatusAcked, clock.t.Add(-time.Minute))
	add("stale", "coord", domain.StatusHeld, clock.t.Add(-21*time.Minute))
	add("other", "member", domain.StatusQueued, time.Time{})
	board, err := m.Board(ctx, by, "", false, 0)
	if err != nil || len(board.Tasks) != 2 || board.Tasks[0].ID != "stale" || !board.Tasks[0].Stale || board.Tasks[1].Stale {
		t.Fatal(board, err)
	}
	all, err := m.Board(ctx, owner, "acme", true, 0)
	if err != nil || len(all.Tasks) != 3 {
		t.Fatal(all, err)
	}
	if _, err = m.Board(ctx, ordinary, "acme", true, 0); !domain.IsCode(err, domain.CodePermissionDenied) {
		t.Fatal(err)
	}
	if _, err = m.Board(ctx, by, "", true, 0); !domain.IsCode(err, domain.CodeInvalidArgument) {
		t.Fatal(err)
	}
	// Board override affects display only.
	board, err = m.Board(ctx, by, "acme", false, 30*time.Minute)
	if err != nil || board.Tasks[0].Stale {
		t.Fatal(board, err)
	}
	policy, err = m.AlertPolicy(ctx, by, "acme", nil, false)
	if err != nil || policy.StaleSeconds != 1200 {
		t.Fatal(policy, err)
	}
	// Revocation is checked afresh, including for dry runs.
	if _, err = db.ExecContext(ctx, `UPDATE project_members SET role='member' WHERE project='p' AND agent='coord'`); err != nil {
		t.Fatal(err)
	}
	if _, err = m.AlertPolicy(ctx, by, "acme", &d, true); !domain.IsCode(err, domain.CodePermissionDenied) {
		t.Fatal("revoked coordinator accepted", err)
	}
}

// The agent holding a quiet task is reminded, with what to do, again after
// each gap until the task moves; a person's project task also reaches the
// project's coordinator. Shell nodes, held or asking tasks get nothing.
func TestTaskMonitorRemindsRecipientAndCoordinator(t *testing.T) {
	ctx := context.Background()
	db, err := sqlite.Open(":memory:")
	if err != nil {
		t.Fatal(err)
	}
	defer db.Close()
	clock := &fakeClock{t: time.Date(2026, 1, 1, 12, 0, 0, 0, time.UTC)}
	agents := sqlite.NewAgentRepo(db)
	projects := sqlite.NewProjectRepo(db)
	messages := sqlite.NewMessageRepo(db)
	if err = sqlite.NewMemberRepo(db).Create(ctx, &domain.Member{ID: "m-alice", Name: "alice", Role: domain.RoleMember, CreatedAt: clock.t}); err != nil {
		t.Fatal(err)
	}
	for name, harness := range map[string]string{"worker": "claude", "coord": "codex", "box": domain.HarnessExec, "asker": "claude", "holder": "claude"} {
		if err = agents.Create(ctx, &domain.Agent{ID: name, Name: domain.AgentName(name), TokenHash: name, Owner: "m-alice", Binding: domain.Binding{Harness: harness}, CreatedAt: clock.t, LastSeenAt: clock.t}); err != nil {
			t.Fatal(err)
		}
	}
	p := &domain.Project{ID: "p", Name: "site", Owner: "m-alice", Visibility: domain.ProjectTeam, CreatedAt: clock.t, UpdatedAt: clock.t}
	if err = projects.Create(ctx, p); err != nil {
		t.Fatal(err)
	}
	for name, role := range map[string]domain.ProjectRole{"coord": domain.ProjectRoleCoordinator, "worker": domain.ProjectRoleMember} {
		if err = projects.PutMember(ctx, &domain.ProjectMember{Project: p.ID, Agent: domain.AgentName(name), Role: role, AddedAt: clock.t}); err != nil {
			t.Fatal(err)
		}
	}
	svc := app.NewMessageService(agents, messages, notify.NewMemory(), security.IDs{}, clock, app.DefaultMessagePolicy())
	monitor := app.NewTaskMonitorService(sqlite.NewTaskMonitorRepo(db), app.NewProjectService(projects, agents, security.IDs{}, clock), svc, nil, security.IDs{}, clock, time.Hour)
	add := func(id, to string, mutate func(*domain.Message)) {
		t.Helper()
		m, _ := domain.NewMessage(id, "@console:alice", domain.AgentName(to), domain.TypeTask, "private task body", "", "", "", clock.t.Add(-16*time.Minute))
		m.FromOwner, m.Project, m.Status = "alice", "site", domain.StatusAcked
		if mutate != nil {
			mutate(m)
		}
		if err := messages.Create(ctx, m); err != nil {
			t.Fatal(err)
		}
	}
	add("task1", "worker", nil)
	add("task-box", "box", nil)
	add("task-ask", "asker", func(m *domain.Message) { m.Asking = "msg_q" })
	add("task-held", "holder", func(m *domain.Message) { m.Status = domain.StatusHeld })
	notes := func(who domain.AgentName) []string {
		t.Helper()
		xs, err := messages.ListRecent(ctx, who, 100)
		if err != nil {
			t.Fatal(err)
		}
		var out []string
		for _, x := range xs {
			if x.Type == domain.TypeNote {
				out = append(out, x.Body)
			}
		}
		return out
	}
	tick := func() {
		t.Helper()
		if err := monitor.Tick(ctx); err != nil {
			t.Fatal(err)
		}
	}

	tick()
	got := notes("worker")
	if len(got) != 1 || !strings.Contains(got[0], "task1 (project site): no activity for 16m0s (reminder 1 of 4)") ||
		!strings.Contains(got[0], "myco message progress --id task1") || !strings.Contains(got[0], "myco message done --id task1") || strings.Contains(got[0], "private task body") {
		t.Fatalf("recipient reminder: %q", got)
	}
	if got := notes("coord"); len(got) != 1 || !strings.Contains(got[0], "task1, a task a person gave worker in project site") || !strings.Contains(got[0], "myco task board --project site --all") {
		t.Fatalf("coordinator reminder: %q", got)
	}
	for _, who := range []domain.AgentName{"box", "asker", "holder"} {
		if got := notes(who); len(got) != 0 {
			t.Fatalf("%s was reminded: %q", who, got)
		}
	}

	// Not again before the next gap (30 minutes) ...
	clock.t = clock.t.Add(20 * time.Minute)
	tick()
	if got := notes("worker"); len(got) != 1 {
		t.Fatalf("reminded before the gap: %q", got)
	}
	// ... then the second one.
	clock.t = clock.t.Add(11 * time.Minute)
	tick()
	if got := notes("worker"); len(got) != 2 || !strings.Contains(got[0]+got[1], "(reminder 2 of 4)") {
		t.Fatalf("second reminder: %q", got)
	}
	// Activity starts over: nothing until it goes quiet again.
	if _, err = messages.Mutate(ctx, "task1", func(m *domain.Message) ([]*domain.Message, error) {
		m.ActiveAt, m.UpdatedAt = clock.t, clock.t
		return nil, nil
	}); err != nil {
		t.Fatal(err)
	}
	clock.t = clock.t.Add(10 * time.Minute)
	tick()
	if got := notes("worker"); len(got) != 2 {
		t.Fatalf("reminded after activity: %q", got)
	}
	clock.t = clock.t.Add(6 * time.Minute)
	tick()
	if got := notes("worker"); len(got) != 3 || strings.Count(strings.Join(got, "\n"), "16m0s (reminder 1 of 4)") != 2 {
		t.Fatalf("a new series after activity: %q", got)
	}
}
