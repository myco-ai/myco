package integration_test

import (
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/myco-ai/myco/internal/api"
	"github.com/myco-ai/myco/internal/app"
	"github.com/myco-ai/myco/internal/client"
)

// A project coordinator's tasks pass the Hub's dispatch checks: the wrong
// project, a full queue and an absent recipient are held back with
// candidates until resent with --force and a reason, which stats
// coordinator counts. A person is never held back. Rosters mark another
// project's agents external and pick leaves them out.
func TestCoordinatorDispatchChecks(t *testing.T) {
	c := ctx(t)
	h := startHub(t, filepath.Join(t.TempDir(), "hub.db"), app.DefaultMessagePolicy())
	admin := h.admin()
	inv, err := admin.InviteMember(c, api.InviteRequest{Name: "bob"})
	if err != nil {
		t.Fatal(err)
	}
	p, err := h.client("").Pair(c, inv.Link[strings.Index(inv.Link, "/c/")+3:], "bob-mac")
	if err != nil {
		t.Fatal(err)
	}
	bob := h.client(p.Token)
	enr, err := bob.CreateEnrollment(c, api.CreateEnrollmentRequest{NamePrefix: "bob-", MaxUses: 8}, false)
	if err != nil {
		t.Fatal(err)
	}
	tokens := map[string]string{}
	for _, name := range []string{"bob-coord", "bob-busy", "bob-idle", "bob-away", "bob-tapnow", "bob-web", "bob-both"} {
		caps := []string{"go"}
		if name == "bob-web" {
			caps = []string{"web"}
		}
		var labels []string
		if name == "bob-both" {
			labels = []string{"home_project=tapnow"} // in both, works for tapnow
		}
		out, err := h.client(enr.Token).Enroll(c, api.EnrollRequest{Name: name, Capabilities: caps, Labels: labels, Binding: api.Binding{Harness: "claude", SessionID: name}}, false)
		if err != nil {
			t.Fatal(err)
		}
		tokens[name] = out.Token
	}
	now := time.Now().UTC()
	for name, tok := range tokens {
		if name == "bob-away" {
			continue // never seen: offline
		}
		q := &api.Quota{Source: "claude", Provider: "claude", Status: "ok", At: now, CheckedAt: now, Windows: []api.QuotaWindow{{Name: "five_hour", Used: .2, DurationSec: 18000}}}
		if err := h.client(tok).ReportRuntime(c, api.Runtime{CLI: "claude", Model: "opus", Quota: q}); err != nil {
			t.Fatal(err)
		}
	}
	for _, pr := range []string{"myco", "tapnow"} {
		if _, err := bob.CreateProject(c, api.CreateProjectRequest{Name: pr}); err != nil {
			t.Fatal(err)
		}
	}
	for _, name := range []string{"bob-coord", "bob-busy", "bob-idle", "bob-away", "bob-web"} {
		req := api.ProjectMemberRequest{}
		if name == "bob-coord" {
			req.Role = ptr("coordinator")
		}
		if _, err := bob.PutProjectMember(c, "myco", name, req); err != nil {
			t.Fatal(err)
		}
	}
	for _, m := range [][2]string{{"tapnow", "bob-tapnow"}, {"tapnow", "bob-both"}, {"myco", "bob-both"}} {
		if _, err := bob.PutProjectMember(c, m[0], m[1], api.ProjectMemberRequest{}); err != nil {
			t.Fatal(err)
		}
	}
	coord := h.client(tokens["bob-coord"])
	send := func(to string, force bool, reason string) (*api.SendResponse, *client.Error) {
		t.Helper()
		res, err := coord.Send(c, api.SendRequest{To: to, Type: "task", Body: "work", Project: "myco", Force: force, ForceReason: reason}, false)
		if err == nil {
			return res, nil
		}
		ce, ok := client.AsError(err)
		if !ok {
			t.Fatal(err)
		}
		return nil, ce
	}

	// Roster: the TapNow session is external to the coordinator.
	r, err := coord.Roster(c, "")
	if err != nil {
		t.Fatal(err)
	}
	by := map[string]api.RosterMember{}
	for _, m := range r.Members {
		by[m.Name] = m
	}
	if tn := by["bob-tapnow"]; !tn.External || tn.HomeProject != "tapnow" || len(tn.Projects) != 1 {
		t.Fatalf("tapnow session: %+v", tn)
	}
	if b := by["bob-busy"]; b.External || b.HomeProject != "myco" {
		t.Fatalf("own member: %+v", b)
	}
	// Pick leaves it out unless asked.
	picked, err := coord.PickAgents(c, client.AgentPickFilter{Skill: "go", Count: 10})
	if err != nil {
		t.Fatal(err)
	}
	for _, cand := range picked.Candidates {
		if cand.Name == "bob-tapnow" {
			t.Fatalf("external agent picked: %+v", picked.Candidates)
		}
	}
	picked, err = coord.PickAgents(c, client.AgentPickFilter{Skill: "go", Count: 10, IncludeExternal: true})
	if err != nil {
		t.Fatal(err)
	}
	found := false
	for _, cand := range picked.Candidates {
		found = found || (cand.Name == "bob-tapnow" && cand.External)
	}
	if !found {
		t.Fatalf("include_external: %+v", picked.Candidates)
	}

	// 1. Wrong project.
	if _, ce := send("bob-tapnow", false, ""); ce == nil || ce.Code != api.DispatchWrongProject || ce.Dispatch == nil ||
		len(ce.Dispatch.TargetProjects) != 1 || ce.Dispatch.TargetProjects[0] != "tapnow" || ce.Retryable || ce.Suggestion == "" || !strings.Contains(ce.Message, "tapnow") {
		t.Fatalf("wrong project: %+v", ce)
	}
	// ... also a member of both that works for the other one.
	if _, ce := send("bob-both", false, ""); ce == nil || ce.Code != api.DispatchWrongProject || ce.Dispatch.Reasons[0] != "home=tapnow" {
		t.Fatalf("member with another home: %+v", ce)
	}

	// 2. Overloaded: two tasks for bob-busy (sent outside the project).
	for i := 0; i < 2; i++ {
		if _, err := coord.Send(c, api.SendRequest{To: "bob-busy", Type: "task", Body: "earlier"}, false); err != nil {
			t.Fatal(err)
		}
	}
	_, ce := send("bob-busy", false, "")
	if ce == nil || ce.Code != api.DispatchOverloaded || ce.Dispatch == nil || len(ce.Dispatch.Candidates) == 0 || ce.Dispatch.Candidates[0].Name != "bob-idle" ||
		ce.Dispatch.Candidates[0].Model != "opus" || ce.Dispatch.Candidates[0].Quota != "available" {
		t.Fatalf("overloaded: %+v %+v", ce, ce.Dispatch)
	}
	for _, cand := range ce.Dispatch.Candidates {
		if cand.Name == "bob-web" || cand.Name == "bob-tapnow" {
			t.Fatalf("candidate without the skill or from another project: %+v", ce.Dispatch.Candidates)
		}
	}

	// 3. Offline recipient.
	if _, ce := send("bob-away", false, ""); ce == nil || ce.Code != api.DispatchTargetUnavailable || !strings.Contains(strings.Join(ce.Dispatch.Reasons, ","), "offline") {
		t.Fatalf("offline: %+v", ce)
	}

	// --force needs a reason; with one it goes through and is counted.
	if _, ce := send("bob-busy", true, ""); ce == nil || ce.Code != "invalid_argument" {
		t.Fatalf("force without reason: %+v", ce)
	}
	if _, ce := send("bob-busy", true, "only bob-busy has the branch"); ce != nil {
		t.Fatalf("forced: %+v", ce)
	}
	if _, ce := send("bob-both", true, "asked by its owner"); ce != nil {
		t.Fatalf("forced wrong project: %+v", ce)
	}
	// --force never makes a non-member one.
	if _, ce := send("bob-tapnow", true, "anyway"); ce == nil || ce.Code != "permission_denied" {
		t.Fatalf("forced to a non-member: %+v", ce)
	}
	// A healthy recipient needs no force.
	if _, ce := send("bob-idle", false, ""); ce != nil {
		t.Fatalf("healthy: %+v", ce)
	}
	st, err := coord.CoordinatorStats(c, "", "1d")
	if err != nil {
		t.Fatal(err)
	}
	if st.Forced != 2 || st.ForcedByCheck[api.DispatchOverloaded] != 1 || st.ForcedByCheck[api.DispatchWrongProject] != 1 {
		t.Fatalf("stats coordinator: forced=%d %+v", st.Forced, st.ForcedByCheck)
	}

	// Ordinary members (not the coordinator) are not checked.
	worker := h.client(tokens["bob-web"])
	if _, err := worker.Send(c, api.SendRequest{To: "bob-tapnow", Type: "task", Body: "x", Project: "myco"}, false); err != nil {
		if ce, ok := client.AsError(err); ok && strings.HasPrefix(ce.Code, "wrong") {
			t.Fatalf("non-coordinator held back: %v", err)
		}
	}

	// Pick with nobody available suggests adding someone.
	picked, err = coord.PickAgents(c, client.AgentPickFilter{Skill: "rust", Project: "myco"})
	if err != nil {
		t.Fatal(err)
	}
	if len(picked.Candidates) != 0 || len(picked.NextSteps) == 0 || picked.NextSteps[len(picked.NextSteps)-1].Kind != "invite" ||
		!strings.Contains(picked.NextSteps[len(picked.NextSteps)-1].Command, "--name myco") {
		t.Fatalf("pick next steps: %+v", picked)
	}
}
