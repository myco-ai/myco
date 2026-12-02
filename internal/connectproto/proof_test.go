package connectproto

import (
	"crypto/ed25519"
	"crypto/rand"
	"net/http"
	"testing"
	"time"
)

func TestProofBindsOwnerMethodQueryAndBody(t *testing.T) {
	pub, key, _ := ed25519.GenerateKey(rand.Reader)
	now := time.Unix(1800000000, 0)
	body := []byte(`{"port":7777}`)
	r, _ := http.NewRequest("POST", "https://hub.example.com/v1/connect/hosts?dry_run=true", nil)
	if err := Sign(r, body, key, "member-a", now); err != nil {
		t.Fatal(err)
	}
	if nonce, err := Verify(r, body, pub, "member-a", now); err != nil || nonce == "" {
		t.Fatal(nonce, err)
	}
	cases := []struct {
		name  string
		edit  func(*http.Request)
		owner string
		body  []byte
		at    time.Time
	}{{"owner", func(*http.Request) {}, "member-b", body, now}, {"body", func(*http.Request) {}, "member-a", []byte(`{"port":8080}`), now}, {"method", func(r *http.Request) { r.Method = "DELETE" }, "member-a", body, now}, {"query", func(r *http.Request) { r.URL.RawQuery = "" }, "member-a", body, now}, {"path", func(r *http.Request) { r.URL.Path = "/v1/connect/other" }, "member-a", body, now}, {"expired", func(*http.Request) {}, "member-a", body, now.Add(3 * time.Minute)}, {"future", func(*http.Request) {}, "member-a", body, now.Add(-2 * time.Minute)}}
	for _, c := range cases {
		t.Run(c.name, func(t *testing.T) {
			copy := r.Clone(r.Context())
			u := *r.URL
			copy.URL = &u
			copy.Header = r.Header.Clone()
			c.edit(copy)
			if _, err := Verify(copy, c.body, pub, c.owner, c.at); err == nil {
				t.Fatal("tampered proof accepted")
			}
		})
	}
}
