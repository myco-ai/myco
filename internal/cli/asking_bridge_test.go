package cli

import (
	"context"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"testing"
	"time"

	"github.com/myco-ai/myco/internal/api"
	"github.com/myco-ai/myco/internal/client"
)

func TestAskingQuestionsRejectUnsupportedAndSecretPrompts(t *testing.T) {
	for _, input := range []string{
		`null`, `{"questions":[]}`, `{"questions":[{"question":"a","options":[]}]}`,
		`{"questions":[{"question":"a","options":[{"label":"same"},{"label":"same"}]}]}`,
		`{"questions":[{"question":"Enter the API key","options":[{"label":"Here"},{"label":"Later"}]}]}`,
	} {
		if _, _, err := askingQuestions(askingHookPayload{Tool: "AskUserQuestion", ToolInput: json.RawMessage(input)}); err == nil {
			t.Fatalf("accepted %s", input)
		}
	}
	for _, input := range []string{`{}`, `{"plan":""}`, `{"plan":"do it","allowedPrompts":[{"tool":"Bash","prompt":"anything"}]}`, `{"plan":"do it","permissionMode":"bypassPermissions"}`} {
		if _, _, err := askingQuestions(askingHookPayload{Tool: "ExitPlanMode", ToolInput: json.RawMessage(input)}); err == nil {
			t.Fatalf("accepted incomplete plan %s", input)
		}
	}
}

func TestAskingAnswerRequiresExactQuestionTaskAndAuthor(t *testing.T) {
	q := askingQuestion{Question: "Which?", Options: []askingOption{{Label: "A — literal label", Description: "detail"}, {Label: "B"}}}
	body, _ := askingQuestionBody(q)
	text, options := parseAsk(body)
	for _, mutate := range []string{"none", "answers", "task", "author", "recipient", "thread", "unreadable", "body", "question-body"} {
		t.Run(mutate, func(t *testing.T) {
			task := api.Message{ID: "task", ThreadID: "thread", Type: "task", From: "@console:owner", To: "worker", Status: "acked", Asking: "question"}
			question := api.Message{ID: "question", ThreadID: "thread", ReplyTo: "task", From: "worker", To: "@console:owner", Ask: true, Body: body}
			answer := api.Message{ID: "answer", ThreadID: "thread", ReplyTo: "task", From: "@console:owner", To: "worker", Type: "steer", Answers: "question", Body: "「" + text + "」" + options[0]}
			switch mutate {
			case "answers":
				answer.Answers = "old-question"
			case "task":
				answer.ReplyTo = "other-task"
			case "author":
				answer.From = "peer"
			case "recipient":
				answer.To = "other-worker"
			case "thread":
				answer.ThreadID = "other-thread"
			case "unreadable":
				answer.Unreadable = "no key"
			case "body":
				answer.Body = ""
			case "question-body":
				question.Body = "different permission request"
			}
			srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
				w.Header().Set("Content-Type", "application/json")
				if r.URL.Path == "/v1/messages/task" {
					_ = json.NewEncoder(w).Encode(task)
					return
				}
				_ = json.NewEncoder(w).Encode(api.MessageList{Messages: []api.Message{question, answer}})
			}))
			defer srv.Close()
			c, err := client.New(srv.URL, "fixture-token")
			if err != nil {
				t.Fatal(err)
			}
			ctx, cancel := context.WithTimeout(context.Background(), 50*time.Millisecond)
			defer cancel()
			got, err := waitAskingAnswer(ctx, &askingTask{client: c, me: &api.Agent{Name: "worker"}, task: &task}, "question", q)
			if mutate == "none" {
				if err != nil || got != q.Options[0].Label {
					t.Fatalf("answer %q %v", got, err)
				}
			} else if err == nil {
				t.Fatalf("accepted mismatched %s: %q", mutate, got)
			}
		})
	}
}
