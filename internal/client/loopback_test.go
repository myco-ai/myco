package client

import (
	"encoding/json"
	"fmt"
	"io"
	"net/http"
	"net/http/httptest"
	"net/url"
	"strings"
	"sync/atomic"
	"testing"

	"github.com/myco-ai/myco/internal/api"
	"github.com/myco-ai/myco/internal/requestid"
)

type rtFunc func(*http.Request) (*http.Response, error)

func (f rtFunc) RoundTrip(r *http.Request) (*http.Response, error) { return f(r) }

// A hub on this computer, joined at a LAN address it no longer has: once
// the address fails and the hub on 127.0.0.1 knows the token, requests go
// there (bodies sent again), and stay there.
func TestLANHubFallsBackToThisComputer(t *testing.T) {
	var got atomic.Value
	hub := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.Header.Get("Authorization") != "Bearer good" {
			w.WriteHeader(http.StatusUnauthorized)
			return
		}
		b, _ := io.ReadAll(r.Body)
		got.Store(r.Method + " " + r.URL.Path + " " + string(b))
		io.WriteString(w, `{"name":"mac-machine"}`)
	}))
	defer hub.Close()
	port := hub.URL[strings.LastIndex(hub.URL, ":")+1:]
	u, _ := url.Parse("http://192.168.50.25:" + port + "/w/team")

	var direct atomic.Int32
	base := rtFunc(func(r *http.Request) (*http.Response, error) {
		direct.Add(1)
		if r.URL.Host != u.Host {
			t.Errorf("direct request to %s", r.URL.Host)
		}
		if r.Body != nil {
			io.ReadAll(r.Body) // a proxy reads it, then says 503
		}
		return &http.Response{StatusCode: http.StatusServiceUnavailable, Body: io.NopCloser(strings.NewReader("proxy")), Request: r}, nil
	})
	c := &Client{base: u, token: "good", http: &http.Client{Transport: forLANHub(u, base)}}
	if err := c.do(t.Context(), http.MethodPost, "/v1/runtime", nil, map[string]string{"cli": "codex"}, nil); err != nil {
		t.Fatal(err)
	}
	if g := got.Load(); g != `POST /w/team/v1/runtime {"cli":"codex"}`+"\n" && g != `POST /w/team/v1/runtime {"cli":"codex"}` {
		t.Fatalf("hub got %q", g)
	}
	if _, err := c.Me(t.Context()); err != nil {
		t.Fatal(err)
	}
	if n := direct.Load(); n != 1 {
		t.Fatalf("%d requests went to the old address, want 1", n)
	}

	// Another hub's token: the failure stands, nothing is redirected.
	other := &Client{base: u, token: "other", http: &http.Client{Transport: forLANHub(u, base)}}
	if _, err := other.Me(t.Context()); err == nil {
		t.Fatal("a token this computer's hub does not know reached it")
	}
}

func TestNativeAskDoesNotReplayFromLANAfterUnknownResult(t *testing.T) {
	for _, status := range []int{502, 503, 504, 0} {
		for _, native := range []bool{true, false} {
			t.Run(fmt.Sprintf("status_%d_native_%t", status, native), func(t *testing.T) {
				var direct, local, probes atomic.Int32
				hub := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
					if r.Header.Get("Authorization") != "Bearer fixture" {
						t.Error("authorization was lost")
						w.WriteHeader(http.StatusUnauthorized)
						return
					}
					if r.Method == http.MethodGet {
						probes.Add(1)
						io.WriteString(w, `{"name":"worker"}`)
						return
					}
					if r.Header.Get(requestid.Header) == "" {
						t.Error("request ID was lost")
					}
					local.Add(1)
					json.NewEncoder(w).Encode(api.MessageResult{Message: api.Message{ID: "local", Ask: native}, AskRunning: native})
				}))
				defer hub.Close()
				port := hub.URL[strings.LastIndex(hub.URL, ":")+1:]
				c, err := New("http://192.168.50.25:"+port+"/w/team", "fixture")
				if err != nil {
					t.Fatal(err)
				}
				lan := c.http.Transport.(withRequestID).base.(*lanHub)
				lan.base = rtFunc(func(r *http.Request) (*http.Response, error) {
					if r.Header.Get("Authorization") != "Bearer fixture" || r.Header.Get(requestid.Header) == "" || r.Context().Value(boundParentKey{}) == nil {
						t.Error("normal request guards were lost")
					}
					var in api.ReplyRequest
					if err := json.NewDecoder(r.Body).Decode(&in); err != nil {
						t.Error(err)
					}
					r.Body.Close()
					if in.AskRunning != native {
						t.Error("wrong mutation payload")
					}
					// The first destination applied the mutation; only the
					// response is unavailable. A second send duplicates it.
					direct.Add(1)
					if status == 0 {
						return nil, io.ErrUnexpectedEOF
					}
					return &http.Response{StatusCode: status, Body: io.NopCloser(strings.NewReader("applied; response unavailable")), Request: r}, nil
				})
				if native {
					_, err = c.AskRunning(t.Context(), "task", "Choose")
					if err == nil || direct.Load() != 1 || local.Load() != 0 || probes.Load() != 0 {
						t.Fatalf("native question replayed: err=%v direct=%d local=%d probes=%d", err, direct.Load(), local.Load(), probes.Load())
					}
				} else {
					_, err = c.Progress(t.Context(), "task", "ordinary progress", false)
					if err != nil || direct.Load() != 1 || local.Load() != 1 || probes.Load() != 1 {
						t.Fatalf("ordinary fallback changed: err=%v direct=%d local=%d probes=%d", err, direct.Load(), local.Load(), probes.Load())
					}
				}
			})
		}
	}
}

func TestNativeAskDoesNotReplayFromCachedLoopbackAfterLostResponse(t *testing.T) {
	for _, native := range []bool{true, false} {
		t.Run(fmt.Sprintf("native_%t", native), func(t *testing.T) {
			var direct, local atomic.Int32
			hub := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
				if r.Method != http.MethodPost || r.Header.Get("Authorization") != "Bearer fixture" || r.Header.Get(requestid.Header) == "" {
					t.Error("normal request guards were lost")
				}
				io.Copy(io.Discard, r.Body)
				local.Add(1)
				// Apply, then lose the response on the already-selected route.
				conn, _, err := w.(http.Hijacker).Hijack()
				if err != nil {
					t.Error(err)
					return
				}
				conn.Close()
			}))
			defer hub.Close()
			port := hub.URL[strings.LastIndex(hub.URL, ":")+1:]
			c, err := New("http://192.168.50.25:"+port, "fixture")
			if err != nil {
				t.Fatal(err)
			}
			lan := c.http.Transport.(withRequestID).base.(*lanHub)
			lan.via = true
			lan.base = rtFunc(func(r *http.Request) (*http.Response, error) {
				direct.Add(1)
				if r.Body != nil {
					io.Copy(io.Discard, r.Body)
					r.Body.Close()
				}
				return &http.Response{StatusCode: 200, Body: io.NopCloser(strings.NewReader(`{"message":{"id":"direct","ask":true},"ask_running":true}`)), Request: r}, nil
			})
			if native {
				_, err = c.AskRunning(t.Context(), "task", "Choose")
				if err == nil || local.Load() != 1 || direct.Load() != 0 {
					t.Fatalf("native question replayed: err=%v local=%d direct=%d", err, local.Load(), direct.Load())
				}
			} else {
				_, err = c.Progress(t.Context(), "task", "ordinary progress", false)
				if err != nil || local.Load() != 1 || direct.Load() != 1 {
					t.Fatalf("ordinary fallback changed: err=%v local=%d direct=%d", err, local.Load(), direct.Load())
				}
			}
		})
	}
}

func TestNativeAskUsesAlreadySelectedLoopback(t *testing.T) {
	var applied atomic.Int32
	hub := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		var in api.ReplyRequest
		if r.Method != http.MethodPost || json.NewDecoder(r.Body).Decode(&in) != nil || !in.Ask || !in.AskRunning {
			t.Error("wrong native question request")
		}
		if r.Header.Get("Authorization") != "Bearer fixture" || r.Header.Get(requestid.Header) == "" {
			t.Error("normal request guards were lost")
		}
		applied.Add(1)
		json.NewEncoder(w).Encode(api.MessageResult{Message: api.Message{ID: "question", Ask: true}, AskRunning: true})
	}))
	defer hub.Close()
	port := hub.URL[strings.LastIndex(hub.URL, ":")+1:]
	c, err := New("http://192.168.50.25:"+port, "fixture")
	if err != nil {
		t.Fatal(err)
	}
	lan := c.http.Transport.(withRequestID).base.(*lanHub)
	lan.via = true
	lan.base = rtFunc(func(r *http.Request) (*http.Response, error) {
		t.Error("known loopback route was ignored")
		return nil, io.ErrUnexpectedEOF
	})
	q, err := c.AskRunning(t.Context(), "task", "Choose")
	if err != nil || q == nil || q.ID != "question" || applied.Load() != 1 {
		t.Fatalf("known route failed: %+v %v applied=%d", q, err, applied.Load())
	}
}

func TestLANHubOnlyForPrivateAddresses(t *testing.T) {
	for _, raw := range []string{"https://hub.example.com", "http://127.0.0.1:7777", "http://8.8.8.8:7777", "http://192.168.1.2"} {
		u, _ := url.Parse(raw)
		if _, ok := forLANHub(u, hubTransport).(*lanHub); ok {
			t.Errorf("%s: wrapped", raw)
		}
	}
	u, _ := url.Parse("http://10.0.0.5:7777")
	if _, ok := forLANHub(u, hubTransport).(*lanHub); !ok {
		t.Error("10.0.0.5:7777 not wrapped")
	}
}
