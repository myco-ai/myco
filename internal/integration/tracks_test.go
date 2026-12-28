package integration_test

import (
	"encoding/json"
	"path/filepath"
	"strings"
	"testing"

	"github.com/myco-ai/myco/internal/api"
	"github.com/myco-ai/myco/internal/app"
)

// An agent shows what it pushes forward (myco track): it ticks steps, the
// person's step waits for them and tells them so, they want changes, the
// agent asks again, they approve, and the agent hears it as a task.
func TestTrackPushedForwardWithAPersonsOK(t *testing.T) {
	home := isolatedHome(t)
	c := ctx(t)
	h := startHub(t, filepath.Join(t.TempDir(), "hub.db"), app.DefaultMessagePolicy())
	admin := h.admin()
	pm := newCLI(t, h, filepath.Join(home, "pm.yaml"))
	pm.must(c, "agent", "register", "--name", "pm")
	other := newCLI(t, h, filepath.Join(home, "web.yaml"))
	other.must(c, "agent", "register", "--name", "web")
	pins, err := admin.Pins(c, "", "pm")
	if err != nil {
		t.Fatal(err)
	}
	person := pins.A // the console's sender

	read := func(out string) *api.Track {
		t.Helper()
		var tr api.Track
		if err := json.Unmarshal([]byte(out), &tr); err != nil {
			t.Fatalf("%v: %s", err, out)
		}
		return &tr
	}
	steps := []string{"--step", "Write the copy, zh and en", "--step", "Build the page @web", "--step", "Sign off the page " + "@" + strings.TrimPrefix(person, "@"), "--step", "Go live @ noon"}
	if _, out, _ := pm.run(c, append([]string{"track", "start", "--title", "New site", "--dry-run"}, steps...)...); !strings.Contains(out, "New site") {
		t.Fatalf("dry run: %s", out)
	}
	if ts, _ := admin.Tracks(c, "", "", "all"); len(ts) != 0 {
		t.Fatal("a dry run was stored")
	}
	tr := read(pm.must(c, append([]string{"track", "start", "--title", "New site"}, steps...)...))
	if len(tr.Steps) != 4 || tr.Steps[0].State != "doing" || tr.Steps[0].Title != "Write the copy, zh and en" || tr.Steps[1].Who != "web" || tr.Steps[2].Who != person || tr.Steps[3].Title != "Go live @ noon" || tr.WaitingFor != "" {
		t.Fatalf("started: %+v", tr)
	}
	// Someone unknown is refused, and nobody else updates it.
	if code, _, _ := pm.run(c, "track", "start", "--title", "x", "--step", "y @nobody-here"); code == 0 {
		t.Fatal("a step for nobody")
	}
	if code, _, _ := other.run(c, "track", "done", "--id", tr.ID); code == 0 {
		t.Fatal("another agent ticked it")
	}
	if code, _, _ := other.run(c, "track", "show", "--id", tr.ID); code != 0 {
		t.Fatal("an agent named on a step cannot see it")
	}

	pm.must(c, "track", "done", "--id", tr.ID)
	pm.must(c, "track", "note", "--id", tr.ID, "--note", "3 of 7 sections")
	tr = read(pm.must(c, "track", "done", "--id", tr.ID, "--next-note", "Version 1", "--next-link", "https://example.com/v1"))
	if tr.WaitingFor != person || tr.Steps[2].Note != "Version 1" || tr.Steps[2].Round != 1 || tr.Steps[1].Note != "3 of 7 sections" {
		t.Fatalf("waits for the person: %+v", tr)
	}

	// Wanting changes needs a word on what; then it is the agent's again.
	if _, err := admin.DecideTrack(c, tr.ID, api.TrackDecide{Step: tr.Steps[2].ID, Round: 1}); err == nil {
		t.Fatal("changes wanted without saying which")
	}
	got, err := admin.DecideTrack(c, tr.ID, api.TrackDecide{Step: tr.Steps[2].ID, Round: 1, Note: "Darker button"})
	if err != nil || got.WaitingFor != "" || got.Steps[2].Returned == nil || got.Steps[2].State != "doing" {
		t.Fatalf("changes wanted: %v %+v", err, got)
	}
	in := pm.must(c, "inbox", "pull")
	if !strings.Contains(in, "Darker button") || !strings.Contains(in, tr.ID) {
		t.Fatalf("the agent was not told: %s", in)
	}
	tr = read(pm.must(c, "track", "ask", "--id", tr.ID, "--note", "Version 2"))
	if tr.WaitingFor != person || tr.Steps[2].Round != 2 {
		t.Fatalf("asked again: %+v", tr)
	}
	// An answer to the version seen before does not count.
	if _, err := admin.DecideTrack(c, tr.ID, api.TrackDecide{Step: tr.Steps[2].ID, Round: 1, Approve: true}); err == nil {
		t.Fatal("an answer to the old version")
	}
	got, err = admin.DecideTrack(c, tr.ID, api.TrackDecide{Step: tr.Steps[2].ID, Round: 2, Approve: true, Body: "通过：Sign off the page"})
	if err != nil || !got.Steps[2].Approved || got.Steps[2].By != person || got.Steps[3].State != "doing" {
		t.Fatalf("approved: %v %+v", err, got)
	}
	if in := pm.must(c, "inbox", "pull"); !strings.Contains(in, "通过：Sign off the page") {
		t.Fatalf("the agent was not told: %s", in)
	}

	// Steps come and go; the last one ticked ends it.
	tr = read(pm.must(c, "track", "add", "--id", tr.ID, "--step", "Tell the team", "--after", "3"))
	if tr.Steps[3].Title != "Tell the team" || tr.Steps[3].State != "doing" || tr.Steps[4].State != "todo" {
		t.Fatalf("added in the middle: %+v", tr.Steps)
	}
	pm.must(c, "track", "skip", "--id", tr.ID)
	if tr = read(pm.must(c, "track", "done", "--id", tr.ID)); tr.State != "done" || tr.EndedAt == nil {
		t.Fatalf("done: %+v", tr)
	}
	if ts, _ := admin.Tracks(c, "pm", "", ""); len(ts) != 0 {
		t.Fatal("still going")
	}
	if ts, _ := admin.Tracks(c, "pm", "", "recent"); len(ts) != 1 {
		t.Fatal("not among the recent ones")
	}
	// Back to a step does it and what follows again.
	tr = read(pm.must(c, "track", "back", "--id", tr.ID, "--step", "2"))
	if tr.State != "active" || tr.Steps[1].State != "doing" || tr.Steps[2].Approved || tr.Steps[3].State != "skipped" || tr.Steps[4].State != "todo" {
		t.Fatalf("back: %+v", tr)
	}
	// The person ends it.
	if got, err = admin.DropTrack(c, tr.ID, api.TrackDrop{}); err != nil || got.State != "dropped" {
		t.Fatalf("dropped: %v %+v", err, got)
	}
	if code, _, _ := pm.run(c, "track", "done", "--id", tr.ID); code == 0 {
		t.Fatal("a dropped one went on")
	}
}

// Steps may go on at the same time ("+ "): they are in hand together, each
// is ticked or approved on its own, and what follows waits for all of them.
func TestTrackStepsAtTheSameTime(t *testing.T) {
	home := isolatedHome(t)
	c := ctx(t)
	h := startHub(t, filepath.Join(t.TempDir(), "hub.db"), app.DefaultMessagePolicy())
	admin := h.admin()
	pm := newCLI(t, h, filepath.Join(home, "pm.yaml"))
	pm.must(c, "agent", "register", "--name", "pm")
	newCLI(t, h, filepath.Join(home, "web.yaml")).must(c, "agent", "register", "--name", "web")
	pins, err := admin.Pins(c, "", "pm")
	if err != nil {
		t.Fatal(err)
	}
	person := pins.A
	var tr *api.Track
	do := func(args ...string) *api.Track {
		t.Helper()
		tr = &api.Track{}
		out := pm.must(c, append([]string{"track"}, args...)...)
		if err := json.Unmarshal([]byte(out), tr); err != nil {
			t.Fatalf("%v: %s", err, out)
		}
		return tr
	}
	states := func(want string) {
		t.Helper()
		var got []string
		for _, s := range tr.Steps {
			v := s.State
			if s.Together {
				v = "+" + v
			}
			got = append(got, v)
		}
		if strings.Join(got, " ") != want {
			t.Fatalf("steps are %q, want %q", strings.Join(got, " "), want)
		}
	}
	refused := func(why string, args ...string) {
		t.Helper()
		if code, _, stderr := pm.run(c, append([]string{"track"}, args...)...); code == 0 || !strings.Contains(stderr, why) {
			t.Fatalf("%v: exit %d, want an error with %q: %s", args, code, why, stderr)
		}
	}

	// The first step has none before it: its "+ " means nothing.
	do("start", "--title", "New sign-up", "--step", "+ Agree on the API", "--step", "Build the API", "--step", "+ Build the page @web",
		"--step", "+ Settle the look @"+strings.TrimPrefix(person, "@"), "--step", "Try it all")
	states("doing todo +todo +todo todo")
	if tr.Steps[2].Title != "Build the page" || tr.Steps[2].Who != "web" {
		t.Fatalf("the step: %+v", tr.Steps[2])
	}
	id := tr.ID
	// Three follow, one of them a person's: the next note is for that one.
	do("done", "--id", id, "--next-note", "Two looks to choose from")
	states("done doing +doing +doing todo")
	if tr.Steps[3].Note != "Two looks to choose from" || tr.Steps[1].Note != "" || tr.Steps[3].Round != 1 {
		t.Fatalf("the note for the person: %+v", tr.Steps)
	}
	// waiting_for speaks of the first one in hand only, as older Apps read it.
	if tr.WaitingFor != "" || len(tr.Waiting()) != 1 || tr.Waiting()[0].ID != tr.Steps[3].ID {
		t.Fatalf("who it waits for: %q %+v", tr.WaitingFor, tr.Waiting())
	}
	refused("3 steps go on at the same time", "done", "--id", id)
	refused("3 steps go on at the same time", "note", "--id", id, "--note", "x")

	// The person answers while the others are still at work.
	look := tr.Steps[3]
	got, err := admin.DecideTrack(c, id, api.TrackDecide{Step: look.ID, Round: 1, Note: "Calmer"})
	if err != nil || got.Steps[3].Returned == nil || got.Steps[1].State != "doing" {
		t.Fatalf("changes wanted: %v %+v", err, got)
	}
	do("ask", "--id", id, "--note", "Version 2")
	if tr.Steps[3].Round != 2 || len(tr.Waiting()) != 1 {
		t.Fatalf("asked again: %+v", tr.Steps[3])
	}
	refused("not a person's step in hand", "ask", "--id", id, "--step", "2")
	if _, err := admin.DecideTrack(c, id, api.TrackDecide{Step: tr.Steps[1].ID, Approve: true}); err == nil {
		t.Fatal("approved a step that asks nobody")
	}
	if _, err := admin.DecideTrack(c, id, api.TrackDecide{Step: look.ID, Round: 2, Approve: true}); err != nil {
		t.Fatal(err)
	}
	// Ticked in any order; the note for the next one goes past those still
	// at work, and the next one begins when all are finished.
	do("done", "--id", id, "--step", "3", "--next-note", "On the test site")
	states("done doing +done +done todo")
	if tr.Steps[4].Note != "On the test site" || tr.Steps[1].Note != "" {
		t.Fatalf("the note for the next: %+v", tr.Steps)
	}
	do("done", "--id", id)
	states("done done +done +done doing")

	// Back to one of them leaves the others as they are.
	do("back", "--id", id, "--step", "3")
	states("done done +doing +done todo")
	// One more beside them, and one after them all.
	do("add", "--id", id, "--step", "+ Write the copy", "--after", "2")
	states("done done +doing +doing +done todo")
	do("add", "--id", id, "--step", "Tell the team", "--after", "2")
	if tr.Steps[5].Title != "Tell the team" {
		t.Fatalf("added after all that go on together: %+v", tr.Steps)
	}
	// Parted: it waits for its turn; joined again: in hand.
	do("set", "--id", id, "--step", "4", "--no-together")
	states("done done +doing todo +done todo todo")
	do("set", "--id", id, "--step", "4", "--together")
	states("done done +doing +doing +done todo todo")
	refused("the first step", "set", "--id", id, "--step", "1", "--together")
}
