package console

import (
	"context"
	"errors"
	"fmt"
	"net/http"
	"net/url"
	"strings"
	"time"

	"github.com/myco-ai/myco/internal/api"
	"github.com/myco-ai/myco/internal/client"
	"github.com/myco-ai/myco/internal/connecthost"
)

func validPublicURL(raw string) bool {
	u, err := url.Parse(strings.TrimSpace(raw))
	return err == nil && (u.Scheme == "https" || u.Scheme == "http") && u.Hostname() != "" && u.User == nil && u.Fragment == ""
}

// A local health check only proves the hub started. Quick tunnels report their
// public URL later; wait for that URL and a real health response through it.
func waitPublicAccess(ctx context.Context, poll time.Duration, read func(context.Context) string) (string, error) {
	var last error
	for {
		public := strings.TrimSpace(read(ctx))
		if public != "" {
			if !validPublicURL(public) {
				return "", fmt.Errorf("the hub reported an invalid public URL")
			}
			last = probePublicHealth(ctx, public)
			if last == nil {
				return public, nil
			}
		} else {
			last = fmt.Errorf("the tunnel has not reported a public URL yet")
		}
		select {
		case <-ctx.Done():
			return "", fmt.Errorf("%v: %w", last, ctx.Err())
		case <-time.After(poll):
		}
	}
}

func probePublicHealth(ctx context.Context, public string) error {
	c, err := client.New(public, "")
	if err != nil {
		return err
	}
	probe, cancel := context.WithTimeout(ctx, 3*time.Second)
	defer cancel()
	h, err := c.Health(probe)
	if err != nil {
		return err
	}
	if !h.OK {
		return fmt.Errorf("the public health check did not report ready")
	}
	return nil
}

// A real DNS or protocol recovery may outlast the ordinary startup window. Extend it
// once only when the child reports that recovery is underway; ordinary
// failures, invalid addresses and cancellation retain their original bounds.
func waitPublicAccessRecovering(ctx context.Context, first, recovery, poll time.Duration, read func(context.Context) string, recovering func() bool) (string, error) {
	initial, cancel := context.WithTimeout(ctx, first)
	public, err := waitPublicAccess(initial, poll, read)
	timedOut := errors.Is(initial.Err(), context.DeadlineExceeded)
	cancel()
	if err == nil || ctx.Err() != nil || !timedOut || !recovering() {
		return public, err
	}
	extra, stop := context.WithTimeout(ctx, recovery)
	defer stop()
	return waitPublicAccess(extra, poll, read)
}

func cloudflareReadiness(dir, kind string) api.ConnectReadiness {
	if kind == "connect" {
		return connecthost.ReadReadiness(dir, time.Now())
	}
	if kind == "cloudflare" {
		return connecthost.ReadCloudflareReadiness(dir, time.Now())
	}
	return api.ConnectReadiness{State: "unknown"}
}

func cloudflareRecoveryPending(dir, kind string) bool {
	health := cloudflareReadiness(dir, kind)
	if health.State != "connected" && health.Stage == "switching_protocol" && health.Protocol == "http2" {
		return true
	}
	if health.State == "connected" || health.Stage == "edge" {
		return false
	}
	switch health.DNSFallback {
	case "resolving", "ready", "active":
		return true
	}
	return false
}

func writePublicAccessNotReady(w http.ResponseWriter, reason error) {
	writeJSON(w, http.StatusServiceUnavailable, api.Error{
		Code: "tunnel_not_ready", Retryable: true,
		Message:    "the local workspace is running, but public access is not ready: " + reason.Error(),
		Suggestion: "retry public access or inspect hub.log; local access remains available",
	})
}

func writeTunnelNotReady(w http.ResponseWriter, dir, kind string, reason error) {
	if kind != "cloudflare" && kind != "connect" {
		writePublicAccessNotReady(w, reason)
		return
	}
	health := cloudflareReadiness(dir, kind)
	code := "cloudflare_unknown"
	message := "Cloudflare public access is not ready. The failure stage is not yet confirmed; inspect connect-cloudflared.log."
	if health.Stage == "dns" || health.Diagnostic == "dns_error" {
		code = "cloudflare_dns_error"
		message = "Cloudflare edge discovery failed during DNS resolution, before a connection on port 7844 could be tested. The proxy DNS cannot resolve argotunnel.com's SRV records."
		writeJSON(w, http.StatusServiceUnavailable, api.Error{Code: "tunnel_not_ready", Reason: code, Retryable: true, Message: message, Suggestion: "Let argotunnel.com use a direct DNS resolver in your proxy's DNS rules, then retry. No machine DNS or proxy setting was changed by myco. See connect-cloudflared.log for the failure stage."})
		return
	} else if health.State == "disconnected" && health.Diagnostic == "fake_ip" {
		code = "cloudflare_fake_ip"
		message = "Cloudflare edge DNS resolves to the TUN/fake-IP range 198.18.0.0/15, and the tunnel is not connected. Check the proxy's edge routing."
	} else if health.Diagnostic == "http2_unreachable" {
		code = "cloudflare_http2_unreachable"
		message = "Cloudflare HTTP/2 connection over TCP port 7844 also failed after switching away from QUIC."
	} else if health.Diagnostic == "edge_unreachable" || health.Stage == "edge" {
		code = "cloudflare_edge_unreachable"
		message = "Cloudflare edge connection on TCP/UDP port 7844 failed after DNS resolution. Check whether a TUN proxy or firewall blocks this port."
	} else if health.State == "connected" {
		code = "cloudflare_public_unreachable"
		message = "The Cloudflare edge tunnel is connected, but the public address health check failed. Check public DNS and whether this computer's proxy can reach the public address."
	}
	writeJSON(w, http.StatusServiceUnavailable, api.Error{Code: "tunnel_not_ready", Reason: code, Retryable: true, Message: message,
		Suggestion: connecthost.CloudflareRoutingHint + " Local access remains available; see connect-cloudflared.log for diagnostics."})
}

// A CLI readiness error may mean only that a quick tunnel has no URL yet.
// Never claim local access remains available without a successful local probe.
func localHubHealthy(ctx context.Context, address string) bool {
	c, err := client.New(address, "")
	if err != nil {
		return false
	}
	probe, cancel := context.WithTimeout(ctx, 3*time.Second)
	defer cancel()
	h, err := c.Health(probe)
	return err == nil && h.OK
}
