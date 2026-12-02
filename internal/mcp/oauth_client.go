package mcp

import (
	"crypto/sha256"
	"errors"
	"net"
	"net/url"
	"slices"
	"strings"

	"github.com/myco-ai/myco/internal/domain"
)

// This state stays in the local process; it never identifies a client on the Hub.
type oauthClientState struct {
	present bool
	binding string
	secret  [32]byte
}

func clientState(c Credential, err error) (oauthClientState, error) {
	if errors.Is(err, ErrMissing) {
		return oauthClientState{}, nil
	}
	if err != nil {
		return oauthClientState{}, ErrStore
	}
	return oauthClientState{present: true, binding: c.Binding, secret: sha256.Sum256([]byte(c.ClientSecret))}, nil
}

func (m *Manager) clientUnchanged(hub, name string, previous oauthClientState) bool {
	c, err := m.Store.Get(hub, name)
	current, err := clientState(c, err)
	return err == nil && current == previous
}

func preRegistered(d domain.MCPDefinition) bool {
	return d.ClientID != "" || d.ClientIDRequired || d.ClientSecretRequired
}

func tokenAuthMethod(methods []string, confidential bool) (string, error) {
	if confidential {
		if slices.Contains(methods, "client_secret_post") {
			return "client_secret_post", nil
		}
		// RFC 8414 defaults to client_secret_basic when the field is absent.
		if len(methods) == 0 || slices.Contains(methods, "client_secret_basic") {
			return "client_secret_basic", nil
		}
	} else if len(methods) == 0 || slices.Contains(methods, "none") {
		return "none", nil
	}
	return "", ErrOAuth
}

func clientTokenValues(values url.Values, c Credential) error {
	switch c.TokenAuthMethod {
	case "", "none": // Empty is a public-client credential written by older runners.
	case "client_secret_post":
		if c.ClientSecret == "" {
			return ErrOAuth
		}
		values.Set("client_secret", c.ClientSecret)
	case "client_secret_basic":
		if c.ClientSecret == "" {
			return ErrOAuth
		}
		values.Del("client_id")
	default:
		return ErrOAuth
	}
	return nil
}

// A protected resource identifier may cover its origin or an ancestor path.
// Never accept an unrelated origin, sibling path, query or URL credential.
func resourceMatches(endpoint, resource string) bool {
	u, e := url.Parse(endpoint)
	r, re := url.Parse(resource)
	if e != nil || re != nil || !safeURL(resource, localURL(u)) || u.Scheme != r.Scheme || !strings.EqualFold(u.Host, r.Host) {
		return false
	}
	p := strings.TrimRight(r.EscapedPath(), "/")
	return p == "" || u.EscapedPath() == p || strings.HasPrefix(u.EscapedPath(), p+"/")
}

func oauthListener(configured string) (net.Listener, string, error) {
	if configured == "" {
		ln, e := net.Listen("tcp4", "127.0.0.1:0")
		if e != nil {
			return nil, "", ErrOAuth
		}
		return ln, "http://" + ln.Addr().String() + "/oauth/callback", nil
	}
	if !domain.ValidMCPOAuthRedirect(configured) {
		return nil, "", ErrOAuth
	}
	u, _ := url.Parse(configured)
	network, address := "tcp4", net.JoinHostPort("127.0.0.1", u.Port())
	if u.Hostname() == "::1" {
		network, address = "tcp6", net.JoinHostPort("::1", u.Port())
	}
	ln, e := net.Listen(network, address)
	if e != nil {
		return nil, "", ErrOAuth
	}
	return ln, configured, nil
}

func bearerTokenType(endpoint, kind string) bool {
	if strings.EqualFold(kind, "Bearer") {
		return true
	}
	// Slack's documented user-token response uses "user" for a bearer token.
	return endpoint == "https://slack.com/api/oauth.v2.user.access" && kind == "user"
}
