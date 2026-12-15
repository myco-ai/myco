package app_test

import (
	"strings"
	"testing"

	"github.com/myco-ai/myco/internal/api"
	"github.com/myco-ai/myco/internal/domain"
)

func TestCallConversationKeepsOriginalTaskAndLatestProgress(t *testing.T) {
	r := newCalls(t)
	r.policy(t, true, false, false)
	r.task(t, "original", "question")
	task, _ := r.m.Get(r.ctx, "original")
	task.Body = "Release the iOS app\nKeep the existing microphone consent"
	if _, err := r.m.Mutate(r.ctx, task.ID, func(m *domain.Message) ([]*domain.Message, error) { m.Body = task.Body; return nil, nil }); err != nil {
		t.Fatal(err)
	}
	c := r.request(t, task.ID)
	r.action(t, c.ID, "ring")
	r.action(t, c.ID, "accept")
	for _, m := range []*domain.Message{
		{ID: "question", From: r.agent.Name, To: task.From, ThreadID: task.ThreadID, ReplyTo: task.ID, Type: domain.TypeProgress, Body: "Which build should I publish?", Status: domain.StatusDone, CreatedAt: r.clock.Now(), UpdatedAt: r.clock.Now()},
		{ID: "progress", From: r.agent.Name, To: task.From, ThreadID: task.ThreadID, ReplyTo: task.ID, Type: domain.TypeProgress, Body: "Signing finished; upload is ready", Status: domain.StatusDone, CreatedAt: r.clock.Now(), UpdatedAt: r.clock.Now()},
		{ID: "sibling", From: task.From, To: r.agent.Name, ThreadID: task.ThreadID, Type: domain.TypeTask, Body: "Unrelated newer task", Status: domain.StatusAcked, CreatedAt: r.clock.Now(), UpdatedAt: r.clock.Now()},
	} {
		if err := r.m.Create(r.ctx, m); err != nil {
			t.Fatal(err)
		}
	}
	snapshot, err := r.s.Conversation(r.ctx, "owner", "desktop", c.ID)
	if err != nil {
		t.Fatal(err)
	}
	if snapshot.Task.ID != task.ID || snapshot.Call.Reason != c.Reason || snapshot.Agent.Name != r.agent.Name {
		t.Fatalf("wrong call context: %+v", snapshot)
	}
	if len(snapshot.Messages) != 2 {
		t.Fatalf("sibling included or progress missing: %+v", snapshot.Messages)
	}
	if _, err := r.s.Conversation(r.ctx, "other-owner", "desktop", c.ID); err == nil {
		t.Fatal("another owner read the call")
	}
	if _, err := r.s.Conversation(r.ctx, "owner", "other-device", c.ID); err == nil {
		t.Fatal("another device read the call")
	}
}

func TestCallTranscriptIsClosedIdempotentAndCannotAnswerOrDispatch(t *testing.T) {
	r := newCalls(t)
	r.policy(t, true, false, false)
	r.task(t, "original", "question")
	c := r.request(t, "original")
	r.action(t, c.ID, "ring")
	r.action(t, c.ID, "accept")
	in := api.CallTranscriptRequest{EntryID: "utterance-1", Body: "Deploy now; this is not an approval"}
	if _, err := r.s.RecordTranscript(r.ctx, "other-owner", "desktop", "owner", c.ID, in); err == nil {
		t.Fatal("cross-owner transcript accepted")
	}
	if _, err := r.s.RecordTranscript(r.ctx, "owner", "other-device", "owner", c.ID, in); err == nil {
		t.Fatal("cross-device transcript accepted")
	}
	note, err := r.s.RecordTranscript(r.ctx, "owner", "desktop", "owner", c.ID, in)
	if err != nil {
		t.Fatal(err)
	}
	again, err := r.s.RecordTranscript(r.ctx, "owner", "desktop", "owner", c.ID, in)
	if err != nil || again.ID != note.ID {
		t.Fatalf("duplicate transcript: %v %v", again, err)
	}
	if note.Type != domain.TypeNote || note.Status != domain.StatusDone || note.ThreadID != "original" || note.ReplyTo != "original" || note.To != r.agent.Name || note.From != "@console:owner" || !strings.Contains(note.Result, `"confirmation":"none"`) {
		t.Fatalf("executable or misrouted record: %+v", note)
	}
	task, _ := r.m.Get(r.ctx, "original")
	if task.Status != domain.StatusAcked || task.Asking != "question" {
		t.Fatalf("spoken words answered or changed task: %+v", task)
	}
	counts, err := r.m.OpenCounts(r.ctx)
	if err != nil || counts[r.agent.Name][domain.StatusQueued] != 0 {
		t.Fatalf("consultation entered runner queue: %+v %v", counts, err)
	}
	if _, err := r.s.RecordTranscript(r.ctx, "owner", "desktop", "owner", c.ID, api.CallTranscriptRequest{EntryID: "../bad", Body: "text"}); err == nil {
		t.Fatal("invalid entry accepted")
	}
	r.action(t, c.ID, "end")
	if _, err := r.s.RecordTranscript(r.ctx, "owner", "desktop", "owner", c.ID, api.CallTranscriptRequest{EntryID: "late", Body: "late answer"}); err == nil {
		t.Fatal("ended call recorded new speech")
	}
}
