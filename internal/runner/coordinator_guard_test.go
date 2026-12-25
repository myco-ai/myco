package runner

import (
	"context"
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/myco-ai/myco/internal/api"
	"github.com/myco-ai/myco/internal/harness"
)

type guardHub struct {
	*fakeHub
	coordinator string
	unlocked    bool
}

func (h *guardHub) GetProject(_ context.Context, name string, _ bool) (*api.Project, error) {
	return &api.Project{Name: name, Members: []api.ProjectMember{{Name: h.coordinator, Role: "coordinator"}, {Name: "worker"}}}, nil
}

func (h *guardHub) CoordinatorGuard(context.Context) (*api.CoordinatorGuard, error) {
	g := &api.CoordinatorGuard{Agent: "me", Projects: []api.CoordinatorGuardProject{{Project: "myco"}}}
	if h.unlocked {
		t := time.Now().Add(time.Hour)
		g.Projects[0].UnlockedUntil = &t
	}
	return g, nil
}

// A project's coordinator gets its turn limited (the hook for Claude Code,
// the read-only sandbox for Codex); a member, or a message outside the
// project, does not; the owner's unlock is passed on.
func TestCoordinatorTurnIsGuarded(t *testing.T) {
	run := func(hub *guardHub, name string) harness.Request {
		t.Helper()
		var got harness.Request
		h := namedHarness{fakeHarness{fn: func(r harness.Request) (harness.Result, error) {
			got = r
			return harness.Result{Output: "ok", SessionID: "s"}, nil
		}}, name}
		r := New(hub, h, NewHubSessions(&fakeBinder{}, ""), nil, Options{Self: "me", Once: true, Concurrency: 1, CoordinatorGuardHook: "myco agent runtime coordinator-guard"}, quiet())
		r.Run(context.Background())
		return got
	}
	msg := func(project string) *fakeHub {
		return newFakeHub(api.Message{ID: "t1", Type: "task", From: "lead", ThreadID: "th1", Project: project, Body: "fix it"})
	}

	req := run(&guardHub{fakeHub: msg("myco"), coordinator: "me"}, "codex")
	if g := req.RoleGuard; g == nil || g.Project != "myco" || g.Hook != "myco agent runtime coordinator-guard" || g.Unlocked {
		t.Fatalf("guard: %+v", req.RoleGuard)
	}
	if !slices.Contains(req.Env, "MYCO_COORDINATOR_GUARD=myco") {
		t.Fatal("the hook does not learn the project")
	}
	if !strings.Contains(req.Prompt, "--- coordinator limits ---") {
		t.Fatalf("Codex is not told why it cannot write:\n%s", req.Prompt)
	}
	req = run(&guardHub{fakeHub: msg("myco"), coordinator: "me"}, "claude")
	if req.RoleGuard == nil || strings.Contains(req.Prompt, "--- coordinator limits ---") {
		t.Fatal("Claude Code: hook, no note")
	}
	req = run(&guardHub{fakeHub: msg("myco"), coordinator: "me", unlocked: true}, "codex")
	if req.RoleGuard == nil || !req.RoleGuard.Unlocked || strings.Contains(req.Prompt, "--- coordinator limits ---") {
		t.Fatalf("unlock not passed on: %+v", req.RoleGuard)
	}
	for _, hub := range []*guardHub{{fakeHub: msg("myco"), coordinator: "lead"}, {fakeHub: msg(""), coordinator: "me"}} {
		req = run(hub, "codex")
		if req.RoleGuard != nil || slices.ContainsFunc(req.Env, func(s string) bool { return strings.HasPrefix(s, "MYCO_COORDINATOR_GUARD=") }) {
			t.Fatalf("guarded a member's turn: %+v", req.RoleGuard)
		}
	}
}

type namedHarness struct {
	fakeHarness
	name string
}

func (h namedHarness) Name() string { return h.name }
