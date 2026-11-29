package httpapi

import (
	"net/http/httptest"
	"net/netip"
	"testing"
)

func TestConnectIPOnlyTrustsExplicitProxy(t *testing.T) {
	s := &Server{}
	r := httptest.NewRequest("POST", "http://example.com/v1/connect/hosts", nil)
	r.RemoteAddr = "192.0.2.1:1234"
	r.Header.Set("X-Real-IP", "198.51.100.2")
	r.Header.Set("X-Forwarded-For", "203.0.113.2")
	if got := s.connectIP(r); got != "192.0.2.1" {
		t.Fatal(got)
	}
	s.connectProxies = []netip.Prefix{netip.MustParsePrefix("192.0.2.0/24")}
	if got := s.connectIP(r); got != "198.51.100.2" {
		t.Fatal(got)
	}
	r.Header.Set("X-Real-IP", "198.51.100.2,203.0.113.2")
	if got := s.connectIP(r); got != "192.0.2.1" {
		t.Fatal(got)
	}
}
