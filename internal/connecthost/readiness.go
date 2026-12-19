package connecthost

import (
	"context"
	"encoding/json"
	"io"
	"net"
	"net/http"
	"os"
	"path/filepath"
	"time"

	"github.com/myco-ai/myco/internal/api"
)

const ReadinessGrace = 20 * time.Second

// ReadinessTracker follows edge connections, independently of registration.
type ReadinessTracker struct{ LostAt time.Time }

func (t *ReadinessTracker) Observe(now time.Time, connections int) api.ConnectReadiness {
	r := api.ConnectReadiness{State: "connected", ReadyConnections: connections, CheckedAt: now}
	if connections > 0 {
		t.LostAt = time.Time{}
		return r
	}
	if t.LostAt.IsZero() {
		t.LostAt = now
	}
	r.Since = t.LostAt
	r.State = "connecting"
	if now.Sub(t.LostAt) >= ReadinessGrace {
		r.State = "disconnected"
	}
	return r
}

// ProbeReady only contacts the exact loopback listener assigned to this child.
// Never use environment proxies or follow redirects from a metrics listener.
func ProbeReady(ctx context.Context, address string) int {
	host, _, err := net.SplitHostPort(address)
	ip := net.ParseIP(host)
	if err != nil || ip == nil || !ip.IsLoopback() {
		return 0
	}
	ctx, cancel := context.WithTimeout(ctx, time.Second)
	defer cancel()
	transport := &http.Transport{Proxy: nil}
	defer transport.CloseIdleConnections()
	c := &http.Client{Transport: transport, CheckRedirect: func(*http.Request, []*http.Request) error { return http.ErrUseLastResponse }}
	req, err := http.NewRequestWithContext(ctx, "GET", "http://"+address+"/ready", nil)
	if err != nil {
		return 0
	}
	resp, err := c.Do(req)
	if err != nil {
		return 0
	}
	defer resp.Body.Close()
	var v struct {
		ReadyConnections int `json:"readyConnections"`
	}
	if resp.StatusCode != http.StatusOK || json.NewDecoder(io.LimitReader(resp.Body, 32<<10)).Decode(&v) != nil || v.ReadyConnections < 1 {
		return 0
	}
	return v.ReadyConnections
}

func SaveReadiness(dir string, r api.ConnectReadiness) error {
	return saveReadiness(dir, "connect-health.json", r)
}

func SaveCloudflareReadiness(dir string, r api.ConnectReadiness) error {
	return saveReadiness(dir, "cloudflare-health.json", r)
}

func saveReadiness(dir, name string, r api.ConnectReadiness) error {
	b, err := json.Marshal(r)
	if err != nil {
		return err
	}
	f, err := os.CreateTemp(dir, ".connect-health-*")
	if err != nil {
		return err
	}
	defer os.Remove(f.Name())
	if err = f.Chmod(0600); err == nil {
		_, err = f.Write(b)
	}
	closeErr := f.Close()
	if err != nil {
		return err
	}
	if closeErr != nil {
		return closeErr
	}
	return os.Rename(f.Name(), filepath.Join(dir, name))
}

// Missing/old observations never inherit a green registration status. An old
// Hub can still be enabled, but must restart before its connectivity is known.
func ReadReadiness(dir string, now time.Time) api.ConnectReadiness {
	return readReadiness(dir, "connect-health.json", now)
}

func ReadCloudflareReadiness(dir string, now time.Time) api.ConnectReadiness {
	return readReadiness(dir, "cloudflare-health.json", now)
}

func readReadiness(dir, name string, now time.Time) api.ConnectReadiness {
	r := api.ConnectReadiness{State: "unknown"}
	b, err := os.ReadFile(filepath.Join(dir, name))
	if err != nil || json.Unmarshal(b, &r) != nil || r.CheckedAt.IsZero() || now.Sub(r.CheckedAt) > 10*time.Second || r.CheckedAt.After(now.Add(time.Second)) {
		return api.ConnectReadiness{State: "unknown"}
	}
	return r
}
