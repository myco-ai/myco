package httpapi

import (
	"context"
	"net/http/httptest"
	"testing"
)

// Only reads keep what they learned about their caller; a write starts
// without a memo even if its context already carries one.
func TestAuthMemoOnlyForReads(t *testing.T) {
	inherited := &authMemo{tokenDone: true, tokenOK: true}
	for _, c := range []struct {
		method string
		memo   bool
	}{{"GET", true}, {"HEAD", true}, {"POST", false}, {"PUT", false}, {"PATCH", false}, {"DELETE", false}} {
		r := httptest.NewRequest(c.method, "/v1/x", nil)
		r = r.WithContext(context.WithValue(r.Context(), authMemoKey{}, inherited))
		m := authMemoOf(withAuthMemo(r))
		if (m != nil) != c.memo {
			t.Errorf("%s: memo %v, want %v", c.method, m != nil, c.memo)
		}
		if m == inherited {
			t.Errorf("%s: kept another request's memo", c.method)
		}
	}
	// No memo to begin with: a write has none either.
	if authMemoOf(withAuthMemo(httptest.NewRequest("POST", "/v1/x", nil))) != nil {
		t.Error("POST got a memo")
	}
}
