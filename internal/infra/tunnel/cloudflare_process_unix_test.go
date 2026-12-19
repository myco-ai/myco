//go:build !windows

package tunnel

import (
	"context"
	"fmt"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strings"
	"sync/atomic"
	"testing"
	"time"
)

func TestCloudflareChildSRVFailureRetriesWithExplicitEdges(t *testing.T) {
	dir := t.TempDir()
	bin := filepath.Join(dir, "cloudflared")
	code := `#!/bin/sh
edge=''
for arg in "$@"; do
  [ "$arg" = '--help' ] && exit 0
  [ "$arg" = '--edge' ] && edge=1
done
if [ -z "$edge" ]; then
  echo 'Could not lookup srv records on _v2-origintunneld._tcp.argotunnel.com: no such host' >&2
  exit 1
fi
echo 'Registered tunnel connection'
`
	if err := os.WriteFile(bin, []byte(code), 0700); err != nil {
		t.Fatal(err)
	}
	var resolutions atomic.Int32
	d := &cloudflareRecovery{resolve: func(context.Context) ([]string, error) {
		resolutions.Add(1)
		return []string{"198.41.192.1:7844", "198.41.200.1:7844"}, nil
	}}
	logs, err := newConnectLog(dir, "")
	if err != nil {
		t.Fatal(err)
	}
	defer logs.Close()
	logs.onLine = d.observe
	args := []string{"tunnel", "--metrics", "127.0.0.1:9090", "--url", "http://127.0.0.1:7777"}
	ctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
	defer cancel()
	if err := runCloudflareChild(ctx, bin, args, []string{}, logs, "127.0.0.1:9090", d, nil); err == nil {
		t.Fatal("fixture did not fail SRV discovery")
	}
	if err := runCloudflareChild(ctx, bin, args, []string{}, logs, "127.0.0.1:9090", d, nil); err != nil || resolutions.Load() != 1 {
		t.Fatal(err, resolutions.Load())
	}
	data, _ := os.ReadFile(filepath.Join(dir, "connect-cloudflared.log"))
	if !strings.Contains(string(data), "Registered tunnel connection") {
		t.Fatal("explicit-edge retry did not launch")
	}
}

func TestCloudflareChildDoesNotRestartHealthyTunnelAfterDNSDiagnostic(t *testing.T) {
	dir := t.TempDir()
	bin := filepath.Join(dir, "cloudflared")
	if err := os.WriteFile(bin, []byte("#!/bin/sh\necho 'DNS prerequisite failed'\nexec /bin/sleep 30\n"), 0700); err != nil {
		t.Fatal(err)
	}
	metrics := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) { fmt.Fprint(w, `{"readyConnections":4}`) }))
	defer metrics.Close()
	var resolutions atomic.Int32
	d := &cloudflareRecovery{dnsAt: time.Now().Add(-time.Minute), resolve: func(context.Context) ([]string, error) {
		resolutions.Add(1)
		return nil, fmt.Errorf("must not resolve")
	}}
	logs, err := newConnectLog(dir, "")
	if err != nil {
		t.Fatal(err)
	}
	defer logs.Close()
	logs.onLine = d.observe
	ctx, cancel := context.WithTimeout(context.Background(), 2500*time.Millisecond)
	defer cancel()
	if err := runCloudflareChild(ctx, bin, []string{"tunnel"}, []string{}, logs, strings.TrimPrefix(metrics.URL, "http://"), d, nil); err != nil || resolutions.Load() != 0 {
		t.Fatal("interrupted healthy tunnel", err, resolutions.Load())
	}
}

func TestCloudflareChildRecoversWhileSRVFailureKeepsProcessRunning(t *testing.T) {
	dir := t.TempDir()
	bin := filepath.Join(dir, "cloudflared")
	code := `#!/bin/sh
for arg in "$@"; do
 [ "$arg" = '--help' ] && exit 0
 [ "$arg" = '--edge' ] && exit 0
done
echo 'DNS prerequisite failed' >&2
exec /bin/sleep 30
`
	if err := os.WriteFile(bin, []byte(code), 0700); err != nil {
		t.Fatal(err)
	}
	metrics := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.WriteHeader(503)
		fmt.Fprint(w, `{"readyConnections":0}`)
	}))
	defer metrics.Close()
	var resolutions atomic.Int32
	d := &cloudflareRecovery{dnsAt: time.Now().Add(-time.Minute), resolve: func(context.Context) ([]string, error) {
		resolutions.Add(1)
		return []string{"198.41.192.1:7844", "198.41.200.1:7844"}, nil
	}}
	logs, err := newConnectLog(dir, "")
	if err != nil {
		t.Fatal(err)
	}
	defer logs.Close()
	logs.onLine = d.observe
	ctx, cancel := context.WithTimeout(context.Background(), 8*time.Second)
	defer cancel()
	if err := runCloudflareChild(ctx, bin, []string{"tunnel"}, []string{}, logs, strings.TrimPrefix(metrics.URL, "http://"), d, nil); err == nil || ctx.Err() != nil || resolutions.Load() != 1 {
		t.Fatal("did not recover the still-running DNS-failed child", err, ctx.Err(), resolutions.Load())
	}
	if err := runCloudflareChild(ctx, bin, []string{"tunnel"}, []string{}, logs, strings.TrimPrefix(metrics.URL, "http://"), d, nil); err != nil {
		t.Fatal("explicit-edge successor did not start", err)
	}
}

func TestCloudflareChildPrecheckSelectsExplicitHTTP2(t *testing.T) {
	for _, live := range []bool{false, true} {
		t.Run(fmt.Sprint(live), func(t *testing.T) {
			dir := t.TempDir()
			bin := filepath.Join(dir, "cloudflared")
			initial := "echo 'QUIC connection failed'\necho 'HTTP/2 connection successful'\nexit 1\n"
			if live {
				initial = "echo 'Initial protocol quic'\necho 'failed to dial to edge with quic: timeout: no recent network activity'\nexec /bin/sleep 30\n"
			}
			code := "#!/bin/sh\nlast=''\nfor arg in \"$@\"; do\n if [ \"$last\" = '--protocol' ] && [ \"$arg\" = 'http2' ]; then echo 'Initial protocol http2';exit 0;fi\n last=\"$arg\"\ndone\n" + initial
			if err := os.WriteFile(bin, []byte(code), 0700); err != nil {
				t.Fatal(err)
			}
			metrics := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
				w.WriteHeader(503)
				fmt.Fprint(w, `{"readyConnections":0}`)
			}))
			defer metrics.Close()
			d := &cloudflareRecovery{}
			if live {
				d.protocol.quicStarted = time.Now().Add(-time.Minute)
			}
			logs, err := newConnectLog(dir, "")
			if err != nil {
				t.Fatal(err)
			}
			defer logs.Close()
			logs.onLine = d.observe
			ctx, cancel := context.WithTimeout(context.Background(), 7*time.Second)
			defer cancel()
			addr := strings.TrimPrefix(metrics.URL, "http://")
			if err := runCloudflareChild(ctx, bin, []string{"tunnel"}, []string{}, logs, addr, d, nil); err != errCloudflareRestart {
				t.Fatal("recovery did not request immediate restart", err)
			}
			if ctx.Err() != nil {
				t.Fatal("recovery waited until parent timeout")
			}
			if err := runCloudflareChild(ctx, bin, []string{"tunnel"}, []string{}, logs, addr, d, nil); err != nil {
				t.Fatal(err)
			}
			if p, f, diag := d.protocolStatus(); p != "http2" || f != "quic_unavailable" || diag != "" {
				t.Fatal(p, f, diag)
			}
		})
	}
}

func TestCloudflareChildKeepsHealthyQUICDespiteHTTP2Suggestion(t *testing.T) {
	dir := t.TempDir()
	bin := filepath.Join(dir, "cloudflared")
	code := "#!/bin/sh\necho 'QUIC connection failed'\necho 'HTTP/2 connection successful'\necho 'Initial protocol quic'\nexec /bin/sleep 30\n"
	if err := os.WriteFile(bin, []byte(code), 0700); err != nil {
		t.Fatal(err)
	}
	metrics := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) { fmt.Fprint(w, `{"readyConnections":4}`) }))
	defer metrics.Close()
	d := &cloudflareRecovery{}
	logs, err := newConnectLog(dir, "")
	if err != nil {
		t.Fatal(err)
	}
	defer logs.Close()
	logs.onLine = d.observe
	ctx, cancel := context.WithTimeout(context.Background(), 2500*time.Millisecond)
	defer cancel()
	if err := runCloudflareChild(ctx, bin, []string{"tunnel"}, []string{}, logs, strings.TrimPrefix(metrics.URL, "http://"), d, nil); err != nil {
		t.Fatal("healthy child was interrupted", err)
	}
	if p, f, _ := d.protocolStatus(); p != "quic" || f != "" {
		t.Fatal("changed healthy protocol", p, f)
	}
}
