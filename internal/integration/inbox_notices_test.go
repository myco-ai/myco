package integration_test

import (
	"encoding/json"
	"path/filepath"
	"testing"

	"github.com/myco-ai/myco/internal/api"
	"github.com/myco-ai/myco/internal/app"
)

func TestCLIConsumesNoteAndAcknowledgesWithoutTaskSteers(t *testing.T) {
	c := ctx(t)
	home := isolatedHome(t)
	h := startHub(t, filepath.Join(home, "hub.db"), app.DefaultMessagePolicy())
	alice := newCLI(t, h, filepath.Join(home, "alice.yaml"))
	bob := newCLI(t, h, filepath.Join(home, "bob.yaml"))
	alice.must(c, "agent", "register", "--name", "alice")
	bob.must(c, "agent", "register", "--name", "bob")
	var sent api.SendResponse
	if err := json.Unmarshal([]byte(alice.must(c, "message", "send", "--to", "bob", "--type", "note", "--body", "FYI")), &sent); err != nil {
		t.Fatal(err)
	}
	var pulled api.MessageList
	if err := json.Unmarshal([]byte(bob.must(c, "inbox", "pull")), &pulled); err != nil {
		t.Fatal(err)
	}
	if len(pulled.Messages) != 1 || pulled.Messages[0].ID != sent.Message.ID || pulled.Messages[0].Status != "done" {
		t.Fatalf("pull: %+v", pulled)
	}
	bob.must(c, "message", "ack", "--id", sent.Message.ID)
	bob.must(c, "message", "done", "--id", sent.Message.ID)
	var next api.MessageList
	if err := json.Unmarshal([]byte(bob.must(c, "inbox", "pull")), &next); err != nil {
		t.Fatal(err)
	}
	if len(next.Messages) != 0 {
		t.Fatalf("consumed note returned: %+v", next)
	}
}
