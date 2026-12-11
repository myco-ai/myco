package cli

import (
	"context"
	"encoding/json"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/myco-ai/myco/internal/api"
	"github.com/myco-ai/myco/internal/cli/cmdkit"
	"github.com/myco-ai/myco/internal/config"
	"github.com/myco-ai/myco/internal/testutil"
)

// The runner takes owner-only changes from a hub only for the owner this
// computer accepted, and only while the hub names them, confirmed. A
// refusal says what to run on the computer.
func TestOwnerCheck(t *testing.T) {
	id := func(s string) *string { return &s }
	for _, tc := range []struct {
		name   string
		me     *api.Agent
		pinned string
		want   string // "" = allowed; else part of the refusal
	}{
		{"accepted owner", &api.Agent{MachineOwnerID: id("mem_a"), MachineOwner: "alice"}, "mem_a", ""},
		{"nothing accepted: no pin from the hub", &api.Agent{MachineOwnerID: id("mem_a"), MachineOwner: "alice"}, "", "confirm --owner mem_a"},
		{"transferred, unconfirmed", &api.Agent{MachineOwnerID: id("mem_m"), MachineOwner: "mallory", MachineOwnerUnconfirmed: true}, "mem_a", "mallory (mem_m)"},
		{"hub says confirmed but names someone else", &api.Agent{MachineOwnerID: id("mem_m")}, "mem_a", "not the owner it accepted"},
		{"unowned", &api.Agent{MachineOwnerID: id("")}, "", "nobody owns"},
		{"older hub", &api.Agent{}, "mem_a", "upgrade the hub"},
		{"no answer", nil, "mem_a", "upgrade the hub"},
	} {
		err := ownerCheck(tc.me, tc.pinned)
		switch {
		case tc.want == "" && err != nil:
			t.Errorf("%s: refused: %v", tc.name, err)
		case tc.want != "" && (err == nil || !strings.Contains(err.Error(), tc.want)):
			t.Errorf("%s: got %v, want a refusal with %q", tc.name, err, tc.want)
		}
	}
}

// Joining a hub at another hub's request (spawn with join_link) leaves
// this computer accepting nobody there, whatever the link's owner: the
// owner-only changes that hub could ask for (spawn.dirs apply to every
// hub) wait for a person here to confirm one.
func TestJoinFromHubAcceptsNoOwner(t *testing.T) {
	home := t.TempDir()
	testutil.SetHome(t, home)
	hub := newHub(t)
	admin := &harnessT{t, map[string]string{"MYCO_HUB": hub, "MYCO_ADMIN_TOKEN": "admin-token-123456", "MYCO_CONFIG": filepath.Join(t.TempDir(), "a.yaml")}}
	newLink := func() string {
		code, out, e := admin.run("link", "create", "--format", "json")
		if code != 0 {
			t.Fatalf("link create: %s", e)
		}
		var link struct {
			JoinURL string `json:"join_url"`
		}
		_ = json.Unmarshal([]byte(out), &link)
		return strings.TrimPrefix(link.JoinURL, hub+"/j/")
	}
	m := &harnessT{t, map[string]string{"MYCO_HUB": hub, "MYCO_JOIN_TOKEN": newLink()}}
	if code, out, e := m.run("machine", "join", "--machine", "box", "--no-service", "--format", "json"); code != 0 {
		t.Fatalf("machine join: %s %s", out, e)
	}
	def := filepath.Join(home, ".myco", "config.yaml")
	if err := config.SetAcceptedOwner(def, hub, "mem_someone", "confirm"); err != nil {
		t.Fatal(err)
	}
	e := &env{defaultPath: def, in: &cmdkit.Invocation{Ctx: context.Background(), Getenv: os.Getenv}}
	// Asked to join a hub it is already in: the owner a person accepted
	// stays (else anyone allowed to ask could wipe it).
	if _, err := e.joinHubForHub(context.Background(), hub, newLink(), "box"); err != nil {
		t.Fatal(err)
	}
	if a, ok, err := config.LoadAcceptedOwner(def, hub); err != nil || !ok || a.OwnerID != "mem_someone" {
		t.Fatalf("asking an existing member to join wiped its accepted owner: %+v %v", a, err)
	}
	// A hub it was not in yet (the membership dropped here) starts with none.
	mf, err := config.LoadMachine(def)
	if err != nil || mf == nil {
		t.Fatal(err)
	}
	mf.MachineHub = config.MachineHub{}
	if err := config.SaveMachine(def, mf); err != nil {
		t.Fatal(err)
	}
	if _, err := e.joinHubForHub(context.Background(), hub, newLink(), "box"); err != nil {
		t.Fatal(err)
	}
	if a, ok, err := config.LoadAcceptedOwner(def, hub); err != nil || ok {
		t.Fatalf("a remote join kept an accepted owner: %+v %v", a, err)
	}
	// Joining again here, by a person, with a link someone owns: that
	// link's owner is the one accepted now. (A link naming nobody, or an
	// older hub, keeps the accepted owner: cmd_join only writes a named one.)
	if err := config.SetAcceptedOwner(def, hub, "mem_someone", "confirm"); err != nil {
		t.Fatal(err)
	}
	m.env["MYCO_JOIN_TOKEN"] = newLink()
	code, out, errOut := m.run("machine", "join", "--machine", "box", "--no-service", "--format", "json")
	var joined struct {
		OwnerID string `json:"owner_id"`
	}
	if code != 0 || json.Unmarshal([]byte(out), &joined) != nil || joined.OwnerID == "" {
		t.Fatalf("machine join again: %s %s", out, errOut)
	}
	if a, ok, _ := config.LoadAcceptedOwner(def, hub); !ok || a.OwnerID != joined.OwnerID || a.Source != "join" {
		t.Fatalf("the link's owner did not replace the accepted owner: %+v", a)
	}
}

// The machine node profile of a hub is found by its hub, not only by the
// name machine.yaml gives it: after joining several workspaces of one
// host again, the names can point at each other's profiles, and the name
// alone would send one workspace's credential to the other.
func TestMachineNodeConfigByHub(t *testing.T) {
	def := filepath.Join(t.TempDir(), "config.yaml")
	root, ws := "https://hub.example.com", "https://hub.example.com/w/team"
	save := func(name, hub, token string) {
		t.Helper()
		if err := config.Save(config.ProfilePath(def, name), &config.Config{Hub: hub, Agent: name, Token: token, Harness: "machine"}); err != nil {
			t.Fatal(err)
		}
	}
	// Crossed: box-2-machine is the workspace's, box-machine the root's.
	save("box-2-machine", ws, "tok-ws")
	save("box-machine", root, "tok-root")
	for _, tc := range []struct {
		h    config.MachineHub
		want string
	}{
		{config.MachineHub{Hub: root, NamePrefix: "box-2-"}, "tok-root"},
		{config.MachineHub{Hub: ws, NamePrefix: "box-"}, "tok-ws"},
		{config.MachineHub{Hub: ws, NamePrefix: "box-2-"}, "tok-ws"},
	} {
		c := config.MachineNodeProfile(def, tc.h)
		if c == nil || c.Token != tc.want {
			t.Errorf("%s (%s): got %+v, want token %s", tc.h.Hub, tc.h.NamePrefix, c, tc.want)
		}
	}
	if c := config.MachineNodeProfile(def, config.MachineHub{Hub: "https://other.example.com", NamePrefix: "box-3-"}); c != nil {
		t.Errorf("a hub with no machine node got %+v", c)
	}
}

// Confirming an owner no hub names says what each hub said, and that a
// hub could not be asked, instead of only "no hub names".
func TestNoOwnerMatchSaysWhy(t *testing.T) {
	err := noOwnerMatch([]machineOwnerRow{
		{Hub: "https://a", Error: "unauthenticated: invalid agent token"},
		{Hub: "https://b", OwnerID: "mem_b", Owner: "bob"},
		{Hub: "https://c", Error: "this computer has no machine node on https://c yet", noNode: true},
	}, "mem_x")
	msg := err.Error() + " " + err.Suggestion
	for _, want := range []string{"no hub names mem_x", "https://a: unauthenticated: invalid agent token", "https://b: names bob (mem_b)", "could not be asked"} {
		if !strings.Contains(msg, want) {
			t.Errorf("refusal %q lacks %q", msg, want)
		}
	}
	if strings.Contains(msg, "https://c") {
		t.Errorf("refusal names a hub without a machine node: %q", msg)
	}
	if err := noOwnerMatch([]machineOwnerRow{{Hub: "https://b", OwnerID: "mem_b"}}, "mem_x"); !strings.Contains(err.Suggestion, "myco machine owner show") {
		t.Errorf("a plain mismatch should point at owner show: %q", err.Suggestion)
	}
}
