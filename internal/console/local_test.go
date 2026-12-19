package console_test

import (
	"context"
	"encoding/json"
	"errors"
	"net/http/httptest"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"testing"

	"github.com/myco-ai/myco/internal/config"
	"github.com/myco-ai/myco/internal/console"
)

// fakeCLI stands in for the myco binary: `hub up` writes hub.env pointing
// at the rig's real hub (as myco does) and reports a quick-tunnel URL;
// `console token create` issues a real console token with the admin token.
type fakeCLI struct {
	r        *rig
	named    *rig
	home     string
	calls    [][]string
	failUp   bool
	installs int
	joins    int
	upResult []byte
}

func (f *fakeCLI) run(_ context.Context, env []string, name string, args ...string) ([]byte, error) {
	f.calls = append(f.calls, args)
	if !slices.ContainsFunc(env, func(kv string) bool {
		return strings.HasPrefix(kv, "PATH=") && strings.Contains(kv, filepath.Join(".local", "bin"))
	}) {
		f.r.t.Errorf("myco must run with the usual install dirs on PATH: %v", env)
	}
	switch strings.Join(args[:2], " ") {
	case "version --offline":
		return []byte(`{"version":"v0.16.9"}`), nil
	case "hub up":
		if f.failUp {
			return []byte(`{"error":"tunnel_not_ready","message":"Funnel is not enabled for this device","suggestion":"enable it: tailscale funnel 7777"}`), errors.New("exit status 2")
		}
		dir := filepath.Join(f.home, ".myco", "hub")
		target := f.r
		if f.named != nil && slices.Contains(args, "--name") {
			dir = filepath.Join(f.home, ".myco", "hubs", "work")
			target = f.named
		}
		os.MkdirAll(dir, 0o700)
		os.WriteFile(filepath.Join(dir, "hub.env"), []byte("MYCO_ADMIN_TOKEN="+adminToken+"\nMYCO_HUB="+target.hubURL+"\n"), 0o600)
		if f.upResult != nil {
			return f.upResult, nil
		}
		return []byte(`{"public_url":"https://abc.trycloudflare.com","reachable":true,"join_url":"https://abc.trycloudflare.com/j/myco_enroll_x"}`), nil
	case "console token":
		if !slices.Contains(args, "--hub") || !slices.Contains(args, "test-mac-app") {
			f.r.t.Errorf("console token create args: %v", args)
		}
		target := f.r
		if f.named != nil && slices.Contains(args, f.named.hubURL) {
			target = f.named
		}
		res, err := target.admin.CreateConsoleToken(context.Background(), "test-mac-app")
		if err != nil {
			return nil, err
		}
		return json.Marshal(map[string]any{"token": res.Token})
	case "hub down":
		return []byte(`{"stopped":true}`), nil
	case "runner service":
		return []byte(`{"installed":true,"running":true}`), nil
	case "link create":
		target := f.r
		if f.named != nil && slices.Contains(env, "MYCO_HUB="+f.named.hubURL) {
			target = f.named
		}
		if !slices.Contains(env, "MYCO_ADMIN_TOKEN="+adminToken) || !slices.Contains(env, "MYCO_HUB="+target.hubURL) {
			f.r.t.Errorf("link create must use the local hub's admin token: %v", env)
		}
		return []byte(`{"join_url":"` + target.hubURL + `/j/myco_enroll_local"}`), nil
	case "machine join":
		if !slices.Contains(args, "--no-service") {
			f.r.t.Errorf("a running runner must not be reinstalled (restarted) by the join: %v", args)
		}
		f.joins++
		hubURL := f.r.hubURL
		if f.named != nil && slices.Contains(args, f.named.hubURL+"/j/myco_enroll_local") {
			hubURL = f.named.hubURL
		}
		path := filepath.Join(f.home, ".myco", "config.yaml")
		machine, _ := config.LoadMachine(path)
		if machine == nil {
			machine = &config.Machine{}
		}
		machine.Put(config.MachineHub{Hub: hubURL, Machine: "test-mac", EnrollToken: "x", NamePrefix: "test-mac-"})
		if err := config.SaveMachine(path, machine); err != nil {
			return nil, err
		}
		return []byte(`{"machine":"test-mac"}`), nil
	}
	f.r.t.Fatalf("unexpected myco call: %v", args)
	return nil, nil
}

func TestLocalHub(t *testing.T) {
	r := newRig(t)
	home := t.TempDir()
	f := &fakeCLI{r: r, home: home}
	mycoPath := ""
	l := &console.Local{Home: home, Device: "test-mac", Run: f.run, Dirs: []string{filepath.Join(home, ".local", "bin")},
		ToolStat: func(string) (os.FileInfo, error) { return nil, os.ErrNotExist },
		LookPath: func(name string) (string, error) {
			if name == "myco" && mycoPath != "" {
				return mycoPath, nil
			}
			if name == "cloudflared" {
				return "/opt/homebrew/bin/cloudflared", nil
			}
			return "", errors.New("not found")
		},
		Install: func(_ context.Context, dir string) (string, error) {
			f.installs++
			mycoPath = filepath.Join(dir, "myco")
			return mycoPath, nil
		}}
	b := &console.Backend{Store: console.NewStore(r.store), Secrets: r.secrets, Local: l, Shell: "mac", Version: "v1"}
	r.app.Config.Handler = b.Handler()

	if code, m, _ := r.do("GET", "/app/info", nil); code != 200 || m["shell"] != "mac" {
		t.Fatalf("info: %d %v", code, m)
	}
	var st console.LocalStatus
	_, _, raw := r.do("GET", "/app/local", nil)
	if err := json.Unmarshal(raw, &st); err != nil || st.Myco != nil || st.Hub != nil || st.Tools["cloudflared"] == nil || st.Tools["tailscale"] != nil || st.Device != "test-mac" {
		t.Fatalf("status before: %v %s", err, raw)
	}
	if code, m, _ := r.do("POST", "/app/local/myco", nil); code != 200 || !strings.HasPrefix(filepath.Base(m["path"].(string)), "myco") || filepath.Base(filepath.Dir(m["path"].(string))) != "bin" || f.installs != 1 {
		t.Fatalf("install: %d %v", code, m)
	}
	r.do("POST", "/app/local/myco", nil)
	if f.installs != 1 {
		t.Fatal("installing again must not download again")
	}

	for _, bad := range []map[string]string{{"tunnel": "ngrok"}, {"tunnel": "tailscale", "hostname": "x.example.com"}} {
		if code, _, _ := r.do("POST", "/app/local/hub", bad); code != 400 {
			t.Fatalf("bad request %v: %d", bad, code)
		}
	}
	f.failUp = true
	if code, m, _ := r.do("POST", "/app/local/hub", map[string]string{"tunnel": "tailscale"}); code != 502 || m["error"] != "tunnel_not_ready" || !strings.Contains(m["suggestion"].(string), "funnel") {
		t.Fatalf("the CLI's error must come through: %d %v", code, m)
	}
	f.failUp = false

	// CLI success is insufficient: old or broken CLIs may return an empty URL,
	// and a URL that failed its public health check must not show success either.
	for _, response := range []string{
		`{"public_url":"","reachable":true}`,
		`{"public_url":"   ","reachable":true}`,
		`{"public_url":"not-a-url","reachable":true}`,
		`{"public_url":"https://abc.trycloudflare.com","reachable":false}`,
	} {
		f.upResult = []byte(response)
		if code, m, raw := r.do("POST", "/app/local/hub", map[string]string{"tunnel": "cloudflare"}); code != 503 || m["error"] != "tunnel_not_ready" || m["retryable"] != true {
			t.Fatalf("false public success: %d %s", code, raw)
		}
	}
	f.upResult = nil
	var res console.StartLocalResult
	code, _, raw := r.do("POST", "/app/local/hub", map[string]string{"tunnel": "cloudflare"})
	if err := json.Unmarshal(raw, &res); err != nil || code != 201 || res.Hub.URL != r.hubURL || res.Hub.Name != "我的工作区" ||
		res.PublicURL != "https://abc.trycloudflare.com" || res.JoinURL == "" || len(res.Warnings) != 1 {
		t.Fatalf("start: %d %v %s", code, err, raw)
	}
	if r.secrets.m[res.Hub.ID] == "" {
		t.Fatal("console token not stored")
	}
	if f.joins != 1 {
		t.Fatalf("this computer must join its local hub as a machine: %d joins", f.joins)
	}
	_, _, raw = r.do("GET", "/app/local", nil)
	if err := json.Unmarshal(raw, &st); err != nil || st.Myco == nil || st.Myco.Version != "v0.16.9" || st.Hub == nil || !st.Hub.Running || !st.Hub.Added || st.Hub.LocalURL != r.hubURL {
		t.Fatalf("status after: %v %s", err, raw)
	}
	// The overview now includes the local hub, through its console token.
	var ov struct{ Hubs []console.HubOverview }
	_, _, raw = r.do("GET", "/app/overview", nil)
	if json.Unmarshal(raw, &ov) != nil || len(ov.Hubs) != 1 || !ov.Hubs[0].OK {
		t.Fatalf("overview with the local hub: %s", raw)
	}
	// Starting again reuses it: no second entry, no second token.
	tokens := len(r.secrets.m)
	if code, _, _ := r.do("POST", "/app/local/hub", map[string]string{"tunnel": "cloudflare"}); code != 200 || len(r.secrets.m) != tokens {
		t.Fatalf("second start: %d (tokens %d -> %d)", code, tokens, len(r.secrets.m))
	}
	if f.joins != 1 {
		t.Fatalf("a computer that already joined must not join again: %d joins", f.joins)
	}
	if hubs, _ := console.NewStore(r.store).List(); len(hubs) != 1 {
		t.Fatalf("hubs after a second start: %+v", hubs)
	}
	// A valid URL from an older CLI without a reachable flag is checked
	// against the real health endpoint rather than rejected by default.
	f.upResult, _ = json.Marshal(map[string]any{"public_url": r.hubURL})
	if code, _, raw := r.do("POST", "/app/local/hub", map[string]string{"tunnel": "cloudflare"}); code != 200 {
		t.Fatalf("older CLI public URL: %d %s", code, raw)
	}
	f.upResult = nil
	if code, m, _ := r.do("POST", "/app/local/hub/stop", nil); code != 200 || m["stopped"] != true {
		t.Fatalf("stop: %d %v", code, m)
	}
	if last := f.calls[len(f.calls)-1]; strings.Join(last[:2], " ") != "hub down" || !slices.Contains(last, "json") {
		t.Fatalf("stop ran %v", last)
	}
}

func TestNoLocalRoutesWithoutLocal(t *testing.T) {
	b := &console.Backend{Store: console.NewStore(filepath.Join(t.TempDir(), "h.json")), Secrets: &memSecrets{m: map[string]string{}}}
	rec := httptest.NewRecorder()
	b.Handler().ServeHTTP(rec, httptest.NewRequest("GET", "/app/local", nil))
	if rec.Code != 404 {
		t.Fatalf("/app/local without Local: %d", rec.Code)
	}
}

func TestNamedLocalHub(t *testing.T) {
	r := newRig(t)
	named := newRig(t)
	home := t.TempDir()
	f := &fakeCLI{r: r, named: named, home: home}
	l := &console.Local{Home: home, Device: "test-mac", Run: f.run,
		LookPath: func(name string) (string, error) {
			if name == "myco" {
				return "/usr/local/bin/myco", nil
			}
			return "", errors.New("missing")
		}}
	b := &console.Backend{Store: console.NewStore(r.store), Secrets: r.secrets, Local: l}
	r.app.Config.Handler = b.Handler()
	if code, _, raw := r.do("POST", "/app/local/hub", map[string]string{"tunnel": "none"}); code != 201 {
		t.Fatalf("default start: %d %s", code, raw)
	}
	code, _, raw := r.do("POST", "/app/local/hub", map[string]string{"name": "work", "tunnel": "none"})
	if code != 201 {
		t.Fatalf("named start: %d %s", code, raw)
	}
	if f.joins != 2 {
		t.Fatalf("both hubs must join this computer: %d", f.joins)
	}
	if hubs, err := b.Store.List(); err != nil || len(hubs) != 2 || hubs[1].Name != "work" || hubs[1].URL != named.hubURL {
		t.Fatalf("stored hubs: %+v %v", hubs, err)
	}
	var st console.LocalStatus
	_, _, raw = r.do("GET", "/app/local", nil)
	if err := json.Unmarshal(raw, &st); err != nil || st.Hub == nil || len(st.Hubs) != 2 || st.Hubs[0].Name != "" || st.Hubs[1].Name != "work" || !st.Hubs[1].Running || !st.Hubs[1].Added {
		t.Fatalf("local hubs: %v %s", err, raw)
	}
	if code, _, raw := r.do("POST", "/app/local/hub/stop", map[string]string{"name": "work"}); code != 200 {
		t.Fatalf("named stop: %d %s", code, raw)
	}
	stopped := false
	for _, call := range f.calls {
		if len(call) >= 2 && call[0] == "hub" && call[1] == "down" && slices.Contains(call, "--name") && slices.Contains(call, "work") {
			stopped = true
		}
	}
	if !stopped {
		t.Fatalf("named stop args: %v", f.calls)
	}
	if code, _, _ := r.do("POST", "/app/local/hub", map[string]string{"name": "Invalid!", "tunnel": "none"}); code != 400 {
		t.Fatalf("invalid name status: %d", code)
	}
}

// The App requests idle-only restart even when the CLI is already current.
// It must never fall back to an immediate service restart.
func TestLocalUpgradeMyco(t *testing.T) {
	r := newRig(t)
	home := t.TempDir()
	var calls []string
	upToDate := false
	run := func(_ context.Context, _ []string, _ string, args ...string) ([]byte, error) {
		calls = append(calls, strings.Join(args[:len(args)-2], " "))
		switch strings.Join(args[:len(args)-2], " ") {
		case "upgrade --restart-when-idle":
			if upToDate {
				return []byte(`{"current":"v0.20.23","target":"v0.20.23","update_available":false}`), nil
			}
			return []byte(`{"current":"v0.20.19","target":"v0.20.23","update_available":true,"restarted":[]}`), nil
		case "runner service status":
			return []byte(`{"running":true}`), nil
		case "runner service restart":
			return []byte(`{}`), nil
		}
		return nil, errors.New("unexpected")
	}
	l := &console.Local{Home: home, Run: run, LookPath: func(name string) (string, error) {
		if name == "myco" {
			return "/usr/local/bin/myco", nil
		}
		return "", errors.New("not found")
	}}
	b := &console.Backend{Store: console.NewStore(r.store), Secrets: r.secrets, Local: l, Shell: "mac", Version: "v1"}
	r.app.Config.Handler = b.Handler()

	if code, m, _ := r.do("POST", "/app/local/myco/upgrade", nil); code != 200 || m["from"] != "v0.20.19" || m["version"] != "v0.20.23" || len(m["restarted"].([]any)) != 0 {
		t.Fatalf("upgrade: %d %v", code, m)
	}
	upToDate, calls = true, nil
	if code, m, _ := r.do("POST", "/app/local/myco/upgrade", nil); code != 200 || len(m["restarted"].([]any)) != 0 || slices.Contains(calls, "runner service restart") {
		t.Fatalf("up to date: %d %v %v", code, m, calls)
	}
}
