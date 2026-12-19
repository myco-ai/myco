package console_test

import (
	"bytes"
	"context"
	"encoding/base64"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"log/slog"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/myco-ai/myco/internal/api"
	"github.com/myco-ai/myco/internal/app"
	"github.com/myco-ai/myco/internal/client"
	"github.com/myco-ai/myco/internal/console"
	"github.com/myco-ai/myco/internal/hubserver"
	"github.com/myco-ai/myco/internal/osutil"
	"github.com/myco-ai/myco/internal/testutil"
	"github.com/zalando/go-keyring"
)

const adminToken = "console-test-admin-token-0123456789"

type memSecrets struct {
	mu sync.Mutex
	m  map[string]string
}

func (s *memSecrets) Get(id string) (string, error) {
	s.mu.Lock()
	defer s.mu.Unlock()
	if v, ok := s.m[id]; ok {
		return v, nil
	}
	return "", errors.New("not found")
}
func (s *memSecrets) Set(id, v string) error {
	s.mu.Lock()
	defer s.mu.Unlock()
	s.m[id] = v
	return nil
}
func (s *memSecrets) Delete(id string) error {
	s.mu.Lock()
	defer s.mu.Unlock()
	delete(s.m, id)
	return nil
}

type rig struct {
	t       *testing.T
	hubURL  string
	admin   *client.Client
	app     *httptest.Server
	secrets *memSecrets
	store   string
}

func newRig(t *testing.T) *rig {
	t.Helper()
	h, err := hubserver.Build(hubserver.Options{DBPath: filepath.Join(t.TempDir(), "hub.db"), AdminToken: adminToken,
		ReadStorageSpace: testutil.AmpleDiskSpace, Policy: app.DefaultMessagePolicy(), OnlineWindow: time.Minute, FilesDir: t.TempDir(), Log: slog.New(slog.NewTextHandler(io.Discard, nil))})
	if err != nil {
		t.Fatal(err)
	}
	hs := httptest.NewServer(h.Handler)
	t.Cleanup(func() { hs.Close(); h.Close() })
	admin, _ := client.New(hs.URL, adminToken)
	r := &rig{t: t, hubURL: hs.URL, admin: admin, secrets: &memSecrets{m: map[string]string{}}, store: filepath.Join(t.TempDir(), "app", "hubs.json")}
	b := &console.Backend{Store: console.NewStore(r.store), Secrets: r.secrets, Timeout: 3 * time.Second}
	r.app = httptest.NewServer(b.Handler())
	t.Cleanup(r.app.Close)
	return r
}

func (r *rig) do(method, path string, body any) (int, map[string]any, []byte) {
	r.t.Helper()
	var rd io.Reader
	if body != nil {
		b, _ := json.Marshal(body)
		rd = bytes.NewReader(b)
	}
	req, _ := http.NewRequest(method, r.app.URL+path, rd)
	resp, err := http.DefaultClient.Do(req)
	if err != nil {
		r.t.Fatal(err)
	}
	defer resp.Body.Close()
	raw, _ := io.ReadAll(resp.Body)
	var m map[string]any
	_ = json.Unmarshal(raw, &m)
	return resp.StatusCode, m, raw
}

func (r *rig) consoleToken(name string) string {
	r.t.Helper()
	res, err := r.admin.CreateConsoleToken(context.Background(), name)
	if err != nil {
		r.t.Fatal(err)
	}
	return res.Token
}

func TestBackendManagesHubsAndAgents(t *testing.T) {
	r := newRig(t)
	ctx := context.Background()
	reg, err := r.admin.Register(ctx, api.RegisterRequest{Name: "worker", Description: "old"}, false)
	if err != nil {
		t.Fatal(err)
	}
	if _, err := r.admin.Register(ctx, api.RegisterRequest{Name: "lead"}, false); err != nil {
		t.Fatal(err)
	}

	// No hubs yet: an empty list (App mode with the first-run guide).
	if code, _, raw := r.do("GET", "/app/hubs", nil); code != 200 || strings.TrimSpace(string(raw)) != "[]" {
		t.Fatalf("empty hubs: %d %s", code, raw)
	}

	// Bad input and the wrong kind of token are refused, and nothing is saved.
	if code, m, _ := r.do("POST", "/app/hubs", map[string]string{"name": "x", "url": "ftp://x", "token": "t"}); code != 400 || m["error"] != "invalid_argument" {
		t.Fatalf("bad url: %d %v", code, m)
	}
	if code, m, _ := r.do("POST", "/app/hubs", map[string]string{"name": "x", "url": r.hubURL, "token": reg.Token}); code != 403 || !strings.Contains(m["message"].(string), "agent token") {
		t.Fatalf("agent token: %d %v", code, m)
	}
	if code, m, _ := r.do("POST", "/app/hubs", map[string]string{"name": "x", "url": r.hubURL, "token": app.ConsoleTokenPrefix + "nope"}); code != 401 {
		t.Fatalf("made-up token: %d %v", code, m)
	}
	if len(r.secrets.m) != 0 {
		t.Fatal("a refused hub left a secret behind")
	}

	// Add the hub with a console token: saved in the store, token only in secrets.
	tok := r.consoleToken("test-mac")
	code, m, _ := r.do("POST", "/app/hubs", map[string]string{"name": "Main", "url": r.hubURL + "/", "token": tok})
	if code != 201 || m["name"] != "Main" || m["url"] != r.hubURL {
		t.Fatalf("add hub: %d %v", code, m)
	}
	id := m["id"].(string)
	stored, _ := os.ReadFile(r.store)
	if strings.Contains(string(stored), tok) || r.secrets.m[id] != tok {
		t.Fatalf("token must be in secrets only; store: %s", stored)
	}
	if st, _ := os.Stat(r.store); osutil.UnixPermissions && st.Mode().Perm() != 0o600 {
		t.Fatalf("store mode %v", st.Mode())
	}

	// A second hub that is down: listed with an error, the first still works.
	dead := httptest.NewServer(http.NotFoundHandler())
	deadURL := dead.URL
	dead.Close()
	downTok := r.consoleToken("down")
	if code, _, _ := r.do("POST", "/app/hubs", map[string]string{"name": "Down", "url": deadURL, "token": downTok}); code != 502 {
		t.Fatalf("adding an unreachable hub: %d", code)
	}
	b := &console.Backend{Store: console.NewStore(r.store), Secrets: r.secrets}
	if _, err := b.Store.Add("Down", deadURL); err != nil {
		t.Fatal(err)
	}

	var hubs []console.HubStatus
	_, _, raw := r.do("GET", "/app/hubs", nil)
	if err := json.Unmarshal(raw, &hubs); err != nil || len(hubs) != 2 || !hubs[0].OK || hubs[1].OK || hubs[1].Error == "" {
		t.Fatalf("hubs: %v %s", err, raw)
	}

	var ov struct {
		Hubs []console.HubOverview `json:"hubs"`
	}
	_, _, raw = r.do("GET", "/app/overview", nil)
	if err := json.Unmarshal(raw, &ov); err != nil || len(ov.Hubs) != 2 || !ov.Hubs[0].OK || ov.Hubs[0].Overview.Viewer.Kind != "admin" ||
		len(ov.Hubs[0].Overview.Agents) != 2 || ov.Hubs[1].OK || ov.Hubs[1].Error == "" {
		t.Fatalf("overview: %v %s", err, raw)
	}

	// Agent operations go to the right hub with the console token.
	if code, m, _ := r.do("PUT", "/app/hubs/"+id+"/aliases/helper", map[string]string{"target": "worker"}); code != 200 || m["alias"] == nil {
		t.Fatalf("set alias: %d %v", code, m)
	}
	if code, m, _ := r.do("GET", "/app/hubs/"+id+"/aliases", nil); code != 200 || m["aliases"] == nil {
		t.Fatalf("list aliases: %d %v", code, m)
	}
	if code, m, _ := r.do("DELETE", "/app/hubs/"+id+"/aliases/helper", nil); code != 200 || m["removed"] != true {
		t.Fatalf("remove alias: %d %v", code, m)
	}
	if code, m, _ := r.do("PUT", "/app/hubs/"+id+"/agents/worker/profile", map[string]any{"display_name": "Worker", "description": "new"}); code != 200 || m["display_name"] != "Worker" {
		t.Fatalf("profile: %d %v", code, m)
	}
	if code, m, _ := r.do("PUT", "/app/hubs/"+id+"/agents/worker/allow_from", map[string]any{"allow_from": []string{"lead"}}); code != 200 {
		t.Fatalf("allow_from: %d %v", code, m)
	}
	if code, _, _ := r.do("PUT", "/app/hubs/"+id+"/agents/worker/allow_from", map[string]any{}); code != 400 {
		t.Fatalf("allow_from missing: %d", code)
	}
	// Group and tags: move to another group (the app removes the old one), add a tag.
	r.do("PUT", "/app/hubs/"+id+"/agents/worker/labels", map[string]any{"add": []string{"group=旧"}})
	code, m, _ = r.do("PUT", "/app/hubs/"+id+"/agents/worker/labels", map[string]any{"add": []string{"group=官网改版", "前端"}, "remove": []string{"group=旧"}})
	if code != 200 || fmt.Sprint(m["labels"]) != "[group=官网改版 前端]" {
		t.Fatalf("labels: %d %v", code, m)
	}
	if code, m, _ := r.do("PUT", "/app/hubs/"+id+"/agents/worker/labels", map[string]any{"add": []string{"Bad Tag"}}); code != 400 {
		t.Fatalf("bad label: %d %v", code, m)
	}
	a, err := r.admin.GetAgent(ctx, "worker")
	if err != nil || a.DisplayName != "Worker" || a.Description != "new" || len(a.AllowFrom) != 1 {
		t.Fatalf("agent after edits: %v %+v", err, a)
	}
	if code, m, _ := r.do("POST", "/app/hubs/"+id+"/agents/worker/kick", nil); code != 200 || m["kicked"] != true {
		t.Fatalf("kick: %d %v", code, m)
	}
	wc, _ := client.New(r.hubURL, reg.Token)
	if _, err := wc.Me(ctx); err == nil {
		t.Fatal("kicked agent's token still works")
	}
	if code, m, _ := r.do("GET", "/app/hubs/"+id+"/threads/msg_nope", nil); code != 404 || m["error"] != "not_found" {
		t.Fatalf("hub errors keep their status and shape: %d %v", code, m)
	}
	if code, _, _ := r.do("DELETE", "/app/hubs/"+id+"/agents/worker", nil); code != 200 {
		t.Fatalf("remove agent: %d", code)
	}
	if _, err := r.admin.GetAgent(ctx, "worker"); err == nil {
		t.Fatal("agent not removed")
	}
	if code, _, _ := r.do("POST", "/app/hubs/hub_nope/agents/lead/kick", nil); code != 404 {
		t.Fatalf("unknown hub: %d", code)
	}

	// A revoked console token shows up as an error on that hub.
	toks, _ := r.admin.ListConsoleTokens(ctx)
	for _, ct := range toks {
		if ct.Name == "test-mac" {
			if _, err := r.admin.RevokeConsoleToken(ctx, ct.ID); err != nil {
				t.Fatal(err)
			}
		}
	}
	_, _, raw = r.do("GET", "/app/overview", nil)
	_ = json.Unmarshal(raw, &ov)
	if ov.Hubs[0].OK || ov.Hubs[0].Error == "" {
		t.Fatalf("revoked token must show as an error: %s", raw)
	}

	// Removing a hub deletes its token.
	if code, _, _ := r.do("DELETE", "/app/hubs/"+id, nil); code != 200 {
		t.Fatalf("remove hub: %d", code)
	}
	if _, ok := r.secrets.m[id]; ok {
		t.Fatal("removing a hub left its token in the keychain")
	}
	if code, _, _ := r.do("DELETE", "/app/hubs/"+id, nil); code != 404 {
		t.Fatalf("removing twice: %d", code)
	}
}

func TestKeychainRoundTrip(t *testing.T) {
	keyring.MockInit()
	k := console.Keychain{}
	if err := k.Set("hub_1", "myco_console_x"); err != nil {
		t.Fatal(err)
	}
	if v, err := k.Get("hub_1"); err != nil || v != "myco_console_x" {
		t.Fatalf("get: %q %v", v, err)
	}
	if err := k.Delete("hub_1"); err != nil {
		t.Fatal(err)
	}
	if err := k.Delete("hub_1"); err != nil {
		t.Fatalf("deleting twice must be fine: %v", err)
	}
	if _, err := k.Get("hub_1"); err == nil {
		t.Fatal("deleted token still there")
	}
}

func TestBackendMachinesAndLinks(t *testing.T) {
	r := newRig(t)
	ctx := context.Background()
	reg, err := r.admin.Register(ctx, api.RegisterRequest{Name: "mac-claude", Binding: api.Binding{Harness: "claude", Environment: "alice-mac"}}, false)
	if err != nil {
		t.Fatal(err)
	}
	wc, _ := client.New(r.hubURL, reg.Token)
	if err := wc.ReportMachine(ctx, api.MachineReport{Fingerprint: strings.Repeat("ef", 16), Name: "alice-mac", OS: "darwin"}); err != nil {
		t.Fatal(err)
	}
	ms, err := r.admin.Machines(ctx)
	if err != nil || len(ms) != 1 {
		t.Fatalf("machines: %v %+v", err, ms)
	}
	code, m, _ := r.do("POST", "/app/hubs", map[string]string{"name": "Main", "url": r.hubURL, "token": r.consoleToken("t")})
	if code != 201 {
		t.Fatalf("add hub: %d %v", code, m)
	}
	id := m["id"].(string)

	if code, m, _ := r.do("PATCH", "/app/hubs/"+id+"/machines/"+ms[0].ID, map[string]string{"name": "Alice 的 Mac"}); code != 200 || m["name"] != "Alice 的 Mac" {
		t.Fatalf("rename: %d %v", code, m)
	}
	// No machine node on it: the hub's reason and suggestion come through.
	if code, m, _ := r.do("POST", "/app/hubs/"+id+"/machines/"+ms[0].ID+"/spawn", map[string]string{"cli": "claude", "dir": "~/code"}); code != 409 || m["error"] != "invalid_state" || m["suggestion"] == nil {
		t.Fatalf("spawn without a machine node: %d %v", code, m)
	}
	code, m, _ = r.do("POST", "/app/hubs/"+id+"/links", map[string]any{})
	if code != 200 || !strings.Contains(m["join_url"].(string), "/j/") || !strings.HasPrefix(m["command"].(string), "curl -fsSL ") {
		t.Fatalf("links: %d %v", code, m)
	}
	if strings.Contains(m["command"].(string), "shell=1") || m["allow_shell"] != false {
		t.Fatalf("a link lets nothing open a terminal unless asked: %v", m)
	}
	// Asked: the command carries ?shell=1, so the computer that runs it
	// allows terminals too (its own choice, made by running it there).
	code, m, _ = r.do("POST", "/app/hubs/"+id+"/links", map[string]any{"allow_shell": true})
	if code != 200 || m["command"] != "curl -fsSL '"+m["join_url"].(string)+"?shell=1' | bash" ||
		m["ps_command"] != "irm '"+m["join_url"].(string)+"?format=ps1&shell=1' | iex" || m["allow_shell"] != true {
		t.Fatalf("links with allow_shell: %d %v", code, m)
	}
	// A shell-node link: run in a folder there, that folder becomes a
	// computer for the agents named; it needs no ?shell=1, and names them.
	if code, m, _ := r.do("POST", "/app/hubs/"+id+"/links", map[string]any{"shell_node": true}); code != 400 || m["error"] != "invalid_argument" {
		t.Fatalf("shell node without allow_from: %d %v", code, m)
	}
	code, m, _ = r.do("POST", "/app/hubs/"+id+"/links", map[string]any{"shell_node": true, "allow_shell": true, "allow_from": []string{"backend"}})
	if code != 200 || m["shell_node"] != true || m["command"] != "curl -fsSL "+m["join_url"].(string)+" | bash" ||
		m["ps_command"] != "irm '"+m["join_url"].(string)+"?format=ps1' | iex" || m["allow_shell"] != false {
		t.Fatalf("shell-node link: %d %v", code, m)
	}
	resp, err := http.Get(m["join_url"].(string) + "?format=sh")
	if err != nil {
		t.Fatal(err)
	}
	script, _ := io.ReadAll(resp.Body)
	resp.Body.Close()
	if !strings.Contains(string(script), `--workdir "$PWD"`) {
		t.Fatalf("the shell-node link's script does not use the folder it runs in:\n%s", script)
	}
	if code, m, _ := r.do("DELETE", "/app/hubs/"+id+"/machines/"+ms[0].ID+"?dry_run=true", nil); code != 200 || m["dry_run"] != true {
		t.Fatalf("remove machine preview: %d %v", code, m)
	}
	if code, m, _ := r.do("DELETE", "/app/hubs/"+id+"/machines/"+ms[0].ID, nil); code != 200 || m["dry_run"] != false || m["removed"] == nil {
		t.Fatalf("remove machine: %d %v", code, m)
	}
}

// A hub from before the recent list answers 404: the app falls back to the
// conversations list instead of showing an error.
func TestRecentFallsBackOnOldHub(t *testing.T) {
	old := httptest.NewServer(http.NotFoundHandler())
	t.Cleanup(old.Close)
	r := newRig(t)
	h, err := console.NewStore(r.store).Add("old hub", old.URL)
	if err != nil {
		t.Fatal(err)
	}
	r.secrets.m[h.ID] = "myco_console_x"
	code, m, raw := r.do("GET", "/app/hubs/"+h.ID+"/recent", nil)
	if code != 200 || m["fallback"] != true {
		t.Fatalf("old hub: %d %s", code, raw)
	}
}

// The recent list through the app: a shell command that failed shows as
// failed, while the hub only knows the task was answered.
func TestRecentThroughTheApp(t *testing.T) {
	r := newRig(t)
	ctx := context.Background()
	reg := func(name, harness string, allow ...string) *client.Client {
		res, err := r.admin.Register(ctx, api.RegisterRequest{Name: name, AllowFrom: allow, Binding: api.Binding{Harness: harness, SessionID: "s-" + name}}, false)
		if err != nil {
			t.Fatal(err)
		}
		c, _ := client.New(r.hubURL, res.Token)
		return c
	}
	lead := reg("lead", "claude")
	box := reg("box", "exec", "lead")
	m, err := lead.Send(ctx, api.SendRequest{To: "box", Body: "go vet ./..."}, false)
	if err != nil {
		t.Fatal(err)
	}
	box.Pull(ctx, 1, 0)
	box.Reply(ctx, m.Message.ID, `{"exit_code":1,"stderr":"vet: bad"}`, false)

	code, h, _ := r.do("POST", "/app/hubs", map[string]string{"name": "Main", "url": r.hubURL, "token": r.consoleToken("test-mac")})
	if code != 201 {
		t.Fatalf("add hub: %d %v", code, h)
	}
	var out console.RecentResponse
	_, _, raw := r.do("GET", "/app/hubs/"+h["id"].(string)+"/recent", nil)
	if err := json.Unmarshal(raw, &out); err != nil || out.Fallback || len(out.Items) != 1 {
		t.Fatalf("recent: %v %s", err, raw)
	}
	if it := out.Items[0]; it.Kind != "pair" || it.Other != "lead" || it.Node != "box" || it.State != "failed" {
		t.Fatalf("row: %+v", it)
	}
}

// A file pasted or attached in the app: uploaded through the app, then
// sent with the task; the agent can download it.
func TestAttachFromTheApp(t *testing.T) {
	r := newRig(t)
	ctx := context.Background()
	res, err := r.admin.Register(ctx, api.RegisterRequest{Name: "lead", Binding: api.Binding{Harness: "claude", SessionID: "s-lead"}}, false)
	if err != nil {
		t.Fatal(err)
	}
	lead, _ := client.New(r.hubURL, res.Token)
	code, h, _ := r.do("POST", "/app/hubs", map[string]string{"name": "Main", "url": r.hubURL, "token": r.consoleToken("test-mac")})
	if code != 201 {
		t.Fatalf("add hub: %d %v", code, h)
	}
	id := h["id"].(string)

	req, _ := http.NewRequest("POST", r.app.URL+"/app/hubs/"+id+"/files?name=notes.txt", strings.NewReader("hello from the app"))
	req.Header.Set("Content-Type", "text/plain")
	resp, err := http.DefaultClient.Do(req)
	if err != nil {
		t.Fatal(err)
	}
	var f api.File
	_ = json.NewDecoder(resp.Body).Decode(&f)
	resp.Body.Close()
	if resp.StatusCode != 201 || f.ID == "" || f.Name != "notes.txt" || f.Size != 18 {
		t.Fatalf("upload: %d %+v", resp.StatusCode, f)
	}

	code, m, raw := r.do("POST", "/app/hubs/"+id+"/messages", map[string]any{"to": "lead", "body": "看一下", "attachments": []string{f.ID}})
	if code != 201 || len(m["attachments"].([]any)) != 1 {
		t.Fatalf("send with attachment: %d %s", code, raw)
	}
	dir := t.TempDir()
	if _, path, err := lead.DownloadFile(ctx, f.ID, dir); err != nil {
		t.Fatalf("agent download: %v", err)
	} else if b, _ := os.ReadFile(path); string(b) != "hello from the app" {
		t.Fatalf("downloaded %q", b)
	}

	// The app reads it back: a text file only as a download, never shown
	// in its page; a picture in place.
	get := func(fid, q string) (*http.Response, string) {
		t.Helper()
		resp, err := http.Get(r.app.URL + "/app/hubs/" + id + "/files/" + fid + q)
		if err != nil {
			t.Fatal(err)
		}
		defer resp.Body.Close()
		b, _ := io.ReadAll(resp.Body)
		return resp, string(b)
	}
	resp2, body := get(f.ID, "")
	if resp2.StatusCode != 200 || body != "hello from the app" || resp2.Header.Get("Content-Type") != "application/octet-stream" ||
		!strings.HasPrefix(resp2.Header.Get("Content-Disposition"), "attachment") {
		t.Fatalf("app read of a text file: %d %q %v", resp2.StatusCode, body, resp2.Header)
	}
	req, _ = http.NewRequest("POST", r.app.URL+"/app/hubs/"+id+"/files?name=shot.png", strings.NewReader("\x89PNG fake"))
	req.Header.Set("Content-Type", "image/png")
	resp, err = http.DefaultClient.Do(req)
	if err != nil {
		t.Fatal(err)
	}
	var img api.File
	_ = json.NewDecoder(resp.Body).Decode(&img)
	resp.Body.Close()
	resp2, body = get(img.ID, "")
	if resp2.StatusCode != 200 || resp2.Header.Get("Content-Type") != "image/png" || !strings.HasPrefix(resp2.Header.Get("Content-Disposition"), "inline") {
		t.Fatalf("app read of a picture: %d %q %v", resp2.StatusCode, body, resp2.Header)
	}
	if resp2, _ = get(img.ID, "?download=1"); !strings.HasPrefix(resp2.Header.Get("Content-Disposition"), "attachment") {
		t.Fatalf("a picture asked for as a download: %v", resp2.Header)
	}
	// Asked for as text (a preview in the app): plain text, never a page;
	// a file that is not text says so.
	if resp2, body = get(f.ID, "?as=text"); resp2.StatusCode != 200 || body != "hello from the app" ||
		resp2.Header.Get("Content-Type") != "text/plain; charset=utf-8" || resp2.Header.Get("X-Content-Type-Options") != "nosniff" {
		t.Fatalf("a text file as text: %d %q %v", resp2.StatusCode, body, resp2.Header)
	}
	if resp2, _ = get(img.ID, "?as=text"); resp2.StatusCode != http.StatusUnsupportedMediaType {
		t.Fatalf("a picture as text: %d", resp2.StatusCode)
	}
	// A video plays in the app's own player: inline under its video type
	// (named .mp4, sent without a type), and in byte ranges (WebKit plays
	// an mp4 only so, and seeks so); asked for as a download, a download.
	clip := "0123456789abcdefghij"
	req, _ = http.NewRequest("POST", r.app.URL+"/app/hubs/"+id+"/files?name=G2.mp4", strings.NewReader(clip))
	req.Header.Set("Content-Type", "application/octet-stream")
	resp, err = http.DefaultClient.Do(req)
	if err != nil {
		t.Fatal(err)
	}
	var vid api.File
	_ = json.NewDecoder(resp.Body).Decode(&vid)
	resp.Body.Close()
	resp2, body = get(vid.ID, "")
	if resp2.StatusCode != 200 || body != clip || resp2.Header.Get("Content-Type") != "video/mp4" ||
		!strings.HasPrefix(resp2.Header.Get("Content-Disposition"), "inline") || resp2.Header.Get("Accept-Ranges") != "bytes" {
		t.Fatalf("app read of a video: %d %q %v", resp2.StatusCode, body, resp2.Header)
	}
	req, _ = http.NewRequest("GET", r.app.URL+"/app/hubs/"+id+"/files/"+vid.ID, nil)
	req.Header.Set("Range", "bytes=10-14")
	resp, err = http.DefaultClient.Do(req)
	if err != nil {
		t.Fatal(err)
	}
	part, _ := io.ReadAll(resp.Body)
	resp.Body.Close()
	if resp.StatusCode != http.StatusPartialContent || string(part) != "abcde" || resp.Header.Get("Content-Range") != "bytes 10-14/20" {
		t.Fatalf("a range of a video: %d %q %v", resp.StatusCode, part, resp.Header)
	}
	if resp2, _ = get(vid.ID, "?download=1"); resp2.Header.Get("Content-Type") != "application/octet-stream" || !strings.HasPrefix(resp2.Header.Get("Content-Disposition"), "attachment") {
		t.Fatalf("a video asked for as a download: %v", resp2.Header)
	}
	if resp2, _ = get("f_nope", ""); resp2.StatusCode != 404 {
		t.Fatalf("unknown file: %d", resp2.StatusCode)
	}
}

func TestAvatarFromTheApp(t *testing.T) {
	r := newRig(t)
	ctx := context.Background()
	if _, err := r.admin.Register(ctx, api.RegisterRequest{Name: "lead", Binding: api.Binding{Harness: "claude", SessionID: "s-lead"}}, false); err != nil {
		t.Fatal(err)
	}
	code, h, _ := r.do("POST", "/app/hubs", map[string]string{"name": "Main", "url": r.hubURL, "token": r.consoleToken("test-mac")})
	if code != 201 {
		t.Fatalf("add hub: %d %v", code, h)
	}
	id := h["id"].(string)

	png := append([]byte("\x89PNG\r\n\x1a\n"), make([]byte, 32)...)
	code, a, raw := r.do("PUT", "/app/hubs/"+id+"/agents/lead/profile", map[string]any{"avatar": "data:image/png;base64," + base64.StdEncoding.EncodeToString(png)})
	word, _ := a["avatar"].(string)
	if code != 200 || !strings.HasPrefix(word, "pic:") {
		t.Fatalf("set picture: %d %s", code, raw)
	}
	resp, err := http.Get(r.app.URL + "/app/hubs/" + id + "/agents/lead/avatar?v=" + word)
	if err != nil {
		t.Fatal(err)
	}
	got, _ := io.ReadAll(resp.Body)
	resp.Body.Close()
	if resp.StatusCode != 200 || !bytes.Equal(got, png) || resp.Header.Get("Content-Type") != "image/png" ||
		!strings.Contains(resp.Header.Get("Cache-Control"), "immutable") {
		t.Fatalf("avatar: %d %v", resp.StatusCode, resp.Header)
	}

	if code, a, raw = r.do("PUT", "/app/hubs/"+id+"/agents/lead/profile", map[string]any{"avatar": "look:c2-p0-f1-s0"}); code != 200 || a["avatar"] != "look:c2-p0-f1-s0" {
		t.Fatalf("set look: %d %s", code, raw)
	}
	resp, err = http.Get(r.app.URL + "/app/hubs/" + id + "/agents/lead/avatar")
	if err != nil {
		t.Fatal(err)
	}
	resp.Body.Close()
	if resp.StatusCode != 404 {
		t.Fatalf("no picture: %d", resp.StatusCode)
	}
}

// Speech to text from the desktop app: the system's voice typing in the
// app's language (Windows), or the app listening itself (macOS), whose text
// the page asks for as it grows; a browser has neither.
func TestDictation(t *testing.T) {
	r := newRig(t)
	if code, m, _ := r.do("GET", "/app/info", nil); code != 200 || m["dictation"] != false {
		t.Fatalf("no dictation in a browser: %d %v", code, m)
	}
	if code, _, _ := r.do("POST", "/app/dictation", map[string]string{"lang": "zh-CN"}); code != 404 {
		t.Fatalf("dictation without one: %d", code)
	}

	// System voice typing, in the language asked for.
	var langs []string
	b := &console.Backend{Store: console.NewStore(r.store), Secrets: r.secrets, Dictate: func(lang string) error { langs = append(langs, lang); return nil }}
	r.app.Config.Handler = b.Handler()
	if code, m, _ := r.do("GET", "/app/info", nil); code != 200 || m["dictation"] != true {
		t.Fatalf("the app says it has dictation: %d %v", code, m)
	}
	if code, m, _ := r.do("POST", "/app/dictation", map[string]string{"lang": "en-US"}); code != 200 || m["mode"] != "system" || len(langs) != 1 || langs[0] != "en-US" {
		t.Fatalf("voice typing: %d %v %v", code, m, langs)
	}

	// The app listening: text as it grows, then the end; stop stops.
	var heard *console.Hearing
	stopped := 0
	b = &console.Backend{Store: console.NewStore(r.store), Secrets: r.secrets, Listen: func(lang string, h *console.Hearing) (func(), error) {
		if lang != "zh-CN" {
			t.Errorf("listening in %q", lang)
		}
		heard = h
		return func() { stopped++ }, nil
	}}
	r.app.Config.Handler = b.Handler()
	code, m, raw := r.do("POST", "/app/dictation", map[string]string{"lang": "zh-CN"})
	id, _ := m["id"].(string)
	if code != 200 || m["mode"] != "listen" || id == "" {
		t.Fatalf("listen: %d %s", code, raw)
	}
	go func() {
		time.Sleep(50 * time.Millisecond)
		heard.Heard("你好", false)
	}()
	if code, m, raw := r.do("GET", "/app/dictation/"+id+"?seq=0", nil); code != 200 || m["text"] != "你好" || m["done"] == true {
		t.Fatalf("the first words: %d %s", code, raw)
	}
	if code, _, _ := r.do("DELETE", "/app/dictation/"+id, nil); code != 204 || stopped != 1 {
		t.Fatalf("stop: %d, stopped %d", code, stopped)
	}
	heard.Heard("你好，世界", true)
	heard.End("")
	if code, m, raw := r.do("GET", "/app/dictation/"+id+"?seq=1", nil); code != 200 || m["text"] != "你好，世界" || m["done"] != true {
		t.Fatalf("the last words and the end: %d %s", code, raw)
	}
	if code, _, _ := r.do("GET", "/app/dictation/nope", nil); code != 404 {
		t.Fatalf("unknown listening: %d", code)
	}
}

// The App's automations page goes to the hub as the person signed in: a
// schedule with a webhook is made (its secret shown once), listed, run now
// (a task from them, marked), changed, and removed.
func TestBackendAutomations(t *testing.T) {
	r := newRig(t)
	ctx := context.Background()
	if _, err := r.admin.Register(ctx, api.RegisterRequest{Name: "worker"}, false); err != nil {
		t.Fatal(err)
	}
	code, m, _ := r.do("POST", "/app/hubs", map[string]string{"name": "Main", "url": r.hubURL, "token": r.consoleToken("test-mac")})
	if code != 201 {
		t.Fatalf("add hub: %d %v", code, m)
	}
	base := "/app/hubs/" + m["id"].(string) + "/automations"
	code, m, raw := r.do("POST", base, map[string]any{"name": "Morning", "to": "worker", "body": "sum up: {{payload}}",
		"schedule": map[string]string{"cron": "0 9 * * 1-5", "tz": "Asia/Shanghai"}, "webhook": true, "skip_if_busy": true, "enabled": true})
	if code != 201 || m["webhook_secret"] == nil || m["webhook_secret"] == "" {
		t.Fatalf("create: %d %s", code, raw)
	}
	a := m["automation"].(map[string]any)
	id := a["id"].(string)
	if a["next_run_at"] == nil || !strings.Contains(a["webhook_url"].(string), "/hooks/"+id) {
		t.Fatalf("automation: %s", raw)
	}
	if code, _, raw := r.do("GET", base, nil); code != 200 || !strings.Contains(string(raw), `"name":"Morning"`) || strings.Contains(string(raw), "whk_") {
		t.Fatalf("list (and never the secret again): %d %s", code, raw)
	}
	if code, m, raw := r.do("POST", base+"/"+id+"/run", map[string]any{}); code != 201 || m["outcome"] != "sent" || m["message_id"] == "" {
		t.Fatalf("run now: %d %s", code, raw)
	}
	if code, m, raw := r.do("PATCH", base+"/"+id, map[string]any{"enabled": false}); code != 200 || m["automation"].(map[string]any)["enabled"] != false {
		t.Fatalf("pause: %d %s", code, raw)
	}
	if code, _, raw := r.do("GET", base+"/"+id, nil); code != 200 || !strings.Contains(string(raw), `"trigger":"manual"`) {
		t.Fatalf("detail with runs: %d %s", code, raw)
	}
	if code, _, _ := r.do("DELETE", base+"/"+id, nil); code != 204 {
		t.Fatalf("delete: %d", code)
	}
	if code, _, _ := r.do("GET", base+"/"+id, nil); code != 404 {
		t.Fatalf("gone: %d", code)
	}
}

// 「换一个来接着做」 from the App: a one-time command is made, the handover
// waits for it, another session takes the node over with it, and the
// handover is done; the hub's own errors come through as they are.
func TestBackendHandovers(t *testing.T) {
	r := newRig(t)
	ctx := context.Background()
	if _, err := r.admin.Register(ctx, api.RegisterRequest{Name: "worker", Binding: api.Binding{Harness: "claude", SessionID: "s-old", Workdir: "/w"}}, false); err != nil {
		t.Fatal(err)
	}
	code, m, _ := r.do("POST", "/app/hubs", map[string]string{"name": "Main", "url": r.hubURL, "token": r.consoleToken("test-mac")})
	if code != 201 {
		t.Fatalf("add hub: %d %v", code, m)
	}
	base := "/app/hubs/" + m["id"].(string) + "/agents/worker"
	code, m, raw := r.do("POST", base+"/handover-link", map[string]any{"note": "new account"})
	if code != 201 || !strings.Contains(m["url"].(string), "/h/myco_takeover_") || !strings.Contains(m["command"].(string), "curl") {
		t.Fatalf("link: %d %s", code, raw)
	}
	url := m["url"].(string)
	if code, _, raw := r.do("GET", base+"/handovers", nil); code != 200 || !strings.Contains(string(raw), `"state":"waiting"`) || strings.Contains(string(raw), "myco_takeover_") {
		t.Fatalf("list while waiting (never the token): %d %s", code, raw)
	}
	anon, _ := client.New(r.hubURL, "")
	if _, err := anon.TakeOver(ctx, api.TakeOverRequest{Token: url[strings.LastIndex(url, "/")+1:], Binding: api.Binding{Harness: "codex", SessionID: "s-new"}}); err != nil {
		t.Fatal(err)
	}
	if code, _, raw := r.do("GET", base+"/handovers", nil); code != 200 || !strings.Contains(string(raw), `"state":"done"`) || !strings.Contains(string(raw), `"note":"new account"`) {
		t.Fatalf("list once taken: %d %s", code, raw)
	}
	if code, m, raw := r.do("POST", base+"/handover", map[string]any{"machine": "nowhere", "cli": "codex"}); code != 404 || m["error"] != "not_found" {
		t.Fatalf("an unknown computer is the hub's error: %d %s", code, raw)
	}
}
