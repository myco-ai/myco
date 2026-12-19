package console

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/myco-ai/myco/internal/api"
	"github.com/myco-ai/myco/internal/connecthost"
)

func TestPublicAccessReportsDNSBeforeUntestedPortAndSeparatesOtherStages(t *testing.T) {
	for _, kind := range []string{"connect", "cloudflare"} {
		for _, tc := range []struct{ state, stage, diagnostic, reason string }{
			{"connecting", "dns", "", "cloudflare_dns_error"},
			{"disconnected", "dns", "dns_error", "cloudflare_dns_error"},
			{"disconnected", "edge", "fake_ip", "cloudflare_fake_ip"},
			{"disconnected", "edge", "edge_unreachable", "cloudflare_edge_unreachable"},
			{"disconnected", "edge", "http2_unreachable", "cloudflare_http2_unreachable"},
			{"connected", "connected", "", "cloudflare_public_unreachable"},
			{"disconnected", "starting", "unknown", "cloudflare_unknown"},
		} {
			t.Run(kind+"/"+tc.reason, func(t *testing.T) {
				dir := t.TempDir()
				r := api.ConnectReadiness{State: tc.state, Stage: tc.stage, Diagnostic: tc.diagnostic, CheckedAt: time.Now()}
				if tc.state == "connected" {
					r.ReadyConnections = 4
				}
				save := connecthost.SaveReadiness
				if kind == "cloudflare" {
					save = connecthost.SaveCloudflareReadiness
				}
				if err := save(dir, r); err != nil {
					t.Fatal(err)
				}
				w := httptest.NewRecorder()
				writeTunnelNotReady(w, dir, kind, fmt.Errorf("fixture-private-detail"))
				var e api.Error
				if json.Unmarshal(w.Body.Bytes(), &e) != nil || w.Code != 503 || e.Code != "tunnel_not_ready" || e.Reason != tc.reason || !e.Retryable {
					t.Fatal(w.Code, w.Body.String())
				}
				if strings.Contains(w.Body.String(), "fixture-private") {
					t.Fatal("raw diagnostic escaped")
				}
				if tc.reason == "cloudflare_dns_error" && (!strings.Contains(e.Message, "before") || !strings.Contains(e.Suggestion, "direct DNS")) {
					t.Fatal(e)
				}
				if tc.reason == "cloudflare_edge_unreachable" && (!strings.Contains(e.Suggestion, "TCP") || !strings.Contains(e.Suggestion, "UDP")) {
					t.Fatal(e)
				}
			})
		}
	}
}

func TestPublicAccessRefinesOnlyCLINotReadyWithHealthyLocalHub(t *testing.T) {
	for _, tc := range []struct {
		code    string
		healthy bool
		want    int
	}{
		{"hub_not_ready", true, 503}, {"hub_not_ready", false, 502}, {"service_failed", true, 502},
	} {
		t.Run(fmt.Sprint(tc.code, tc.healthy), func(t *testing.T) {
			local := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) { writeJSON(w, 200, map[string]bool{"ok": tc.healthy}) }))
			defer local.Close()
			home := t.TempDir()
			dir := filepath.Join(home, ".myco", "hub")
			if err := os.MkdirAll(dir, 0700); err != nil {
				t.Fatal(err)
			}
			if err := os.WriteFile(filepath.Join(dir, "hub.env"), []byte("MYCO_HUB="+local.URL+"\n"), 0600); err != nil {
				t.Fatal(err)
			}
			if err := connecthost.SaveCloudflareReadiness(dir, api.ConnectReadiness{State: "disconnected", Stage: "dns", Diagnostic: "dns_error", CheckedAt: time.Now()}); err != nil {
				t.Fatal(err)
			}
			l := &Local{Home: home, LookPath: func(string) (string, error) { return "/fixture/myco", nil }, Run: func(context.Context, []string, string, ...string) ([]byte, error) {
				out, _ := json.Marshal(map[string]string{"error": tc.code, "message": "fixture CLI failed"})
				return out, errors.New("fixture failure")
			}}
			b := &Backend{Local: l, Store: NewStore(filepath.Join(home, "hubs.json")), Secrets: &backupSecrets{token: "fixture-console"}}
			w := httptest.NewRecorder()
			r := httptest.NewRequest("POST", "/app/local/hub", strings.NewReader(`{"tunnel":"cloudflare"}`))
			b.Handler().ServeHTTP(w, r)
			var e api.Error
			if json.Unmarshal(w.Body.Bytes(), &e) != nil || w.Code != tc.want {
				t.Fatal(w.Code, w.Body.String())
			}
			if tc.want == 503 && e.Reason != "cloudflare_dns_error" {
				t.Fatal(e)
			}
			if tc.want == 502 && (e.Code != tc.code || e.Reason != "") {
				t.Fatal("masked a non-tunnel failure", e)
			}
		})
	}
}
