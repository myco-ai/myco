package connecthost

import (
	"context"
	"net"
	"net/netip"
	"time"
)

// CloudflareRoutingHint applies to QUIC (UDP) and HTTP/2 (TCP). HTTP/2 also
// uses 7844, so forcing it cannot provide a 443 fallback.
const CloudflareRoutingHint = "Route argotunnel.com and cftunnel.com directly or through a proxy node that allows port 7844 over both TCP and UDP. HTTP/2 also uses TCP 7844, not 443."

// CloudflareFakeIP checks only known edge DNS names, never a user-supplied
// hostname. A synthetic answer is evidence of interception, not proof that
// the proxy cannot forward it: only show it as a failure with failed health.
func CloudflareFakeIP(ctx context.Context, lookup func(context.Context, string) ([]net.IPAddr, error)) bool {
	if lookup == nil {
		lookup = net.DefaultResolver.LookupIPAddr
	}
	ctx, cancel := context.WithTimeout(ctx, time.Second)
	defer cancel()
	benchmark := netip.MustParsePrefix("198.18.0.0/15")
	for _, host := range []string{"region1.v2.argotunnel.com", "region2.v2.argotunnel.com"} {
		answers, err := lookup(ctx, host)
		if err != nil {
			continue
		}
		for _, answer := range answers {
			if ip, ok := netip.AddrFromSlice(answer.IP); ok && benchmark.Contains(ip.Unmap()) {
				return true
			}
		}
	}
	return false
}
