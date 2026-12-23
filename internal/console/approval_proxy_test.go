package console_test

import (
	"context"
	"testing"

	"github.com/myco-ai/myco/internal/api"
	"github.com/myco-ai/myco/internal/client"
	"github.com/myco-ai/myco/internal/e2e"
)

func TestSingleApprovalProxyReadsAuthorizedCard(t *testing.T) {
	r := newRig(t)
	c := context.Background()
	reg, err := r.admin.Register(c, api.RegisterRequest{Name: "worker"}, false)
	if err != nil {
		t.Fatal(err)
	}
	worker, _ := client.New(r.hubURL, reg.Token)
	identity, err := e2e.NewIdentity()
	if err != nil {
		t.Fatal(err)
	}
	pub := identity.Public()
	if _, err := worker.PutSecretKey(c, api.SecretKey{Enc: pub.Enc, Sign: pub.Sign}); err != nil {
		t.Fatal(err)
	}
	approval, err := worker.RequestSecret(c, api.SecretRequest{Name: "DEMO", Reason: "fixture only", Commands: []string{"gh"}}, false, false)
	if err != nil {
		t.Fatal(err)
	}
	code, hub, raw := r.do("POST", "/app/hubs", map[string]string{"name": "Main", "url": r.hubURL, "token": r.consoleToken("approval-app")})
	if code != 201 {
		t.Fatalf("add Hub: %d %s", code, raw)
	}
	path := "/app/hubs/" + hub["id"].(string) + "/approvals/"
	code, card, raw := r.do("GET", path+approval.ApprovalID, nil)
	if code != 200 || card["id"] != approval.ApprovalID || card["kind"] != "secret_request" {
		t.Fatalf("card: %d %s", code, raw)
	}
	if code, _, raw := r.do("GET", path+"apr_unknown", nil); code != 404 {
		t.Fatalf("unknown card: %d %s", code, raw)
	}
}
