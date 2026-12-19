package tunnel

import (
	"context"
	"encoding/json"
	"fmt"
	"io"
	"net"
	"net/http"
	"net/netip"
	"net/url"
	"os/exec"
	"strings"
	"sync"
	"time"
)

// This recovery changes only a cloudflared command, never the machine's DNS.
// Only explicit SRV discovery failures can enable it; zero connections alone
// are not evidence of a DNS problem.
type cloudflareRecovery struct {
	mu                        sync.Mutex
	protocol                  cloudflareProtocol
	dnsAt                     time.Time
	stage                     string
	fallback                  string
	edges                     []string
	expires                   time.Time
	lastAttempt               time.Time
	supportChecked, supported bool
	resolve                   func(context.Context) ([]string, error) // tests; nil uses the fixed HTTPS resolvers
}

func (d *cloudflareRecovery) observe(line string) {
	text := strings.ToLower(line)
	d.mu.Lock()
	defer d.mu.Unlock()
	d.observeProtocolLocked(text, time.Now())
	if strings.Contains(text, "could not lookup srv records") || strings.Contains(text, "dns prerequisite failed") || strings.Contains(text, "edge discovery:") && strings.Contains(text, "dns query failed") {
		if d.dnsAt.IsZero() {
			d.dnsAt = time.Now()
		}
		d.stage = "dns"
		d.protocol.quicSince = time.Time{}
		d.protocol.quicStarted = time.Time{}
	} else if (strings.Contains(text, "7844") && (strings.Contains(text, "timeout") || strings.Contains(text, "fail") || strings.Contains(text, "refused")) || strings.Contains(text, "failed to dial to edge") || strings.Contains(text, "unable to establish connection with cloudflare edge")) && !strings.Contains(text, "skip") && !strings.Contains(text, "quic connection failed") && (!d.protocol.forcedHTTP2 || d.protocol.runningHTTP2) {
		d.stage = "edge"
		d.dnsAt = time.Time{}
	}
}

func (d *cloudflareRecovery) snapshot(connected bool) (stage, fallback string) {
	if d == nil {
		return "", ""
	}
	d.mu.Lock()
	defer d.mu.Unlock()
	if connected {
		d.dnsAt = time.Time{}
		d.stage = "connected"
		d.protocol.quicSince = time.Time{}
		d.protocol.quicStarted = time.Time{}
		d.protocol.http2Failed = false
		d.protocol.tcpOK, d.protocol.udpFailed, d.protocol.udpOK, d.protocol.suggestedHTTP2 = false, false, false, false
	}
	if !connected && d.stage == "connected" {
		d.stage = "starting"
	}
	return d.stage, d.fallback
}

func (d *cloudflareRecovery) needsRecovery(wait bool) bool {
	d.mu.Lock()
	defer d.mu.Unlock()
	return d.stage == "dns" && !d.dnsAt.IsZero() && (!wait || time.Since(d.dnsAt) >= 20*time.Second) && time.Since(d.lastAttempt) >= 30*time.Second && len(d.edges) == 0
}

func (d *cloudflareRecovery) arguments(args []string) []string {
	d.mu.Lock()
	defer d.mu.Unlock()
	args = d.protocolArgumentsLocked(args)
	if len(d.edges) > 0 && time.Now().After(d.expires) {
		d.edges = nil
		d.dnsAt = time.Time{}
		d.lastAttempt = time.Time{}
		d.fallback = ""
	}
	if len(d.edges) == 0 {
		if d.stage == "connected" {
			d.stage = "starting"
		}
		return args
	}
	d.fallback = "active"
	if !d.protocol.forcedHTTP2 {
		d.stage = "starting"
	}
	out := []string{args[0]}
	for _, edge := range d.edges {
		out = append(out, "--edge", edge)
	}
	return append(out, args[1:]...)
}

func (d *cloudflareRecovery) recover(ctx context.Context, bin string) bool {
	d.mu.Lock()
	if d.stage != "dns" || len(d.edges) > 0 || d.dnsAt.IsZero() || time.Since(d.lastAttempt) < 30*time.Second {
		d.mu.Unlock()
		return false
	}
	d.lastAttempt = time.Now()
	d.fallback = "resolving"
	checked, supported := d.supportChecked, d.supported
	d.mu.Unlock()
	if !checked {
		probe, cancel := context.WithTimeout(ctx, 5*time.Second)
		cmd := exec.CommandContext(probe, bin, "tunnel", "--edge", "127.0.0.1:7844", "--help")
		cmd.Env = connectEnv()
		cmd.WaitDelay = time.Second
		err := cmd.Run()
		cancel()
		supported = err == nil
		d.mu.Lock()
		d.supportChecked = true
		d.supported = supported
		d.mu.Unlock()
	}
	if !supported {
		d.mu.Lock()
		d.fallback = "unsupported"
		d.mu.Unlock()
		return false
	}
	lookup, cancel := context.WithTimeout(ctx, 8*time.Second)
	resolve := d.resolve
	if resolve == nil {
		resolve = func(c context.Context) ([]string, error) { return resolveCloudflareEdges(c, nil, nil) }
	}
	edges, err := resolve(lookup)
	cancel()
	d.mu.Lock()
	defer d.mu.Unlock()
	if d.stage != "dns" || ctx.Err() != nil {
		d.fallback = ""
		return false
	}
	if err != nil {
		d.fallback = "unavailable"
		return false
	}
	d.edges = edges
	d.expires = time.Now().Add(5 * time.Minute)
	d.fallback = "ready"
	d.stage = "starting"
	d.dnsAt = time.Time{}
	return true
}

// The only queries are A/AAAA of Cloudflare's two documented edge regions.
// Literal HTTPS resolver IPs avoid another dependency on the broken local DNS.
// Default certificate validation, proxy configuration and tunnel TLS settings
// are preserved. No account/host credential is sent in these DNS requests.
func resolveCloudflareEdges(ctx context.Context, supplied *http.Client, endpoints []string) ([]string, error) {
	if endpoints == nil {
		endpoints = []string{"https://1.1.1.1/dns-query", "https://1.0.0.1/dns-query"}
	}
	hc := http.Client{}
	if supplied != nil {
		hc = *supplied
	}
	hc.CheckRedirect = func(*http.Request, []*http.Request) error { return http.ErrUseLastResponse }
	type result struct {
		region int
		kind   int
		ips    []string
	}
	ch := make(chan result, 4)
	for region, host := range []string{"region1.v2.argotunnel.com", "region2.v2.argotunnel.com"} {
		for _, kind := range []int{1, 28} {
			go func(region int, host string, kind int) {
				var ips []string
				for _, endpoint := range endpoints {
					ips = queryCloudflareIPs(ctx, &hc, endpoint, host, kind)
					if len(ips) > 0 || ctx.Err() != nil {
						break
					}
				}
				ch <- result{region, kind, ips}
			}(region, host, kind)
		}
	}
	answers := [2][2][]string{}
	for range 4 {
		r := <-ch
		family := 0
		if r.kind == 28 {
			family = 1
		}
		answers[r.region][family] = r.ips
	}
	// Fast AAAA replies must not crowd out IPv4 on an IPv4-only network.
	// Keep both families in a deterministic order, with IPv4 first.
	regions := [2][]string{}
	for region := range 2 {
		for i := 0; i < 4; i++ {
			for family := range 2 {
				if i < len(answers[region][family]) {
					regions[region] = append(regions[region], answers[region][family][i])
				}
			}
		}
	}
	if len(regions[0]) == 0 || len(regions[1]) == 0 {
		return nil, fmt.Errorf("both Cloudflare edge regions could not be resolved")
	}
	// Alternating regions preserves diversity in cloudflared's static-edge
	// allocator. Keep a bounded fresh set instead of pinning addresses on disk.
	out := []string{}
	seen := map[string]bool{}
	for i := 0; i < 4; i++ {
		for region := range 2 {
			if i < len(regions[region]) {
				ip := regions[region][i]
				if !seen[ip] {
					out = append(out, net.JoinHostPort(ip, "7844"))
					seen[ip] = true
				}
			}
		}
	}
	if len(out) < 2 {
		return nil, fmt.Errorf("insufficient distinct Cloudflare edges")
	}
	return out, nil
}

func queryCloudflareIPs(ctx context.Context, hc *http.Client, endpoint, host string, kind int) []string {
	u, err := url.Parse(endpoint)
	if err != nil {
		return nil
	}
	q := u.Query()
	q.Set("name", host)
	q.Set("type", fmt.Sprint(kind))
	u.RawQuery = q.Encode()
	bounded, cancel := context.WithTimeout(ctx, 3*time.Second)
	defer cancel()
	req, err := http.NewRequestWithContext(bounded, "GET", u.String(), nil)
	if err != nil {
		return nil
	}
	req.Header.Set("Accept", "application/dns-json")
	resp, err := hc.Do(req)
	if err != nil {
		return nil
	}
	defer resp.Body.Close()
	var answer struct {
		Status *int
		Answer []struct {
			Name string
			Type int
			Data string
		}
	}
	if resp.StatusCode != 200 || json.NewDecoder(io.LimitReader(resp.Body, 64<<10)).Decode(&answer) != nil || answer.Status == nil || *answer.Status != 0 {
		return nil
	}
	out := []string{}
	for _, a := range answer.Answer {
		if a.Type != kind || strings.TrimSuffix(strings.ToLower(a.Name), ".") != host {
			continue
		}
		ip, err := netip.ParseAddr(a.Data)
		if err != nil {
			continue
		}
		ip = ip.Unmap()
		if kind == 1 && !ip.Is4() || kind == 28 && !ip.Is6() {
			continue
		}
		if !ip.IsGlobalUnicast() || ip.IsPrivate() || netip.MustParsePrefix("198.18.0.0/15").Contains(ip) {
			continue
		}
		out = append(out, ip.String())
		if len(out) >= 4 {
			break
		}
	}
	return out
}
