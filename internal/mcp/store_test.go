package mcp

import (
	"os"
	"path/filepath"
	"runtime"
	"testing"
)

func TestMCPLinuxFilesArePrivateAndRejectSymlinks(t *testing.T) {
	if runtime.GOOS == "windows" || runtime.GOOS == "darwin" {
		t.Skip("native-store platforms use the separately tested Keychain/Credential Manager adapter")
	}
	root := filepath.Join(t.TempDir(), "secrets")
	s := LocalStore{Root: root}
	c := Credential{Header: "private-value"}
	if s.Set("hub", "tracker", c) != nil {
		t.Fatal("file store write")
	}
	p, _ := s.path("hub", "tracker")
	fi, e := os.Stat(p)
	if e != nil || fi.Mode().Perm() != 0600 {
		t.Fatal("non-private file")
	}
	for _, dir := range []string{root, filepath.Dir(p)} {
		fi, e = os.Stat(dir)
		if e != nil || fi.Mode().Perm() != 0700 {
			t.Fatal("non-private directory")
		}
	}
	if got, e := s.Get("hub", "tracker"); e != nil || got.Header != c.Header {
		t.Fatal("file store read")
	}
	os.Chmod(p, 0644)
	if _, e = s.Get("hub", "tracker"); e != ErrStore {
		t.Fatal("insecure file accepted")
	}
	os.Remove(p)
	target := filepath.Join(t.TempDir(), "target")
	os.WriteFile(target, []byte(`{"header":"private-value"}`), 0600)
	os.Symlink(target, p)
	if _, e = s.Get("hub", "tracker"); e != ErrStore {
		t.Fatal("credential symlink followed")
	}
	if s.Set("hub", "../bad", c) != ErrStore {
		t.Fatal("invalid name accepted")
	}
}

func TestMCPDefaultStoreRejectsMissingHome(t *testing.T) {
	for _, home := range []string{"", "relative-home"} {
		store := DefaultStore(home)
		if err := store.Set("hub", "tracker", Credential{Header: "private-key"}); err != ErrStore {
			t.Fatal("missing home accepted")
		}
	}
}
