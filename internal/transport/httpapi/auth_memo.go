package httpapi

import (
	"context"
	"net/http"
	"sync"

	"github.com/myco-ai/myco/internal/app"
	"github.com/myco-ai/myco/internal/domain"
)

// A read (GET/HEAD) resolves its console token and its actor once. Listings
// such as the overview and the project list decide per agent what the
// caller may see (the account, the quota, a resume link), and each decision
// used to look the token and its member up again: two queries per agent per
// call, with Apps polling every few seconds. Writes are left out: one may
// change the very token or member it is authenticated by, and later checks
// in that request must see the change.
type authMemoKey struct{}

type authMemo struct {
	mu        sync.Mutex
	tokenDone bool
	token     *domain.ConsoleToken
	tokenOK   bool
	actorDone bool
	actor     app.Actor
}

// withAuthMemo gives a read a fresh memo and takes any away from other
// requests (one could reach here in a context made for another request).
func withAuthMemo(r *http.Request) *http.Request {
	if r.Method != http.MethodGet && r.Method != http.MethodHead {
		if authMemoOf(r) == nil {
			return r
		}
		return r.WithContext(context.WithValue(r.Context(), authMemoKey{}, (*authMemo)(nil)))
	}
	return r.WithContext(context.WithValue(r.Context(), authMemoKey{}, &authMemo{}))
}

func authMemoOf(r *http.Request) *authMemo {
	m, _ := r.Context().Value(authMemoKey{}).(*authMemo)
	return m
}

// consoleToken authenticates the request's bearer as a console token (once
// per read request). s.console must be set.
func (s *Server) consoleToken(r *http.Request) (*domain.ConsoleToken, bool) {
	m := authMemoOf(r)
	if m == nil {
		return s.console.Authenticate(r.Context(), bearer(r))
	}
	m.mu.Lock()
	defer m.mu.Unlock()
	if !m.tokenDone {
		m.token, m.tokenOK = s.console.Authenticate(r.Context(), bearer(r))
		m.tokenDone = true
	}
	return m.token, m.tokenOK
}
