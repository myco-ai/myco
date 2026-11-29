package connecthost

import (
	"context"
	"github.com/myco-ai/myco/internal/client"
	"github.com/myco-ai/myco/internal/osutil"
	"net/http"
	"net/http/httptest"
	"os"
	"testing"
)

func TestConnectHostPrivateStateAndSources(t *testing.T) {
	for _, u := range []string{"http://example.com", "https://user:pass@example.com", "https://example.com/path", "https://example.com?x=1", "https://example.com#token"} {
		if _, err := ValidateSource(u); err == nil {
			t.Errorf("accepted %s", u)
		}
	}
	dir := t.TempDir()
	s, err := NewState("https://account.example.com", "demo-mac", 7777)
	if err != nil {
		t.Fatal(err)
	}
	s.Owner = "member-demo"
	if err = s.Save(dir); err != nil {
		t.Fatal(err)
	}
	loaded, err := Load(dir)
	if err != nil || loaded.ID != s.ID {
		t.Fatal(loaded, err)
	}
	if osutil.UnixPermissions {
		if err = os.Chmod(File(dir), 0644); err != nil {
			t.Fatal(err)
		}
		if _, err = Load(dir); err == nil {
			t.Fatal("accepted public key file")
		}
	}
}
func TestConnectHostRedirectAndUnsupported(t *testing.T) {
	hits := 0
	target := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) { hits++; t.Error("credential followed redirect") }))
	defer target.Close()
	origin := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) { http.Redirect(w, r, target.URL, 302) }))
	defer origin.Close()
	if _, err := Account(context.Background(), origin.URL, "private-console-test"); err == nil {
		t.Fatal("accepted redirect")
	}
	if hits != 0 {
		t.Fatal(hits)
	}
	old := httptest.NewServer(http.NotFoundHandler())
	defer old.Close()
	s, err := NewState(old.URL, "demo", 7777)
	if err != nil {
		t.Fatal(err)
	}
	s.Owner = "demo"
	_, err = s.Status(context.Background())
	ce, ok := err.(*client.Error)
	if !ok || ce.Code != "unsupported" {
		t.Fatal(err)
	}
}

func TestConnectHostMutationLock(t *testing.T) {
	path := File(t.TempDir()) + ".lock"
	unlock, err := lockState(path)
	if err != nil {
		t.Fatal(err)
	}
	if second, e := lockState(path); e == nil {
		second()
		unlock()
		t.Fatal("concurrent Connect mutations accepted")
	}
	unlock()
	third, err := lockState(path)
	if err != nil {
		t.Fatal(err)
	}
	third()
}
