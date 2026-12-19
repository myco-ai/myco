package httpapi_test

import (
	"testing"
	"time"
)

func TestSessionPullConsumesNoticesButKeepsTaskAndSteerLeases(t *testing.T) {
	clock := &leaseTestClock{}
	clock.nanos.Store(time.Now().UTC().UnixNano())
	h := newHubWithClock(t, shortPolicy(), clock)
	alice, bob := h.register("alice", nil), h.register("bob", nil)
	note := h.do("POST", "/v1/messages", alice, map[string]any{"to": "bob", "type": "note", "body": "FYI"}).want(t, 201)
	id := str(note.body, "message", "id")
	pulled := messages(t, h.do("POST", "/v1/inbox/pull", bob, nil).want(t, 200))
	if len(pulled) != 1 || pulled[0]["id"] != id || pulled[0]["status"] != "done" || pulled[0]["lease_until"] != nil {
		t.Fatalf("notice not consumed: %+v", pulled)
	}
	clock.advance(time.Hour)
	if ms := messages(t, h.do("POST", "/v1/inbox/pull", bob, nil).want(t, 200)); len(ms) != 0 {
		t.Fatalf("notice redelivered: %+v", ms)
	}
	// Old CLIs ack, then query steers even for a note. Both must succeed.
	h.do("POST", "/v1/messages/"+id+"/ack", bob, nil).want(t, 200)
	h.do("GET", "/v1/messages/"+id+"/steers?consume=true", bob, nil).want(t, 200)
	h.do("POST", "/v1/messages/"+id+"/done", bob, nil).want(t, 200)
	h.do("POST", "/v1/messages/"+id+"/ack", alice, nil).wantErr(t, 403, "permission_denied")
	h.do("GET", "/v1/messages/"+id+"/steers", alice, nil).wantErr(t, 403, "permission_denied")

	task := h.send(alice, "bob", "work")
	h.do("POST", "/v1/inbox/pull", bob, nil).want(t, 200)
	h.do("POST", "/v1/messages/"+task+"/ack", bob, nil).want(t, 200)
	ask := h.do("POST", "/v1/messages/"+task+"/progress", bob, map[string]any{"body": "Which option?", "ask": true}).want(t, 201)
	question := str(ask.body, "message", "id")
	pulled = messages(t, h.do("POST", "/v1/inbox/pull", alice, nil).want(t, 200))
	if len(pulled) != 1 || pulled[0]["id"] != question || pulled[0]["type"] != "progress" || pulled[0]["status"] != "done" {
		t.Fatalf("question not consumed: %+v", pulled)
	}
	clock.advance(time.Hour)
	if ms := messages(t, h.do("POST", "/v1/inbox/pull", alice, nil).want(t, 200)); len(ms) != 0 {
		t.Fatalf("question redelivered: %+v", ms)
	}
	held := h.do("GET", "/v1/messages/"+task, bob, nil).want(t, 200)
	if str(held.body, "status") != "held" || str(held.body, "asking") != question {
		t.Fatalf("question consumed its task: %s", held.raw)
	}
	// The consumed question is still answerable; its steer remains leased.
	h.do("POST", "/v1/messages/"+task+"/steer", alice, map[string]any{"body": "Option A"}).want(t, 201)
	first := messages(t, h.do("POST", "/v1/inbox/pull", bob, nil).want(t, 200))
	if len(first) != 1 || first[0]["type"] != "steer" || first[0]["status"] != "delivered" {
		t.Fatalf("steer not leased: %+v", first)
	}
	clock.advance(time.Second)
	second := messages(t, h.do("POST", "/v1/inbox/pull", bob, nil).want(t, 200))
	if len(second) != 1 || second[0]["id"] != first[0]["id"] || second[0]["attempts"] != float64(2) {
		t.Fatalf("steer not retried: %+v", second)
	}
}

func TestRunnerPullKeepsNoticeLeaseForHandoff(t *testing.T) {
	clock := &leaseTestClock{}
	clock.nanos.Store(time.Now().UTC().UnixNano())
	h := newHubWithClock(t, shortPolicy(), clock)
	alice, bob := h.register("alice", nil), h.register("bob", nil)
	h.do("POST", "/v1/messages", alice, map[string]any{"to": "bob", "type": "note", "body": "FYI"}).want(t, 201)
	first := messages(t, h.do("POST", "/v1/inbox/pull", bob, map[string]any{"via": "runner"}).want(t, 200))
	if len(first) != 1 || first[0]["status"] != "delivered" {
		t.Fatalf("runner notice not leased: %+v", first)
	}
	clock.advance(time.Second)
	second := messages(t, h.do("POST", "/v1/inbox/pull", bob, map[string]any{"via": "runner"}).want(t, 200))
	if len(second) != 1 || second[0]["id"] != first[0]["id"] || second[0]["attempts"] != float64(2) {
		t.Fatalf("runner handoff not retried: %+v", second)
	}
	// An old delivered notice is consumed on the next session pull, too.
	clock.advance(time.Second)
	last := messages(t, h.do("POST", "/v1/inbox/pull", bob, nil).want(t, 200))
	if len(last) != 1 || last[0]["status"] != "done" {
		t.Fatalf("legacy notice not consumed: %+v", last)
	}
	clock.advance(time.Hour)
	if ms := messages(t, h.do("POST", "/v1/inbox/pull", bob, nil).want(t, 200)); len(ms) != 0 {
		t.Fatalf("legacy notice redelivered: %+v", ms)
	}
}
