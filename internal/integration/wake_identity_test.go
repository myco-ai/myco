package integration_test

import (
	"github.com/myco-ai/myco/internal/api"
	"github.com/myco-ai/myco/internal/app"
	"path/filepath"
	"testing"
	"time"
)

func TestWakeDoesNotTransferToRecreatedAgent(t *testing.T) {
	c := ctx(t)
	clock := &cloudQuotaClock{}
	clock.at.Store(time.Date(2030, 1, 2, 12, 0, 0, 0, time.UTC).UnixNano())
	h := startHubWithClock(t, filepath.Join(t.TempDir(), "hub.db"), app.DefaultMessagePolicy(), clock)
	old := h.client(h.register(api.RegisterRequest{Name: "wake-owner", Binding: api.Binding{Harness: "inbox", SessionID: "old"}}))
	created, err := old.AddWake(c, "", api.WakeInput{Note: "The original agent's private note", InSec: 60}, false)
	if err != nil {
		t.Fatal(err)
	}
	if _, err = h.admin().RemoveAgent(c, "wake-owner", false); err != nil {
		t.Fatal(err)
	}
	fresh := h.client(h.register(api.RegisterRequest{Name: "wake-owner", Binding: api.Binding{Harness: "inbox", SessionID: "new"}}))
	if _, err = fresh.Wake(c, created.Wake.ID); err == nil {
		t.Fatal("recreated agent read the old note")
	}
	if _, err = fresh.WakeNote(c, created.Wake.ID); err == nil {
		t.Fatal("recreated agent read own-note route")
	}
	list, err := fresh.Wakes(c, "")
	if err != nil || len(list.Wakes) != 0 {
		t.Fatalf("old wake visible: %+v %v", list, err)
	}
	if _, err = fresh.ChangeWake(c, created.Wake.ID, "run", false); err == nil {
		t.Fatal("recreated agent fired the old wake")
	}
	clock.at.Add(int64(61 * time.Second))
	h.h.Automations.RunDue(c)
	batch, err := fresh.Pull(c, 10, 0)
	if err != nil || len(batch) != 0 {
		t.Fatalf("old wake delivered to a new identity: %+v %v", batch, err)
	}
	for range 10 {
		if _, err = fresh.AddWake(c, "", api.WakeInput{Note: "New identity", InSec: 60}, false); err != nil {
			t.Fatal(err)
		}
	}
}
