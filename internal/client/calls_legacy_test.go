package client

import (
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"testing"

	"github.com/myco-ai/myco/internal/domain"
)

func TestCallPolicyOldHubDoesNotReceiveUnsupportedEditors(t *testing.T) {
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Content-Type", "application/json")
		if r.URL.Path != "/v1/console/call-policy" {
			t.Errorf("unexpected path %s", r.URL.Path)
			w.WriteHeader(404)
			return
		}
		if r.Method == http.MethodPut {
			var body map[string]json.RawMessage
			if err := json.NewDecoder(r.Body).Decode(&body); err != nil {
				t.Error(err)
			}
			if _, exists := body["quiet_editors"]; exists {
				w.WriteHeader(400)
				w.Write([]byte(`{"error":"invalid_argument","message":"unknown field quiet_editors"}`))
				return
			}
		}
		w.Write([]byte(`{"version":1,"enabled":true,"zone":"UTC","quiet_from":1320,"quiet_to":480,"grants":[]}`))
	}))
	defer server.Close()
	c, err := New(server.URL, "fixture")
	if err != nil {
		t.Fatal(err)
	}
	p, err := c.CallPolicy(t.Context())
	if err != nil {
		t.Fatal(err)
	}
	if p.QuietEditors != nil {
		t.Fatal("old Hub unexpectedly advertised editor permissions")
	}
	p.QuietFrom = 1380
	if _, err := c.SetCallPolicy(t.Context(), *p); err != nil {
		t.Fatalf("new client broke an old Hub's existing settings: %v", err)
	}
	// An explicit empty array must survive encoding: omission means preserve,
	// whereas [] is how the human revokes every editor on a newer Hub.
	p.QuietEditors = []domain.CallQuietEditor{}
	body, err := json.Marshal(p)
	if err != nil {
		t.Fatal(err)
	}
	var encoded map[string]json.RawMessage
	if err = json.Unmarshal(body, &encoded); err != nil {
		t.Fatal(err)
	}
	if string(encoded["quiet_editors"]) != "[]" {
		t.Fatal("explicit revoke was omitted", string(body))
	}
}
