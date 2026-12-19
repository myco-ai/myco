package cli

import (
	"bytes"
	"context"
	"fmt"
	"io"
	"net/netip"
	"os"
	"path/filepath"
	"strings"
	"time"

	. "github.com/myco-ai/myco/internal/cli/cmdkit"
	"github.com/myco-ai/myco/internal/config"
	"github.com/myco-ai/myco/internal/connecthost"
	"github.com/myco-ai/myco/internal/hubserver"
	"github.com/myco-ai/myco/internal/infra/connectcf"
	"github.com/myco-ai/myco/internal/osutil"
	"github.com/myco-ai/myco/internal/service"
)

// connectControlOptions reads operator-only configuration. The account token is
// deliberately not a command-line flag, a saved Hub setting, or a child argument.
func connectControlOptions(in *Invocation) (hubserver.Options, error) {
	var o hubserver.Options
	account := strings.TrimSpace(in.Getenv("MYCO_CONNECT_CF_ACCOUNT_ID"))
	zone := strings.TrimSpace(in.Getenv("MYCO_CONNECT_CF_ZONE_ID"))
	token := strings.TrimSpace(in.Getenv("MYCO_CONNECT_CF_TOKEN"))
	file := strings.TrimSpace(in.Getenv("MYCO_CONNECT_CF_TOKEN_FILE"))
	domain := strings.TrimSpace(in.Getenv("MYCO_CONNECT_DOMAIN"))
	if account == "" && zone == "" && token == "" && file == "" && domain == "" {
		return o, nil
	}
	if file != "" {
		st, err := os.Stat(file)
		if err != nil || !st.Mode().IsRegular() || osutil.UnixPermissions && st.Mode().Perm()&0077 != 0 {
			return o, errorf("not_configured", ExitUsage, "use a private regular file (0600)", "invalid Connect account token file")
		}
		b, err := os.ReadFile(file)
		if err != nil {
			return o, errorf("not_configured", ExitUsage, "check the Connect token file", "cannot read Connect account token file")
		}
		token = strings.TrimSpace(string(b))
	}
	if domain == "" {
		return o, errorf("not_configured", ExitUsage, "set MYCO_CONNECT_DOMAIN to the managed zone", "Connect domain is missing")
	}
	p, err := connectcf.New(account, zone, token)
	if err != nil {
		return o, errorf("not_configured", ExitUsage, "set the Connect account/zone IDs and private API token", "Connect control plane is not configured")
	}
	o.ConnectProvider = p
	o.ConnectDomain = domain
	for _, raw := range strings.Split(in.Getenv("MYCO_CONNECT_TRUSTED_PROXIES"), ",") {
		if strings.TrimSpace(raw) == "" {
			continue
		}
		prefix, err := netip.ParsePrefix(strings.TrimSpace(raw))
		if err != nil {
			return o, errorf("invalid_argument", ExitUsage, "use comma-separated proxy CIDRs", "invalid Connect trusted proxy")
		}
		o.ConnectProxies = append(o.ConnectProxies, prefix)
	}
	return o, nil
}
func (e *env) connectDir() (string, error) {
	name := e.in.String("name")
	if !service.ValidHubName(name) {
		return "", errorf("invalid_argument", ExitUsage, "use a valid local Hub name", "invalid Hub name")
	}
	if dir := e.in.String("state-dir"); dir != "" {
		if e.in.Cmd.Name != "status" && !e.in.Bool("no-start") {
			return "", errorf("invalid_argument", ExitUsage, "use --no-start with --state-dir", "a custom state directory cannot restart a managed Hub")
		}
		return filepath.Abs(dir)
	}
	return e.hubDirFor(name), nil
}
func (e *env) connectRestart(kind string, port int) error {
	args := []string{"hub", "up", "--tunnel", kind, "--format", "json"}
	if n := e.in.String("name"); n != "" {
		args = append(args, "--name", n)
	}
	if port > 0 {
		args = append(args, "--port", fmt.Sprint(port))
	}
	var out, errOut bytes.Buffer
	code := runCLI(e.in.Ctx, args, strings.NewReader(""), &out, &errOut, e.in.Getenv, false)
	if code != 0 {
		return errorf("tunnel_not_ready", ExitUnavailable, "inspect the local Hub log; Connect state is kept for retry", "local Hub restart did not finish")
	}
	return nil
}
func hubConnectCommand() *Command {
	flags := []Flag{{Name: "name", Kind: String, Help: "Local Hub name (omit for the default Hub)"}, {Name: "state-dir", Kind: String, Help: "Advanced: explicit host state directory (requires --no-start)"}, {Name: "no-start", Kind: Bool, Help: "Only change Connect registration/state; do not restart the local Hub"}}
	enable := &Command{Name: "enable", Mutating: true, Summary: "Authorize this Hub for a stable myco Connect address", Long: "Uses a personal console login on an already trusted account Hub. The console token is read from a private file and is never saved in Connect state. Starts the local Hub with Connect unless --no-start is set.", Examples: []string{"myco hub connect enable --account-url https://hub.example.com --account-token-file ./console-token --label demo-mac"}, Flags: append(append([]Flag{}, flags...), Flag{Name: "account-url", Kind: String, Required: true, Help: "The account Hub you already signed in to (HTTPS)"}, Flag{Name: "account-token-file", Kind: String, Required: true, Help: "Private file containing your personal console token"}, Flag{Name: "label", Kind: String, Default: "computer", Help: "Readable computer label"}, Flag{Name: "port", Kind: Int, Help: "Local Hub port (existing port, otherwise 7777; a named Hub uses the first free port from 7778)"}), Run: handler(func(e *env) error {
		dir, err := e.connectDir()
		if err != nil {
			return err
		}
		source, err := connecthost.ValidateSource(e.in.String("account-url"))
		if err != nil {
			return errorf("invalid_argument", ExitUsage, "use the trusted account Hub root HTTPS address", "invalid Connect account address")
		}
		port := e.in.Int("port")
		if !e.in.IsSet("port") {
			port = hubPort(dir)
			if state, loadErr := connecthost.Load(dir); loadErr == nil {
				port = state.Port
			}
			if port == 0 && e.in.String("name") != "" && e.in.String("state-dir") == "" {
				port, err = firstHubPort(config.Dir(e.defaultPath))
				if err != nil {
					return err
				}
			}
			if port == 0 {
				port = 7777
			}
		}
		if port < 1 || port > 65535 {
			return errorf("invalid_argument", ExitUsage, "use a valid Hub port", "invalid Hub port")
		}
		if e.in.Bool("dry-run") {
			return e.dryRun(map[string]any{"action": "connect_enable", "account_url": source, "port": port, "label": e.in.String("label"), "restart": !e.in.Bool("no-start")})
		}
		file := e.in.String("account-token-file")
		st, err := os.Stat(file)
		if err != nil || !st.Mode().IsRegular() || osutil.UnixPermissions && st.Mode().Perm()&0077 != 0 {
			return errorf("invalid_argument", ExitUsage, "use a private regular token file (0600)", "invalid account console token file")
		}
		b, err := os.ReadFile(file)
		if err != nil {
			return errorf("invalid_argument", ExitUsage, "check the token file", "cannot read console token file")
		}
		h, err := connecthost.Register(e.in.Ctx, dir, source, strings.TrimSpace(string(b)), e.in.String("label"), port, false)
		if err != nil {
			return err
		}
		if !e.in.Bool("no-start") {
			if err = e.connectRestart("connect", port); err != nil {
				return err
			}
		}
		return e.p.Print(map[string]any{"enabled": true, "host": h}, func(w io.Writer) { fmt.Fprintln(w, h.URL) })
	})}
	disable := &Command{Name: "disable", Mutating: true, Summary: "Remove this host's Connect tunnel and DNS record", Flags: flags, Run: handler(func(e *env) error {
		dir, err := e.connectDir()
		if err != nil {
			return err
		}
		s, err := connecthost.Load(dir)
		if err != nil {
			return errorf("not_configured", ExitUsage, "enable Connect first", "Connect is not configured for this Hub")
		}
		if e.in.Bool("dry-run") {
			return e.dryRun(map[string]any{"action": "connect_disable", "host": s.Host, "restart": !e.in.Bool("no-start")})
		}
		if !e.in.Bool("no-start") {
			if err = e.connectRestart("none", s.Port); err != nil {
				return err
			}
		}
		h, err := connecthost.Disable(e.in.Ctx, dir, false)
		if err != nil {
			return err
		}
		return e.p.Print(map[string]any{"enabled": false, "host": h}, func(w io.Writer) { fmt.Fprintln(w, "Connect disabled; local access remains available") })
	})}
	status := &Command{Name: "status", Summary: "Show this host's Connect address and live tunnel connectivity", Flags: flags, Run: handler(func(e *env) error {
		dir, err := e.connectDir()
		if err != nil {
			return err
		}
		s, err := connecthost.Load(dir)
		if os.IsNotExist(err) {
			return e.p.Print(map[string]any{"enabled": false}, nil)
		}
		if err != nil {
			return err
		}
		statusCtx, stopStatus := context.WithTimeout(e.in.Ctx, 2*time.Second)
		h, statusErr := s.Status(statusCtx)
		stopStatus()
		if statusErr != nil {
			h = s.Host
		}
		if !s.Enabled {
			return e.p.Print(map[string]any{"enabled": false, "host": h}, func(w io.Writer) { fmt.Fprintln(w, "disabled") })
		}
		readiness := connecthost.ReadReadiness(dir, time.Now())
		warning := ""
		if readiness.State == "disconnected" {
			warning = "Cloudflare is not connected; the failure stage is unconfirmed. Check connect-cloudflared.log, SRV DNS resolution and TCP/UDP port 7844."
			switch readiness.Diagnostic {
			case "dns_error":
				warning = "DNS resolution failed before port 7844 could be tested. Let argotunnel.com use direct DNS in the proxy's DNS rules, then retry."
			case "fake_ip":
				warning = "Cloudflare edge DNS resolves to TUN/fake-IP (198.18.0.0/15). " + connecthost.CloudflareRoutingHint
			case "http2_unreachable":
				warning = "HTTP/2 over TCP port 7844 also failed. " + connecthost.CloudflareRoutingHint
			case "edge_unreachable":
				warning = "Cloudflare edge connection failed after DNS resolution. " + connecthost.CloudflareRoutingHint
			}
		}
		if readiness.State != "connected" && readiness.ProtocolFallback == "quic_unavailable" && readiness.Diagnostic != "http2_unreachable" && readiness.Stage != "dns" {
			warning = "UDP port 7844 is unavailable; switched to HTTP/2 over TCP."
		}
		return e.p.Print(map[string]any{"enabled": s.Enabled, "host": h, "readiness": readiness, "warning": warning}, func(w io.Writer) {
			if !s.Enabled {
				fmt.Fprintln(w, "disabled")
				return
			}
			fmt.Fprintf(w, "%s  %s (edge connections: %d)\n", readiness.State, h.URL, readiness.ReadyConnections)
			if warning != "" {
				fmt.Fprintln(w, warning)
			}
			if readiness.State == "unknown" {
				fmt.Fprintln(w, "Connectivity has not been observed. Restart this local workspace to enable the connectivity check.")
			}
		})
	})}
	return (&Command{Name: "connect", Summary: "Use an account Hub to give this local Hub a stable public address"}).Add(enable, disable, status)
}
