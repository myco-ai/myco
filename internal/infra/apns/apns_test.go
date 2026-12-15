package apns

import (
	"context"
	"crypto/ecdsa"
	"crypto/elliptic"
	"crypto/rand"
	"crypto/sha256"
	"crypto/x509"
	"encoding/base64"
	"encoding/json"
	"encoding/pem"
	"math/big"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
	"time"

	"github.com/myco-ai/myco/internal/domain"
)

func testSender(t *testing.T) *Sender {
	t.Helper()
	k, e := ecdsa.GenerateKey(elliptic.P256(), rand.Reader)
	if e != nil {
		t.Fatal(e)
	}
	b, e := x509.MarshalPKCS8PrivateKey(k)
	if e != nil {
		t.Fatal(e)
	}
	s, e := New(Config{KeyID: "test-key", TeamID: "test-team", Topic: "test.app", Key: pem.EncodeToMemory(&pem.Block{Type: "PRIVATE KEY", Bytes: b})})
	if e != nil {
		t.Fatal(e)
	}
	return s
}

func TestHTTP2TokenAndPushHeaders(t *testing.T) {
	s := testSender(t)
	now := time.Date(2026, 1, 1, 0, 0, 0, 0, time.UTC)
	s.now = func() time.Time { return now }
	var seen []string
	srv := httptest.NewUnstartedServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.ProtoMajor != 2 {
			t.Error("not HTTP/2")
		}
		if r.URL.Path != "/3/device/abcd" {
			t.Error("wrong token path")
		}
		jwt := strings.TrimPrefix(r.Header.Get("authorization"), "bearer ")
		seen = append(seen, jwt)
		parts := strings.Split(jwt, ".")
		if len(parts) != 3 {
			t.Error("invalid JWT")
			w.WriteHeader(400)
			return
		}
		b, e := base64.RawURLEncoding.DecodeString(parts[2])
		if e != nil || len(b) != 64 {
			t.Error("invalid signature")
			return
		}
		h := sha256.Sum256([]byte(parts[0] + "." + parts[1]))
		if !ecdsa.Verify(&s.key.PublicKey, h[:], new(big.Int).SetBytes(b[:32]), new(big.Int).SetBytes(b[32:])) {
			t.Error("bad ES256 signature")
		}
		if r.Header.Get("apns-push-type") == "voip" {
			if r.Header.Get("apns-topic") != "test.app.voip" || r.Header.Get("apns-expiration") != "0" {
				t.Error("unsafe VoIP headers")
			}
		} else if r.Header.Get("apns-topic") != "test.app" {
			t.Error("wrong alert topic")
		}
	}))
	srv.EnableHTTP2 = true
	srv.StartTLS()
	defer srv.Close()
	s.client = srv.Client()
	s.endpoint = func(string) string { return srv.URL }
	m := domain.PushMessage{Device: domain.PushDevice{Environment: "sandbox", AlertToken: "abcd", VoIPToken: "abcd"}, Kind: "alert", Payload: json.RawMessage(`{"aps":{"alert":"Notice"}}`), ExpiresAt: now.Add(time.Minute)}
	for i := 0; i < 4; i++ {
		if i == 1 {
			m.Kind = "voip"
		}
		if i == 2 {
			m.Kind = "call_alert"
		}
		if i == 3 {
			now = now.Add(51 * time.Minute)
		}
		if out := s.Send(context.Background(), m); out.Status != 200 {
			t.Fatalf("send: %+v", out)
		}
	}
	if seen[0] != seen[1] || seen[1] != seen[2] || seen[2] == seen[3] {
		t.Fatal("provider token not cached/refreshed")
	}
}

func TestProviderErrorsDoNotLeakResponseOrToken(t *testing.T) {
	s := testSender(t)
	srv := httptest.NewUnstartedServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.WriteHeader(410)
		_, _ = w.Write([]byte(`{"reason":"Unregistered"}`))
	}))
	srv.EnableHTTP2 = true
	srv.StartTLS()
	s.client = srv.Client()
	s.endpoint = func(string) string { return srv.URL }
	m := domain.PushMessage{Device: domain.PushDevice{Environment: "production", AlertToken: "deadbeef"}, Kind: "alert", Payload: json.RawMessage(`{"aps":{}}`), ExpiresAt: time.Now().Add(time.Minute)}
	if out := s.Send(context.Background(), m); !out.InvalidToken || out.Reason != "Unregistered" {
		t.Fatalf("bad invalidation: %+v", out)
	}
	srv.Close()
	out := s.Send(context.Background(), m)
	b, _ := json.Marshal(out)
	if strings.Contains(string(b), "deadbeef") || strings.Contains(string(b), srv.URL) {
		t.Fatal("transport error leaked routing data")
	}
	if out.Reason != "transport_unavailable" {
		t.Fatalf("wrong sanitized error: %+v", out)
	}
}

func TestDisabledEnvironmentDoesNotReadKey(t *testing.T) {
	for _, k := range []string{"MYCO_APNS_KEY_ID", "MYCO_APNS_TEAM_ID", "MYCO_APNS_TOPIC", "MYCO_APNS_KEY_FILE"} {
		t.Setenv(k, "")
	}
	if s, e := FromEnvironment(); s != nil || e != nil {
		t.Fatal("default must be disabled")
	}
}
