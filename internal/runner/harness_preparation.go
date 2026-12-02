package runner

import (
	"context"

	"github.com/myco-ai/myco/internal/harness"
)

// prepareHarness starts no model turn. Join it before Run (including when the
// context is canceled), so a canceled preparation cannot outlive its owner.
// Errors deliberately stay with Run, which owns transport fallback decisions.
func prepareHarness(ctx context.Context, h harness.Harness, req harness.Request) func() {
	p, ok := h.(harness.Preparer)
	if !ok {
		return func() {}
	}
	done := make(chan struct{})
	go func() {
		defer close(done)
		_ = p.Prepare(ctx, req)
	}()
	return func() { <-done }
}
