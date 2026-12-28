package integration_test

import (
	"fmt"
	"testing"
	"time"

	"github.com/myco-ai/myco/internal/api"
	"github.com/myco-ai/myco/internal/client"
	"github.com/myco-ai/myco/internal/domain"
	"github.com/myco-ai/myco/internal/infra/sqlite"
)

func TestDedicatedAnswerRequiresQuestionAndTaskSender(t *testing.T) {
	x := newChatHub(t)
	c := ctx(t)
	task, err := x.bob.ConsoleSend(c, api.SendRequest{To: "bob-claude", Body: "choose"})
	if err != nil {
		t.Fatal(err)
	}
	if _, err := x.bot.Pull(c, 10, 0); err != nil {
		t.Fatal(err)
	}
	q, _, err := x.bot.Ask(c, task.Message.ID, "Which region?", nil, false)
	if err != nil {
		t.Fatal(err)
	}
	for _, by := range []*client.Client{x.carol, x.bot} {
		_, err := by.AnswerQuestion(c, task.Message.ID, api.QuestionAnswerRequest{Body: "Tokyo", QuestionID: q.ID})
		e, ok := client.AsError(err)
		if !ok || e.Code != "permission_denied" {
			t.Fatalf("unauthorized answer: %v", err)
		}
	}
	_, err = x.bob.AnswerQuestion(c, task.Message.ID, api.QuestionAnswerRequest{Body: "Tokyo"})
	e, ok := client.AsError(err)
	if !ok || e.Code != "invalid_argument" {
		t.Fatalf("missing question accepted: %v", err)
	}
	answer, err := x.bob.AnswerQuestion(c, task.Message.ID, api.QuestionAnswerRequest{Body: "Tokyo", QuestionID: q.ID})
	if err != nil || answer.Answers != q.ID {
		t.Fatalf("sender answer: %+v %v", answer, err)
	}
}

func TestApprovalByIDOutsideRecentWindowAndOwnerIsolation(t *testing.T) {
	x := startSecretHub(t)
	c := ctx(t)
	req, err := x.agent.RequestSecret(c, api.SecretRequest{Name: "DEMO", Reason: "for the fixture", Commands: []string{"gh"}}, false, false)
	if err != nil {
		t.Fatal(err)
	}
	db, err := sqlite.Open(x.db)
	if err != nil {
		t.Fatal(err)
	}
	defer db.Close()
	repo := sqlite.NewApprovalRepo(db)
	original, err := repo.Get(c, req.ApprovalID)
	if err != nil {
		t.Fatal(err)
	}
	for i := 0; i < 105; i++ {
		a := *original
		a.ID, a.Status, a.CreatedAt = fmt.Sprintf("apr_recent_%03d", i), domain.ApprovalDenied, original.CreatedAt.Add(time.Duration(i+1)*time.Second)
		if err := repo.Create(c, &a); err != nil {
			t.Fatal(err)
		}
	}
	list, err := x.owner.Approvals(c, "pending")
	if err != nil || len(list) != 0 {
		t.Fatalf("recent list fixture: %d %v", len(list), err)
	}
	got, err := x.owner.Approval(c, original.ID)
	if err != nil || got.ID != original.ID || got.Kind != "secret_request" || got.Status != "pending" || len(got.Payload) == 0 {
		t.Fatalf("old pending card: %+v %v", got, err)
	}
	foreign := *original
	foreign.ID, foreign.Owner = "apr_foreign", "another-owner"
	if err := repo.Create(c, &foreign); err != nil {
		t.Fatal(err)
	}
	for _, id := range []string{foreign.ID, "apr_unknown"} {
		_, err := x.owner.Approval(c, id)
		e, ok := client.AsError(err)
		if !ok || e.Code != "not_found" {
			t.Fatalf("foreign/unknown approval visible: %v", err)
		}
	}
	if _, err := x.agent.Approval(c, original.ID); err == nil {
		t.Fatal("agent read console approval")
	}
	original.Status = domain.ApprovalDenied
	if err := repo.Save(c, original); err != nil {
		t.Fatal(err)
	}
	got, err = x.owner.Approval(c, original.ID)
	if err != nil || got.Status != "denied" {
		t.Fatalf("receipt: %+v %v", got, err)
	}
	expired := *original
	expired.ID, expired.Status, expired.CreatedAt = "apr_old", domain.ApprovalPending, time.Now().Add(-25*time.Hour)
	if err := repo.Create(c, &expired); err != nil {
		t.Fatal(err)
	}
	got, err = x.owner.Approval(c, expired.ID)
	if err != nil || got.Status != "expired" {
		t.Fatalf("expiry: %+v %v", got, err)
	}
	stored, err := repo.Get(c, expired.ID)
	if err != nil || stored.Status != domain.ApprovalPending {
		t.Fatal("read mutated approval", err)
	}
}
