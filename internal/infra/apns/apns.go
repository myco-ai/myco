// Package apns sends bounded, token-authenticated requests over HTTP/2.
package apns

import (
	"bytes"
	"context"
	"crypto/ecdsa"
	"crypto/elliptic"
	"crypto/rand"
	"crypto/sha256"
	"crypto/tls"
	"crypto/x509"
	"encoding/base64"
	"encoding/json"
	"encoding/pem"
	"errors"
	"io"
	"net/http"
	"os"
	"strconv"
	"strings"
	"sync"
	"time"

	"github.com/myco-ai/myco/internal/domain"
)

// Config is server-only. Load credentials from environment or private files;
// never expose these fields as command flags or HTTP settings.
type Config struct {
	KeyID, TeamID, Topic string
	Key                  []byte
}

func FromEnvironment() (*Sender, error) {
	return FromEnvironmentWith(os.Getenv)
}
func FromEnvironmentWith(getenv func(string) string) (*Sender, error) {
	c := Config{KeyID: getenv("MYCO_APNS_KEY_ID"), TeamID: getenv("MYCO_APNS_TEAM_ID"), Topic: getenv("MYCO_APNS_TOPIC")}
	path := getenv("MYCO_APNS_KEY_FILE")
	if c.KeyID == "" && c.TeamID == "" && c.Topic == "" && path == "" {
		return nil, nil
	}
	var err error
	c.Key, err = os.ReadFile(path)
	if err != nil {
		return nil, errors.New("cannot read APNs private key file")
	}
	return New(c)
}

type Sender struct {
	mu                   sync.Mutex
	key                  *ecdsa.PrivateKey
	keyID, teamID, topic string
	jwt                  string
	issued               time.Time
	client               *http.Client
	endpoint             func(string) string
	now                  func() time.Time
}

func New(c Config) (*Sender, error) {
	if c.KeyID == "" || c.TeamID == "" || c.Topic == "" || strings.ContainsAny(c.Topic+c.KeyID+c.TeamID, "\r\n\x00") {
		return nil, errors.New("incomplete APNs configuration")
	}
	b, _ := pem.Decode(c.Key)
	if b == nil {
		return nil, errors.New("invalid APNs private key")
	}
	k, err := x509.ParsePKCS8PrivateKey(b.Bytes)
	if err != nil {
		return nil, errors.New("invalid APNs private key")
	}
	e, ok := k.(*ecdsa.PrivateKey)
	if !ok || e.Curve != elliptic.P256() {
		return nil, errors.New("APNs requires an ES256 private key")
	}
	t := http.DefaultTransport.(*http.Transport).Clone()
	t.ForceAttemptHTTP2 = true
	t.TLSClientConfig = &tls.Config{MinVersion: tls.VersionTLS12}
	t.ResponseHeaderTimeout = 10 * time.Second
	s := &Sender{key: e, keyID: c.KeyID, teamID: c.TeamID, topic: c.Topic, client: &http.Client{Transport: t, Timeout: 12 * time.Second, CheckRedirect: func(*http.Request, []*http.Request) error { return http.ErrUseLastResponse }}, now: time.Now}
	s.endpoint = func(env string) string {
		if env == "sandbox" {
			return "https://api.sandbox.push.apple.com"
		}
		return "https://api.push.apple.com"
	}
	return s, nil
}

func (s *Sender) token() (string, error) {
	s.mu.Lock()
	defer s.mu.Unlock()
	now := s.now()
	if s.jwt != "" && now.Sub(s.issued) >= 0 && now.Sub(s.issued) < 50*time.Minute {
		return s.jwt, nil
	}
	header, _ := json.Marshal(map[string]string{"alg": "ES256", "kid": s.keyID})
	claims, _ := json.Marshal(map[string]any{"iss": s.teamID, "iat": now.Unix()})
	enc := base64.RawURLEncoding
	unsigned := enc.EncodeToString(header) + "." + enc.EncodeToString(claims)
	h := sha256.Sum256([]byte(unsigned))
	r, ss, err := ecdsa.Sign(rand.Reader, s.key, h[:])
	if err != nil {
		return "", errors.New("APNs signing failed")
	}
	sig := make([]byte, 64)
	r.FillBytes(sig[:32])
	ss.FillBytes(sig[32:])
	s.jwt = unsigned + "." + enc.EncodeToString(sig)
	s.issued = now
	return s.jwt, nil
}

func (s *Sender) Send(ctx context.Context, m domain.PushMessage) domain.PushResult {
	if m.Device.Environment != "sandbox" && m.Device.Environment != "production" {
		return domain.PushResult{Reason: "invalid_environment"}
	}
	token := m.Device.AlertToken
	topic := s.topic
	pushType := m.Kind
	if m.Kind == "call_alert" {
		pushType = "alert"
	}
	if m.Kind == "voip" {
		token = m.Device.VoIPToken
		topic += ".voip"
	} else if pushType != "alert" {
		return domain.PushResult{Reason: "invalid_push_type"}
	}
	if !validToken(token) || !json.Valid(m.Payload) || len(m.Payload) > 4096 {
		return domain.PushResult{Reason: "invalid_payload"}
	}
	jwt, err := s.token()
	if err != nil {
		return domain.PushResult{Reason: "signing_failed"}
	}
	req, err := http.NewRequestWithContext(ctx, http.MethodPost, s.endpoint(m.Device.Environment)+"/3/device/"+token, bytes.NewReader(m.Payload))
	if err != nil {
		return domain.PushResult{Reason: "request_failed"}
	}
	req.Header.Set("authorization", "bearer "+jwt)
	req.Header.Set("content-type", "application/json")
	req.Header.Set("apns-topic", topic)
	req.Header.Set("apns-push-type", pushType)
	req.Header.Set("apns-priority", "10")
	expiry := int64(0)
	if m.Kind != "voip" && m.Kind != "call_alert" {
		expiry = m.ExpiresAt.Unix()
	}
	req.Header.Set("apns-expiration", strconv.FormatInt(expiry, 10))
	if m.CollapseID != "" && len(m.CollapseID) <= 64 {
		req.Header.Set("apns-collapse-id", m.CollapseID)
	}
	resp, err := s.client.Do(req)
	// url.Error includes the full device token. Never return or log it.
	if err != nil {
		return domain.PushResult{Reason: "transport_unavailable"}
	}
	defer resp.Body.Close()
	if resp.ProtoMajor != 2 {
		return domain.PushResult{Reason: "http2_required"}
	}
	out := domain.PushResult{Status: resp.StatusCode}
	if resp.StatusCode == 200 {
		_, _ = io.Copy(io.Discard, io.LimitReader(resp.Body, 4096))
		return out
	}
	var body struct {
		Reason string `json:"reason"`
	}
	_ = json.NewDecoder(io.LimitReader(resp.Body, 4096)).Decode(&body)
	// Only allow provider constants; arbitrary response text may contain secrets.
	switch body.Reason {
	case "BadDeviceToken", "DeviceTokenNotForTopic", "Unregistered":
		out.Reason = body.Reason
		out.InvalidToken = true
	case "TooManyRequests", "TooManyProviderTokenUpdates", "ExpiredProviderToken", "InvalidProviderToken", "ServiceUnavailable", "InternalServerError", "Shutdown", "BadTopic", "TopicDisallowed", "Forbidden":
		out.Reason = body.Reason
	default:
		out.Reason = "provider_rejected"
	}
	if v, e := strconv.Atoi(resp.Header.Get("retry-after")); e == nil && v > 0 && v <= 3600 {
		out.RetryAfter = time.Duration(v) * time.Second
	}
	return out
}

func validToken(v string) bool {
	if len(v) < 2 || len(v) > 512 || len(v)%2 != 0 {
		return false
	}
	for _, c := range v {
		if !(c >= '0' && c <= '9' || c >= 'a' && c <= 'f' || c >= 'A' && c <= 'F') {
			return false
		}
	}
	return true
}
