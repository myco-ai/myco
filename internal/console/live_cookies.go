package console

import (
	"crypto/sha256"
	"net/http/cookiejar"
	"net/url"
	"sync"
)

// A page gateway can survive replacing a workspace sign-in. Never reuse
// the previous person's application session with a different credential.
type liveCookieSessions struct {
	mu       sync.Mutex
	identity [32]byte
	jar      *cookiejar.Jar
}

func (s *liveCookieSessions) forToken(token string) *cookiejar.Jar {
	s.mu.Lock()
	defer s.mu.Unlock()
	identity := sha256.Sum256([]byte(token))
	if s.jar == nil || s.identity != identity {
		s.jar, _ = cookiejar.New(nil)
		s.identity = identity
	}
	return s.jar
}

type liveCookieKey struct{}
type liveCookieRequest struct {
	jar *cookiejar.Jar
	url *url.URL
}
