package tunnel

import (
	"context"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"reflect"
	"strconv"
	"strings"
	"sync/atomic"
	"testing"
	"time"
)

func TestCloudflareDoHResolvesBothRegionsWithoutCredentials(t *testing.T) {
	var requests atomic.Int32
	s := httptest.NewTLSServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		requests.Add(1)
		if r.Header.Get("Authorization") != "" || r.Header.Get("Proxy-Authorization") != "" {
			t.Error("credential sent to DNS")
		}
		host := r.URL.Query().Get("name")
		kind, _ := strconv.Atoi(r.URL.Query().Get("type"))
		if host != "region1.v2.argotunnel.com" && host != "region2.v2.argotunnel.com" {
			t.Error("unexpected DNS name", host)
		}
		ip := "198.41.192.1"
		if strings.HasPrefix(host, "region2") {
			ip = "198.41.200.1"
		}
		if kind == 28 {
			ip = "2606:4700:a0::1"
			if strings.HasPrefix(host, "region2") {
				ip = "2606:4700:a8::1"
			}
		}
		json.NewEncoder(w).Encode(map[string]any{"Status": 0, "Answer": []any{map[string]any{"name": host + ".", "type": kind, "data": ip}}})
	}))
	defer s.Close()
	edges, err := resolveCloudflareEdges(context.Background(), s.Client(), []string{s.URL})
	if err != nil || len(edges) != 4 || requests.Load() != 4 {
		t.Fatal(edges, err, requests.Load())
	}
	if !reflect.DeepEqual(edges, []string{"198.41.192.1:7844", "198.41.200.1:7844", "[2606:4700:a0::1]:7844", "[2606:4700:a8::1]:7844"}) {
		t.Fatal("DNS response order changed address-family preference", edges)
	}
	for _, edge := range edges {
		if !strings.HasSuffix(edge, ":7844") {
			t.Fatal("changed tunnel port", edge)
		}
	}
}

func TestCloudflareDoHRejectsInvalidAnswersAndRedirects(t *testing.T) {
	for _, tc := range []struct{ name, body string }{
		{"private", `{"Status":0,"Answer":[{"name":"region1.v2.argotunnel.com","type":1,"data":"10.0.0.1"}]}`},
		{"loopback", `{"Status":0,"Answer":[{"name":"region1.v2.argotunnel.com","type":1,"data":"127.0.0.1"}]}`},
		{"fake-ip", `{"Status":0,"Answer":[{"name":"region1.v2.argotunnel.com","type":1,"data":"198.19.255.254"}]}`},
		{"other-name", `{"Status":0,"Answer":[{"name":"other.example","type":1,"data":"198.41.192.1"}]}`},
		{"other-type", `{"Status":0,"Answer":[{"name":"region1.v2.argotunnel.com","type":28,"data":"198.41.192.1"}]}`},
		{"missing-status", `{"Answer":[{"name":"region1.v2.argotunnel.com","type":1,"data":"198.41.192.1"}]}`},
		{"nxdomain", `{"Status":3,"Answer":[{"name":"region1.v2.argotunnel.com","type":1,"data":"198.41.192.1"}]}`},
		{"bad-json", `{"Status":0`},
	} {
		t.Run(tc.name, func(t *testing.T) {
			s := httptest.NewTLSServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) { w.Write([]byte(tc.body)) }))
			defer s.Close()
			if got := queryCloudflareIPs(context.Background(), s.Client(), s.URL, "region1.v2.argotunnel.com", 1); len(got) != 0 {
				t.Fatal(got)
			}
		})
	}
	var followed atomic.Bool
	target := httptest.NewTLSServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) { followed.Store(true) }))
	defer target.Close()
	s := httptest.NewTLSServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) { http.Redirect(w, r, target.URL, 302) }))
	defer s.Close()
	if _, err := resolveCloudflareEdges(context.Background(), s.Client(), []string{s.URL}); err == nil || followed.Load() {
		t.Fatal("accepted DNS redirect", err, followed.Load())
	}
	ctx, cancel := context.WithCancel(context.Background())
	cancel()
	if _, err := resolveCloudflareEdges(ctx, s.Client(), []string{s.URL}); err == nil {
		t.Fatal("ignored cancellation")
	}
}

func TestCloudflareRecoveryRequiresSRVFailureAndKeepsOriginalOptions(t *testing.T) {
	d := &cloudflareRecovery{supportChecked: true, supported: true, resolve: func(context.Context) ([]string, error) {
		return []string{"198.41.192.1:7844", "198.41.200.1:7844"}, nil
	}}
	for _, line := range []string{"readyConnections=0", "lookup cfd-features.argotunnel.com: i/o timeout", "dial tcp 198.41.192.1:7844: i/o timeout"} {
		d.observe(line)
		if d.needsRecovery(false) {
			t.Fatal("non-SRV failure triggered fallback", line)
		}
	}
	d.observe("Could not lookup srv records on _v2-origintunneld._tcp.argotunnel.com: no such host")
	if !d.needsRecovery(false) || d.needsRecovery(true) {
		t.Fatal("lost DNS evidence or recovery grace")
	}
	if !d.recover(context.Background(), "unused") {
		t.Fatal("did not load fallback edges")
	}
	args := []string{"tunnel", "--metrics", "127.0.0.1:9090", "--no-autoupdate", "run", "--token-file", "private-file"}
	got := d.arguments(args)
	withoutEdges := []string{}
	for i := 0; i < len(got); i++ {
		if got[i] == "--edge" {
			i++
			continue
		}
		withoutEdges = append(withoutEdges, got[i])
	}
	if !reflect.DeepEqual(withoutEdges, args) {
		t.Fatal("changed protocol, origin or private token options", got)
	}
	if stage, source := d.snapshot(true); stage != "connected" || source != "active" {
		t.Fatal(stage, source)
	}
	d.expires = time.Now().Add(-time.Second)
	if next := d.arguments(args); !reflect.DeepEqual(next, args) {
		t.Fatal("reused expired static edges")
	}
}

func TestCloudflareDoHRequiresTrustedCertificate(t *testing.T) {
	s := httptest.NewTLSServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		t.Error("untrusted TLS connection reached the DNS handler")
	}))
	defer s.Close()
	if got := queryCloudflareIPs(context.Background(), &http.Client{}, s.URL, "region1.v2.argotunnel.com", 1); len(got) != 0 {
		t.Fatal("accepted an untrusted DNS certificate", got)
	}
}

func TestCloudflareRecoveryDiscardsLookupAfterStageChanges(t *testing.T) {
	var d *cloudflareRecovery
	d = &cloudflareRecovery{supportChecked: true, supported: true, resolve: func(context.Context) ([]string, error) {
		d.observe("dial tcp 198.41.192.1:7844: i/o timeout")
		return []string{"198.41.192.1:7844", "198.41.200.1:7844"}, nil
	}}
	d.observe("DNS prerequisite failed")
	if d.recover(context.Background(), "unused") {
		t.Fatal("applied an obsolete DNS recovery after reaching the edge")
	}
	if stage, fallback := d.snapshot(false); stage != "edge" || fallback != "" {
		t.Fatal(stage, fallback)
	}
}
