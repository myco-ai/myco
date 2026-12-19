package tunnel

import (
	"reflect"
	"strings"
	"testing"
	"time"
)

func TestCloudflareProtocolAdoptsOnlyDegradedQUICPrecheck(t *testing.T) {
	for _, tc := range []struct {
		name  string
		lines []string
		want  bool
	}{
		{"tcp-only", []string{"UDP Connectivity Port 7844 FAIL QUIC connection failed", "TCP Connectivity Port 7844 PASS HTTP/2 connection successful"}, true},
		{"summary", []string{"SUMMARY: Environment ready with degraded transport. cloudflared will proceed using 'http2'."}, true},
		{"structured", []string{`{"suggested_protocol":"http2"}`}, true},
		{"both-failed", []string{"QUIC connection failed", "HTTP/2 connection failed"}, false},
		{"udp-works", []string{"QUIC connection failed", "HTTP/2 connection successful", "QUIC connection successful"}, false},
		{"zero-is-not-evidence", []string{"readyConnections=0"}, false},
		{"dns", []string{"HTTP/2 connection successful", "QUIC connection failed", "DNS prerequisite failed"}, false},
	} {
		t.Run(tc.name, func(t *testing.T) {
			d := &cloudflareRecovery{}
			for _, line := range tc.lines {
				d.observe(line)
			}
			if got := d.needsHTTP2(time.Now()); got != tc.want {
				t.Fatal(got, tc.want)
			}
			if tc.want {
				if !d.useHTTP2() || d.useHTTP2() {
					t.Fatal("selection was not one-way")
				}
				protocol, fallback, diagnostic := d.protocolStatus()
				if protocol != "http2" || fallback != "quic_unavailable" || diagnostic != "" {
					t.Fatal(protocol, fallback, diagnostic)
				}
				d.snapshot(true)
				if d.needsHTTP2(time.Now()) {
					t.Fatal("healthy tunnel requested restart")
				}
			}
		})
	}
}

func TestCloudflareProtocolQUICOutageHasBoundedGraceAndHealthyReset(t *testing.T) {
	d := &cloudflareRecovery{}
	now := time.Now()
	d.observeProtocolLocked("initial protocol quic", now)
	d.observeProtocolLocked("failed to dial to edge with quic: timeout: no recent network activity", now.Add(10*time.Second))
	if d.needsHTTP2(now.Add(24*time.Second)) || !d.needsHTTP2(now.Add(25*time.Second)) {
		t.Fatal("grace is not measured from the unconnected QUIC start")
	}
	d.snapshot(true)
	if d.needsHTTP2(now.Add(time.Minute)) {
		t.Fatal("retained stale outage after connection")
	}
}

func TestCloudflareProtocolArgumentsPreserveDNSAndPrivateOptions(t *testing.T) {
	for _, flag := range [][]string{nil, {"--protocol", "quic"}, {"--protocol=auto"}, {"--protocol", "http2"}} {
		d := &cloudflareRecovery{edges: []string{"198.41.192.1:7844", "198.41.200.1:7844"}, expires: time.Now().Add(time.Minute)}
		d.useHTTP2()
		args := append([]string{"tunnel"}, flag...)
		args = append(args, "--metrics", "127.0.0.1:9090", "run", "--token-file", "fixture-private-file")
		got := d.arguments(args)
		want := []string{"tunnel", "--edge", "198.41.192.1:7844", "--edge", "198.41.200.1:7844", "--protocol", "http2", "--metrics", "127.0.0.1:9090", "run", "--token-file", "fixture-private-file"}
		if !reflect.DeepEqual(got, want) {
			t.Fatal("lost options or duplicated protocol", got)
		}
	}
}

func TestCloudflareProtocolReportsHTTP2FailureSeparately(t *testing.T) {
	d := &cloudflareRecovery{}
	d.useHTTP2()
	d.arguments([]string{"tunnel"})
	d.observe("Initial protocol http2")
	d.observe("UDP Connectivity Port 7844 FAIL QUIC connection failed")
	if stage, _ := d.snapshot(false); stage != "switching_protocol" {
		t.Fatal("UDP precheck masked the selected TCP attempt", stage)
	}
	d.observe("Unable to establish connection with Cloudflare edge error=failed to dial tcp 198.41.192.1:7844: i/o timeout")
	p, f, diag := d.protocolStatus()
	if p != "http2" || f != "quic_unavailable" || diag != "http2_unreachable" {
		t.Fatal(p, f, diag)
	}
	d.snapshot(true)
	if _, _, diag = d.protocolStatus(); diag != "" {
		t.Fatal("connected tunnel still reported an error", diag)
	}
	d.snapshot(false)
	if _, _, diag = d.protocolStatus(); diag != "" {
		t.Fatal("retained an old HTTP/2 error after a healthy connection", diag)
	}
	d.observe("DNS prerequisite failed")
	if _, _, diag = d.protocolStatus(); diag != "" {
		t.Fatal("HTTP/2 error masked a DNS failure", diag)
	}
	if strings.Contains(strings.Join(d.arguments([]string{"tunnel"}), " "), "443") {
		t.Fatal("changed the tunnel port")
	}
}

func TestCloudflareProtocolIgnoresRetiringQUICFailureAfterSelection(t *testing.T) {
	d := &cloudflareRecovery{}
	d.observe("Initial protocol quic")
	d.useHTTP2()
	d.observe("Unable to establish connection with Cloudflare edge error=failed to dial to edge with quic: context canceled")
	if _, _, diagnostic := d.protocolStatus(); diagnostic != "" {
		t.Fatal("old QUIC exit became an HTTP/2 failure", diagnostic)
	}
	if stage, _ := d.snapshot(false); stage != "switching_protocol" {
		t.Fatal("retiring process replaced the recovery stage", stage)
	}
	d.arguments([]string{"tunnel"})
	d.observe("Initial protocol http2")
	d.observe("Unable to establish connection with Cloudflare edge error=dial tcp 198.41.192.1:7844: i/o timeout")
	if _, _, diagnostic := d.protocolStatus(); diagnostic != "http2_unreachable" {
		t.Fatal("lost the new HTTP/2 failure", diagnostic)
	}
}
