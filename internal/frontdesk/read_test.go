package frontdesk

import (
	"context"
	"encoding/json"
	"errors"
	"strings"
	"testing"
	"time"

	"github.com/myco-ai/myco/internal/api"
)

type fakeReader struct {
	calls        int
	project, doc string
	fail         bool
}

func (f *fakeReader) Health(context.Context) (*api.Health, error) {
	f.calls++
	return &api.Health{ServerVersion: "v1.0.0", LatestVersion: "v1.1.0"}, nil
}
func (f *fakeReader) Overview(context.Context, int) (*api.Overview, error) {
	f.calls++
	return &api.Overview{GeneratedAt: time.Unix(1700000000, 0), Agents: []api.AgentStatus{{State: "working", Agent: api.Agent{Name: "demo", Runtime: &api.Runtime{Quota: &api.Quota{Source: "codex", Status: "transient_error", At: time.Unix(1600000000, 0), ProfileRef: "private-account-ref", Windows: []api.QuotaWindow{{Name: "five_hour", Used: 1, Status: "rejected"}}}}}}}}, nil
}
func (f *fakeReader) GetProject(_ context.Context, name string, _ bool) (*api.Project, error) {
	f.calls++
	f.project = name
	return &api.Project{Members: []api.ProjectMember{{Name: "demo"}, {Name: "teammate"}}, Name: name, Goal: "release", Memory: &api.ProjectDoc{Body: "Remember this"}, Docs: []api.ProjectDoc{{Name: "guide"}, {Name: "photo", Binary: true}}}, nil
}
func (f *fakeReader) GetProjectDoc(_ context.Context, project, doc string) (*api.ProjectDoc, error) {
	f.calls++
	f.project, f.doc = project, doc
	if f.fail {
		return nil, errors.New("sensitive server details")
	}
	return &api.ProjectDoc{Name: doc, Body: strings.Repeat("文", 6000)}, nil
}
func TestReadToolsStayWithinScope(t *testing.T) {
	for _, name := range []string{"quota", "project_info", "project_document"} {
		f := &fakeReader{}
		out := Read(context.Background(), f, Scope{Agent: "demo"}, name, map[string]string{"project": "demo", "document": "guide"})
		if f.calls != 0 || !strings.Contains(out, "private owner") {
			t.Fatal(name, out, f.calls)
		}
	}
	f := &fakeReader{}
	scope := Scope{Agent: "demo", Project: "demo-project", Private: true}
	if out := Read(context.Background(), f, scope, "project_info", map[string]string{"project": "elsewhere"}); f.calls != 0 || !strings.Contains(out, "outside") {
		t.Fatal(out)
	}
	for _, name := range []string{"agent_status", "latest_release", "quota", "project_info"} {
		out := Read(context.Background(), f, scope, name, nil)
		if !json.Valid([]byte(out)) {
			t.Fatal(name, out)
		}
		if name == "quota" && (!strings.Contains(out, `"numbers_current":false`) || !strings.Contains(out, `"availability":"unknown"`) || !strings.Contains(out, `"status":"transient_error"`)) {
			t.Fatal("stale quota became current:", out)
		}
		if strings.Contains(out, "private-account-ref") {
			t.Fatal("quota leaked credential binding")
		}
	}
	out := Read(context.Background(), f, scope, "project_document", map[string]string{"document": "guide", "offset": "5000"})
	var d struct {
		Body      string `json:"body"`
		Next      int    `json:"next_offset"`
		Truncated bool   `json:"truncated"`
	}
	if json.Unmarshal([]byte(out), &d) != nil || len([]rune(d.Body)) != 1000 || d.Next != 6000 || d.Truncated || f.project != "demo-project" {
		t.Fatal(out)
	}
	out = Read(context.Background(), f, scope, "project_document", map[string]string{"document": "guide"})
	if len(out) > 24000 || !strings.Contains(out, `"truncated":true`) {
		t.Fatal("document paging is not bounded")
	}
	out = Read(context.Background(), f, scope, "project_document", map[string]string{"document": "guide", "offset": "-1"})
	if !strings.Contains(out, "invalid document offset") {
		t.Fatal(out)
	}
	f.fail = true
	out = Read(context.Background(), f, scope, "project_document", map[string]string{"document": "guide"})
	if strings.Contains(out, "sensitive") || !strings.Contains(out, "not permitted") {
		t.Fatal(out)
	}
}

func (f *fakeReader) GetAgent(ctx context.Context, name string) (*api.Agent, error) {
	ov, err := f.Overview(ctx, 0)
	if err != nil {
		return nil, err
	}
	a := ov.Agents[0].Agent
	a.Name = name
	a.State = ov.Agents[0].State
	return &a, nil
}

func TestReadOtherAgentRequiresPrivateProjectMembership(t *testing.T) {
	for _, tc := range []struct {
		private bool
		agent   string
		calls   int
		want    string
	}{
		{false, "teammate", 0, "private owner"},
		{true, "outsider", 1, "outside"},
		{true, "teammate", 2, `"agent":"teammate"`},
	} {
		f := &fakeReader{}
		out := Read(context.Background(), f, Scope{Agent: "demo", Project: "demo-project", Private: tc.private}, "agent_status", map[string]string{"agent": tc.agent})
		if f.calls != tc.calls || !strings.Contains(out, tc.want) {
			t.Fatal(tc, f.calls, out)
		}
	}
}

type rejectedReader struct{ fakeReader }

func (f *rejectedReader) GetAgent(context.Context, string) (*api.Agent, error) {
	return &api.Agent{Name: "demo", Runtime: &api.Runtime{Quota: &api.Quota{Status: "rejected", CheckedAt: time.Now()}}}, nil
}
func TestQuotaPreservesFreshRejectionWithoutNumbers(t *testing.T) {
	out := Read(context.Background(), &rejectedReader{}, Scope{Agent: "demo", Private: true}, "quota", nil)
	if !strings.Contains(out, `"availability":"blocked"`) || !strings.Contains(out, `"numbers_current":false`) {
		t.Fatal(out)
	}
}
