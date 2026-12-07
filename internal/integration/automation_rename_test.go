package integration_test

import (
	"path/filepath"
	"strings"
	"testing"

	"github.com/myco-ai/myco/internal/api"
	"github.com/myco-ai/myco/internal/app"
)

// An automation sends as its owner. Renamed since it was made, the owner
// reads their chat with the agent as the new name: the automation's tasks
// must land there (as the new name), not in a conversation with the old one
// that the App no longer opens. Personal and project automations alike.
func TestAutomationSendsAsItsOwnersCurrentName(t *testing.T) {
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
	enr, err := bob.CreateEnrollment(c, api.CreateEnrollmentRequest{NamePrefix: "bob-", MaxUses: 1}, false)
	if err != nil {
		t.Fatal(err)
	}
	if _, err := h.client(enr.Token).Enroll(c, api.EnrollRequest{Name: "bob-claude", Binding: api.Binding{Harness: "claude", SessionID: "s"}}, false); err != nil {
		t.Fatal(err)
	}
	pr, err := bob.CreateProject(c, api.CreateProjectRequest{Name: "team"})
	if err != nil {
		t.Fatal(err)
	}
	if _, err := bob.PutProjectMember(c, pr.Name, "bob-claude", api.ProjectMemberRequest{}); err != nil {
		t.Fatal(err)
	}
	var ids []string
	for _, project := range []string{"", pr.Name} {
		in := api.AutomationRequest{Name: ptr("every 2h " + project), To: ptr("bob-claude"), Body: ptr("check " + project),
			Schedule: &api.AutomationSchedule{Cron: "0 */2 * * *"}}
		if project != "" {
			in.Project = ptr(project)
		}
		res, err := bob.CreateAutomation(c, in)
		if err != nil {
			t.Fatal(err)
		}
		if res.Automation.From != "@console:bob" {
			t.Fatalf("made as %s", res.Automation.From)
		}
		ids = append(ids, res.Automation.ID)
	}

	if _, err := bob.UpdateMember(c, "bob", api.MemberUpdateRequest{Name: "robert"}); err != nil {
		t.Fatal(err)
	}
	sent := map[string]bool{}
	for _, id := range ids {
		run, err := bob.RunAutomation(c, id)
		if err != nil || run.Outcome != "sent" {
			t.Fatalf("run %s: %v %+v", id, err, run)
		}
		sent[run.MessageID] = true
	}
	// What the App reads for the chat between the person and the agent.
	ex, err := bob.Exchanges(c, "bob-claude", "@console:robert", 0, 50)
	if err != nil {
		t.Fatal(err)
	}
	for _, m := range ex.Messages {
		if sent[m.ID] {
			if m.From != "@console:robert" || m.Automation == "" {
				t.Fatalf("sent as %s: %+v", m.From, m)
			}
			delete(sent, m.ID)
		}
	}
	if len(sent) != 0 {
		t.Fatalf("not in the chat with the renamed owner: %v (got %+v)", sent, ex.Messages)
	}
}
