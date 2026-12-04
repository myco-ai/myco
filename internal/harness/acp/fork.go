package acp

import (
	"context"

	"github.com/myco-ai/myco/internal/harness"
)

func (*agent) CanFork()        {}
func (*agent) NegotiatesFork() {}

// CheckFork only initializes a disposable protocol connection. It neither
// loads the source nor creates a session, so refusal leaves history untouched.
func (a *agent) CheckFork(ctx context.Context, req harness.Request) error {
	t, release, err := a.acquire(ctx, req)
	if err != nil {
		return err
	}
	defer release()
	defer t.stop(true)
	if !supportsResume(t.init.AgentCapabilities.SessionCapabilities.Fork) {
		return harness.ErrForkUnsupported
	}
	return nil
}
