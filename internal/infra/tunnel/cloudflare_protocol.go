package tunnel

import (
	"strings"
	"time"
)

const cloudflareQUICGrace = 25 * time.Second

// All fields share cloudflareRecovery.mu. Decisions come from this child's
// bounded, redacted output; zero ready connections alone never selects HTTP/2.
type cloudflareProtocol struct {
	selected                               string
	fallback                               string
	tcpOK, udpFailed, udpOK                bool
	suggestedHTTP2                         bool
	quicSince                              time.Time
	quicStarted                            time.Time
	forcedHTTP2, runningHTTP2, http2Failed bool
}

func (d *cloudflareRecovery) observeProtocolLocked(text string, now time.Time) {
	p := &d.protocol
	if strings.Contains(text, "initial protocol http2") {
		p.selected = "http2"
	}
	if strings.Contains(text, "initial protocol quic") {
		p.selected = "quic"
		if p.quicStarted.IsZero() {
			p.quicStarted = now
		}
	}
	if strings.Contains(text, "http/2 connection successful") {
		p.tcpOK = true
	}
	if strings.Contains(text, "quic connection successful") {
		p.udpOK = true
	}
	if strings.Contains(text, "quic connection failed") {
		p.udpFailed = true
	}
	if strings.Contains(text, "suggested_protocol=http2") || strings.Contains(text, `"suggested_protocol":"http2"`) || strings.Contains(text, "will proceed using 'http2'") {
		p.suggestedHTTP2 = true
	}
	if strings.Contains(text, "failed to dial to edge with quic") && (strings.Contains(text, "timeout") || strings.Contains(text, "no recent network activity")) {
		if p.quicSince.IsZero() {
			p.quicSince = p.quicStarted
			if p.quicSince.IsZero() {
				p.quicSince = now
			}
		}
	}
	if p.runningHTTP2 && strings.Contains(text, "http/2 connection failed") {
		p.http2Failed = true
	}
	if p.runningHTTP2 && !strings.Contains(text, "quic") && !strings.Contains(text, "precheck") && (strings.Contains(text, "failed to dial to edge") && !strings.Contains(text, "quic") || strings.Contains(text, "unable to establish connection with cloudflare edge") || strings.Contains(text, "7844") && strings.Contains(text, "dial tcp") && (strings.Contains(text, "timeout") || strings.Contains(text, "refused"))) {
		p.http2Failed = true
	}
}

func (d *cloudflareRecovery) needsHTTP2(now time.Time) bool {
	d.mu.Lock()
	defer d.mu.Unlock()
	p := &d.protocol
	return d.stage != "dns" && !p.forcedHTTP2 && ((p.suggestedHTTP2 || p.tcpOK && p.udpFailed && !p.udpOK) || !p.quicSince.IsZero() && now.Sub(p.quicSince) >= cloudflareQUICGrace)
}

func (d *cloudflareRecovery) useHTTP2() bool {
	d.mu.Lock()
	defer d.mu.Unlock()
	if d.stage == "connected" || d.stage == "dns" || d.protocol.forcedHTTP2 {
		return false
	}
	d.protocol.forcedHTTP2 = true
	d.protocol.selected = "http2"
	d.protocol.fallback = "quic_unavailable"
	d.protocol.http2Failed = false
	d.stage = "switching_protocol"
	return true
}

func (d *cloudflareRecovery) protocolArgumentsLocked(args []string) []string {
	p := &d.protocol
	if p.selected == "" {
		p.selected = "auto"
	}
	// A fresh child must establish its own precheck evidence. Retain the QUIC
	// outage timer across unsuccessful restarts; a healthy observation clears it.
	p.tcpOK, p.udpFailed, p.udpOK, p.suggestedHTTP2 = false, false, false, false
	p.http2Failed = false
	if !p.forcedHTTP2 {
		p.runningHTTP2 = false
		p.selected = "auto"
		return args
	}
	p.selected = "http2"
	p.runningHTTP2 = true
	d.stage = "switching_protocol"
	out := []string{args[0], "--protocol", "http2"}
	for i := 1; i < len(args); i++ {
		if args[i] == "--protocol" {
			if i+1 < len(args) {
				i++
			}
			continue
		}
		if strings.HasPrefix(args[i], "--protocol=") {
			continue
		}
		out = append(out, args[i])
	}
	return out
}

func (d *cloudflareRecovery) protocolStatus() (selected, fallback, diagnostic string) {
	if d == nil {
		return "", "", ""
	}
	d.mu.Lock()
	defer d.mu.Unlock()
	p := &d.protocol
	selected = p.selected
	if selected == "" {
		selected = "auto"
	}
	if d.stage != "connected" && d.stage != "dns" && p.forcedHTTP2 && p.http2Failed {
		diagnostic = "http2_unreachable"
	}
	return selected, p.fallback, diagnostic
}
