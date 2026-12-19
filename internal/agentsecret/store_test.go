package agentsecret

import (
	"bytes"
	"errors"
	"os"
	"path/filepath"
	"runtime"
	"testing"

	"github.com/myco-ai/myco/internal/mcp"
	"github.com/myco-ai/myco/internal/testutil"
)

func TestFileStoreEncryptsAndBinds(t *testing.T) {
	root := filepath.Join(testutil.TempDir(t), "values")
	s := LocalStore{Root: root, FileKey: FileKey("private-receiving-key-for-test")}
	hub := "https://hub.example.test"
	if _, err := s.Get(hub, "worker", "API_KEY"); !errors.Is(err, ErrMissing) {
		t.Fatalf("empty store: %v", err)
	}
	e := Entry{SecretID: "sec_1", Version: 2, Value: []byte(fake)}
	if err := s.Set(hub, "worker", "API_KEY", e); err != nil {
		t.Fatal(err)
	}
	got, err := s.Get(hub, "worker", "API_KEY")
	if err != nil || got.SecretID != "sec_1" || got.Version != 2 || string(got.Value) != fake {
		t.Fatalf("get %v", err)
	}
	p := s.path(hub, "worker", "API_KEY")
	b, err := os.ReadFile(p)
	if err != nil {
		t.Fatal(err)
	}
	if bytes.Contains(b, []byte(fake)) || bytes.Contains(b, []byte("sec_1")) {
		t.Fatal("the file holds the value in the clear")
	}
	if runtime.GOOS != "windows" {
		fi, _ := os.Stat(p)
		if fi.Mode().Perm() != 0o600 {
			t.Fatalf("file mode %v", fi.Mode().Perm())
		}
	}
	// Another hub, agent or key cannot read it; a copied file does not
	// open under another name.
	other := LocalStore{Root: root, FileKey: FileKey("another-key")}
	if _, err := other.Get(hub, "worker", "API_KEY"); !errors.Is(err, ErrStore) {
		t.Fatalf("another key read it: %v", err)
	}
	if _, err := s.Get("https://other.example.test", "worker", "API_KEY"); !errors.Is(err, ErrMissing) {
		t.Fatalf("another hub: %v", err)
	}
	moved := s.path(hub, "worker", "OTHER")
	if err := os.WriteFile(moved, b, 0o600); err != nil {
		t.Fatal(err)
	}
	if _, err := s.Get(hub, "worker", "OTHER"); !errors.Is(err, ErrStore) {
		t.Fatalf("a renamed file opened: %v", err)
	}
	if fmtd := e.String(); bytes.Contains([]byte(fmtd), []byte(fake)) {
		t.Fatal("Entry prints its value")
	}
	if err := s.Delete(hub, "worker", "API_KEY"); err != nil {
		t.Fatal(err)
	}
	if _, err := s.Get(hub, "worker", "API_KEY"); !errors.Is(err, ErrMissing) {
		t.Fatalf("after delete: %v", err)
	}
	// Bad names never reach the file system.
	if err := s.Set(hub, "../x", "API_KEY", e); err == nil {
		t.Fatal("bad agent name accepted")
	}
	if err := s.Set(hub, "worker", "../../x", e); err == nil {
		t.Fatal("bad secret name accepted")
	}
	// No key, no store: never a plaintext fallback.
	if err := (LocalStore{Root: root}).Set(hub, "worker", "API_KEY", e); err == nil {
		t.Fatal("stored without a file key")
	}
}

type memNative map[string][]byte

func (m memNative) Read(k string) ([]byte, error) {
	v, ok := m[k]
	if !ok {
		return nil, mcp.ErrMissing
	}
	return v, nil
}
func (m memNative) Write(k string, b []byte) error { m[k] = b; return nil }
func (m memNative) Remove(k string) error          { delete(m, k); return nil }

func TestNativeStoreKeys(t *testing.T) {
	n := memNative{}
	s := LocalStore{Native: n}
	if err := s.Set("https://hub", "worker", "API_KEY", Entry{SecretID: "sec_1", Version: 1, Value: []byte(fake)}); err != nil {
		t.Fatal(err)
	}
	if len(n) != 1 {
		t.Fatalf("entries %d", len(n))
	}
	for k := range n {
		if bytes.Contains([]byte(k), []byte(fake)) {
			t.Fatal("value in the key name")
		}
	}
	got, err := s.Get("https://hub/", "worker", "API_KEY")
	if err != nil || string(got.Value) != fake {
		t.Fatalf("get %v", err)
	}
	if err := s.Delete("https://hub", "worker", "API_KEY"); err != nil || len(n) != 0 {
		t.Fatalf("delete %v %d", err, len(n))
	}
	if _, err := s.Get("https://hub", "worker", "API_KEY"); !errors.Is(err, ErrMissing) {
		t.Fatalf("missing %v", err)
	}
}
