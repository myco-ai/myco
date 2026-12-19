package tunnel

import (
	"context"
	"io"
	"os/exec"
	"time"

	"github.com/myco-ai/myco/internal/connecthost"
)

// runCloudflareChild owns one child. A confirmed DNS discovery failure can
// restart it with fresh explicit edges, preserving protocol, origin options,
// token handling and cloudflared's default certificate verification.
func runCloudflareChild(ctx context.Context, bin string, args, env []string, output io.Writer, metrics string, recovery *cloudflareRecovery, heartbeat func(context.Context) error) error {
	childCtx, cancel := context.WithCancel(ctx)
	defer cancel()
	cmd := exec.CommandContext(childCtx, bin, recovery.arguments(args)...)
	cmd.Env = env
	cmd.Stdout = output
	cmd.Stderr = output
	cmd.WaitDelay = 2 * time.Second
	if err := cmd.Start(); err != nil {
		return err
	}
	done := make(chan error, 1)
	go func() { done <- cmd.Wait() }()
	if heartbeat != nil {
		heartbeatDone := make(chan struct{})
		go func() {
			defer close(heartbeatDone)
			timer := time.NewTicker(time.Minute)
			defer timer.Stop()
			for {
				_ = heartbeat(childCtx)
				select {
				case <-childCtx.Done():
					return
				case <-timer.C:
				}
			}
		}()
		defer func() { cancel(); <-heartbeatDone }()
	}
	tick := time.NewTicker(2 * time.Second)
	defer tick.Stop()
	for {
		select {
		case err := <-done:
			if ctx.Err() != nil {
				return nil
			}
			if recovery.needsRecovery(false) {
				recovery.recover(ctx, bin)
			}
			return err
		case <-tick.C:
			if recovery.needsRecovery(true) && connecthost.ProbeReady(childCtx, metrics) == 0 && recovery.recover(ctx, bin) {
				// Do not interrupt a tunnel that recovered during the HTTPS lookup.
				if connecthost.ProbeReady(childCtx, metrics) > 0 {
					continue
				}
				cancel()
				return <-done
			}
		case <-ctx.Done():
			cancel()
			<-done
			return nil
		}
	}
}
