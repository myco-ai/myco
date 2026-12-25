package app_test

import (
	"context"
	"testing"

	"github.com/myco-ai/myco/internal/app"
	"github.com/myco-ai/myco/internal/domain"
)

// A person is told once per version put to them, and it is settled when it
// no longer waits.
func TestTrackNoticesFollowWhoItWaitsFor(t *testing.T) {
	src := app.TrackNotices{Person: func(_ context.Context, name string) string { return "mem_" + name[len("@console:"):] }}
	tr := &domain.Track{ID: "trk_1", Agent: "pm", Title: "New site", State: domain.TrackActive, Steps: []domain.TrackStep{
		{ID: "stp_1", Title: "Build", State: domain.TrackStepTodo},
		{ID: "stp_2", Title: "Sign off", State: domain.TrackStepTodo, Who: "@console:ann"},
	}}
	now := (&fakeClock{}).Now()
	tr.Settle(now)
	if ch := src.Notices(t.Context(), domain.TrackChanged{Track: tr}); len(ch.Add)+len(ch.Resolve) != 0 {
		t.Fatalf("the agent's own step: %+v", ch)
	}
	tr.Current().Finish(now, domain.TrackStepDone, "pm", "")
	tr.Settle(now)
	ch := src.Notices(t.Context(), domain.TrackChanged{Track: tr})
	if len(ch.Add) != 1 || ch.Add[0].Recipient != "mem_ann" || ch.Add[0].Kind != domain.NoticeDecision || ch.Add[0].Target != "agent:pm" {
		t.Fatalf("their turn: %+v", ch)
	}
	was := tr.AskRef()
	if ch := src.Notices(t.Context(), domain.TrackChanged{Track: tr, Was: was}); len(ch.Add)+len(ch.Resolve) != 0 {
		t.Fatalf("a note does not tell again: %+v", ch)
	}
	tr.Current().Returned = &domain.TrackReturned{By: "@console:ann"}
	tr.Settle(now)
	if ch := src.Notices(t.Context(), domain.TrackChanged{Track: tr, Was: was}); len(ch.Add) != 0 || len(ch.Resolve) != 1 || ch.Resolve[0].Ref != was {
		t.Fatalf("answered: %+v", ch)
	}
}
