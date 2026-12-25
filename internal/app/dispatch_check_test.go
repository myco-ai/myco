package app

import (
	"strings"
	"testing"
	"time"

	"github.com/myco-ai/myco/internal/api"
	"github.com/myco-ai/myco/internal/domain"
)

func TestHomeProjectAndExternal(t *testing.T) {
	cases := []struct {
		labels, projects []string
		home             string
	}{
		{nil, nil, ""},
		{nil, []string{"myco"}, "myco"},
		{nil, []string{"myco", "tapnow"}, ""},
		{[]string{"home_project=tapnow"}, []string{"myco", "tapnow"}, "tapnow"},
		{[]string{"home_project=TapNow"}, []string{"myco", "tapnow"}, "tapnow"},
		// A label naming a project it is not in decides nothing.
		{[]string{"home_project=canvas"}, []string{"myco"}, "myco"},
	}
	for _, c := range cases {
		if got := HomeProject(c.labels, c.projects); got != c.home {
			t.Errorf("HomeProject(%v, %v) = %q, want %q", c.labels, c.projects, got, c.home)
		}
	}
	if IsExternal("tapnow", []string{"tapnow"}, nil) {
		t.Error("no context: nobody is external")
	}
	if !IsExternal("tapnow", []string{"tapnow"}, []string{"myco"}) {
		t.Error("another project's agent must be external")
	}
	if !IsExternal("tapnow", []string{"myco", "tapnow"}, []string{"myco"}) {
		t.Error("a member whose home is elsewhere must be external")
	}
	if IsExternal("", []string{"myco", "tapnow"}, []string{"myco"}) {
		t.Error("a member of several projects without a home is internal where it is a member")
	}
	if !IsExternal("", nil, []string{"myco"}) {
		t.Error("an agent in no project is external to a project")
	}
}

func dm(name string, online bool, queued, active int, quota string, age time.Duration, caps ...string) DispatchMember {
	a := &domain.Agent{Name: domain.AgentName(name), Capabilities: caps, Runtime: domain.Runtime{CLI: "claude", Model: "opus"},
		MachineID: "m1", Binding: domain.Binding{Harness: "claude", SessionID: "s-" + name, Workdir: "/w"}}
	m := DispatchMember{Agent: a, State: AgentOverview{Online: online, Queued: queued, InProgress: active}, Quota: quota, QuotaVisible: true, Projects: []string{"myco"}, Home: "myco"}
	if age >= 0 {
		m.QuotaAge = &age
	}
	return m
}

func TestCheckDispatch(t *testing.T) {
	coord := &domain.Agent{Name: "coord"}
	fresh := time.Minute
	idleGo := dm("idle-go", true, 0, 0, "available", fresh, "go")
	busyGo := dm("busy-go", true, 1, 1, "available", fresh, "go")
	idleWeb := dm("idle-web", true, 0, 0, "available", fresh, "web")

	// Healthy, lightly loaded target: no check.
	in := DispatchInput{Sender: coord, Project: "myco", Target: dm("t", true, 1, 0, "available", fresh, "go"), TargetMember: true, Members: []DispatchMember{idleGo}}
	if c := CheckDispatch(in); c != nil {
		t.Fatalf("healthy target held back: %+v", c)
	}

	// Wrong project: not a member, names its project.
	other := dm("tapnow-1", true, 0, 0, "available", fresh, "go")
	other.Projects, other.Home = []string{"tapnow"}, "tapnow"
	in = DispatchInput{Sender: coord, Project: "myco", Target: other, TargetProjects: []string{"tapnow"}, Members: []DispatchMember{idleGo, idleWeb}}
	c := CheckDispatch(in)
	if c == nil || c.Check != api.DispatchWrongProject || len(c.TargetProjects) != 1 || c.TargetProjects[0] != "tapnow" {
		t.Fatalf("wrong project: %+v", c)
	}
	if len(c.Candidates) != 1 || c.Candidates[0].Name != "idle-go" || c.Candidates[0].Model != "opus" {
		t.Fatalf("wrong project candidates: %+v", c.Candidates)
	}
	// A member whose home is elsewhere is the wrong project too.
	in.TargetMember = true
	if c := CheckDispatch(in); c == nil || c.Check != api.DispatchWrongProject || c.Reasons[0] != "home=tapnow" {
		t.Fatalf("member with another home: %+v", c)
	}

	// Overloaded: two open tasks and an idle member with the same skill.
	in = DispatchInput{Sender: coord, Project: "myco", Target: dm("t", true, 1, 1, "available", fresh, "go"), TargetMember: true, Members: []DispatchMember{idleGo, idleWeb, busyGo}}
	c = CheckDispatch(in)
	if c == nil || c.Check != api.DispatchOverloaded || len(c.Candidates) != 1 || c.Candidates[0].Name != "idle-go" {
		t.Fatalf("overloaded: %+v", c)
	}
	if c.NextSteps[0].Kind != "send" || !strings.Contains(c.NextSteps[0].Command, "--to idle-go") || c.NextSteps[len(c.NextSteps)-1].Kind != "force" {
		t.Fatalf("overloaded next steps: %+v", c.NextSteps)
	}
	// ... but with nobody idle with that skill it goes through.
	in.Members = []DispatchMember{idleWeb, busyGo}
	if c := CheckDispatch(in); c != nil {
		t.Fatalf("overloaded without alternative held back: %+v", c)
	}

	// Offline or blocked: held back even without candidates, with ways to
	// add someone.
	for _, target := range []DispatchMember{dm("t", false, 0, 0, "available", fresh, "go"), dm("t", true, 0, 0, "blocked", fresh, "go")} {
		in = DispatchInput{Sender: coord, Project: "myco", Target: target, TargetMember: true, Members: []DispatchMember{busyGo}, TaskID: "msg_1"}
		c = CheckDispatch(in)
		if c == nil || c.Check != api.DispatchTargetUnavailable || len(c.Candidates) != 0 {
			t.Fatalf("unavailable: %+v", c)
		}
		var kinds []string
		for _, n := range c.NextSteps {
			kinds = append(kinds, n.Kind)
		}
		if strings.Join(kinds, ",") != "fork,invite,force" || !strings.Contains(c.NextSteps[0].Command, "myco agent fork --from busy-go --for-task msg_1") ||
			!strings.Contains(c.NextSteps[1].Command, "myco project invite-agent --name myco") {
			t.Fatalf("unavailable next steps: %+v", c.NextSteps)
		}
	}

	// Unknown or stale quota: held back only when someone has known room.
	for _, target := range []DispatchMember{dm("t", true, 0, 0, "unknown", -1, "go"), dm("t", true, 0, 0, "unknown", 2*time.Hour, "go")} {
		in = DispatchInput{Sender: coord, Project: "myco", Target: target, TargetMember: true, Members: []DispatchMember{idleGo}}
		if c := CheckDispatch(in); c == nil || c.Check != api.DispatchTargetUnavailable || c.Candidates[0].Name != "idle-go" {
			t.Fatalf("stale quota: %+v", c)
		}
		in.Members = []DispatchMember{dm("x", true, 0, 0, "unknown", -1, "go")}
		if c := CheckDispatch(in); c != nil {
			t.Fatalf("stale quota without better candidate held back: %+v", c)
		}
	}
	// Quota read 20 minutes ago (unknown for pick, but under an hour) and a
	// quota the sender may not see decide nothing.
	in = DispatchInput{Sender: coord, Project: "myco", Target: dm("t", true, 0, 0, "unknown", 20*time.Minute, "go"), TargetMember: true, Members: []DispatchMember{idleGo}}
	if c := CheckDispatch(in); c != nil {
		t.Fatalf("recent quota held back: %+v", c)
	}
	hidden := dm("t", true, 0, 0, "unknown", -1, "go")
	hidden.QuotaVisible = false
	in.Target = hidden
	if c := CheckDispatch(in); c != nil {
		t.Fatalf("hidden quota held back: %+v", c)
	}

	// People and shell nodes are not checked.
	human := dm("h", false, 5, 5, "blocked", fresh)
	human.Agent.Binding.Harness = "" // a person
	if c := CheckDispatch(DispatchInput{Sender: coord, Project: "myco", Target: human}); c != nil {
		t.Fatalf("person checked: %+v", c)
	}
}

func TestAddMemberStepsQuotes(t *testing.T) {
	steps := AddMemberSteps("", []string{"code review"}, nil, "")
	if len(steps) != 1 || steps[0].Kind != "invite" || !strings.Contains(steps[0].Command, "--name <project>") ||
		!strings.Contains(steps[0].Command, "--note 'code review'") {
		t.Fatalf("%+v", steps)
	}
}
