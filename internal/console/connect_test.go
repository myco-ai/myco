package console_test

import (
	"context"
	"encoding/json"
	"github.com/myco-ai/myco/internal/api"
	"github.com/myco-ai/myco/internal/app"
	"github.com/myco-ai/myco/internal/client"
	"github.com/myco-ai/myco/internal/connecthost"
	"github.com/myco-ai/myco/internal/console"
	"github.com/myco-ai/myco/internal/hubserver"
	"github.com/myco-ai/myco/internal/testutil"
	"io"
	"log/slog"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"
)

func TestConnectDesktopUsesSavedAccountAndLocalPort(t *testing.T) {
	cf := testutil.NewConnectCloudflare(t)
	h, err := hubserver.Build(hubserver.Options{DBPath: filepath.Join(t.TempDir(), "hub.db"), FilesDir: t.TempDir(), AdminToken: adminToken, Policy: app.DefaultMessagePolicy(), OnlineWindow: time.Minute, ConnectProvider: cf.Provider(t), ConnectDomain: "example.com", Log: slog.New(slog.NewTextHandler(io.Discard, nil))})
	if err != nil {
		t.Fatal(err)
	}
	hs := httptest.NewServer(h.Handler)
	defer hs.Close()
	defer h.Close()
	admin, _ := client.New(hs.URL, adminToken)
	tok, err := admin.CreateConsoleToken(context.Background(), "demo-app")
	if err != nil {
		t.Fatal(err)
	}
	store := console.NewStore(filepath.Join(t.TempDir(), "hubs.json"))
	account, err := store.Add("Demo account", hs.URL)
	if err != nil {
		t.Fatal(err)
	}
	home := t.TempDir()
	dir := filepath.Join(home, ".myco", "hub")
	if err = os.MkdirAll(dir, 0700); err != nil {
		t.Fatal(err)
	}
	if err = os.WriteFile(filepath.Join(dir, "hub.env"), []byte("MYCO_HUB="+hs.URL+"\n"), 0600); err != nil {
		t.Fatal(err)
	}
	b := &console.Backend{Store: store, Secrets: &memSecrets{m: map[string]string{account.ID: tok.Token}}, Local: &console.Local{Home: home, Device: "demo-mac"}, Timeout: time.Second}
	appServer := httptest.NewServer(b.Handler())
	defer appServer.Close()
	call := func(method, path, body string) (int, string) {
		t.Helper()
		req, _ := http.NewRequest(method, appServer.URL+path, strings.NewReader(body))
		resp, e := http.DefaultClient.Do(req)
		if e != nil {
			t.Fatal(e)
		}
		defer resp.Body.Close()
		raw, _ := io.ReadAll(resp.Body)
		return resp.StatusCode, string(raw)
	}
	if code, raw := call("GET", "/app/local/connect/accounts", ""); code != 200 || !strings.Contains(raw, account.ID) || strings.Contains(raw, tok.Token) {
		t.Fatal(code, raw)
	}
	input, _ := json.Marshal(map[string]string{"account": account.ID})
	cf.SetFailure("configure")
	if code, _ := call("POST", "/app/local/connect", string(input)); code == 200 {
		t.Fatal("partial provider failure reported success")
	}
	if code, raw := call("GET", "/app/local/connect", ""); code != 200 || !strings.Contains(raw, `"cleanup_pending":true`) {
		t.Fatal("partial reservation cannot be cleaned from App", code, raw)
	}
	cf.SetFailure("")
	if code, raw := call("DELETE", "/app/local/connect", ""); code != 200 {
		t.Fatal(code, raw)
	}
	if a, b := cf.Counts(); a != 0 || b != 0 {
		t.Fatal("partial reservation leak", a, b)
	}

	if code, raw := call("POST", "/app/local/connect", string(input)); code != 200 || !strings.Contains(raw, "https://c-") || strings.Contains(raw, tok.Token) || strings.Contains(raw, cf.Server.URL) {
		t.Fatal(code, raw)
	}
	if code, raw := call("GET", "/app/local/connect/qr", ""); code != 200 || !strings.Contains(raw, "data:image/png;base64,") {
		t.Fatal(code, raw)
	}
	if code, raw := call("GET", "/app/local/connect", ""); code != 200 || !strings.Contains(raw, `"enabled":true`) || strings.Contains(raw, "private_key") || strings.Contains(raw, "token") {
		t.Fatal(code, raw)
	}
	for _, v := range []struct {
		state string
		count int
	}{{"disconnected", 0}, {"connected", 4}} {
		if err := connecthost.SaveReadiness(dir, api.ConnectReadiness{State: v.state, ReadyConnections: v.count, CheckedAt: time.Now()}); err != nil {
			t.Fatal(err)
		}
		if code, raw := call("GET", "/app/local/connect", ""); code != 200 || !strings.Contains(raw, `"state":"`+v.state+`"`) {
			t.Fatal(code, raw)
		}
	}
	// Listener port is read from native state; URLs/ports are not browser inputs.
	if code, raw := call("POST", "/app/local/connect", `{"account":"`+account.ID+`","port":80,"origin":"http://example.com"}`); code != 400 {
		t.Fatal(code, raw)
	}
	if code, raw := call("DELETE", "/app/local/connect", ""); code != 200 {
		t.Fatal(code, raw)
	}
	if a, b := cf.Counts(); a != 0 || b != 0 {
		t.Fatal(a, b)
	}
}
