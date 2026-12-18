// Package agentsecret keeps agents' secrets on their computer and runs
// commands with them: values arrive sealed for the agent's receiving key,
// are stored in the system's credential store (or an encrypted private
// file), and reach a command only through its environment, with its output
// masked. Values never go into errors, logs or Hub requests.
package agentsecret

import (
	"crypto/aes"
	"crypto/cipher"
	"crypto/hkdf"
	"crypto/rand"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"errors"
	"os"
	"path/filepath"
	"runtime"
	"strings"

	"github.com/myco-ai/myco/internal/domain"
	"github.com/myco-ai/myco/internal/mcp"
)

var (
	// ErrMissing: this computer has no value for the secret.
	ErrMissing = errors.New("secret is not on this computer")
	// ErrStore: the store could not be used safely.
	ErrStore = errors.New("secret store unavailable")
)

// NativeService is the Keychain / Credential Manager service of agents'
// secrets, apart from MCP credentials ("myco MCP").
const NativeService = "myco secrets"

// Entry is a stored secret: its hub id, version and value.
type Entry struct {
	SecretID string `json:"secret_id"`
	Version  int    `json:"version"`
	Value    []byte `json:"value"`
}

func (Entry) String() string   { return "[private secret]" }
func (Entry) GoString() string { return "[private secret]" }

// Store keeps values per hub, agent and secret name.
type Store interface {
	Get(hub, agent, name string) (Entry, error)
	Set(hub, agent, name string, e Entry) error
	Delete(hub, agent, name string) error
}

type native interface {
	Read(key string) ([]byte, error)
	Write(key string, b []byte) error
	Remove(key string) error
}

// LocalStore uses the system credential store (Native) when set, else
// files under Root: 0600, written atomically, encrypted with FileKey
// (AES-256-GCM, bound to the hub, agent and name). There is no plaintext
// fallback.
type LocalStore struct {
	Root    string
	FileKey []byte // 32 bytes; derived from the agent's receiving key
	Native  native
}

// EnvStore is the variable that, set to "file", keeps secrets in
// encrypted files on macOS and Windows too (a computer without a usable
// Keychain; tests).
const EnvStore = "MYCO_SECRET_STORE"

// DefaultStore is this computer's store for an agent: Keychain on macOS,
// Credential Manager on Windows, encrypted files under
// <mycoDir>/secrets/values elsewhere (Linux, WSL) or when files is set.
// receiveKey is the agent's private receiving key (its marshalled form),
// which the file key is derived from.
func DefaultStore(mycoDir, receiveKey string, files bool) Store {
	s := LocalStore{FileKey: FileKey(receiveKey)}
	if mycoDir != "" && filepath.IsAbs(mycoDir) {
		s.Root = filepath.Join(mycoDir, "secrets", "values")
	}
	if !files && (runtime.GOOS == "darwin" || runtime.GOOS == "windows") {
		s.Native = mcp.NewNativeStore(NativeService)
	}
	return s
}

// FileKey derives the key that encrypts stored files from the agent's
// private receiving key ("" when there is none).
func FileKey(receiveKey string) []byte {
	if strings.TrimSpace(receiveKey) == "" {
		return nil
	}
	k, err := hkdf.Key(sha256.New, []byte(receiveKey), nil, "myco secret file v1", 32)
	if err != nil {
		return nil
	}
	return k
}

func namespace(hub string) string {
	h := sha256.Sum256([]byte(strings.TrimRight(hub, "/")))
	return hex.EncodeToString(h[:16])
}

func check(agent, name string) error {
	if _, err := domain.ParseAgentName(agent); err != nil {
		return ErrStore
	}
	if _, err := domain.ParseSecretName(name); err != nil {
		return ErrStore
	}
	return nil
}

func (s LocalStore) key(hub, agent, name string) string {
	return namespace(hub) + ":" + agent + ":" + name
}

func (s LocalStore) path(hub, agent, name string) string {
	return filepath.Join(s.Root, namespace(hub), agent, name+".json")
}

type sealedFile struct {
	Format string `json:"format"`
	Nonce  []byte `json:"n"`
	CT     []byte `json:"ct"`
}

const fileFormat = "myco-secret-v1"

func (s LocalStore) gcm() (cipher.AEAD, error) {
	if len(s.FileKey) != 32 {
		return nil, ErrStore
	}
	b, err := aes.NewCipher(s.FileKey)
	if err != nil {
		return nil, ErrStore
	}
	return cipher.NewGCM(b)
}

func (s LocalStore) Get(hub, agent, name string) (Entry, error) {
	if err := check(agent, name); err != nil {
		return Entry{}, err
	}
	var raw []byte
	var err error
	if s.Native != nil {
		raw, err = s.Native.Read(s.key(hub, agent, name))
		if errors.Is(err, mcp.ErrMissing) {
			return Entry{}, ErrMissing
		}
		if err != nil {
			return Entry{}, ErrStore
		}
	} else {
		if s.Root == "" {
			return Entry{}, ErrStore
		}
		p := s.path(hub, agent, name)
		if !safeParents(filepath.Dir(p)) {
			return Entry{}, ErrStore
		}
		fi, err := os.Lstat(p)
		if os.IsNotExist(err) {
			return Entry{}, ErrMissing
		}
		if err != nil || !fi.Mode().IsRegular() || (runtime.GOOS != "windows" && fi.Mode().Perm()&0077 != 0) || fi.Size() > 1<<20 {
			return Entry{}, ErrStore
		}
		b, err := os.ReadFile(p)
		if err != nil {
			return Entry{}, ErrStore
		}
		var f sealedFile
		if json.Unmarshal(b, &f) != nil || f.Format != fileFormat {
			return Entry{}, ErrStore
		}
		g, err := s.gcm()
		if err != nil || len(f.Nonce) != g.NonceSize() {
			return Entry{}, ErrStore
		}
		if raw, err = g.Open(nil, f.Nonce, f.CT, []byte(s.key(hub, agent, name))); err != nil {
			return Entry{}, ErrStore
		}
	}
	var e Entry
	if json.Unmarshal(raw, &e) != nil {
		return Entry{}, ErrStore
	}
	return e, nil
}

func (s LocalStore) Set(hub, agent, name string, e Entry) error {
	if err := check(agent, name); err != nil {
		return err
	}
	raw, err := json.Marshal(e)
	if err != nil || len(raw) > 48<<10 {
		return ErrStore
	}
	if s.Native != nil {
		if s.Native.Write(s.key(hub, agent, name), raw) != nil {
			return ErrStore
		}
		return nil
	}
	if s.Root == "" {
		return ErrStore
	}
	g, err := s.gcm()
	if err != nil {
		return err
	}
	nonce := make([]byte, g.NonceSize())
	if _, err := rand.Read(nonce); err != nil {
		return ErrStore
	}
	b, _ := json.Marshal(sealedFile{Format: fileFormat, Nonce: nonce, CT: g.Seal(nil, nonce, raw, []byte(s.key(hub, agent, name)))})
	p := s.path(hub, agent, name)
	dir := filepath.Dir(p)
	if !safeParents(dir) || os.MkdirAll(dir, 0o700) != nil {
		return ErrStore
	}
	for at := dir; ; at = filepath.Dir(at) {
		fi, err := os.Lstat(at)
		if err != nil || fi.Mode()&os.ModeSymlink != 0 {
			return ErrStore
		}
		if at == s.Root || filepath.Dir(at) == at {
			break
		}
	}
	for at := dir; ; at = filepath.Dir(at) {
		if os.Chmod(at, 0o700) != nil {
			return ErrStore
		}
		if at == s.Root || filepath.Dir(at) == at {
			break
		}
	}
	f, err := os.CreateTemp(dir, ".secret-*")
	if err != nil {
		return ErrStore
	}
	defer os.Remove(f.Name())
	if _, err := f.Write(b); err != nil {
		f.Close()
		return ErrStore
	}
	if f.Close() != nil || os.Rename(f.Name(), p) != nil {
		return ErrStore
	}
	return nil
}

func (s LocalStore) Delete(hub, agent, name string) error {
	if err := check(agent, name); err != nil {
		return err
	}
	if s.Native != nil {
		if s.Native.Remove(s.key(hub, agent, name)) != nil {
			return ErrStore
		}
		return nil
	}
	if s.Root == "" {
		return ErrStore
	}
	p := s.path(hub, agent, name)
	if !safeParents(filepath.Dir(p)) {
		return ErrStore
	}
	if err := os.Remove(p); err != nil && !os.IsNotExist(err) {
		return ErrStore
	}
	return nil
}

// safeParents refuses a path through a symlink or a non-directory.
func safeParents(dir string) bool {
	for at := dir; ; at = filepath.Dir(at) {
		fi, err := os.Lstat(at)
		if err == nil && (!fi.IsDir() || fi.Mode()&os.ModeSymlink != 0) {
			return false
		}
		if err != nil && !os.IsNotExist(err) {
			return false
		}
		if filepath.Dir(at) == at {
			return true
		}
	}
}
