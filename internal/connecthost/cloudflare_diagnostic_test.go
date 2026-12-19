package connecthost

import (
	"context"
	"fmt"
	"net"
	"testing"
)

func TestCloudflareFakeIPUsesExactBenchmarkRangeAndKnownNames(t *testing.T) {
	for _, tc := range []struct {
		ip   string
		want bool
	}{{"198.18.0.0", true}, {"198.19.255.255", true}, {"198.17.255.255", false}, {"198.20.0.0", false}, {"198.41.192.1", false}, {"2606:4700:a0::1", false}} {
		t.Run(tc.ip, func(t *testing.T) {
			got := CloudflareFakeIP(context.Background(), func(ctx context.Context, host string) ([]net.IPAddr, error) {
				if host != "region1.v2.argotunnel.com" && host != "region2.v2.argotunnel.com" {
					t.Fatal("unexpected diagnostic host", host)
				}
				return []net.IPAddr{{IP: net.ParseIP(tc.ip)}}, nil
			})
			if got != tc.want {
				t.Fatal(got, tc.want)
			}
		})
	}
	if CloudflareFakeIP(context.Background(), func(context.Context, string) ([]net.IPAddr, error) { return nil, fmt.Errorf("DNS unavailable") }) {
		t.Fatal("DNS failure claimed fake IP")
	}
}
