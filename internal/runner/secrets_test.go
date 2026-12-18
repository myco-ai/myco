package runner

import (
	"context"
	"testing"

	"github.com/myco-ai/myco/internal/api"
	"github.com/myco-ai/myco/internal/harness"
)

// Secret values entered for the agent are fetched before its turn, so the
// hub can drop their ciphertext without waiting for myco secret run.
func TestSecretsAreFetchedBeforeATurn(t *testing.T) {
	hub := newFakeHub(api.Message{ID: "task", Type: "task", From: "lead", To: "dev", Body: "work"})
	var order []string
	r := New(hub, fakeHarness{fn: func(harness.Request) (harness.Result, error) {
		order = append(order, "run")
		return harness.Result{}, nil
	}}, NewMemorySessions(), DefaultPrompt{}, Options{Self: "dev", Once: true, SyncSecrets: func(ctx context.Context) {
		if _, ok := ctx.Deadline(); !ok {
			t.Error("the sync has no deadline")
		}
		order = append(order, "sync")
	}}, quiet())
	if err := r.Run(context.Background()); err != nil {
		t.Fatal(err)
	}
	if len(order) != 2 || order[0] != "sync" || order[1] != "run" {
		t.Fatalf("order = %v, want sync before run", order)
	}
}
