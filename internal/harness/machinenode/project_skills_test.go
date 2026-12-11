package machinenode

import (
	"context"
	"encoding/json"
	"errors"
	"github.com/myco-ai/myco/internal/api"
	"github.com/myco-ai/myco/internal/harness"
	"testing"
)

func TestProjectSkillConsentOnlyComputerOwnerOperation(t *testing.T) {
	r := newRig(t)
	called := 0
	r.node.Deps.OwnerCheck = func(context.Context) error { return nil }
	r.node.Deps.SkillConsent = func(context.Context, *api.ProjectSkillComputerConsent) error { called++; return nil }
	payload, _ := json.Marshal(api.SpawnRequest{CLI: api.ProjectSkillConsentCLI, SkillConsent: &api.ProjectSkillComputerConsent{Project: "project", Owner: "owner", SHA256: "digest", Nonce: "nonce", Allow: true}})
	req := harness.Request{From: "lead", Body: string(payload)}
	if got := r.node.spawn(context.Background(), req); !got.Denied || called != 0 {
		t.Fatal("agent approved computer")
	}
	req.From = AdminSender
	if got := r.node.spawn(context.Background(), req); got.Denied || got.SkillConsent == nil || called != 1 {
		t.Fatalf("owner operation: %+v", got)
	}
	r.node.Deps.OwnerCheck = func(context.Context) error { return errors.New("owner changed") }
	if got := r.node.spawn(context.Background(), req); !got.Denied || called != 1 {
		t.Fatal("unconfirmed owner approved")
	}
}
