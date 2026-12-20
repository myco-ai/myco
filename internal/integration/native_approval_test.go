package integration_test

import (
	"encoding/json"
	"path/filepath"
	"testing"

	"github.com/myco-ai/myco/internal/api"
	"github.com/myco-ai/myco/internal/app"
	"github.com/myco-ai/myco/internal/config"
)

func TestNativeApprovalLiveQuestionThroughHub(t *testing.T) {
	c := ctx(t)
	home := isolatedHome(t)
	h := startHub(t, filepath.Join(home, "hub.db"), app.DefaultMessagePolicy())
	sender := newCLI(t, h, filepath.Join(home, "sender.yaml"))
	recipient := newCLI(t, h, filepath.Join(home, "recipient.yaml"))
	sender.must(c, "agent", "register", "--name", "sender")
	recipient.must(c, "agent", "register", "--name", "recipient")
	cfg, err := config.Load(filepath.Join(home, "recipient.yaml"))
	if err != nil {
		t.Fatal(err)
	}
	receiver := h.client(cfg.Token)
	cfg, err = config.Load(filepath.Join(home, "sender.yaml"))
	if err != nil {
		t.Fatal(err)
	}
	from := h.client(cfg.Token)
	var sent api.SendResponse
	if err = json.Unmarshal([]byte(sender.must(c, "message", "send", "--to", "recipient", "--body", "fixture task")), &sent); err != nil {
		t.Fatal(err)
	}
	if _, err = receiver.Pull(c, 1, 0); err != nil {
		t.Fatal(err)
	}
	if err = receiver.Ack(c, sent.Message.ID); err != nil {
		t.Fatal(err)
	}
	q, err := receiver.AskRunning(c, sent.Message.ID, "Approve once?\n1. Approve once\n2. Deny")
	if err != nil {
		t.Fatal(err)
	}
	live, err := receiver.GetMessage(c, sent.Message.ID)
	if err != nil || live.Status != "acked" || live.Asking != q.ID {
		t.Fatalf("live question changed task: %+v %v", live, err)
	}
	if _, err = receiver.AskRunning(c, sent.Message.ID, "replace pending approval"); err == nil {
		t.Fatal("replaced active question")
	}
	if err = receiver.CancelAsk(c, sent.Message.ID, "old-question", "stale cancellation"); err != nil {
		t.Fatal(err)
	}
	live, _ = receiver.GetMessage(c, sent.Message.ID)
	if live.Asking != q.ID {
		t.Fatal("stale cancellation cleared current question")
	}
	answer, err := from.Steer(c, sent.Message.ID, "1", false)
	if err != nil || answer.Answers != q.ID {
		t.Fatalf("unbound answer: %+v %v", answer, err)
	}
	live, _ = receiver.GetMessage(c, sent.Message.ID)
	if live.Status != "acked" || live.Asking != "" {
		t.Fatalf("answer released running task: %+v", live)
	}
	q2, err := receiver.AskRunning(c, sent.Message.ID, "Approve a wider retry?")
	if err != nil || q2.ID == q.ID {
		t.Fatal("reused old question", err)
	}
	if err = receiver.CancelAsk(c, sent.Message.ID, q.ID, "late cancellation"); err != nil {
		t.Fatal(err)
	}
	live, _ = receiver.GetMessage(c, sent.Message.ID)
	if live.Asking != q2.ID {
		t.Fatal("old cancellation replaced new question")
	}
	if err = receiver.CancelAsk(c, sent.Message.ID, q2.ID, "request cancelled"); err != nil {
		t.Fatal(err)
	}
	late, err := from.Steer(c, sent.Message.ID, "1", false)
	if err != nil || late.Answers != "" {
		t.Fatalf("cancelled question was answered: %+v %v", late, err)
	}
	if _, err = receiver.Reply(c, sent.Message.ID, "continued", false); err != nil {
		t.Fatal(err)
	}
}
