package console_test

import (
	"context"
	"testing"

	"github.com/myco-ai/myco/internal/api"
	"github.com/myco-ai/myco/internal/client"
)

func TestConsoleAnswerProxyKeepsQuestionBindingAndRetryKey(t *testing.T) {
	r := newRig(t)
	ctx := context.Background()
	reg, err := r.admin.Register(ctx, api.RegisterRequest{Name: "worker"}, false)
	if err != nil {
		t.Fatal(err)
	}
	sent, err := r.admin.ConsoleSend(ctx, api.SendRequest{To: "worker", Body: "deploy"})
	if err != nil {
		t.Fatal(err)
	}
	worker, _ := client.New(r.hubURL, reg.Token)
	if _, err = worker.Pull(ctx, 10, 0); err != nil {
		t.Fatal(err)
	}
	question, _, err := worker.Ask(ctx, sent.Message.ID, "Which region?", nil, false)
	if err != nil {
		t.Fatal(err)
	}
	code, hub, raw := r.do("POST", "/app/hubs", map[string]string{"name": "Main", "url": r.hubURL, "token": r.consoleToken("answer-app")})
	if code != 201 {
		t.Fatalf("add Hub: %d %s", code, raw)
	}
	path := "/app/hubs/" + hub["id"].(string) + "/messages/" + sent.Message.ID + "/steer"
	in := api.SteerRequest{Body: "Tokyo", Answers: question.ID, IdempotencyKey: "answer-1"}
	code, first, raw := r.do("POST", path, in)
	if code != 201 || first["answers"] != question.ID {
		t.Fatalf("answer: %d %s", code, raw)
	}
	// A new question can arrive before an uncertain first call is retried.
	second, _, err := worker.Ask(ctx, sent.Message.ID, "Which size?", nil, false)
	if err != nil {
		t.Fatal(err)
	}
	code, again, raw := r.do("POST", path, in)
	if code != 201 || again["id"] != first["id"] {
		t.Fatalf("retry must return original answer: %d %s", code, raw)
	}
	in.IdempotencyKey = "stale-answer"
	code, _, raw = r.do("POST", path, in)
	if code != 409 {
		t.Fatalf("stale question must be rejected: %d %s", code, raw)
	}
	in.Answers, in.IdempotencyKey, in.Body = second.ID, "answer-2", "Small"
	code, answer, raw := r.do("POST", path, in)
	if code != 201 || answer["answers"] != second.ID {
		t.Fatalf("current question must remain answerable: %d %s", code, raw)
	}
}

func TestDedicatedAnswerProxyKeepsQuestionBindingAndRetryKey(t *testing.T) {
	r := newRig(t)
	ctx := context.Background()
	reg, err := r.admin.Register(ctx, api.RegisterRequest{Name: "worker"}, false)
	if err != nil {
		t.Fatal(err)
	}
	sent, err := r.admin.ConsoleSend(ctx, api.SendRequest{To: "worker", Body: "deploy"})
	if err != nil {
		t.Fatal(err)
	}
	worker, _ := client.New(r.hubURL, reg.Token)
	if _, err = worker.Pull(ctx, 10, 0); err != nil {
		t.Fatal(err)
	}
	question, _, err := worker.Ask(ctx, sent.Message.ID, "Which region?", nil, false)
	if err != nil {
		t.Fatal(err)
	}
	code, hub, raw := r.do("POST", "/app/hubs", map[string]string{"name": "Main", "url": r.hubURL, "token": r.consoleToken("answer-app")})
	if code != 201 {
		t.Fatalf("add Hub: %d %s", code, raw)
	}
	path := "/app/hubs/" + hub["id"].(string) + "/messages/" + sent.Message.ID + "/answer"
	in := api.QuestionAnswerRequest{Body: "Tokyo", QuestionID: question.ID, IdempotencyKey: "answer-1"}
	code, first, raw := r.do("POST", path, in)
	if code != 201 || first["answers"] != question.ID {
		t.Fatalf("answer: %d %s", code, raw)
	}
	// A new question can arrive before an uncertain first call is retried.
	second, _, err := worker.Ask(ctx, sent.Message.ID, "Which size?", nil, false)
	if err != nil {
		t.Fatal(err)
	}
	code, again, raw := r.do("POST", path, in)
	if code != 201 || again["id"] != first["id"] {
		t.Fatalf("retry must return original answer: %d %s", code, raw)
	}
	in.IdempotencyKey = "stale-answer"
	code, _, raw = r.do("POST", path, in)
	if code != 409 {
		t.Fatalf("stale question must be rejected: %d %s", code, raw)
	}
	in.QuestionID, in.IdempotencyKey, in.Body = second.ID, "answer-2", "Small"
	code, answer, raw := r.do("POST", path, in)
	if code != 201 || answer["answers"] != second.ID {
		t.Fatalf("current question must remain answerable: %d %s", code, raw)
	}
}
