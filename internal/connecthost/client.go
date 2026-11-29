// Package connecthost owns a local Hub's narrow Connect identity. Account console
// credentials are used for authorization only and are never saved in this state.
package connecthost

import (
	"bytes"
	"context"
	"crypto/ed25519"
	"crypto/rand"
	"encoding/base64"
	"encoding/json"
	"fmt"
	"io"
	"net"
	"net/http"
	"net/url"
	"os"
	"path/filepath"
	"runtime"
	"strings"
	"time"

	"github.com/myco-ai/myco/internal/api"
	"github.com/myco-ai/myco/internal/client"
	"github.com/myco-ai/myco/internal/connectproto"
)

type State struct {
	Source     string          `json:"source"`
	Owner      string          `json:"owner"`
	ID         string          `json:"id"`
	PrivateKey string          `json:"private_key"`
	Label      string          `json:"label"`
	Port       int             `json:"port"`
	Enabled    bool            `json:"enabled"`
	Host       api.ConnectHost `json:"host"`
}

func File(dir string) string { return filepath.Join(dir, "connect.json") }
func ValidateSource(raw string) (string, error) {
	u, err := url.Parse(strings.TrimSpace(raw))
	if err != nil || u.Hostname() == "" || u.User != nil || u.RawQuery != "" || u.Fragment != "" || u.Path != "" && u.Path != "/" {
		return "", fmt.Errorf("Connect requires the account Hub's root HTTPS address")
	}
	ip := net.ParseIP(u.Hostname())
	loop := strings.EqualFold(u.Hostname(), "localhost") || ip != nil && ip.IsLoopback()
	if u.Scheme != "https" && !(u.Scheme == "http" && loop) {
		return "", fmt.Errorf("Connect account service must use HTTPS (HTTP is only allowed on loopback)")
	}
	u.Path = ""
	return strings.TrimRight(u.String(), "/"), nil
}
func Load(dir string) (*State, error) {
	path := File(dir)
	st, err := os.Stat(path)
	if err != nil {
		return nil, err
	}
	if !st.Mode().IsRegular() || runtime.GOOS != "windows" && st.Mode().Perm()&0077 != 0 {
		return nil, fmt.Errorf("Connect host state must be a private regular file (0600)")
	}
	b, err := os.ReadFile(path)
	if err != nil {
		return nil, err
	}
	var s State
	if json.Unmarshal(b, &s) != nil {
		return nil, fmt.Errorf("invalid Connect host state")
	}
	key, err := s.key()
	if err != nil {
		return nil, err
	}
	if s.ID != connectproto.HostID(key.Public().(ed25519.PublicKey)) {
		return nil, fmt.Errorf("Connect host state identity mismatch")
	}
	if _, err = ValidateSource(s.Source); err != nil {
		return nil, err
	}
	return &s, nil
}
func (s *State) key() (ed25519.PrivateKey, error) {
	b, err := base64.StdEncoding.DecodeString(s.PrivateKey)
	if err != nil || len(b) != ed25519.PrivateKeySize {
		return nil, fmt.Errorf("invalid Connect host key")
	}
	return ed25519.PrivateKey(b), nil
}
func (s *State) Save(dir string) error {
	if err := os.MkdirAll(dir, 0700); err != nil {
		return err
	}
	b, err := json.Marshal(s)
	if err != nil {
		return err
	}
	f, err := os.CreateTemp(dir, ".connect-*")
	if err != nil {
		return err
	}
	name := f.Name()
	defer os.Remove(name)
	if err = f.Chmod(0600); err == nil {
		_, err = f.Write(b)
	}
	if err == nil {
		err = f.Sync()
	}
	closeErr := f.Close()
	if err != nil {
		return err
	}
	if closeErr != nil {
		return closeErr
	}
	return os.Rename(name, File(dir))
}
func NewState(source, label string, port int) (*State, error) {
	source, err := ValidateSource(source)
	if err != nil {
		return nil, err
	}
	if port < 1 || port > 65535 {
		return nil, fmt.Errorf("invalid Hub port")
	}
	pub, key, err := ed25519.GenerateKey(rand.Reader)
	if err != nil {
		return nil, err
	}
	return &State{Source: source, ID: connectproto.HostID(pub), PrivateKey: base64.StdEncoding.EncodeToString(key), Label: label, Port: port}, nil
}
func newHTTP() *http.Client {
	return &http.Client{Timeout: 90 * time.Second, CheckRedirect: func(*http.Request, []*http.Request) error { return http.ErrUseLastResponse }}
}

func Available(ctx context.Context, source string) bool {
	source, err := ValidateSource(source)
	if err != nil {
		return false
	}
	req, err := http.NewRequestWithContext(ctx, "GET", source+"/v1/health", nil)
	if err != nil {
		return false
	}
	resp, err := newHTTP().Do(req)
	if err != nil {
		return false
	}
	defer resp.Body.Close()
	var h api.Health
	return resp.StatusCode == 200 && json.NewDecoder(io.LimitReader(resp.Body, 32<<10)).Decode(&h) == nil && h.Connect
}

// Account reads the personal login without following redirects or downgrades.
func Account(ctx context.Context, source, token string) (*api.Whoami, error) {
	source, err := ValidateSource(source)
	if err != nil {
		return nil, err
	}
	req, err := http.NewRequestWithContext(ctx, "GET", source+"/v1/console/me", nil)
	if err != nil {
		return nil, err
	}
	req.Header.Set("Authorization", "Bearer "+token)
	resp, err := newHTTP().Do(req)
	if err != nil {
		return nil, &client.Error{Code: "connect_unavailable", Message: "account login could not be verified", Retryable: true}
	}
	defer resp.Body.Close()
	if resp.StatusCode != 200 {
		return nil, &client.Error{Code: "unauthenticated", Message: "sign in to the account Hub with a personal console token"}
	}
	var who api.Whoami
	if json.NewDecoder(io.LimitReader(resp.Body, 32<<10)).Decode(&who) != nil {
		return nil, &client.Error{Code: "connect_unavailable", Message: "invalid account response"}
	}
	return &who, nil
}

func (s *State) call(ctx context.Context, method, path string, body any, accountToken string, out any) error {
	source, err := ValidateSource(s.Source)
	if err != nil {
		return err
	}
	var b []byte
	if body != nil {
		b, err = json.Marshal(body)
		if err != nil {
			return err
		}
	}
	req, err := http.NewRequestWithContext(ctx, method, source+path, bytes.NewReader(b))
	if err != nil {
		return err
	}
	key, err := s.key()
	if err != nil {
		return err
	}
	if err = connectproto.Sign(req, b, key, s.Owner, time.Now()); err != nil {
		return err
	}
	req.Header.Set("Content-Type", "application/json")
	if accountToken != "" {
		req.Header.Set("Authorization", "Bearer "+accountToken)
	}
	resp, err := newHTTP().Do(req)
	if err != nil {
		return &client.Error{Code: "connect_unavailable", Message: "Connect account service is unavailable", Retryable: true}
	}
	defer resp.Body.Close()
	if resp.StatusCode < 200 || resp.StatusCode >= 300 {
		e := &client.Error{Status: resp.StatusCode}
		var wire api.Error
		if json.NewDecoder(io.LimitReader(resp.Body, 32<<10)).Decode(&wire) == nil {
			e.Code = wire.Code
			e.Message = wire.Message
			e.Suggestion = wire.Suggestion
			e.Retryable = wire.Retryable
		}
		if resp.StatusCode == 404 || resp.StatusCode == 405 {
			e.Code = "unsupported"
			e.Message = "this account Hub does not support Connect"
			e.Suggestion = "upgrade the account Hub and enable its Connect service"
		}
		if e.Code == "" {
			e.Code = "connect_unavailable"
			e.Message = "Connect request failed"
		}
		return e
	}
	if out != nil && json.NewDecoder(io.LimitReader(resp.Body, 64<<10)).Decode(out) != nil {
		return &client.Error{Code: "connect_unavailable", Message: "invalid Connect response", Retryable: true}
	}
	return nil
}

// Register saves the key before the request so an interrupted authorization can
// be retried or cleaned up with the same immutable host identity.
func Register(ctx context.Context, dir, source, token, label string, port int, dry bool) (api.ConnectHost, error) {
	source, err := ValidateSource(source)
	if err != nil {
		return api.ConnectHost{}, err
	}
	who, err := Account(ctx, source, token)
	if err != nil {
		return api.ConnectHost{}, err
	}
	if who.Member == nil {
		return api.ConnectHost{}, &client.Error{Code: "permission_denied", Message: "sign in with a personal console token to use Connect"}
	}
	if !dry {
		if err = os.MkdirAll(dir, 0700); err != nil {
			return api.ConnectHost{}, err
		}
		unlock, e := lockState(File(dir) + ".lock")
		if e != nil {
			return api.ConnectHost{}, &client.Error{Code: "conflict", Message: "Connect state is being changed by another process", Suggestion: "retry after the other operation finishes"}
		}
		defer unlock()
	}
	var s *State
	s, err = Load(dir)
	if err != nil && !os.IsNotExist(err) {
		return api.ConnectHost{}, err
	}
	if s != nil && (s.Source != source || s.Owner != "" && s.Owner != who.Member.ID) {
		if !s.Enabled && s.Host.State == "inactive" {
			s = nil
		} else {
			return api.ConnectHost{}, &client.Error{Code: "conflict", Message: "disable and unlink the current Connect host before selecting another account"}
		}
	}
	if s == nil {
		s, err = NewState(source, label, port)
		if err != nil {
			return api.ConnectHost{}, err
		}
	}
	if s.Enabled && s.Port != port {
		return api.ConnectHost{}, &client.Error{Code: "conflict", Message: "disable Connect before changing its Hub port"}
	}
	s.Owner = who.Member.ID
	s.Label = label
	s.Port = port
	if !dry {
		if err = s.Save(dir); err != nil {
			return api.ConnectHost{}, err
		}
	}
	key, _ := s.key()
	in := api.ConnectRegister{PublicKey: base64.StdEncoding.EncodeToString(key.Public().(ed25519.PublicKey)), Label: label, Port: port}
	path := "/v1/connect/hosts"
	if dry {
		path += "?dry_run=true"
	}
	var host api.ConnectHost
	if err = s.call(ctx, "POST", path, in, token, &host); err != nil {
		if !dry {
			// A provider failure may follow a persisted reservation. Reconcile
			// metadata using this same host key so the App can offer cleanup;
			// an unavailable read never proves that registration was absent.
			readCtx, stop := context.WithTimeout(ctx, 2*time.Second)
			observed, readErr := s.Status(readCtx)
			stop()
			if readErr == nil && observed.ID == s.ID && observed.Owner == s.Owner && observed.Port == s.Port {
				s.Host = observed
				if saveErr := s.Save(dir); saveErr != nil {
					return api.ConnectHost{}, saveErr
				}
			}
		}
		return api.ConnectHost{}, err
	}
	u, urlErr := url.Parse(host.URL)
	if host.ID != s.ID || host.Owner != s.Owner || host.Port != port || !dry && (host.State != "ready" || urlErr != nil || u.Scheme != "https" || u.User != nil || u.Hostname() == "" || u.Path != "" || u.RawQuery != "" || u.Fragment != "") {
		return api.ConnectHost{}, fmt.Errorf("Connect response identity mismatch")
	}
	if !dry {
		s.Host = host
		s.Enabled = true
		if err = s.Save(dir); err != nil {
			return api.ConnectHost{}, err
		}
	}
	return host, nil
}
func (s *State) Status(ctx context.Context) (api.ConnectHost, error) {
	var h api.ConnectHost
	err := s.call(ctx, "GET", "/v1/connect/hosts/"+s.ID, nil, "", &h)
	return h, err
}
func (s *State) Token(ctx context.Context) (string, error) {
	var t api.ConnectToken
	err := s.call(ctx, "POST", "/v1/connect/hosts/"+s.ID+"/token", nil, "", &t)
	return t.Token, err
}
func (s *State) Heartbeat(ctx context.Context) error {
	var h api.ConnectHost
	return s.call(ctx, "POST", "/v1/connect/hosts/"+s.ID+"/heartbeat", nil, "", &h)
}
func Disable(ctx context.Context, dir string, dry bool) (api.ConnectHost, error) {
	if !dry {
		unlock, e := lockState(File(dir) + ".lock")
		if e != nil {
			return api.ConnectHost{}, &client.Error{Code: "conflict", Message: "Connect state is being changed by another process", Suggestion: "retry after the other operation finishes"}
		}
		defer unlock()
	}
	s, err := Load(dir)
	if err != nil {
		return api.ConnectHost{}, err
	}
	path := "/v1/connect/hosts/" + s.ID
	if dry {
		path += "?dry_run=true"
	}
	var h api.ConnectHost
	if !dry {
		s.Enabled = false
		s.Host.State = "cleanup_pending"
		if err = s.Save(dir); err != nil {
			return api.ConnectHost{}, err
		}
	}
	if err = s.call(ctx, "DELETE", path, nil, "", &h); err != nil {
		return api.ConnectHost{}, err
	}
	if !dry {
		s.Enabled = false
		s.Host = h
		if err = s.Save(dir); err != nil {
			return api.ConnectHost{}, err
		}
	}
	return h, nil
}
