package integration_test

import (
	"bytes"
	"crypto/ed25519"
	"encoding/base64"
	"encoding/json"
	"io"
	"net/http"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/myco-ai/myco/internal/app"
	"github.com/myco-ai/myco/internal/connecthost"
	"github.com/myco-ai/myco/internal/connectproto"
	"github.com/myco-ai/myco/internal/infra/sqlite"
	"github.com/myco-ai/myco/internal/testutil"
)

func TestConnectRealHubWithFakeCloudflare(t *testing.T) {
	c := ctx(t)
	h := startHub(t, filepath.Join(t.TempDir(), "hub.db"), app.DefaultMessagePolicy())
	cf := testutil.NewConnectCloudflare(t)
	db, err := sqlite.Open(h.db)
	if err != nil {
		t.Fatal(err)
	}
	defer db.Close()
	svc, err := app.NewConnectService(sqlite.NewConnectRepo(db), cf.Provider(t), sqlite.NewMemberRepo(db), app.SystemClock{}, app.ConnectOptions{Domain: "example.com"})
	if err != nil {
		t.Fatal(err)
	}
	h.h.Server.SetConnect(svc, nil)
	tok, err := h.admin().CreateConsoleToken(c, "connect-owner-app")
	if err != nil {
		t.Fatal(err)
	}
	who, err := h.client(tok.Token).Whoami(c)
	if err != nil || who.Member == nil {
		t.Fatalf("personal console fixture: %+v %v", who, err)
	}
	dir := t.TempDir()
	v, err := connecthost.Register(c, dir, h.url, tok.Token, "demo-mac", 7777, false)
	if err != nil {
		t.Fatal(err)
	}
	if v.State != "ready" || !strings.HasPrefix(v.URL, "https://c-") || strings.Count(strings.TrimPrefix(v.URL, "https://"), ".") != 2 {
		t.Fatal(v)
	}
	s, err := connecthost.Load(dir)
	if err != nil {
		t.Fatal(err)
	}
	token, err := s.Token(c)
	if err != nil || !strings.HasPrefix(token, "fixture-run-token-") || strings.Contains(token, testutil.ConnectAccountSecret) {
		t.Fatal("wrong run-token boundary", err)
	}
	saved, err := os.ReadFile(connecthost.File(dir))
	if err != nil || bytes.Contains(saved, []byte(token)) || bytes.Contains(saved, []byte(tok.Token)) || bytes.Contains(saved, []byte(testutil.ConnectAccountSecret)) {
		t.Fatal("credential leaked into host state", err)
	}
	// The CLI operates on the same host identity without reading caller credentials.
	cl := newCLI(t, h, filepath.Join(t.TempDir(), "cli.yaml"))
	tokenFile := filepath.Join(t.TempDir(), "console-token")
	if err = os.WriteFile(tokenFile, []byte(tok.Token), 0600); err != nil {
		t.Fatal(err)
	}
	enabled := cl.must(c, "hub", "connect", "enable", "--state-dir", dir, "--no-start", "--account-url", h.url, "--account-token-file", tokenFile, "--label", "demo-mac", "--port", "7777")
	if strings.Contains(enabled, tok.Token) || !strings.Contains(enabled, v.URL) {
		t.Fatal("CLI enable credential boundary")
	}
	out := cl.must(c, "hub", "connect", "status", "--state-dir", dir)
	if !strings.Contains(out, v.URL) || strings.Contains(out, s.PrivateKey) {
		t.Fatal("CLI status boundary")
	}
	_, origins := cf.Snapshot()
	if len(origins) != 1 || origins[0] != "http://127.0.0.1:7777" {
		t.Fatal(origins)
	}
	// Account authentication alone is never enough to obtain a run token.
	request, _ := http.NewRequestWithContext(c, "POST", h.url+"/v1/connect/hosts/"+s.ID+"/token", nil)
	request.Header.Set("Authorization", "Bearer "+tok.Token)
	resp, err := http.DefaultClient.Do(request)
	if err != nil {
		t.Fatal(err)
	}
	resp.Body.Close()
	if resp.StatusCode != 401 {
		t.Fatal("console obtained host token", resp.StatusCode)
	}
	// A second host on the same account cannot sign for the first host.
	other, err := connecthost.NewState(h.url, "other", 7778)
	if err != nil {
		t.Fatal(err)
	}
	rawKey, _ := base64.StdEncoding.DecodeString(other.PrivateKey)
	request, _ = http.NewRequestWithContext(c, "POST", h.url+"/v1/connect/hosts/"+s.ID+"/token", nil)
	connectproto.Sign(request, nil, ed25519.PrivateKey(rawKey), s.Owner, time.Now())
	resp, err = http.DefaultClient.Do(request)
	if err != nil {
		t.Fatal(err)
	}
	resp.Body.Close()
	if resp.StatusCode != 401 {
		t.Fatal("other host obtained token", resp.StatusCode)
	}
	// The same signed request cannot be replayed, or have dry_run flipped.
	key, _ := base64.StdEncoding.DecodeString(s.PrivateKey)
	path := "/v1/connect/hosts/" + s.ID + "/heartbeat"
	request, _ = http.NewRequestWithContext(c, "POST", h.url+path, nil)
	connectproto.Sign(request, nil, ed25519.PrivateKey(key), s.Owner, time.Now())
	headers := request.Header.Clone()
	for i := 0; i < 2; i++ {
		r, _ := http.NewRequestWithContext(c, "POST", h.url+path, nil)
		r.Header = headers.Clone()
		resp, err = http.DefaultClient.Do(r)
		if err != nil {
			t.Fatal(err)
		}
		resp.Body.Close()
		want := 200
		if i == 1 {
			want = 401
		}
		if resp.StatusCode != want {
			t.Fatal("replay", resp.StatusCode)
		}
	}
	request, _ = http.NewRequestWithContext(c, "DELETE", h.url+"/v1/connect/hosts/"+s.ID+"?dry_run=true", nil)
	connectproto.Sign(request, nil, ed25519.PrivateKey(key), s.Owner, time.Now())
	request.URL.RawQuery = ""
	resp, err = http.DefaultClient.Do(request)
	if err != nil {
		t.Fatal(err)
	}
	resp.Body.Close()
	if resp.StatusCode != 401 {
		t.Fatal("query tampering", resp.StatusCode)
	}
	// No caller can supply a hostname or an arbitrary ingress origin.
	in := map[string]any{"public_key": base64.StdEncoding.EncodeToString(ed25519.PrivateKey(key).Public().(ed25519.PublicKey)), "label": "demo", "port": 7777, "origin": "http://192.0.2.1"}
	b, _ := json.Marshal(in)
	request, _ = http.NewRequestWithContext(c, "POST", h.url+"/v1/connect/hosts", bytes.NewReader(b))
	request.Header.Set("Authorization", "Bearer "+tok.Token)
	connectproto.Sign(request, b, ed25519.PrivateKey(key), s.Owner, time.Now())
	resp, err = http.DefaultClient.Do(request)
	if err != nil {
		t.Fatal(err)
	}
	io.Copy(io.Discard, resp.Body)
	resp.Body.Close()
	if resp.StatusCode != 400 {
		t.Fatal("arbitrary origin accepted", resp.StatusCode)
	}
	if _, err = connecthost.Disable(c, dir, true); err != nil {
		t.Fatal(err)
	}
	if a, b := cf.Counts(); a != 1 || b != 1 {
		t.Fatal("dry-run deleted resources", a, b)
	}
	if _, err = connecthost.Disable(c, dir, false); err != nil {
		t.Fatal(err)
	}
	if a, b := cf.Counts(); a != 0 || b != 0 {
		t.Fatal("resource leak", a, b)
	}
	// Re-enable keeps the name/key binding while replacing deleted resources.
	again, err := connecthost.Register(c, dir, h.url, tok.Token, "demo-mac", 7777, false)
	if err != nil || again.URL != v.URL {
		t.Fatal(again, err)
	}
	cl.must(c, "hub", "connect", "disable", "--state-dir", dir, "--no-start")
	if a, b := cf.Counts(); a != 0 || b != 0 {
		t.Fatal("CLI cleanup left resources", a, b)
	}
}
