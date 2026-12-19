package tunnel

import (
	"context"
	"errors"
	"io"
	"os/exec"
	"time"

	"github.com/myco-ai/myco/internal/connecthost"
)

var errCloudflareRestart = errors.New("restart Cloudflare child after connectivity recovery")

// runCloudflareChild owns one child. Confirmed DNS or QUIC failures can
// restart it with fresh edges or explicit HTTP/2, preserving origin options,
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
			restart := false
			if recovery.needsHTTP2(time.Now()) {
				restart = recovery.useHTTP2()
			}
			if recovery.needsRecovery(false) {
				restart = recovery.recover(ctx, bin) || restart
			}
			if restart {
				return errCloudflareRestart
			}
			return err
		case <-tick.C:
			dns := recovery.needsRecovery(true)
			protocol := recovery.needsHTTP2(time.Now())
			if !dns && !protocol {
				continue
			}
			if connecthost.ProbeReady(childCtx, metrics) > 0 {
				recovery.snapshot(true)
				continue
			}
			if dns && recovery.recover(ctx, bin) {
				if connecthost.ProbeReady(childCtx, metrics) > 0 {
					recovery.snapshot(true)
					continue
				}
				cancel()
				<-done
				return errCloudflareRestart
			}
			if protocol {
				// Recheck immediately before selecting and restarting: a healthy QUIC
				// tunnel must not be interrupted by an earlier precheck suggestion.
				if connecthost.ProbeReady(childCtx, metrics) > 0 {
					recovery.snapshot(true)
					continue
				}
				if recovery.useHTTP2() {
					cancel()
					<-done
					return errCloudflareRestart
				}
			}
		case <-ctx.Done():
			cancel()
			<-done
			return nil
		}
	}
}
