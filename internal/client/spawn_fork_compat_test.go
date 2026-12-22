package client

import (
	"encoding/json"
	"io"
	"net/http"
	"net/http/httptest"
	"strings"
	"sync/atomic"
	"testing"
	"time"

	"github.com/myco-ai/myco/internal/api"
)

const forkSourceUnknownField = `invalid JSON body: json: unknown field "fork_source_id"`

func TestForkHistorySpawnOldHubStrictDecoderDowngradesOnce(t *testing.T) {
	calls, dispatches := 0, 0
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		calls++
		var old struct {
			CLI      string `json:"cli"`
			Dir      string `json:"dir"`
			ForkFrom string `json:"fork_from"`
		}
		dec := json.NewDecoder(r.Body)
		dec.DisallowUnknownFields()
		if err := dec.Decode(&old); err != nil {
			if err.Error() != `json: unknown field "fork_source_id"` {
				t.Error(err)
			}
			w.WriteHeader(400)
			json.NewEncoder(w).Encode(map[string]string{"error": "invalid_argument", "message": "invalid JSON body: " + err.Error()})
			return
		}
		dispatches++
		if old.CLI != "claude" || old.ForkFrom != "native-session" || old.Dir != "/work" {
			t.Error(old)
		}
		json.NewEncoder(w).Encode(api.SpawnResult{Agent: "copy", CLI: "claude", SessionID: "copy-marker"})
	}))
	defer srv.Close()
	c, _ := New(srv.URL, "token")
	out, err := c.SpawnOnMachine(t.Context(), "machine", api.SpawnRequest{CLI: "claude", Dir: "/work", ForkFrom: "native-session", ForkSourceID: "source-id"}, time.Second)
	if err != nil || out.Agent != "copy" || calls != 2 || dispatches != 1 {
		t.Fatal(out, err, calls, dispatches)
	}
}

func TestForkHistorySpawnNeverDowngradesOtherErrors(t *testing.T) {
	for _, tt := range []struct {
		name          string
		status        int
		code, message string
	}{
		{"other-400", 400, "invalid_argument", "source is invalid"},
		{"wrong-field", 400, "invalid_argument", `invalid JSON body: json: unknown field "different"`},
		{"substring-is-not-proof", 400, "invalid_argument", forkSourceUnknownField + " after dispatch"},
		{"wrong-code", 400, "permission_denied", forkSourceUnknownField},
		{"conflict", 409, "invalid_argument", forkSourceUnknownField},
		{"internal", 500, "invalid_argument", forkSourceUnknownField},
		{"bad-gateway", 502, "unavailable", forkSourceUnknownField},
	} {
		t.Run(tt.name, func(t *testing.T) {
			calls := 0
			srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
				calls++
				w.WriteHeader(tt.status)
				json.NewEncoder(w).Encode(map[string]string{"error": tt.code, "message": tt.message})
			}))
			defer srv.Close()
			c, _ := New(srv.URL, "token")
			_, err := c.SpawnOnMachine(t.Context(), "machine", api.SpawnRequest{CLI: "claude", ForkFrom: "session", ForkSourceID: "source"}, time.Second)
			if err == nil || calls != 1 {
				t.Fatal(err, calls)
			}
		})
	}
}

func TestForkHistorySpawnUnknownResultNeverReplaysFromLAN(t *testing.T) {
	for _, network := range []bool{false, true} {
		t.Run(map[bool]string{false: "applied-then-503", true: "applied-then-network-loss"}[network], func(t *testing.T) {
			var local atomic.Int32
			fallback := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) { local.Add(1); io.WriteString(w, `{}`) }))
			defer fallback.Close()
			port := fallback.URL[strings.LastIndex(fallback.URL, ":")+1:]
			c, _ := New("http://192.168.50.25:"+port, "token")
			direct := 0
			c.http.Transport.(withRequestID).base.(*lanHub).base = rtFunc(func(r *http.Request) (*http.Response, error) {
				direct++
				io.Copy(io.Discard, r.Body)
				r.Body.Close()
				if network {
					return nil, io.ErrUnexpectedEOF
				}
				return &http.Response{StatusCode: 503, Body: io.NopCloser(strings.NewReader("unknown outcome")), Request: r}, nil
			})
			_, err := c.SpawnOnMachine(t.Context(), "machine", api.SpawnRequest{CLI: "claude", ForkFrom: "session", ForkSourceID: "source"}, time.Second)
			if err == nil || direct != 1 || local.Load() != 0 {
				t.Fatal(err, direct, local.Load())
			}
		})
	}
}

func TestForkHistorySpawnDowngradeHasNoThirdAttempt(t *testing.T) {
	calls := 0
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		calls++
		if calls == 1 {
			w.WriteHeader(400)
			json.NewEncoder(w).Encode(map[string]string{"error": "invalid_argument", "message": forkSourceUnknownField})
			return
		}
		w.WriteHeader(503)
		io.WriteString(w, "applied but response unavailable")
	}))
	defer srv.Close()
	c, _ := New(srv.URL, "token")
	if _, err := c.SpawnOnMachine(t.Context(), "machine", api.SpawnRequest{CLI: "claude", ForkFrom: "session", ForkSourceID: "source"}, time.Second); err == nil || calls != 2 {
		t.Fatal(err, calls)
	}
}

func TestForkHistorySpawnDowngradedLANAttemptStillCannotReplay(t *testing.T) {
	var local atomic.Int32
	fallback := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) { local.Add(1); io.WriteString(w, `{}`) }))
	defer fallback.Close()
	port := fallback.URL[strings.LastIndex(fallback.URL, ":")+1:]
	c, _ := New("http://192.168.50.25:"+port, "token")
	direct := 0
	c.http.Transport.(withRequestID).base.(*lanHub).base = rtFunc(func(r *http.Request) (*http.Response, error) {
		direct++
		var in api.SpawnRequest
		if err := json.NewDecoder(r.Body).Decode(&in); err != nil {
			t.Error(err)
		}
		r.Body.Close()
		if direct == 1 {
			if in.ForkSourceID == "" {
				t.Error("source ID missing on initial attempt")
			}
			b, _ := json.Marshal(map[string]string{"error": "invalid_argument", "message": forkSourceUnknownField})
			return &http.Response{StatusCode: 400, Body: io.NopCloser(strings.NewReader(string(b))), Request: r}, nil
		}
		if in.ForkSourceID != "" {
			t.Error("downgrade did not strip source ID")
		}
		return &http.Response{StatusCode: 503, Body: io.NopCloser(strings.NewReader("applied but response lost")), Request: r}, nil
	})
	if _, err := c.SpawnOnMachine(t.Context(), "machine", api.SpawnRequest{CLI: "claude", ForkFrom: "session", ForkSourceID: "source"}, time.Second); err == nil || direct != 2 || local.Load() != 0 {
		t.Fatal(err, direct, local.Load())
	}
}

// An invalid copy request must not become a normal new-session spawn when
// an old Hub rejects the extra provenance field before validating fork_from.
func TestForkHistorySpawnMissingNativeSourceDoesNotBecomeNewSession(t *testing.T) {
	calls, dispatches := 0, 0
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		calls++
		var old struct {
			CLI      string `json:"cli"`
			ForkFrom string `json:"fork_from"`
		}
		dec := json.NewDecoder(r.Body)
		dec.DisallowUnknownFields()
		if err := dec.Decode(&old); err != nil {
			w.WriteHeader(http.StatusBadRequest)
			json.NewEncoder(w).Encode(map[string]string{"error": "invalid_argument", "message": "invalid JSON body: " + err.Error()})
			return
		}
		dispatches++
		json.NewEncoder(w).Encode(api.SpawnResult{Agent: "unexpected-new-session"})
	}))
	defer srv.Close()
	c, _ := New(srv.URL, "token")
	_, err := c.SpawnOnMachine(t.Context(), "machine", api.SpawnRequest{CLI: "codex", ForkSourceID: "source-id"}, time.Second)
	if err == nil || calls != 1 || dispatches != 0 {
		t.Fatal(err, calls, dispatches)
	}
}
