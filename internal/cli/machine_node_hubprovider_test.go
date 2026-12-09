package cli

import (
	"context"
	"net/http"
	"net/http/httptest"
	"sync/atomic"
	"testing"

	"github.com/myco-ai/myco/internal/client"
	"github.com/myco-ai/myco/internal/harness/machinenode"
)

// L4 (i119 review): a spawn request that the hub did not send is refused
// before its grant is used: the grant is not spent for nothing.
func TestAHubProviderGrantIsUsedOnlyForARequestTheHubSent(t *testing.T) {
	var asked atomic.Int32
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.URL.Path == "/v1/me/provider-material" {
			asked.Add(1)
		}
		w.Header().Set("Content-Type", "application/json")
		w.WriteHeader(http.StatusForbidden)
		w.Write([]byte(`{"error":"permission_denied","message":"no"}`))
	}))
	defer srv.Close()
	c, err := client.New(srv.URL, "node-token")
	if err != nil {
		t.Fatal(err)
	}
	ctx := context.Background()
	for _, sender := range []string{"@console:mallory", "planter", ""} {
		if _, _, _, err := hubProvider(ctx, c, "claude", sender, "pgr_x", ""); err == nil {
			t.Fatalf("a request from %q was taken", sender)
		}
	}
	if n := asked.Load(); n != 0 {
		t.Fatalf("the grant was used %d times for requests the hub did not send", n)
	}
	if _, _, _, err := hubProvider(ctx, c, "claude", machinenode.AdminSender, "pgr_x", ""); err == nil {
		t.Fatal("a refused grant was taken")
	}
	if asked.Load() != 1 {
		t.Fatal("the hub's own request did not fetch")
	}
}

// A provider sealed for this computer is taken from the owner it accepted
// (by member id), not from whoever an administrator made its machine
// node's owner on the hub.
func TestProviderSenderFollowsTheAcceptedOwner(t *testing.T) {
	me := `{"id":"a1","name":"box-machine","owner":"mallory","owner_id":"mem_m","machine_owner_id":"mem_a","machine_owner":"alice"}`
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Content-Type", "application/json")
		w.Write([]byte(me))
	}))
	defer srv.Close()
	c, err := client.New(srv.URL, "node-token")
	if err != nil {
		t.Fatal(err)
	}
	ctx := context.Background()
	admin := machinenode.AdminSender
	if _, err := providerSenderOK(ctx, c, admin, "@console:mallory", "mem_a"); err == nil {
		t.Fatal("the machine node's (transferred) owner was trusted over the accepted one")
	}
	if owner, err := providerSenderOK(ctx, c, admin, "@console:alice", "mem_a"); err != nil || owner != "mem_a" {
		t.Fatalf("the accepted owner: %q, %v", owner, err)
	}
	if _, err := providerSenderOK(ctx, c, admin, "@console:alice", "mem_other"); err == nil {
		t.Fatal("taken while the hub names someone else than the accepted owner")
	}
	me = `{"id":"a1","name":"box-machine","owner":"mallory","owner_id":"mem_m","machine_owner_id":"mem_a","machine_owner":"alice","machine_owner_unconfirmed":true}`
	if _, err := providerSenderOK(ctx, c, admin, "@console:alice", "mem_a"); err == nil {
		t.Fatal("taken while the hub's owner is unconfirmed")
	}
	// Nothing accepted here yet: as before, the node's owner.
	if owner, err := providerSenderOK(ctx, c, admin, "@console:mallory", ""); err != nil || owner != "mem_m" {
		t.Fatalf("without an accepted owner: %q, %v", owner, err)
	}
}
