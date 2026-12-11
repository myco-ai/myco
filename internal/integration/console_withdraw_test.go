package integration_test

import (
	"encoding/json"
	"errors"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/myco-ai/myco/internal/api"
	"github.com/myco-ai/myco/internal/app"
	"github.com/myco-ai/myco/internal/client"
)

func TestConsoleWithdrawOnlyOwnUnclaimedQueue(t *testing.T) {
	c := ctx(t)
	h := startHub(t, filepath.Join(t.TempDir(), "hub.db"), app.DefaultMessagePolicy())
	con := h.admin()
	worker := h.client(h.register(api.RegisterRequest{Name: "worker"}))
	senderToken := h.register(api.RegisterRequest{Name: "sender"})
	sender := h.client(senderToken)
	check := func(code string, err error) {
		t.Helper()
		var ce *client.Error
		if !errors.As(err, &ce) || ce.Code != code {
			t.Fatalf("want %s, got %v", code, err)
		}
	}
	send := func() *api.Message {
		t.Helper()
		out, err := con.ConsoleSend(c, api.SendRequest{To: "worker", Body: "queued draft"})
		if err != nil {
			t.Fatal(err)
		}
		return &out.Message
	}
	// A real message send between agents, with an open dependency: the App
	// must not turn it into the person's editable draft, even for an admin.
	first := send()
	// Claim while it is the only available task: same-millisecond random IDs
	// must not make the test pull one of the later handoffs instead.
	if _, err := worker.Pull(c, 1, 0); err != nil {
		t.Fatal(err)
	}
	peerFirst, err := sender.Send(c, api.SendRequest{To: "worker", Body: "agent first"}, false)
	if err != nil {
		t.Fatal(err)
	}
	senderCLI := newCLI(t, h, filepath.Join(t.TempDir(), "sender.yaml"))
	senderCLI.env["HOME"] = t.TempDir()
	senderCLI.env["MYCO_TOKEN"] = senderToken
	var peer api.SendResponse
	if err := json.Unmarshal([]byte(senderCLI.must(c, "message", "send", "--to", "worker", "--body", "agent handoff", "--after", peerFirst.Message.ID)), &peer); err != nil {
		t.Fatal(err)
	}
	if peer.Message.From != "sender" {
		t.Fatalf("CLI sender: %s", peer.Message.From)
	}
	_, err = con.ConsoleWithdraw(c, peer.Message.ID)
	check("permission_denied", err)
	got, err := sender.GetMessage(c, peer.Message.ID)
	if err != nil || got.Status != "queued" {
		t.Fatalf("peer task changed: %+v %v", got, err)
	}
	// Another person's message is not the administrator's draft either.
	inv, err := con.InviteMember(c, api.InviteRequest{Name: "bob"})
	if err != nil {
		t.Fatal(err)
	}
	paired, err := h.client("").Pair(c, inv.Link[strings.Index(inv.Link, "/c/")+3:], "bob-device")
	if err != nil {
		t.Fatal(err)
	}
	bob := h.client(paired.Token)
	theirs, err := bob.ConsoleSend(c, api.SendRequest{To: "worker", Body: "bob draft"})
	if err != nil {
		t.Fatal(err)
	}
	_, err = con.ConsoleWithdraw(c, theirs.Message.ID)
	check("permission_denied", err)
	// Pull wins the race: the atomic state check must refuse editing, without
	// stopping the task. A busy release resets attempts but preserves history.
	_, err = con.ConsoleWithdraw(c, first.ID)
	check("invalid_state", err)
	released, err := worker.Release(c, first.ID, time.Minute, false)
	if err != nil || released.Attempts != 0 || !released.EverDelivered {
		t.Fatalf("release history: %+v %v", released, err)
	}
	_, err = con.ConsoleWithdraw(c, first.ID)
	check("invalid_state", err)
	// The caller's unclaimed task is withdrawn once; an agent token cannot
	// act through the console endpoint.
	own := send()
	_, err = sender.ConsoleWithdraw(c, own.ID)
	check("permission_denied", err)
	stopped, err := con.ConsoleWithdraw(c, own.ID)
	if err != nil || stopped.Status != "failed" || stopped.Error != "stopped by the sender" {
		t.Fatalf("withdraw: %+v %v", stopped, err)
	}
	_, err = con.ConsoleWithdraw(c, own.ID)
	check("invalid_state", err)
}
