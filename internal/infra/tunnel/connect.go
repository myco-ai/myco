package tunnel

import (
	"bytes"
	"context"
	"errors"
	"fmt"
	"net"
	"net/url"
	"os"
	"os/exec"
	"strconv"
	"strings"
	"time"

	"github.com/myco-ai/myco/internal/connecthost"
)

// Connect uses only this host's signature key and an in-memory run
// token. The Cloudflare account credential never reaches this machine.
type Connect struct {
	o     Options
	state *connecthost.State
	bin   string
}

func (c *Connect) Name() string { return "connect" }
func (c *Connect) Prepare(ctx context.Context, local string) (string, error) {
	s, err := connecthost.Load(c.o.StateDir)
	if err != nil {
		return "", &Error{Msg: "Connect is not authorized for this Hub", Fix: "sign in and enable myco Connect in the App, or run myco hub connect enable"}
	}
	if !s.Enabled {
		return "", &Error{Msg: "Connect is disabled", Fix: "enable myco Connect first"}
	}
	u, err := url.Parse(local)
	if err != nil || u.Scheme != "http" || u.User != nil || u.RawQuery != "" || u.Path != "" {
		return "", fmt.Errorf("Connect requires the Hub's loopback HTTP listener")
	}
	ip := net.ParseIP(u.Hostname())
	port, e := strconv.Atoi(u.Port())
	if ip == nil || !ip.IsLoopback() || e != nil || port != s.Port {
		return "", fmt.Errorf("Connect requires the authorized loopback Hub port")
	}
	bin, err := lookPath("cloudflared", "/opt/homebrew/bin/cloudflared", "/usr/local/bin/cloudflared")
	if err != nil {
		return "", &Error{Msg: "cloudflared is not installed", Fix: "install cloudflared or enable Connect in the App to install it"}
	}
	probeCtx, stop := context.WithTimeout(ctx, 5*time.Second)
	probe := exec.CommandContext(probeCtx, bin, "tunnel", "run", "--help")
	probe.Env = connectEnv()
	probe.WaitDelay = 2 * time.Second
	help, probeErr := probe.Output()
	stop()
	if probeErr != nil || !bytes.Contains(help, []byte("--token-file")) {
		return "", &Error{Msg: "cloudflared does not support private token files", Fix: "upgrade cloudflared to 2025.4.0 or later, then retry Connect"}
	}
	h, err := s.Status(ctx)
	if err != nil {
		return "", err
	}
	if h.State != "ready" || h.Port != s.Port || h.ID != s.ID {
		return "", fmt.Errorf("Connect host is not ready")
	}
	c.state = s
	c.bin = bin
	return h.URL, nil
}
func (c *Connect) Run(ctx context.Context, local string, onURL func(string)) error {
	if c.state == nil {
		return fmt.Errorf("Connect has not been prepared")
	}
	backoff := time.Second
	recovery := &cloudflareRecovery{}
	// Readiness must keep advancing even while the account service is slow.
	metricsUpdates := make(chan string)
	monitorCtx, stopMonitor := context.WithCancel(ctx)
	monitorDone := make(chan struct{})
	go func() {
		defer close(monitorDone)
		monitorCloudflareReadiness(monitorCtx, c.o.StateDir, "connect", metricsUpdates, recovery)
	}()
	defer func() { stopMonitor(); <-monitorDone }()
	setMetrics := func(address string) {
		select {
		case metricsUpdates <- address:
		case <-monitorCtx.Done():
		}
	}
	for ctx.Err() == nil {
		token, err := c.state.Token(ctx)
		if err == nil {
			// --token-file avoids process-list disclosure. A bounded redacting writer
			// handles child diagnostics before they reach the private rolling log.
			f, e := os.CreateTemp(c.o.StateDir, ".connect-run-*")
			if e != nil {
				return fmt.Errorf("cannot create private Connect run file")
			}
			name := f.Name()
			e = f.Chmod(0600)
			if e == nil {
				_, e = f.WriteString(token)
			}
			f.Close()
			if e != nil {
				os.Remove(name)
				return fmt.Errorf("cannot write private Connect run file")
			}
			logs, logErr := newConnectLog(c.o.StateDir, token)
			token = ""
			if logErr != nil {
				os.Remove(name)
				return fmt.Errorf("cannot open private Connect log")
			}
			listener, listenErr := net.Listen("tcp4", "127.0.0.1:0")
			if listenErr != nil {
				logs.Close()
				os.Remove(name)
				return fmt.Errorf("cannot allocate Connect metrics listener")
			}
			metrics := listener.Addr().String()
			listener.Close()
			logs.onLine = recovery.observe
			setMetrics(metrics)
			_ = runCloudflareChild(ctx, c.bin, []string{"tunnel", "--metrics", metrics, "--no-autoupdate", "run", "--token-file", name}, connectEnv(), logs, metrics, recovery, c.state.Heartbeat)
			logs.Close()
			setMetrics("")
			os.Remove(name)
		}
		if ctx.Err() != nil {
			return nil
		}
		if errors.Is(err, errCloudflareRestart) {
			backoff = time.Second
			continue
		}
		c.o.Log.Warn("Connect client retry", "retry_in", backoff)
		select {
		case <-ctx.Done():
			return nil
		case <-time.After(backoff):
		}
		backoff = min(backoff*2, time.Minute)
	}
	return nil
}

func (c *Connect) monitorReadiness(ctx context.Context, updates <-chan string) {
	monitorCloudflareReadiness(ctx, c.o.StateDir, "connect", updates, nil)
}

func monitorCloudflareReadiness(ctx context.Context, dir, kind string, updates <-chan string, recovery *cloudflareRecovery) {
	tracker := &connecthost.ReadinessTracker{}
	metrics := ""
	lastDNS := time.Time{}
	fakeIP := false
	observe := func() {
		connections := 0
		if metrics != "" {
			connections = connecthost.ProbeReady(ctx, metrics)
		}
		now := time.Now()
		r := tracker.Observe(now, connections)
		r.Stage, r.DNSFallback = recovery.snapshot(connections > 0)
		var protocolDiagnostic string
		r.Protocol, r.ProtocolFallback, protocolDiagnostic = recovery.protocolStatus()
		if connections > 0 {
			r.Stage = "connected"
		}
		if r.Stage == "" {
			r.Stage = "starting"
		}
		if r.State == "disconnected" {
			if r.Stage != "dns" && now.Sub(lastDNS) >= 30*time.Second {
				fakeIP = connecthost.CloudflareFakeIP(ctx, nil)
				lastDNS = now
			}
			r.Diagnostic = "unknown"
			if r.Stage == "edge" {
				r.Diagnostic = "edge_unreachable"
			}
			if r.Stage == "dns" {
				r.Diagnostic = "dns_error"
			} else if fakeIP {
				r.Diagnostic = "fake_ip"
			}
		}
		if protocolDiagnostic != "" && r.State != "connected" {
			r.Diagnostic = protocolDiagnostic
			r.Stage = "edge"
		}
		if kind == "connect" {
			_ = connecthost.SaveReadiness(dir, r)
		} else {
			_ = connecthost.SaveCloudflareReadiness(dir, r)
		}
	}
	observe()
	tick := time.NewTicker(2 * time.Second)
	defer tick.Stop()
	for {
		select {
		case <-ctx.Done():
			return
		case metrics = <-updates:
			observe()
		case <-tick.C:
			observe()
		}
	}
}

func connectEnv() []string {
	envs := []string{}
	for _, env := range os.Environ() {
		if !strings.HasPrefix(env, "MYCO_CONNECT_CF_") && !strings.HasPrefix(env, "TUNNEL_") && !strings.HasPrefix(env, "CLOUDFLARE_") && !strings.HasPrefix(env, "CF_API_") {
			envs = append(envs, env)
		}
	}
	return envs
}
