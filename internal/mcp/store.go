// Package mcp resolves workspace tool definitions using machine-local credentials.
// Credentials never enter Hub requests, command arguments or diagnostic errors.
package mcp

import (
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"errors"
	"os"
	"path/filepath"
	"runtime"
	"strings"
	"sync"
	"time"

	"github.com/myco-ai/myco/internal/domain"
)

var ErrMissing = errors.New("MCP credentials unavailable")
var ErrStore = errors.New("MCP credential store unavailable")

// Credential is private machine state. Binding prevents credential reuse after
// a URL, command, auth type or environment-name change under the same name.
type Credential struct {
	Binding            string            `json:"binding"`
	Header             string            `json:"header,omitempty"`
	Env                map[string]string `json:"env,omitempty"`
	AccessToken        string            `json:"access_token,omitempty"`
	RefreshToken       string            `json:"refresh_token,omitempty"`
	ExpiresAt          time.Time         `json:"expires_at,omitempty"`
	ClientID           string            `json:"client_id,omitempty"`
	ClientSecret       string            `json:"client_secret,omitempty"`
	TokenAuthMethod    string            `json:"token_auth_method,omitempty"`
	TokenEndpoint      string            `json:"token_endpoint,omitempty"`
	RevocationEndpoint string            `json:"revocation_endpoint,omitempty"`
	Resource           string            `json:"resource,omitempty"`
}

func (Credential) String() string   { return "[private MCP credential]" }
func (Credential) GoString() string { return "[private MCP credential]" }
func Binding(d domain.MCPDefinition) string {
	d.Title = ""
	d.Preset = ""
	d.Enabled = nil
	b, _ := json.Marshal(d)
	h := sha256.Sum256(b)
	return hex.EncodeToString(h[:])
}
func namespace(hub string) string {
	h := sha256.Sum256([]byte(strings.TrimRight(hub, "/")))
	return hex.EncodeToString(h[:])
}

type Store interface {
	Get(hub, name string) (Credential, error)
	Set(hub, name string, c Credential) error
	Delete(hub, name string) error
}

// LocalStore uses Keychain/Credential Manager without a plaintext fallback on
// macOS/Windows. Linux/WSL uses a private directory with atomic 0600 files.
type LocalStore struct{ Root string }

func DefaultStore(home string) Store {
	if home == "" || !filepath.IsAbs(home) {
		return LocalStore{}
	}
	return LocalStore{Root: filepath.Join(home, ".myco", "secrets", "mcp")}
}
func (s LocalStore) path(hub, name string) (string, error) {
	if !domain.ValidMCPName(name) || s.Root == "" {
		return "", ErrStore
	}
	return filepath.Join(s.Root, namespace(hub), name+".json"), nil
}
func (s LocalStore) Get(hub, name string) (Credential, error) {
	p, e := s.path(hub, name)
	if e != nil {
		return Credential{}, e
	}
	var b []byte
	if runtime.GOOS == "darwin" || runtime.GOOS == "windows" {
		b, e = nativeSecrets.read(namespace(hub) + ":" + name)
		if e != nil {
			return Credential{}, e
		}
	} else {
		if !safeSecretParents(filepath.Dir(p)) {
			return Credential{}, ErrStore
		}
		fi, err := os.Lstat(p)
		if os.IsNotExist(err) {
			return Credential{}, ErrMissing
		}
		if err != nil || !fi.Mode().IsRegular() || fi.Mode().Perm()&0077 != 0 || fi.Size() > 65536 {
			return Credential{}, ErrStore
		}
		b, e = os.ReadFile(p)
		if e != nil {
			return Credential{}, ErrStore
		}
	}
	var c Credential
	if json.Unmarshal(b, &c) != nil {
		return Credential{}, ErrStore
	}
	return c, nil
}
func (s LocalStore) Set(hub, name string, c Credential) error {
	p, e := s.path(hub, name)
	if e != nil {
		return e
	}
	b, e := json.Marshal(c)
	if e != nil || len(b) > 65536 {
		return ErrStore
	}
	if runtime.GOOS == "darwin" || runtime.GOOS == "windows" {
		return nativeSecrets.write(namespace(hub)+":"+name, b)
	}
	dir := filepath.Dir(p)
	if !safeSecretParents(dir) || os.MkdirAll(dir, 0700) != nil {
		return ErrStore
	}
	// Refuse symlinked credential directories, including configured parents.
	for at := dir; at != "." && at != "/"; at = filepath.Dir(at) {
		fi, err := os.Lstat(at)
		if err != nil || fi.Mode()&os.ModeSymlink != 0 {
			return ErrStore
		}
	}
	if os.Chmod(s.Root, 0700) != nil || os.Chmod(dir, 0700) != nil {
		return ErrStore
	}
	f, err := os.CreateTemp(dir, ".mcp-*")
	if err != nil {
		return ErrStore
	}
	defer os.Remove(f.Name())
	if _, err = f.Write(b); err != nil {
		f.Close()
		return ErrStore
	}
	if f.Close() != nil || os.Rename(f.Name(), p) != nil {
		return ErrStore
	}
	return nil
}
func (s LocalStore) Delete(hub, name string) error {
	p, e := s.path(hub, name)
	if e != nil {
		return e
	}
	if runtime.GOOS == "darwin" || runtime.GOOS == "windows" {
		return nativeSecrets.remove(namespace(hub) + ":" + name)
	}
	if !safeSecretParents(filepath.Dir(p)) {
		return ErrStore
	}
	if e = os.Remove(p); e != nil && !os.IsNotExist(e) {
		return ErrStore
	}
	return nil
}

var defaultMu sync.Mutex
var defaultManagers = map[string]*Manager{}

// DefaultManager shares refresh serialization across runner profiles on one host.
func DefaultManager(home string) *Manager {
	defaultMu.Lock()
	defer defaultMu.Unlock()
	m := defaultManagers[home]
	if m == nil {
		m = NewManager(DefaultStore(home))
		defaultManagers[home] = m
	}
	return m
}

func safeSecretParents(dir string) bool {
	for at := dir; at != "." && at != "/"; at = filepath.Dir(at) {
		fi, e := os.Lstat(at)
		if os.IsNotExist(e) {
			continue
		}
		if e != nil || !fi.IsDir() || fi.Mode()&os.ModeSymlink != 0 {
			return false
		}
	}
	return true
}
