package runner

import (
	"context"
	"errors"
	"strings"
	"testing"

	"github.com/myco-ai/myco/internal/api"
	"github.com/myco-ai/myco/internal/harness"
)

type cardHub struct {
	*fakeHub
	coordinates []string
	err         error
	asked       []string
}

func (h *cardHub) CoordinatorCards(_ context.Context, project string) (*api.CoordinatorCards, error) {
	h.asked = append(h.asked, project)
	if h.err != nil {
		return nil, h.err
	}
	out := &api.CoordinatorCards{Coordinates: h.coordinates, Cards: []api.CoordinatorCard{}}
	for _, p := range h.coordinates {
		if project == "" || project == p {
			out.Cards = append(out.Cards, api.CoordinatorCard{Project: p, Text: "--- coordinator state card: project " + p + " ---\n"})
		}
	}
	return out, nil
}

// A coordinator's prompt starts with its state card, at every wake; an
// agent that coordinates nothing is not asked again for a while, and an
// older hub only costs one failed read.
func TestCoordinatorCardInFrontOfPrompt(t *testing.T) {
	var prompts []string
	h := fakeHarness{fn: func(r harness.Request) (harness.Result, error) {
		prompts = append(prompts, r.Prompt)
		return harness.Result{Output: "ok", SessionID: "s"}, nil
	}}
	hub := &cardHub{fakeHub: newFakeHub(
		api.Message{ID: "t1", Type: "task", From: "lead", To: "lead", ThreadID: "th1", Project: "acme", Body: "Coordinator heartbeat for project acme"},
		api.Message{ID: "t2", Type: "task", From: "@console:alice", ThreadID: "th2", Body: "how is it going?"},
	), coordinates: []string{"acme"}}
	r := New(hub, h, NewHubSessions(&fakeBinder{}, ""), nil, Options{Self: "lead", Once: true, Concurrency: 1}, quiet())
	r.Run(context.Background())
	r.Run(context.Background())
	if len(prompts) != 2 {
		t.Fatalf("runs: %d", len(prompts))
	}
	for i, p := range prompts {
		if !strings.HasPrefix(p, "--- coordinator state card: project acme ---\n") {
			t.Fatalf("prompt %d does not start with the card:\n%s", i, p)
		}
	}
	if strings.Join(hub.asked, ",") != "acme," {
		t.Fatalf("asked %q", hub.asked)
	}

	none := &cardHub{fakeHub: newFakeHub(
		api.Message{ID: "t3", Type: "task", From: "@console:alice", ThreadID: "th3", Body: "hi"},
		api.Message{ID: "t4", Type: "task", From: "@console:alice", ThreadID: "th4", Body: "again"},
	)}
	prompts = nil
	r = New(none, h, NewHubSessions(&fakeBinder{}, ""), nil, Options{Self: "coder", Once: true, Concurrency: 1}, quiet())
	r.Run(context.Background())
	r.Run(context.Background())
	if len(prompts) != 2 || strings.Contains(prompts[0]+prompts[1], "state card") || len(none.asked) != 1 {
		t.Fatalf("ordinary agent: asked %d\n%s", len(none.asked), prompts)
	}

	old := &cardHub{fakeHub: newFakeHub(api.Message{ID: "t5", Type: "task", From: "@console:alice", ThreadID: "th5", Body: "hi"}), err: errors.New("not found")}
	prompts = nil
	New(old, h, NewHubSessions(&fakeBinder{}, ""), nil, Options{Self: "coder", Once: true, Concurrency: 1}, quiet()).Run(context.Background())
	if len(prompts) != 1 || strings.Contains(prompts[0], "state card") {
		t.Fatalf("older hub:\n%s", prompts)
	}
}
