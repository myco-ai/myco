package httpapi_test

import (
	"testing"

	"github.com/myco-ai/myco/internal/app"
)

// An answer sent from a notification goes once, and only to the question it
// answers.
func TestConsoleAnswerIsSentOnceAndOnlyWhileAsked(t *testing.T) {
	h := newHub(t, app.DefaultMessagePolicy())
	bob := h.register("bob", nil)
	task := str(h.do("POST", "/v1/console/messages", adminToken, map[string]any{"to": "bob", "body": "deploy"}).want(t, 201).body, "message", "id")
	h.do("POST", "/v1/inbox/pull", bob, nil).want(t, 200)
	question := str(h.do("POST", "/v1/messages/"+task+"/progress", bob, map[string]any{"body": "Which region?\n1. Tokyo\n2. Virginia", "ask": true}).want(t, 201).body, "message", "id")

	answer := map[string]any{"body": "1", "answers": question, "idempotency_key": "notif-1"}
	first := h.do("POST", "/v1/console/messages/"+task+"/steer", adminToken, answer).want(t, 201)
	if str(first.body, "answers") != question {
		t.Fatalf("not an answer to its question: %s", first.raw)
	}
	// The phone sends it again (a retry): the first one stands.
	again := h.do("POST", "/v1/console/messages/"+task+"/steer", adminToken, answer).want(t, 201)
	if str(again.body, "id") != str(first.body, "id") {
		t.Fatalf("retry sent a second answer: %s", again.raw)
	}
	// Another device answers the same question: it was answered already.
	h.do("POST", "/v1/console/messages/"+task+"/steer", adminToken, map[string]any{"body": "2", "answers": question, "idempotency_key": "notif-2"}).wantErr(t, 409, "conflict")
	steers := steerMessages(t, h.do("GET", "/v1/messages/"+task+"/steers", bob, nil).want(t, 200))
	if len(steers) != 1 || str(steers[0], "body") != "1" {
		t.Fatalf("want one answer: %v", steers)
	}
	// An ordinary correction still goes as before.
	h.do("POST", "/v1/console/messages/"+task+"/steer", adminToken, map[string]any{"body": "also check the logs"}).want(t, 201)
}

func TestConsoleAnswerToANewerQuestionIsRefused(t *testing.T) {
	h := newHub(t, app.DefaultMessagePolicy())
	bob := h.register("bob", nil)
	task := str(h.do("POST", "/v1/console/messages", adminToken, map[string]any{"to": "bob", "body": "deploy"}).want(t, 201).body, "message", "id")
	h.do("POST", "/v1/inbox/pull", bob, nil).want(t, 200)
	first := str(h.do("POST", "/v1/messages/"+task+"/progress", bob, map[string]any{"body": "Which region?", "ask": true}).want(t, 201).body, "message", "id")
	h.do("POST", "/v1/console/messages/"+task+"/steer", adminToken, map[string]any{"body": "Tokyo"}).want(t, 201)
	h.do("POST", "/v1/messages/"+task+"/progress", bob, map[string]any{"body": "Which size?", "ask": true}).want(t, 201)
	// A stale notification of the first question does not answer the second.
	h.do("POST", "/v1/console/messages/"+task+"/steer", adminToken, map[string]any{"body": "Tokyo", "answers": first, "idempotency_key": "late"}).wantErr(t, 409, "conflict")
}
