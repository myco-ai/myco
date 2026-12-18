package connecthost

import (
	"context"
	"fmt"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
	"time"
)

func TestReadinessTracksOutageRecoveryAndStaleObservations(t *testing.T) {
	now := time.Now()
	tracker := &ReadinessTracker{}
	if r := tracker.Observe(now, 0); r.State != "connecting" {
		t.Fatal(r)
	}
	if r := tracker.Observe(now.Add(19*time.Second), 0); r.State != "connecting" {
		t.Fatal(r)
	}
	if r := tracker.Observe(now.Add(20*time.Second), 0); r.State != "disconnected" {
		t.Fatal(r)
	}
	r := tracker.Observe(now.Add(21*time.Second), 4)
	if r.State != "connected" || !tracker.LostAt.IsZero() {
		t.Fatal(r)
	}
	dir := t.TempDir()
	if err := SaveReadiness(dir, r); err != nil {
		t.Fatal(err)
	}
	if got := ReadReadiness(dir, r.CheckedAt); got.State != "connected" {
		t.Fatal(got)
	}
	if got := ReadReadiness(dir, r.CheckedAt.Add(11*time.Second)); got.State != "unknown" || got.ReadyConnections != 0 {
		t.Fatal(got)
	}
	if got := tracker.Observe(now.Add(22*time.Second), 0); got.State != "connecting" {
		t.Fatal(got)
	}
	if got := ReadReadiness(t.TempDir(), now); got.State != "unknown" {
		t.Fatal(got)
	}
}
func TestProbeReadyRequiresBothHTTP200AndPositiveConnections(t *testing.T) {
	for _, tc := range []struct{ code, count, want int }{{503, 0, 0}, {200, 0, 0}, {503, 4, 0}, {200, 4, 4}} {
		t.Run(fmt.Sprint(tc), func(t *testing.T) {
			s := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
				if r.URL.Path != "/ready" {
					t.Error(r.URL.Path)
				}
				w.WriteHeader(tc.code)
				fmt.Fprintf(w, `{"readyConnections":%d}`, tc.count)
			}))
			defer s.Close()
			if got := ProbeReady(context.Background(), strings.TrimPrefix(s.URL, "http://")); got != tc.want {
				t.Fatal(got)
			}
		})
	}
	if ProbeReady(context.Background(), "example.com:80") != 0 {
		t.Fatal("accepted remote metrics")
	}
	target := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) { t.Error("followed metrics redirect") }))
	defer target.Close()
	redirect := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) { http.Redirect(w, r, target.URL, 302) }))
	defer redirect.Close()
	if ProbeReady(context.Background(), strings.TrimPrefix(redirect.URL, "http://")) != 0 {
		t.Fatal("accepted redirect")
	}
}
