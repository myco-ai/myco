package tunnel

import (
	"context"
	"fmt"
	"net/http"
	"net/http/httptest"
	"strings"
	"sync/atomic"
	"testing"
	"time"

	"github.com/myco-ai/myco/internal/api"
	"github.com/myco-ai/myco/internal/connecthost"
)

func TestCloudflareProtocolReadinessTransitionsAndPersistsSelectedProtocol(t *testing.T) {
	dir := t.TempDir()
	var ready atomic.Bool
	metrics := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if !ready.Load() {
			w.WriteHeader(503)
			fmt.Fprint(w, `{"readyConnections":0}`)
			return
		}
		fmt.Fprint(w, `{"readyConnections":2}`)
	}))
	defer metrics.Close()
	d := &cloudflareRecovery{}
	d.useHTTP2()
	d.arguments([]string{"tunnel"})
	updates := make(chan string, 1)
	updates <- strings.TrimPrefix(metrics.URL, "http://")
	ctx, cancel := context.WithCancel(context.Background())
	done := make(chan struct{})
	go func() { defer close(done); monitorCloudflareReadiness(ctx, dir, "connect", updates, d) }()
	defer func() { cancel(); <-done }()
	wait := func(match func(api.ConnectReadiness) bool) api.ConnectReadiness {
		t.Helper()
		deadline := time.Now().Add(5 * time.Second)
		for time.Now().Before(deadline) {
			r := connecthost.ReadReadiness(dir, time.Now())
			if match(r) {
				return r
			}
			time.Sleep(10 * time.Millisecond)
		}
		t.Fatal("readiness transition missing")
		return api.ConnectReadiness{}
	}
	r := wait(func(r api.ConnectReadiness) bool { return r.Protocol == "http2" && r.Stage == "switching_protocol" })
	if r.ProtocolFallback != "quic_unavailable" || r.State == "connected" {
		t.Fatal(r)
	}
	d.observe("Unable to establish connection with Cloudflare edge error=dial tcp 198.41.192.1:7844: i/o timeout")
	wait(func(r api.ConnectReadiness) bool { return r.Diagnostic == "http2_unreachable" && r.Stage == "edge" })
	ready.Store(true)
	r = wait(func(r api.ConnectReadiness) bool { return r.State == "connected" })
	if r.Protocol != "http2" || r.ReadyConnections != 2 || r.Diagnostic != "" || r.Stage != "connected" {
		t.Fatal(r)
	}
}
