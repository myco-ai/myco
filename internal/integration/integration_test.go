// Package integration exercises a real hub over HTTP: SQLite on disk, the
// HTTP API, the Go client and the CLI (including `runner start` with the
// shell and exec harnesses), all in one process. Unlike the unit tests, the
// pieces are only wired together the way `myco hub serve` and the CLI wire
// them, so these tests pin down behaviour across layers: restarts, leases,
// concurrent pulls, allow-lists, broadcasts and attachments.
package integration_test

import (
	"bytes"
	"context"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"fmt"
	"github.com/myco-ai/myco/internal/release"
	"image"
	"image/png"
	"io"
	"log/slog"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"runtime"
	"strings"
	"sync"
	"sync/atomic"
	"testing"
	"time"

	"github.com/myco-ai/myco/internal/api"
	"github.com/myco-ai/myco/internal/app"
	"github.com/myco-ai/myco/internal/cli"
	"github.com/myco-ai/myco/internal/client"
	"github.com/myco-ai/myco/internal/config"
	"github.com/myco-ai/myco/internal/harness"
	"github.com/myco-ai/myco/internal/hubserver"
	"github.com/myco-ai/myco/internal/infra/sqlite"
	"github.com/myco-ai/myco/internal/osutil"
	"github.com/myco-ai/myco/internal/testutil"
)

const adminToken = "integration-admin-token-0123456789"

// hub is one running hub process (handler + HTTP server) on a DB file.
type hub struct {
	t   *testing.T
	db  string
	url string
	srv *httptest.Server
	h   *hubserver.Hub
	// rewrite, when set, may change a request before the hub sees it
	// (to play an older client that the test cannot run).
	rewrite atomic.Pointer[func(*http.Request)]
}

func startHub(t *testing.T, db string, p app.MessagePolicy) *hub {
	t.Helper()
	return startHubWithClock(t, db, p, nil)
}

func startHubWithClock(t *testing.T, db string, p app.MessagePolicy, clock app.Clock) *hub {
	t.Helper()
	// Service tests use small fixtures; explicit cross-repository acceptance
	// uses the pinned real app bundles in the separate checkout.
	official := testutil.OfficialDir(t)
	if os.Getenv("APPS_TEST_ROOT") != "" {
		official = filepath.Join(testutil.AppsRoot(t), "dist", "official")
	}
	seedDatabase(t, db)
	started := time.Now()
	h, err := hubserver.Build(hubserver.Options{DBPath: db, AdminToken: adminToken, ReadStorageSpace: testutil.AmpleDiskSpace, Policy: p, OfficialDir: official,
		OnlineWindow: time.Minute, Clock: clock, Log: slog.New(slog.NewTextHandler(io.Discard, nil))})
	if err != nil {
		t.Fatal(err)
	}
	t.Logf("Hub build: %s", time.Since(started))
	x := &hub{t: t, db: db, h: h}
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if f := x.rewrite.Load(); f != nil {
			(*f)(r)
		}
		h.Handler.ServeHTTP(w, r)
	}))
	x.url, x.srv = srv.URL, srv
	t.Cleanup(x.stop)
	return x
}

// stop shuts the hub down (idempotent), like killing `myco hub serve`.
func (x *hub) stop() {
	if x.srv != nil {
		x.srv.Close()
		if err := x.h.Close(); err != nil {
			x.t.Errorf("close Hub: %v", err)
		}
		x.srv = nil
	}
}

func (x *hub) admin() *client.Client { return x.client(adminToken) }

func (x *hub) client(token string) *client.Client {
	x.t.Helper()
	c, err := client.New(x.url, token)
	if err != nil {
		x.t.Fatal(err)
	}
	return c
}

// register creates an agent and returns its token.
func (x *hub) register(req api.RegisterRequest) string {
	x.t.Helper()
	out, err := x.admin().Register(context.Background(), req, false)
	if err != nil {
		x.t.Fatalf("register %s: %v", req.Name, err)
	}
	return out.Token
}

func policy(lease time.Duration, attempts int) app.MessagePolicy {
	p := app.DefaultMessagePolicy()
	p.Lease, p.MaxAttempts = lease, attempts
	return p
}

func ctx(t *testing.T) context.Context {
	c, cancel := context.WithTimeout(context.Background(), 30*time.Second)
	t.Cleanup(cancel)
	return c
}

// A hub restart keeps agents, tokens and queued work; a message that was
// pulled but never acknowledged before the crash is delivered again.
func TestRestartKeepsStateAndRedeliversUnacked(t *testing.T) {
	c := ctx(t)
	db := filepath.Join(t.TempDir(), "hub.db")
	// The lease is long enough to outlast a restart on a slow machine; the
	// test waits for its real end, not a guess.
	const lease = 2 * time.Second
	h1 := startHub(t, db, policy(lease, 5))
	aliceTok := h1.register(api.RegisterRequest{Name: "alice"})
	bobTok := h1.register(api.RegisterRequest{Name: "bob"})

	sent, err := h1.client(aliceTok).Send(c, api.SendRequest{To: "bob", Body: "survive the restart"}, false)
	if err != nil {
		t.Fatal(err)
	}
	got, err := h1.client(bobTok).Pull(c, 10, 0)
	if err != nil || len(got) != 1 || got[0].ID != sent.Message.ID {
		t.Fatalf("first pull: %v %+v", err, got)
	}
	leaseEnd := time.Now().Add(lease)
	if got[0].LeaseUntil != nil {
		leaseEnd = *got[0].LeaseUntil
	}
	h1.stop() // crash before bob acks

	h2 := startHub(t, db, policy(lease, 5))
	bob := h2.client(bobTok)
	if _, err := bob.Me(c); err != nil {
		t.Fatalf("token lost across restart: %v", err)
	}
	// Only meaningful while the lease clearly has not run out yet.
	var early []api.Message
	if before := time.Now(); before.Before(leaseEnd.Add(-200 * time.Millisecond)) {
		early, _ = bob.Pull(c, 10, 0)
		if len(early) != 0 && time.Now().Before(leaseEnd) {
			t.Fatalf("redelivered before the lease expired: %+v", early)
		}
	} else {
		t.Logf("restart took past the lease (%s late); not checking early redelivery", before.Sub(leaseEnd))
	}
	if got = early; len(got) == 0 {
		time.Sleep(time.Until(leaseEnd) + 100*time.Millisecond)
		got, err = bob.Pull(c, 10, 0)
	}
	if err != nil || len(got) != 1 || got[0].ID != sent.Message.ID || got[0].Attempts != 2 {
		t.Fatalf("redelivery after restart: %v %+v", err, got)
	}
	if _, err := bob.Reply(c, got[0].ID, "made it", false); err != nil {
		t.Fatal(err)
	}
	reply, err := h2.client(aliceTok).WaitReply(c, sent.Message.ID, 5*time.Second)
	if err != nil || reply == nil || reply.Body != "made it" {
		t.Fatalf("reply after restart: %v %+v", err, reply)
	}
}

// Many concurrent long-polls on one inbox never hand the same message out twice.
func TestConcurrentPullsNeverDoubleDeliver(t *testing.T) {
	c := ctx(t)
	h := startHub(t, filepath.Join(t.TempDir(), "hub.db"), policy(time.Minute, 5))
	sender := h.client(h.register(api.RegisterRequest{Name: "sender"}))
	workerTok := h.register(api.RegisterRequest{Name: "worker"})
	const n = 60
	for i := 0; i < n; i++ {
		if _, err := sender.Send(c, api.SendRequest{To: "worker", Type: "note", Body: fmt.Sprint(i)}, false); err != nil {
			t.Fatal(err)
		}
	}
	var (
		mu   sync.Mutex
		seen = map[string]int{}
		wg   sync.WaitGroup
	)
	for g := 0; g < 8; g++ {
		wg.Add(1)
		go func() {
			defer wg.Done()
			w := h.client(workerTok)
			for {
				msgs, err := w.Pull(c, 3, 200*time.Millisecond)
				if err != nil {
					t.Error(err)
					return
				}
				if len(msgs) == 0 {
					return
				}
				mu.Lock()
				for _, m := range msgs {
					seen[m.ID]++
				}
				mu.Unlock()
			}
		}()
	}
	wg.Wait()
	if len(seen) != n {
		t.Fatalf("got %d distinct messages, want %d", len(seen), n)
	}
	for id, k := range seen {
		if k != 1 {
			t.Errorf("%s delivered %d times", id, k)
		}
	}
}

// A message that keeps being pulled without an ack is failed after
// MaxAttempts deliveries instead of bouncing forever.
func TestUnackedMessageFailsAfterMaxAttempts(t *testing.T) {
	c := ctx(t)
	h := startHub(t, filepath.Join(t.TempDir(), "hub.db"), policy(80*time.Millisecond, 2))
	alice := h.client(h.register(api.RegisterRequest{Name: "alice"}))
	bob := h.client(h.register(api.RegisterRequest{Name: "bob"}))
	sent, err := alice.Send(c, api.SendRequest{To: "bob", Body: "never acked"}, false)
	if err != nil {
		t.Fatal(err)
	}
	for attempt := 1; attempt <= 2; attempt++ {
		got, err := bob.Pull(c, 1, 0)
		if err != nil || len(got) != 1 || got[0].Attempts != attempt {
			t.Fatalf("attempt %d: %v %+v", attempt, err, got)
		}
		time.Sleep(120 * time.Millisecond)
	}
	if got, _ := bob.Pull(c, 1, 0); len(got) != 0 {
		t.Fatalf("delivered a third time: %+v", got)
	}
	m, err := alice.GetMessage(c, sent.Message.ID)
	if err != nil || m.Status != "failed" {
		t.Fatalf("status after exhausting attempts: %v %+v", err, m)
	}
}

// Broadcast fans out by label selector and tracks every reply.
func TestBroadcastFansOutAndCollectsReplies(t *testing.T) {
	c := ctx(t)
	h := startHub(t, filepath.Join(t.TempDir(), "hub.db"), app.DefaultMessagePolicy())
	lead := h.client(h.register(api.RegisterRequest{Name: "lead"}))
	toks := map[string]string{}
	for _, n := range []string{"r1", "r2", "r3"} {
		toks[n] = h.register(api.RegisterRequest{Name: n, Labels: []string{"group=review"}})
	}
	h.register(api.RegisterRequest{Name: "other", Labels: []string{"group=ops"}})

	bc, err := lead.Broadcast(c, api.BroadcastRequest{Selector: "group=review", Body: "status?"}, false)
	if err != nil {
		t.Fatal(err)
	}
	for n, tok := range toks {
		w := h.client(tok)
		msgs, err := w.Pull(c, 5, 0)
		if err != nil || len(msgs) != 1 || msgs[0].BroadcastID != bc.BroadcastID {
			t.Fatalf("%s: %v %+v", n, err, msgs)
		}
		if _, err := w.Reply(c, msgs[0].ID, "ok from "+n, false); err != nil {
			t.Fatal(err)
		}
	}
	if msgs, _ := h.client(h.register(api.RegisterRequest{Name: "other", RotateToken: true})).Pull(c, 5, 0); len(msgs) != 0 {
		t.Fatalf("agent outside the selector got the broadcast: %+v", msgs)
	}
	st, err := lead.BroadcastStatus(c, bc.BroadcastID, false)
	if err != nil || st.Total != 3 || st.Answered != 3 {
		t.Fatalf("broadcast status: %v %+v", err, st)
	}
}

// Attachments: the recipient downloads exactly the uploaded bytes; an agent
// that is neither uploader nor recipient cannot.
func TestAttachmentsRoundTripAndStayPrivate(t *testing.T) {
	c := ctx(t)
	h := startHub(t, filepath.Join(t.TempDir(), "hub.db"), app.DefaultMessagePolicy())
	alice := h.client(h.register(api.RegisterRequest{Name: "alice"}))
	bob := h.client(h.register(api.RegisterRequest{Name: "bob"}))
	eve := h.client(h.register(api.RegisterRequest{Name: "eve"}))

	dir := t.TempDir()
	content := bytes.Repeat([]byte("myco attachment\n"), 4096)
	src := filepath.Join(dir, "report.txt")
	if err := os.WriteFile(src, content, 0o600); err != nil {
		t.Fatal(err)
	}
	f, err := alice.UploadFile(c, src)
	if err != nil {
		t.Fatal(err)
	}
	sum := sha256.Sum256(content)
	if f.SHA256 != hex.EncodeToString(sum[:]) {
		t.Fatalf("hub sha256 %s", f.SHA256)
	}
	if _, err := alice.Send(c, api.SendRequest{To: "bob", Type: "note", Body: "see attached", Attachments: []string{f.ID}}, false); err != nil {
		t.Fatal(err)
	}
	got, path, err := bob.DownloadFile(c, f.ID, filepath.Join(dir, "bob"))
	if err != nil || got.ID != f.ID {
		t.Fatalf("bob download: %v", err)
	}
	if b, _ := os.ReadFile(path); !bytes.Equal(b, content) {
		t.Fatalf("downloaded %d bytes, want %d identical", len(b), len(content))
	}
	_, _, err = eve.DownloadFile(c, f.ID, filepath.Join(dir, "eve"))
	if e, ok := client.AsError(err); !ok || (e.Code != "permission_denied" && e.Code != "not_found") {
		t.Fatalf("eve downloaded someone else's attachment: %v", err)
	}
}

// --- CLI-level tests: the same entry point as the binary -------------------

// cliEnv runs `myco` in-process as one identity.
type cliEnv struct {
	t   *testing.T
	env map[string]string
}

func newCLI(t *testing.T, h *hub, cfg string) *cliEnv {
	return &cliEnv{t: t, env: map[string]string{"MYCO_HUB": h.url, "MYCO_CONFIG": cfg, "MYCO_ADMIN_TOKEN": adminToken,
		"MYCO_FORMAT": "json", "PATH": os.Getenv("PATH"), "HOME": os.Getenv("HOME")}}
}

func (e *cliEnv) run(c context.Context, args ...string) (int, string, string) {
	var out, errb bytes.Buffer
	code := cli.Run(c, args, strings.NewReader(""), &out, &errb, func(k string) string { return e.env[k] }, false)
	return code, out.String(), errb.String()
}

func (e *cliEnv) must(c context.Context, args ...string) string {
	e.t.Helper()
	code, out, errb := e.run(c, args...)
	if code != 0 {
		e.t.Fatalf("myco %s: exit %d\n%s%s", strings.Join(args, " "), code, out, errb)
	}
	return out
}

// isolatedHome points HOME at a temp dir: the runner keeps state, sessions
// and attachments under ~/.myco.
func isolatedHome(t *testing.T) string {
	home := testutil.TempDir(t)
	testutil.SetHome(t, home)
	return home
}

// A shell-harness runner turns a task into a reply: the full path a real
// agent takes (pull, lease, ack, run the CLI, reply) with a deterministic CLI.
func TestRunnerAnswersTasksThroughShellHarness(t *testing.T) {
	home := isolatedHome(t)
	c := ctx(t)
	h := startHub(t, filepath.Join(t.TempDir(), "hub.db"), app.DefaultMessagePolicy())
	alice := newCLI(t, h, filepath.Join(home, "alice.yaml"))
	worker := newCLI(t, h, filepath.Join(home, "worker.yaml"))
	alice.must(c, "agent", "register", "--name", "alice")
	worker.must(c, "agent", "register", "--name", "worker", "--harness", "shell")

	out := alice.must(c, "message", "send", "--to", "worker", "--body", "make me loud")
	var sent api.SendResponse
	if err := json.Unmarshal([]byte(out), &sent); err != nil {
		t.Fatal(err)
	}
	// The prompt arrives on stdin; answer with the upper-cased message body.
	body := `sed -n '/^--- message body ---$/,$p' | tail -n +2 | tr a-z A-Z`
	worker.must(c, "runner", "start", "--once", "--harness", "shell", "--command", body, "--workdir", t.TempDir())

	out = alice.must(c, "message", "wait", "--id", sent.Message.ID, "--timeout", "5s")
	if !strings.Contains(out, "MAKE ME LOUD") {
		t.Fatalf("reply: %s", out)
	}
	// The worker's runner is bound to its session; the hub now knows the harness.
	out = alice.must(c, "agent", "get", "--name", "worker")
	if !strings.Contains(out, `"harness": "shell"`) {
		t.Fatalf("binding not recorded: %s", out)
	}
}

// An exec node runs commands only for allowed senders, only from its
// allow-list, and always answers with a structured result.
func TestExecNodeEnforcesSendersAndAllowList(t *testing.T) {
	home := isolatedHome(t)
	c := ctx(t)
	h := startHub(t, filepath.Join(t.TempDir(), "hub.db"), app.DefaultMessagePolicy())
	lead := newCLI(t, h, filepath.Join(home, "lead.yaml"))
	coder := newCLI(t, h, filepath.Join(home, "coder.yaml"))
	ciCfg := filepath.Join(home, "ci.yaml")
	ci := newCLI(t, h, ciCfg)
	lead.must(c, "agent", "register", "--name", "lead")
	coder.must(c, "agent", "register", "--name", "coder")
	ci.must(c, "agent", "register", "--name", "ci", "--harness", "exec", "--allow-from", "lead", "--workdir", t.TempDir())
	f, err := os.OpenFile(ciCfg, os.O_APPEND|os.O_WRONLY, 0)
	if err != nil {
		t.Fatal(err)
	}
	fmt.Fprint(f, "runner:\n  harness: exec\n  exec:\n    allow: [\"echo *\"]\n")
	f.Close()

	// Senders outside allow_from are refused by the hub before anything runs.
	if code, _, _ := coder.run(c, "exec", "--to", "ci", "--cmd", "echo hi"); code != cli.ExitPermission {
		t.Fatalf("coder exec: exit %d, want %d", code, cli.ExitPermission)
	}

	// lead's exec blocks until the node answers; serve the node meanwhile.
	type res struct {
		code int
		out  string
	}
	run := func(cmd string) res {
		done := make(chan res, 1)
		go func() {
			code, out, _ := lead.run(c, "exec", "--to", "ci", "--cmd", cmd, "--timeout", "10s")
			done <- res{code, out}
		}()
		for {
			select {
			case r := <-done:
				return r
			case <-time.After(100 * time.Millisecond):
				ci.run(c, "runner", "start", "--once")
			}
		}
	}
	if r := run("echo 'hello from ci'"); r.code != 0 || !strings.Contains(r.out, "hello from ci") {
		t.Fatalf("allowed command: exit %d %s", r.code, r.out)
	}
	r := run("cat /etc/hostname")
	if r.code == 0 || !strings.Contains(r.out, `"denied": true`) {
		t.Fatalf("command outside the allow-list ran: exit %d %s", r.code, r.out)
	}
	// Chaining is rejected even when the prefix matches.
	if r := run("echo ok; cat /etc/hostname"); r.code == 0 || !strings.Contains(r.out, `"denied": true`) {
		t.Fatalf("chained command ran: exit %d %s", r.code, r.out)
	}
	// Every decision is audited on the node.
	audit, err := os.ReadFile(filepath.Join(home, ".myco", "logs", "ci.exec.jsonl"))
	if err != nil || strings.Count(string(audit), "\n") < 3 {
		t.Fatalf("audit log: %v\n%s", err, audit)
	}
}

// A hub that stopped halfway through removing an agent (older hubs deleted
// the agent first) left an alias pointing at nothing; a new agent with the
// old name would have inherited it. The hub sweeps such aliases at start-up.
func TestRestartSweepsDanglingAliases(t *testing.T) {
	c := ctx(t)
	db := filepath.Join(t.TempDir(), "hub.db")
	h1 := startHub(t, db, app.DefaultMessagePolicy())
	h1.register(api.RegisterRequest{Name: "bob"})
	if _, err := h1.admin().SetAlias(c, "reviewer", "bob", false); err != nil {
		t.Fatal(err)
	}
	h1.stop()

	// Simulate the interrupted removal: the agent row is gone, the alias is not.
	raw, err := sqlite.Open(db)
	if err != nil {
		t.Fatal(err)
	}
	if err := sqlite.NewAgentRepo(raw).Delete(c, "bob"); err != nil {
		t.Fatal(err)
	}
	raw.Close()

	h2 := startHub(t, db, app.DefaultMessagePolicy())
	if list, err := h2.admin().ListAliases(c); err != nil || len(list) != 0 {
		t.Fatalf("dangling alias survived a restart: %v %+v", err, list)
	}
	// A new "bob" does not pick up the old alias.
	h2.register(api.RegisterRequest{Name: "bob"})
	if _, err := h2.admin().GetAgent(c, "reviewer"); err == nil {
		t.Fatal("alias reviewer still routes to the new bob")
	}
}

// Admin routes answer 401 for a missing or unknown token and 403 for a valid
// agent token, and the CLI treats both as a permission error (exit 4).
func TestAdminRoutesDistinguish401And403(t *testing.T) {
	home := isolatedHome(t)
	c := ctx(t)
	h := startHub(t, filepath.Join(t.TempDir(), "hub.db"), app.DefaultMessagePolicy())
	agentTok := h.register(api.RegisterRequest{Name: "alice"})
	for _, tc := range []struct {
		token, code string
	}{{"", "unauthenticated"}, {"wrong-admin-token", "unauthenticated"}, {agentTok, "permission_denied"}} {
		_, err := h.client(tc.token).Register(c, api.RegisterRequest{Name: "x"}, false)
		if e, ok := client.AsError(err); !ok || e.Code != tc.code {
			t.Errorf("token %q: %v, want %s", tc.token[:min(len(tc.token), 6)], err, tc.code)
		}
	}
	e := newCLI(t, h, filepath.Join(home, "x.yaml"))
	e.env["MYCO_ADMIN_TOKEN"] = "wrong-admin-token"
	if code, _, _ := e.run(c, "agent", "register", "--name", "x"); code != cli.ExitPermission {
		t.Fatalf("CLI with a wrong admin token: exit %d, want %d", code, cli.ExitPermission)
	}
}

// fakePi is a stand-in for the `pi` agent CLI (the "pi" preset): it prints
// the JSONL events myco parses, keeps one session id, and on resume answers
// with that id so the test can tell the same session was continued.
const fakePi = `#!/bin/sh
sess=${FAKE_PI_SESS:-pi-sess-1}
case " $* " in
  *" --session "*) printf '{"type":"session","id":"%s"}\n' "$sess"
                   printf '{"type":"message_end","message":{"role":"assistant","content":"resumed %s in %s key=%s"}}\n' "$sess" "$PWD" "$FAKE_PROVIDER_KEY" ;;
  *)               printf '{"type":"session","id":"%s"}\n' "$sess"
                   printf '{"type":"message_end","message":{"role":"assistant","content":"ready key=%s"}}\n' "$FAKE_PROVIDER_KEY" ;;
esac
`

// agent spawn end to end: a machine joins with a link (and gets a machine
// node), its runner serves the node, another agent spawns a session in a
// directory there, and the new agent then answers by resuming that session.
func TestAgentSpawnEndToEnd(t *testing.T) {
	testutil.NeedsPOSIXShell(t) // fakePi
	home := isolatedHome(t)
	realHome, homeErr := filepath.EvalSymlinks(home)
	if homeErr != nil {
		t.Fatal(homeErr)
	}
	home = realHome
	bin := t.TempDir()
	if err := os.WriteFile(filepath.Join(bin, "pi"), []byte(fakePi), 0o755); err != nil {
		t.Fatal(err)
	}
	t.Setenv("PATH", bin+string(os.PathListSeparator)+os.Getenv("PATH"))
	if err := os.MkdirAll(filepath.Join(home, "proj"), 0o700); err != nil {
		t.Fatal(err)
	}
	c := ctx(t)
	h := startHub(t, filepath.Join(t.TempDir(), "hub.db"), app.DefaultMessagePolicy())
	link, err := h.admin().CreateEnrollment(c, api.CreateEnrollmentRequest{Kind: "link", AllowFrom: []string{"lead"}, MaxUses: 1, TTLSeconds: 3600}, false)
	if err != nil {
		t.Fatal(err)
	}
	lead := newCLI(t, h, filepath.Join(home, "lead.yaml"))
	coder := newCLI(t, h, filepath.Join(home, "coder.yaml"))
	lead.must(c, "agent", "register", "--name", "lead")
	coder.must(c, "agent", "register", "--name", "coder")

	// The machine joins; its machine node appears with the link's allow_from.
	box := newCLI(t, h, filepath.Join(home, ".myco", "config.yaml"))
	delete(box.env, "MYCO_HUB")
	delete(box.env, "MYCO_ADMIN_TOKEN")
	box.env["PATH"] = os.Getenv("PATH")
	out := box.must(c, "machine", "join", "--link", link.JoinURL, "--machine", "box", "--no-service")
	if !strings.Contains(out, `"machine_node": "box-machine"`) {
		t.Fatalf("machine join did not create the machine node: %s", out)
	}
	node, err := h.admin().GetAgent(c, "box-machine")
	if err != nil || node.Binding.Harness != "machine" || len(node.AllowFrom) != 1 || node.AllowFrom[0] != "lead" {
		t.Fatalf("machine node: %v %+v", err, node)
	}
	// Joining again with a new link (the App connecting it once more) keeps
	// it the same computer: no "box-2", no second machine node, and the new
	// link is not used up.
	again, err := h.admin().CreateEnrollment(c, api.CreateEnrollmentRequest{Kind: "link", MaxUses: 1, TTLSeconds: 3600}, false)
	if err != nil {
		t.Fatal(err)
	}
	out = box.must(c, "machine", "join", "--link", again.JoinURL, "--machine", "box", "--no-service")
	if !strings.Contains(out, `"machine": "box"`) || !strings.Contains(out, `"machine_node": "box-machine"`) || strings.Contains(out, "box-2") {
		t.Fatalf("joining again made another machine: %s", out)
	}
	if es, err := h.admin().ListEnrollments(c); err != nil {
		t.Fatal(err)
	} else {
		for _, e := range es {
			if e.ID == again.Enrollment.ID && e.Uses != 0 {
				t.Fatalf("joining again used up the new link: %+v", e)
			}
		}
	}

	// Provider settings (like ANTHROPIC_BASE_URL / ANTHROPIC_API_KEY) are
	// captured once for the machine node; spawned sessions use them on the
	// first turn and inherit them afterwards. The runner itself never has
	// the variable, so only the env file can provide it.
	t.Setenv("FAKE_PROVIDER_KEY", "k1")
	box.must(c, "runner", "env", "capture", "--agent", "box-machine", "--var", "FAKE_PROVIDER_KEY")
	os.Unsetenv("FAKE_PROVIDER_KEY")

	// The machine's runner serves the node (and, later, the spawned agent).
	rctx, stop := context.WithCancel(c)
	done := make(chan struct{})
	go func() { defer close(done); box.run(rctx, "runner", "start", "--all", "--log-level", "error") }()
	t.Cleanup(func() { stop(); <-done })

	out = lead.must(c, "agent", "spawn", "--on", "box", "--dir", filepath.Join(home, "proj"), "--cli", "pi",
		"--name", "rev", "--description", "reviews proj", "--timeout", "20s")
	var sp struct{ Result api.SpawnResult }
	if err := json.Unmarshal([]byte(out), &sp); err != nil {
		t.Fatalf("spawn output: %s", out)
	}
	r := sp.Result
	if r.Agent != "box-rev" || !harness.IsNewSession(r.SessionID) || r.CLI != "pi" || r.Access != "workspace" || r.Reply != "" ||
		r.Workdir != filepath.Join(home, "proj") {
		t.Fatalf("spawn result: %+v", r)
	}
	a, err := h.admin().GetAgent(c, "box-rev")
	if err != nil || !harness.IsNewSession(a.Binding.SessionID) || a.Binding.Workdir != filepath.Join(home, "proj") || a.Description != "reviews proj" {
		t.Fatalf("spawned agent: %v %+v", err, a)
	}

	// The first task creates the session without an extra warm-up turn.
	out = lead.must(c, "message", "send", "--to", "box-rev", "--body", "first task", "--wait", "20s")
	if !strings.Contains(out, "ready key=k1") {
		t.Fatalf("new session first task: %s", out)
	}
	// The new agent is served right away and resumes the created session.
	out = lead.must(c, "message", "send", "--to", "box-rev", "--body", "status?", "--wait", "20s")
	if !strings.Contains(out, "resumed pi-sess-1 in "+filepath.Join(home, "proj")+" key=k1") {
		t.Fatalf("the spawned agent did not resume its session with the machine's provider settings: %s", out)
	}

	// The machine's rules: senders outside allow_from, and directories
	// outside home, are refused.
	if code, _, _ := coder.run(c, "agent", "spawn", "--on", "box", "--dir", filepath.Join(home, "proj"), "--cli", "pi", "--timeout", "5s"); code != cli.ExitPermission {
		t.Fatalf("coder spawn: exit %d, want %d", code, cli.ExitPermission)
	}
	code, _, errOut := lead.run(c, "agent", "spawn", "--on", "box", "--dir", t.TempDir(), "--cli", "pi", "--timeout", "20s")
	if code != cli.ExitPermission || !strings.Contains(errOut, "outside the folders this computer allows") {
		t.Fatalf("spawn outside home: exit %d %s", code, errOut)
	}

	// The admin (console) starts sessions on the machine too: its runner
	// reported the machine, the machine node makes it able to, and the
	// node's allow_from (only lead) does not apply; its directory rules do.
	var boxID string
	for i := 0; i < 50 && boxID == ""; i++ {
		ms, err := h.admin().Machines(c)
		if err != nil {
			t.Fatal(err)
		}
		for _, m := range ms {
			if m.CanSpawn && !m.Legacy && m.Name == "box" {
				boxID = m.ID
			}
		}
		if boxID == "" {
			time.Sleep(100 * time.Millisecond)
		}
	}
	if boxID == "" {
		t.Fatal("the box machine never reported itself with a usable machine node")
	}
	res, err := h.admin().SpawnOnMachine(c, boxID, api.SpawnRequest{CLI: "pi", Dir: filepath.Join(home, "proj"), Name: "rev2"}, 20*time.Second)
	if err != nil || !strings.HasPrefix(res.Agent, "box-") || res.Reply != "" || !harness.IsNewSession(res.SessionID) {
		t.Fatalf("admin spawn: %v %+v", err, res)
	}
	_, err = h.admin().SpawnOnMachine(c, boxID, api.SpawnRequest{CLI: "pi", Dir: t.TempDir()}, 20*time.Second)
	if e, ok := client.AsError(err); !ok || e.Code != "permission_denied" || !strings.Contains(e.Message, "outside the folders") {
		t.Fatalf("admin spawn outside the machine's directories: %v", err)
	}
	// Asking the machine about itself through the hub: its folders and
	// limit, nothing started, nothing recorded as a spawn.
	info, err := h.admin().SpawnOnMachine(c, boxID, api.SpawnRequest{CLI: api.InfoCLI, Dir: "/ignored"}, 20*time.Second)
	if err != nil || info.Info == nil || info.Agent != "" || len(info.Info.Dirs) != 1 || info.Info.Dirs[0] != "~" ||
		info.Info.NewDir != "~/myco" || info.Info.MaxAccess != "workspace" || info.Info.AIs == nil || info.Info.Sessions == nil {
		t.Fatalf("machine info: %v %+v", err, info)
	}
	if _, err := h.client("").SpawnOnMachine(c, boxID, api.SpawnRequest{CLI: "pi", Dir: "~"}, time.Second); err == nil {
		t.Fatal("spawn without a token")
	}

	// How many agent CLIs it runs at once: anyone who may use the machine
	// sees it; only its owner changes it (here nobody owns it, so the
	// hub's owner), and its runner applies it at once.
	cc, err := h.admin().SpawnOnMachine(c, boxID, api.SpawnRequest{CLI: api.ConcurrencyCLI}, 20*time.Second)
	if err != nil || cc.Concurrency == nil || cc.Concurrency.Limit != config.DefaultMaxConcurrent || cc.Concurrency.Source != config.ConcurrencyFromDefault {
		t.Fatalf("concurrency: %v %+v", err, cc)
	}
	ops, err := h.admin().InviteMember(c, api.InviteRequest{Name: "ops", Role: "admin"})
	if err != nil {
		t.Fatal(err)
	}
	opsPair, err := h.client("").Pair(c, ops.Link[strings.Index(ops.Link, "/c/")+3:], "ops-laptop")
	if err != nil {
		t.Fatal(err)
	}
	if _, err := h.client(opsPair.Token).SpawnOnMachine(c, boxID, api.SpawnRequest{CLI: api.ConcurrencyCLI}, 20*time.Second); err != nil {
		t.Fatalf("an administrator cannot see it: %v", err)
	}
	_, err = h.client(opsPair.Token).SpawnOnMachine(c, boxID, api.SpawnRequest{CLI: api.ConcurrencyCLI, MaxConcurrent: 2}, 20*time.Second)
	if e, ok := client.AsError(err); !ok || e.Code != "permission_denied" || !strings.Contains(e.Message, "only the owner of this computer") {
		t.Fatalf("an administrator who does not own it changed it: %v", err)
	}
	leadCfg, err := config.Load(filepath.Join(home, "lead.yaml"))
	if err != nil {
		t.Fatal(err)
	}
	if _, err := h.client(leadCfg.Token).SpawnOnMachine(c, boxID, api.SpawnRequest{CLI: api.ConcurrencyCLI, MaxConcurrent: 2}, 20*time.Second); err == nil {
		t.Fatal("an agent changed it")
	}
	cc, err = h.admin().SpawnOnMachine(c, boxID, api.SpawnRequest{CLI: api.ConcurrencyCLI, MaxConcurrent: 7}, 20*time.Second)
	if err != nil || cc.Concurrency == nil || cc.Concurrency.Limit != 7 || cc.Concurrency.Source != config.ConcurrencyFromSetting {
		t.Fatalf("set concurrency: %v %+v", err, cc)
	}
	if info, err := h.admin().SpawnOnMachine(c, boxID, api.SpawnRequest{CLI: api.InfoCLI}, 20*time.Second); err != nil || info.Info.Concurrency == nil || info.Info.Concurrency.Limit != 7 {
		t.Fatalf("info after: %v %+v", err, info)
	}

	rootIdentity, identityErr := h.admin().Whoami(c)
	if identityErr != nil || rootIdentity.EffectiveMemberID == "" {
		t.Fatalf("admin token has no immutable owner identity: %v %+v", identityErr, rootIdentity)
	}
	opsIdentity, identityErr := h.client(opsPair.Token).Whoami(c)
	if identityErr != nil || opsIdentity.Member == nil || opsIdentity.EffectiveMemberID != opsIdentity.Member.ID || opsIdentity.EffectiveMemberID == rootIdentity.EffectiveMemberID {
		t.Fatalf("member identity: %v %+v", identityErr, opsIdentity)
	}
	// The owner may add an existing folder over the machine connection,
	// without SSH or a restart. Other admins and agents cannot expand it.
	extra, err := filepath.EvalSymlinks(t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	wantDirsError := func(what string, err error, status int, code string) {
		t.Helper()
		if e, ok := client.AsError(err); !ok || e.Status != status || e.Code != code {
			t.Fatalf("%s: want %d %s, got %v", what, status, code, err)
		}
	}
	_, err = h.client(opsPair.Token).AllowMachineDirs(c, boxID, api.MachineDirsRequest{Add: []string{extra}}, 20*time.Second)
	wantDirsError("non-owner admin allows folders", err, 403, "permission_denied")
	if e, _ := client.AsError(err); !strings.Contains(e.Message, "only the owner of this computer") {
		t.Fatalf("non-owner did not reach owner check: %v", err)
	}
	_, err = h.client(opsPair.Token).SpawnOnMachine(c, boxID, api.SpawnRequest{CLI: api.DirsCLI, DirsAdd: []string{extra}}, 20*time.Second)
	wantDirsError("non-owner admin bypasses dedicated route", err, 403, "permission_denied")
	if e, _ := client.AsError(err); !strings.Contains(e.Message, "only the owner of this computer") {
		t.Fatalf("spawn did not reach owner check: %v", err)
	}
	// Agent tokens are rejected by the console middleware, before ownership
	// is checked. The administrator cases above exercise isMachineOwner.
	_, err = h.client(leadCfg.Token).AllowMachineDirs(c, boxID, api.MachineDirsRequest{Add: []string{extra}}, 20*time.Second)
	wantDirsError("agent uses console route", err, 403, "permission_denied")
	if e, _ := client.AsError(err); !strings.Contains(e.Message, "admin token required") {
		t.Fatalf("agent was not rejected by console authentication: %v", err)
	}
	for _, operation := range []string{api.DirsCLI, " dirs ", api.ConcurrencyCLI, api.InfoCLI, api.UpgradeCLI, api.StopProcessCLI, api.MCPCLI, api.FilesCLI, api.FileReadCLI, api.FileThumbsCLI, api.AIInstallCLI, api.AIInstallStatusCLI, api.LogCLI, app.ForkOperationCLI, app.RetireOperationCLI} {
		_, err = h.client(opsPair.Token).HandOver(c, "box-rev", api.HandoverRequest{Machine: "box", CLI: operation, Dir: extra}, 20*time.Second, false)
		wantDirsError("handover forwards "+operation, err, 400, "invalid_argument")
	}
	if hs, err := h.admin().Handovers(c, "box-rev"); err != nil || len(hs) != 0 {
		t.Fatalf("rejected machine operation created a handover: %+v %v", hs, err)
	}
	_, err = h.admin().AllowMachineDirs(c, boxID, api.MachineDirsRequest{Add: []string{extra}, Remove: []string{"~"}}, 20*time.Second)
	wantDirsError("remote removal", err, 400, "invalid_argument")
	for _, dir := range []string{filepath.Join(extra, "missing"), "/.", "/tmp/..", "~/..", "..", `C:\.`} {
		_, err = h.admin().AllowMachineDirs(c, boxID, api.MachineDirsRequest{Add: []string{dir}}, 20*time.Second)
		wantDirsError("unsafe or missing folder "+dir, err, 409, "invalid_state")
	}
	dirs, err := h.admin().AllowMachineDirs(c, boxID, api.MachineDirsRequest{Add: []string{extra}}, 20*time.Second)
	if err != nil || dirs.Dirs == nil || len(dirs.Dirs.Dirs) != 2 || !dirs.Dirs.Changed {
		t.Fatalf("allow folder: %v %+v", err, dirs)
	}
	if res, err := h.admin().SpawnOnMachine(c, boxID, api.SpawnRequest{CLI: "pi", Dir: extra, Name: "allowed-folder"}, 20*time.Second); err != nil || res.Workdir != extra {
		t.Fatalf("new policy not live: %v %+v", err, res)
	}
	// Its files: the owner looks, inside the folders it allows; another
	// administrator cannot.
	if err := os.WriteFile(filepath.Join(extra, "notes.txt"), []byte("hello"), 0o600); err != nil {
		t.Fatal(err)
	}
	if res, err := h.admin().SpawnOnMachine(c, boxID, api.SpawnRequest{CLI: api.FilesCLI, Dir: extra}, 20*time.Second); err != nil || res.Files == nil || len(res.Files.Entries) == 0 {
		t.Fatalf("owner lists files: %v %+v", err, res)
	}
	if res, err := h.admin().SpawnOnMachine(c, boxID, api.SpawnRequest{CLI: api.FileReadCLI, Dir: filepath.Join(extra, "notes.txt")}, 20*time.Second); err != nil || res.Files == nil || res.Files.File == nil || res.Files.File.Text != "hello" {
		t.Fatalf("owner reads a file: %v %+v", err, res)
	}
	_, err = h.client(opsPair.Token).SpawnOnMachine(c, boxID, api.SpawnRequest{CLI: api.FileReadCLI, Dir: filepath.Join(extra, "notes.txt")}, 20*time.Second)
	wantDirsError("non-owner admin reads a file", err, 403, "permission_denied")
	// Its pictures: thumbnails of a folder's, a preview of one.
	pic := image.NewRGBA(image.Rect(0, 0, 300, 200))
	var picPNG bytes.Buffer
	if err := png.Encode(&picPNG, pic); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(extra, "shot.png"), picPNG.Bytes(), 0o600); err != nil {
		t.Fatal(err)
	}
	if res, err := h.admin().SpawnOnMachine(c, boxID, api.SpawnRequest{CLI: api.FileThumbsCLI, Dir: extra}, 20*time.Second); err != nil || res.Files == nil || res.Files.Thumbs["shot.png"].Width != 300 || len(res.Files.Thumbs["shot.png"].Data) == 0 {
		t.Fatalf("owner gets thumbnails: %v %+v", err, res)
	}
	if res, err := h.admin().SpawnOnMachine(c, boxID, api.SpawnRequest{CLI: api.FileReadCLI, Dir: filepath.Join(extra, "shot.png")}, 20*time.Second); err != nil || res.Files == nil || res.Files.File.Image == nil || res.Files.File.Image.Height != 200 {
		t.Fatalf("owner previews a picture: %v %+v", err, res)
	}
	_, err = h.client(opsPair.Token).SpawnOnMachine(c, boxID, api.SpawnRequest{CLI: api.FileThumbsCLI, Dir: extra}, 20*time.Second)
	wantDirsError("non-owner admin gets thumbnails", err, 403, "permission_denied")
	// Its runner log: the owner reads it (none yet here: said so, not
	// refused); another administrator cannot.
	if res, err := h.admin().SpawnOnMachine(c, boxID, api.SpawnRequest{CLI: api.LogCLI}, 20*time.Second); (err == nil && res.Log == nil) || (err != nil && !strings.Contains(err.Error(), "no runner log yet")) {
		t.Fatalf("owner reads the runner log: %v %+v", err, res)
	}
	_, err = h.client(opsPair.Token).SpawnOnMachine(c, boxID, api.SpawnRequest{CLI: api.LogCLI}, 20*time.Second)
	wantDirsError("non-owner admin reads the runner log", err, 403, "permission_denied")
	// Installing an AI there: the owner asks how one goes, or names one
	// myco knows (an unknown name runs nothing); another admin cannot.
	if res, err := h.admin().SpawnOnMachine(c, boxID, api.SpawnRequest{CLI: api.AIInstallStatusCLI, Target: "codex"}, 20*time.Second); err != nil || res.AIInstall == nil || res.AIInstall.State != "none" {
		t.Fatalf("owner asks an install's progress: %v %+v", err, res)
	}
	if _, err := h.admin().SpawnOnMachine(c, boxID, api.SpawnRequest{CLI: api.AIInstallCLI, Target: "nosuch-ai"}, 20*time.Second); err == nil || !strings.Contains(err.Error(), "does not know") {
		t.Fatalf("unknown AI: %v", err)
	}
	_, err = h.admin().SpawnOnMachine(c, boxID, api.SpawnRequest{CLI: api.AIInstallCLI, Target: "codex; rm -rf ~"}, 20*time.Second)
	wantDirsError("install target is a name", err, 400, "invalid_argument")
	_, err = h.client(opsPair.Token).SpawnOnMachine(c, boxID, api.SpawnRequest{CLI: api.AIInstallCLI, Target: "codex"}, 20*time.Second)
	wantDirsError("non-owner admin installs an AI", err, 403, "permission_denied")
	// Once the computer is ops's, ops changes it from the App (its console
	// asks the machine node through the hub), and the hub's owner no longer.
	if opsPair.Member == nil {
		t.Fatal("pairing named no member")
	}
	if err := h.admin().SetMachineOwner(c, boxID, opsPair.Member.ID); err != nil {
		t.Fatal(err)
	}
	opsApp := newAppDevice(t, h.url, opsPair.Token)
	if code, m, raw := opsApp.do("GET", "/app/hubs/"+opsApp.hub+"/machines/"+boxID+"/concurrency", nil); code != 200 || m["limit"] != float64(7) {
		t.Fatalf("app reads it: %d %s", code, raw)
	}
	if code, _, raw := opsApp.do("POST", "/app/hubs/"+opsApp.hub+"/machines/"+boxID+"/concurrency", map[string]int{"max_concurrent": 99}); code != 400 {
		t.Fatalf("app out of range: %d %s", code, raw)
	}
	// An administrator's transfer alone gives ops none of the owner-only
	// controls: allowing more folders would let them start agents in
	// someone else's folders without that person agreeing.
	if ms, err := h.admin().Machines(c); err != nil {
		t.Fatal(err)
	} else {
		for _, m := range ms {
			if m.ID == boxID && (!m.OwnerUnconfirmed || m.OwnerID != opsPair.Member.ID) {
				t.Fatalf("transferred machine not shown unconfirmed: %+v", m)
			}
		}
	}
	notConfirmed := func(what string, err error) {
		t.Helper()
		if e, ok := client.AsError(err); !ok || e.Code != "permission_denied" || !strings.Contains(e.Message, "has not confirmed you") {
			t.Fatalf("%s before the computer confirmed: %v", what, err)
		}
	}
	other, err := filepath.EvalSymlinks(t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	_, err = h.client(opsPair.Token).AllowMachineDirs(c, boxID, api.MachineDirsRequest{Add: []string{other}}, 20*time.Second)
	notConfirmed("new owner allows folders", err)
	_, err = h.client(opsPair.Token).SpawnOnMachine(c, boxID, api.SpawnRequest{CLI: api.DirsCLI, DirsAdd: []string{other}}, 20*time.Second)
	notConfirmed("new owner allows folders through spawn", err)
	_, err = h.client(opsPair.Token).SpawnOnMachine(c, boxID, api.SpawnRequest{CLI: api.ConcurrencyCLI, MaxConcurrent: 3}, 20*time.Second)
	notConfirmed("new owner changes concurrency", err)
	if code, _, raw := opsApp.do("POST", "/app/hubs/"+opsApp.hub+"/machines/"+boxID+"/concurrency", map[string]int{"max_concurrent": 12}); code == 200 {
		t.Fatalf("app changed it before the computer confirmed: %s", raw)
	}
	// Only the computer can confirm: not the new owner, not an agent.
	if err := h.client(leadCfg.Token).ConfirmMachineOwner(c, opsPair.Member.ID); err == nil {
		t.Fatal("an agent that is not the machine node confirmed the owner")
	}
	if code, _, errOut := box.run(c, "machine", "owner", "confirm", "--owner", "somebody-else"); code == 0 || !strings.Contains(errOut, "no hub names") {
		t.Fatalf("confirming someone the hub does not name: %d %s", code, errOut)
	}
	if out := box.must(c, "machine", "owner", "show"); !strings.Contains(out, opsPair.Member.ID) || !strings.Contains(out, `"owner_unconfirmed": true`) {
		t.Fatalf("owner show: %s", out)
	}
	if code, _, errOut := box.run(c, "machine", "owner", "confirm", "--owner", "ops"); code == 0 || !strings.Contains(errOut, "no hub names") {
		t.Fatalf("confirming by a name an administrator can change: %d %s", code, errOut)
	}
	boxDefault := filepath.Join(home, ".myco", "config.yaml")
	box.must(c, "machine", "owner", "confirm", "--owner", opsPair.Member.ID)
	if a, ok, err := config.LoadAcceptedOwner(boxDefault, h.url); err != nil || !ok || a.OwnerID != opsPair.Member.ID {
		t.Fatalf("the computer did not remember the owner it accepted: %v %+v", err, a)
	}
	// Confirmed: ops widens the computer for real now.
	if d, err := h.client(opsPair.Token).AllowMachineDirs(c, boxID, api.MachineDirsRequest{Add: []string{other}}, 20*time.Second); err != nil || d.Dirs == nil || !d.Dirs.Changed {
		t.Fatalf("confirmed owner allows a folder: %v %+v", err, d)
	}
	// …and asks, from the App, how installing an AI there goes.
	if code, m, raw := opsApp.do("GET", "/app/hubs/"+opsApp.hub+"/machines/"+boxID+"/ais/codex/install", nil); code != 200 || m["state"] != "none" {
		t.Fatalf("app asks an install's progress: %d %s", code, raw)
	}
	// The computer holds its own record: while it accepts someone else
	// than the hub names (here, written by hand), it refuses even though the
	// hub lets the request through, and says what to run.
	if err := config.SetAcceptedOwner(boxDefault, h.url, "mem_someone_else", "confirm"); err != nil {
		t.Fatal(err)
	}
	_, err = h.client(opsPair.Token).AllowMachineDirs(c, boxID, api.MachineDirsRequest{Add: []string{t.TempDir()}}, 20*time.Second)
	if e, ok := client.AsError(err); !ok || e.Code != "permission_denied" || !strings.Contains(e.Message, "myco machine owner confirm --owner "+opsPair.Member.ID) {
		t.Fatalf("the computer took a change for an owner it did not accept: %v", err)
	}
	if err := config.SetAcceptedOwner(boxDefault, h.url, opsPair.Member.ID, "confirm"); err != nil {
		t.Fatal(err)
	}
	if code, m, raw := opsApp.do("POST", "/app/hubs/"+opsApp.hub+"/machines/"+boxID+"/concurrency", map[string]int{"max_concurrent": 12}); code != 200 || m["limit"] != float64(12) || m["source"] != "setting" {
		t.Fatalf("app sets it: %d %s", code, raw)
	}
	_, err = h.admin().AllowMachineDirs(c, boxID, api.MachineDirsRequest{Add: []string{extra}}, 20*time.Second)
	wantDirsError("former owner after transfer", err, 403, "permission_denied")
	if d, err := h.client(opsPair.Token).AllowMachineDirs(c, boxID, api.MachineDirsRequest{Add: []string{extra}}, 20*time.Second); err != nil || d.Dirs == nil || d.Dirs.Changed {
		t.Fatalf("new owner repeat allow: %v %+v", err, d)
	}
	_, err = h.admin().SpawnOnMachine(c, boxID, api.SpawnRequest{CLI: api.ConcurrencyCLI, MaxConcurrent: 3}, 20*time.Second)
	if e, ok := client.AsError(err); !ok || e.Code != "permission_denied" {
		t.Fatalf("the hub's owner changed ops's computer: %v", err)
	}

	// Handing box-rev over to a new session on the machine: its first turn
	// is the handover note; the node keeps its name; from then on the
	// runner wakes the new session (the old one's runner stops by itself).
	t.Setenv("FAKE_PI_SESS", "pi-sess-2")
	ho, err := h.admin().HandOver(c, "box-rev", api.HandoverRequest{Machine: "box", CLI: "pi", Dir: filepath.Join(home, "proj"), Note: "a fresh session"}, 20*time.Second, false)
	if err != nil || ho.Spawn == nil || ho.Spawn.Agent != "box-rev" || ho.Spawn.SessionID != "pi-sess-2" || ho.Handover.State != "done" ||
		ho.Handover.To.Binding.SessionID != "pi-sess-2" {
		t.Fatalf("handover: %v %+v", err, ho)
	}
	out = lead.must(c, "message", "send", "--to", "box-rev", "--body", "still there?", "--wait", "20s")
	if !strings.Contains(out, "resumed pi-sess-2 in "+filepath.Join(home, "proj")) {
		t.Fatalf("after the handover the runner should wake the new session: %s", out)
	}

	// Only a machine's own credentials can create a machine node.
	plain, err := h.admin().CreateEnrollment(c, api.CreateEnrollmentRequest{NamePrefix: "x-"}, false)
	if err != nil {
		t.Fatal(err)
	}
	_, err = h.client(plain.Token).Enroll(c, api.EnrollRequest{Binding: api.Binding{Harness: "machine", SessionID: "machine:h:u", Environment: "h"}}, false)
	if e, ok := client.AsError(err); !ok || e.Code != "permission_denied" {
		t.Fatalf("plain enrollment created a machine node: %v", err)
	}
}

// fakeReleases serves a release API (latest = tag) and the release assets for
// this platform, like GitHub does.
func fakeReleases(t *testing.T, tag string, bin []byte, sum string) *httptest.Server {
	t.Helper()
	asset := release.AssetName(runtime.GOOS, runtime.GOARCH)
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		switch r.URL.Path {
		case "/api/latest":
			fmt.Fprintf(w, `{"tag_name":%q}`, tag)
		case "/dl/" + tag + "/SHA256SUMS":
			fmt.Fprintf(w, "%s  %s\n", sum, asset)
		case "/dl/" + tag + "/" + asset:
			w.Write(bin)
		default:
			http.NotFound(w, r)
		}
	}))
	t.Cleanup(srv.Close)
	return srv
}

func setVersion(t *testing.T, v string) {
	old := cli.Version
	cli.Version = v
	t.Cleanup(func() { cli.Version = old })
}

// The hub reports its build and the newest release; version and doctor show
// what is out of date.
func TestHubReportsVersionsAndClientsWarn(t *testing.T) {
	home := isolatedHome(t)
	setVersion(t, "v0.16.6")
	c := ctx(t)
	rel := fakeReleases(t, "v0.16.7", nil, "")
	check := &release.Checker{API: rel.URL + "/api/latest", HTTP: rel.Client()}
	h, err := hubserver.Build(hubserver.Options{DBPath: filepath.Join(t.TempDir(), "hub.db"), AdminToken: adminToken,
		Policy: app.DefaultMessagePolicy(), OnlineWindow: time.Minute, Log: slog.New(slog.NewTextHandler(io.Discard, nil)),
		Version: "v0.16.5", UpdateCheck: check})
	if err != nil {
		t.Fatal(err)
	}
	srv := httptest.NewServer(h.Handler)
	t.Cleanup(func() { srv.Close(); h.Close() })
	x := &hub{t: t, url: srv.URL}

	health, err := x.client("").Health(c)
	if err != nil || health.ServerVersion != "v0.16.5" || health.LatestVersion != "" || health.UpdateAvailable {
		t.Fatalf("before the first check: %v %+v", err, health)
	}
	if err := check.Check(c); err != nil {
		t.Fatal(err)
	}
	health, _ = x.client("").Health(c)
	if health.LatestVersion != "v0.16.7" || !health.UpdateAvailable {
		t.Fatalf("after the check: %+v", health)
	}

	e := newCLI(t, x, filepath.Join(home, "a.yaml"))
	e.must(c, "agent", "register", "--name", "alice")
	out := e.must(c, "version")
	for _, want := range []string{`"version": "v0.16.6"`, `"version": "v0.16.5"`, `"latest": "v0.16.7"`, `"update_available": true`} {
		if !strings.Contains(out, want) {
			t.Errorf("version output lacks %s:\n%s", want, out)
		}
	}
	_, out, _ = e.run(c, "doctor")
	for _, want := range []string{"the hub runs v0.16.5, older than this machine's v0.16.6", "myco v0.16.7 is available"} {
		if !strings.Contains(out, want) {
			t.Errorf("doctor output lacks %q:\n%s", want, out)
		}
	}
}

// myco upgrade: verified download, atomic replace, nothing changed on a bad
// checksum, and dev builds are not replaced without an explicit version.
func TestUpgradeReplacesBinaryAfterVerifying(t *testing.T) {
	home := isolatedHome(t)
	setVersion(t, "v0.16.6")
	c := ctx(t)
	newBin := []byte("#!/bin/sh\necho v0.16.7\n")
	sum := sha256.Sum256(newBin)
	rel := fakeReleases(t, "v0.16.7", newBin, hex.EncodeToString(sum[:]))
	target := filepath.Join(t.TempDir(), "myco")
	if err := os.WriteFile(target, []byte("old binary"), 0o755); err != nil {
		t.Fatal(err)
	}
	e := &cliEnv{t: t, env: map[string]string{"HOME": home, "MYCO_FORMAT": "json", "PATH": os.Getenv("PATH"),
		release.EnvAPI: rel.URL + "/api/latest", release.EnvDownload: rel.URL + "/dl", cli.EnvUpgradeTarget: target}}

	out := e.must(c, "upgrade", "--check")
	if !strings.Contains(out, `"update_available": true`) || !strings.Contains(out, `"target": "v0.16.7"`) {
		t.Fatalf("check: %s", out)
	}
	if b, _ := os.ReadFile(target); string(b) != "old binary" {
		t.Fatal("--check must not change anything")
	}
	out = e.must(c, "upgrade", "--no-restart")
	if b, _ := os.ReadFile(target); string(b) != string(newBin) {
		t.Fatalf("binary not replaced: %s", out)
	}
	if st, _ := os.Stat(target); osutil.UnixPermissions && st.Mode().Perm() != 0o755 {
		t.Fatalf("mode %v", st.Mode())
	}

	// A tampered download is refused and the binary stays as it was.
	os.WriteFile(target, []byte("old binary"), 0o755)
	tampered := fakeReleases(t, "v0.16.7", newBin, strings.Repeat("a", 64))
	e.env[release.EnvAPI], e.env[release.EnvDownload] = tampered.URL+"/api/latest", tampered.URL+"/dl"
	code, _, errOut := e.run(c, "upgrade", "--no-restart")
	if code == 0 || !strings.Contains(errOut, "checksum mismatch") {
		t.Fatalf("tampered upgrade: exit %d %s", code, errOut)
	}
	if b, _ := os.ReadFile(target); string(b) != "old binary" {
		t.Fatal("a failed upgrade changed the binary")
	}

	// Up to date: nothing to do. Dev builds need an explicit version.
	setVersion(t, "v0.16.7")
	if out := e.must(c, "upgrade", "--no-restart"); !strings.Contains(out, `"update_available": false`) {
		t.Fatalf("up to date: %s", out)
	}
	setVersion(t, "dev")
	if code, _, _ := e.run(c, "upgrade", "--no-restart"); code != cli.ExitUsage {
		t.Fatalf("dev build: exit %d", code)
	}
}

// Ordinary commands never wait for the version check: with a hub that
// accepts connections but never answers health checks, a command that does
// not need the hub still returns at once; notices come from the cache, at
// most once a day, and only on a terminal.
func TestUpdateNoticesNeverBlock(t *testing.T) {
	home := isolatedHome(t)
	setVersion(t, "v0.16.6")
	hang := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		<-r.Context().Done() // never answers
	}))
	t.Cleanup(hang.Close)
	cfg := filepath.Join(home, ".myco", "config.yaml")
	os.MkdirAll(filepath.Dir(cfg), 0o700)
	os.WriteFile(cfg, []byte("hub: "+hang.URL+"\n"), 0o600)

	run := func(tty bool) (time.Duration, string) {
		var out, errb bytes.Buffer
		start := time.Now()
		cli.Run(context.Background(), []string{"schema", "--all"}, strings.NewReader(""), &out, &errb,
			func(k string) string { return map[string]string{"HOME": home, "PATH": os.Getenv("PATH")}[k] }, tty)
		return time.Since(start), errb.String()
	}
	if d, _ := run(true); d > 2*time.Second {
		t.Fatalf("a command waited %s for the update check", d)
	}

	// A cached newer release is shown once, then not again for a day.
	cache := filepath.Join(home, ".myco", "update-check.json")
	os.WriteFile(cache, []byte(`{"hub":"`+hang.URL+`","hub_version":"v0.16.6","hub_known":true,"latest":"v0.16.9","checked_at":"`+
		time.Now().Format(time.RFC3339)+`"}`), 0o600)
	if _, errOut := run(false); strings.Contains(errOut, "notice") {
		t.Fatal("notice printed without a terminal")
	}
	if _, errOut := run(true); !strings.Contains(errOut, "myco v0.16.9 is available") {
		t.Fatalf("no notice: %q", errOut)
	}
	if _, errOut := run(true); strings.Contains(errOut, "notice") {
		t.Fatal("notice repeated within a day")
	}
	// MYCO_NO_UPDATE_CHECK=1 silences everything.
	os.WriteFile(cache, []byte(`{"latest":"v0.16.9"}`), 0o600)
	var errb bytes.Buffer
	cli.Run(context.Background(), []string{"schema", "--all"}, strings.NewReader(""), io.Discard, &errb,
		func(k string) string {
			return map[string]string{"HOME": home, release.EnvNoCheck: "1"}[k]
		}, true)
	if strings.Contains(errb.String(), "notice") {
		t.Fatal("notice despite MYCO_NO_UPDATE_CHECK=1")
	}
}

// The runner reads the agent's env file before every turn: adding
// runner.env_file to the profile (or re-capturing it) applies to the next
// message without restarting the runner.
func TestRunnerPicksUpEnvFileWithoutRestart(t *testing.T) {
	testutil.NeedsPOSIXShell(t)
	home := isolatedHome(t)
	c := ctx(t)
	h := startHub(t, filepath.Join(t.TempDir(), "hub.db"), app.DefaultMessagePolicy())
	alice := newCLI(t, h, filepath.Join(home, "alice.yaml"))
	workerCfg := filepath.Join(home, "worker.yaml")
	worker := newCLI(t, h, workerCfg)
	alice.must(c, "agent", "register", "--name", "alice")
	worker.must(c, "agent", "register", "--name", "worker", "--harness", "shell")

	rctx, stop := context.WithCancel(c)
	done := make(chan struct{})
	go func() {
		defer close(done)
		worker.run(rctx, "runner", "start", "--harness", "shell", "--command", `echo "key=$PROVIDER_KEY"`, "--workdir", t.TempDir(), "--log-level", "error")
	}()
	t.Cleanup(func() { stop(); <-done })

	ask := func() string {
		return alice.must(c, "message", "send", "--to", "worker", "--body", "key?", "--wait", "20s")
	}
	if out := ask(); !strings.Contains(out, "key=") || strings.Contains(out, "key=k1") {
		t.Fatalf("before the env file: %s", out)
	}
	envFile := filepath.Join(home, "worker.env")
	if err := os.WriteFile(envFile, []byte("PROVIDER_KEY=k1\n"), 0o600); err != nil {
		t.Fatal(err)
	}
	cfg, err := config.Load(workerCfg)
	if err != nil {
		t.Fatal(err)
	}
	cfg.Runner.EnvFile = envFile
	if err := config.Save(workerCfg, cfg); err != nil {
		t.Fatal(err)
	}
	if out := ask(); !strings.Contains(out, "key=k1") {
		t.Fatalf("the running runner did not pick up the new env file: %s", out)
	}
	if err := os.WriteFile(envFile, []byte("PROVIDER_KEY=k2\n"), 0o600); err != nil {
		t.Fatal(err)
	}
	if out := ask(); !strings.Contains(out, "key=k2") {
		t.Fatalf("a re-captured env file did not apply: %s", out)
	}
}

// Console tokens: per-device admin credentials. Only the hub's admin token
// manages them; a console token can do admin work (list, kick, overview)
// but not mint or revoke console tokens; a revoked one stops at once.
func TestConsoleTokens(t *testing.T) {
	home := isolatedHome(t)
	c := ctx(t)
	h := startHub(t, filepath.Join(t.TempDir(), "hub.db"), app.DefaultMessagePolicy())
	aliceTok := h.register(api.RegisterRequest{Name: "alice"})

	// The CLI on the hub machine (admin token) issues one; the plain token is
	// printed once and is not stored.
	adminCLI := newCLI(t, h, filepath.Join(home, "admin.yaml"))
	out := adminCLI.must(c, "console", "token", "create", "--name", "alice-mac")
	var created struct {
		ConsoleToken api.ConsoleToken `json:"console_token"`
		Token        string           `json:"token"`
		Hub          string           `json:"hub"`
	}
	if err := json.Unmarshal([]byte(out), &created); err != nil {
		t.Fatalf("console token create: %s", out)
	}
	if !strings.HasPrefix(created.Token, app.ConsoleTokenPrefix) || created.ConsoleToken.Name != "alice-mac" || !created.ConsoleToken.Active || created.Hub == "" {
		t.Fatalf("created: %+v", created)
	}
	list := adminCLI.must(c, "console", "token", "list")
	if strings.Contains(list, created.Token) || !strings.Contains(list, created.ConsoleToken.ID) {
		t.Fatalf("list must show the token's id and never the token: %s", list)
	}

	// It works as an admin credential ...
	con := h.client(created.Token)
	if _, err := con.ListEnrollments(c); err != nil {
		t.Fatalf("console token on an admin route: %v", err)
	}
	if _, err := con.Register(c, api.RegisterRequest{Name: "bob"}, false); err != nil {
		t.Fatalf("console token registering an agent: %v", err)
	}
	// ... and records when it was last used ...
	toks, err := h.admin().ListConsoleTokens(c)
	if err != nil || len(toks) != 1 || toks[0].LastUsedAt == nil {
		t.Fatalf("last used not recorded: %v %+v", err, toks)
	}
	// ... but cannot manage console tokens (403), and neither can agents.
	for name, cl := range map[string]*client.Client{"console": con, "agent": h.client(aliceTok)} {
		_, err := cl.CreateConsoleToken(c, "evil")
		if e, ok := client.AsError(err); !ok || e.Code != "permission_denied" {
			t.Errorf("%s token creating a console token: %v, want permission_denied", name, err)
		}
		_, err = cl.RevokeConsoleToken(c, created.ConsoleToken.ID)
		if e, ok := client.AsError(err); !ok || e.Code != "permission_denied" {
			t.Errorf("%s token revoking a console token: %v, want permission_denied", name, err)
		}
	}
	// A token that only looks like one is unauthenticated.
	_, err = h.client(app.ConsoleTokenPrefix + "made-up").ListEnrollments(c)
	if e, ok := client.AsError(err); !ok || e.Code != "unauthenticated" {
		t.Fatalf("made-up console token: %v", err)
	}

	// Revoked: unauthenticated right away; revoking again is fine.
	adminCLI.must(c, "console", "token", "revoke", "--id", created.ConsoleToken.ID)
	adminCLI.must(c, "console", "token", "revoke", "--id", created.ConsoleToken.ID)
	_, err = con.ListEnrollments(c)
	if e, ok := client.AsError(err); !ok || e.Code != "unauthenticated" {
		t.Fatalf("revoked console token: %v, want unauthenticated", err)
	}
}

// Kick signs an agent out: its token stops working at once, it shows as
// offline, its record and queued messages stay, and it can come back.
func TestKickSignsAnAgentOut(t *testing.T) {
	home := isolatedHome(t)
	c := ctx(t)
	h := startHub(t, filepath.Join(t.TempDir(), "hub.db"), app.DefaultMessagePolicy())
	leadTok := h.register(api.RegisterRequest{Name: "lead"})
	workerTok := h.register(api.RegisterRequest{Name: "worker", Labels: []string{"group=a"}})
	if _, err := h.client(workerTok).Me(c); err != nil {
		t.Fatal(err)
	}
	if _, err := h.client(leadTok).Send(c, api.SendRequest{To: "worker", Body: "queued before the kick"}, false); err != nil {
		t.Fatal(err)
	}
	if _, err := h.client(leadTok).KickAgent(c, "worker", false); err == nil {
		t.Fatal("an agent token kicked another agent")
	}

	adminCLI := newCLI(t, h, filepath.Join(home, "admin.yaml"))
	if code, _, _ := adminCLI.run(c, "agent", "kick", "--name", "worker", "--dry-run"); code != cli.ExitDryRun {
		t.Fatalf("dry run: exit %d", code)
	}
	if _, err := h.client(workerTok).Me(c); err != nil {
		t.Fatalf("a dry run must not sign the agent out: %v", err)
	}
	adminCLI.must(c, "agent", "kick", "--name", "worker")

	_, err := h.client(workerTok).Me(c)
	if e, ok := client.AsError(err); !ok || e.Code != "unauthenticated" {
		t.Fatalf("kicked agent's token: %v, want unauthenticated", err)
	}
	a, err := h.admin().GetAgent(c, "worker")
	if err != nil || a.Online || len(a.Labels) != 1 {
		t.Fatalf("kicked agent must stay, offline, with its labels: %v %+v", err, a)
	}
	// It comes back with a new token, and its queued message is still there.
	back, err := h.admin().Register(c, api.RegisterRequest{Name: "worker", RotateToken: true}, false)
	if err != nil {
		t.Fatal(err)
	}
	msgs, err := h.client(back.Token).Pull(c, 10, 0)
	if err != nil || len(msgs) != 1 || msgs[0].Body != "queued before the kick" {
		t.Fatalf("queued message after coming back: %v %+v", err, msgs)
	}
	if _, err := h.admin().KickAgent(c, "nobody", false); err == nil {
		t.Fatal("kicking an unknown agent must fail")
	}
}

// Machines are identified by the fingerprint their runners report: the same
// device is one machine however many agents, joins or host names it has;
// agents of runners that have not reported yet are grouped by host name;
// people are not on machines; machine nodes are not listed as a machine's
// agents but make it able to start sessions.
func TestMachinesAreUniqueAndSeparateFromNodes(t *testing.T) {
	c := ctx(t)
	h := startHub(t, filepath.Join(t.TempDir(), "hub.db"), app.DefaultMessagePolicy())
	tok := map[string]string{}
	for _, r := range []api.RegisterRequest{
		{Name: "mac-claude", Binding: api.Binding{Harness: "claude", Environment: "Alices-MacBook.local"}},
		{Name: "mac-codex", Binding: api.Binding{Harness: "codex", Environment: "alices-macbook"}},
		{Name: "old-codex", Binding: api.Binding{Harness: "codex", Environment: "192.168.1.42"}},
		{Name: "cloud-a", Binding: api.Binding{Harness: "claude-cloud", Environment: "claude-cloud_default"}},
		{Name: "vps-shell", Binding: api.Binding{Harness: "exec", Environment: "srv1"}},
		{Name: "alice"},
	} {
		tok[r.Name] = h.register(r)
	}
	// Before any report: grouped by host name (case and ".local" ignored).
	ms, err := h.admin().Machines(c)
	if err != nil {
		t.Fatal(err)
	}
	byName := func(ms []api.Machine) map[string]api.Machine {
		out := map[string]api.Machine{}
		for _, m := range ms {
			out[m.Name] = m
		}
		return out
	}
	m := byName(ms)
	if len(ms) != 3 || len(m["Alices-MacBook.local"].Agents) != 2 || !m["Alices-MacBook.local"].Legacy || len(m["srv1"].Agents) != 1 {
		t.Fatalf("legacy grouping: %+v", ms)
	}
	for _, x := range ms {
		for _, a := range x.Agents {
			if a == "alice" {
				t.Fatal("a person is not on a machine")
			}
		}
	}

	// Both Mac agents report the same fingerprint (new runners), one even
	// after a host name change: one machine, named after its join name.
	fp := strings.Repeat("ab", 16)
	r1 := api.MachineReport{Fingerprint: fp, Name: "alice-mac", Hostname: "Alices-MacBook.local", OS: "darwin", Arch: "arm64", MycoVersion: "v0.16.9"}
	if err := h.client(tok["mac-claude"]).ReportMachine(c, r1); err != nil {
		t.Fatal(err)
	}
	r2 := r1
	r2.Hostname, r2.Name = "Alices-MacBook-2.local", "something-else"
	if err := h.client(tok["mac-codex"]).ReportMachine(c, r2); err != nil {
		t.Fatal(err)
	}
	if err := h.client(tok["mac-claude"]).ReportRuntime(c, api.Runtime{CLI: "claude", CLIVersion: "2.1.240", Model: "claude-opus-5-5", ModelSource: "configured", Access: "workspace", RunnerSlots: &api.RunnerSlots{MaxConcurrent: 3, InUse: 3, Waiting: 2, At: time.Now(), Queue: []api.RunnerQueuedTask{{MessageID: "msg_waiting", Position: 2}}}}); err != nil {
		t.Fatal(err)
	}
	ms, _ = h.admin().Machines(c)
	m = byName(ms)
	mac, ok := m["alice-mac"]
	if !ok || mac.Legacy || len(mac.Agents) != 2 || mac.OS != "darwin" || mac.Hostname != "Alices-MacBook-2.local" || len(ms) != 3 {
		t.Fatalf("one machine for one device: %+v", ms)
	}
	if err := h.client(tok["old-codex"]).ReportMachine(c, api.MachineReport{Fingerprint: "x"}); err == nil {
		t.Fatal("a too-short fingerprint must be refused")
	}
	if err := h.client(tok["cloud-a"]).ReportMachine(c, api.MachineReport{Fingerprint: strings.Repeat("cd", 16)}); err == nil {
		t.Fatal("a cloud session must not create a machine")
	}

	// The overview (admin) carries machines, kinds and runtimes.
	ov, err := h.admin().Overview(c, 5)
	if err != nil {
		t.Fatal(err)
	}
	if len(ov.Machines) != 3 {
		t.Fatalf("overview machines: %+v", ov.Machines)
	}
	kinds := map[string]string{}
	for _, a := range ov.Agents {
		kinds[a.Agent.Name] = a.Agent.Kind
		if a.Agent.Name == "mac-claude" && (a.Agent.MachineID != mac.ID || a.Agent.Runtime == nil || a.Agent.Runtime.Model != "claude-opus-5-5") {
			t.Fatalf("mac-claude in the overview: %+v", a.Agent)
		}
		if a.Agent.Name == "old-codex" && !strings.HasPrefix(a.Agent.MachineID, "env:") {
			t.Fatalf("a legacy agent still gets its (legacy) machine: %+v", a.Agent)
		}
		if (a.Agent.Name == "cloud-a" || a.Agent.Name == "alice") && a.Agent.MachineID != "" {
			t.Fatalf("cloud sessions and people are not on machines: %+v", a.Agent)
		}
	}
	if kinds["vps-shell"] != "shell" || kinds["alice"] != "human" || kinds["cloud-a"] != "agent" {
		t.Fatalf("kinds: %v", kinds)
	}
	// Runtime survives actual strict HTTP decoding, SQLite and overview DTOs.
	for _, v := range ov.Agents {
		if v.Agent.Name == "mac-claude" {
			slots := v.Agent.Runtime.RunnerSlots
			if slots == nil || slots.Waiting != 2 || len(slots.Queue) != 1 || slots.Queue[0].Position != 2 {
				t.Fatalf("lost runtime slots: %+v", slots)
			}
		}
	}
	rc := h.client(tok["mac-claude"])
	if err := rc.ReportRuntime(c, api.Runtime{CLI: "claude", RunnerSlots: &api.RunnerSlots{MaxConcurrent: 3, InUse: 3, At: time.Now()}}); err != nil {
		t.Fatal(err)
	}
	fresh, err := rc.Me(c)
	if err != nil || fresh.Runtime == nil || fresh.Runtime.RunnerSlots == nil || len(fresh.Runtime.RunnerSlots.Queue) != 0 {
		t.Fatalf("queue not cleared: %+v %v", fresh, err)
	}
	if err := rc.ReportRuntime(c, api.Runtime{RunnerSlots: &api.RunnerSlots{MaxConcurrent: 3, InUse: 4, At: time.Now()}}); err == nil {
		t.Fatal("invalid slot counts accepted")
	}
	// An agent's own overview does not list machines.
	if ov, _ := h.client(tok["mac-claude"]).Overview(c, 5); len(ov.Machines) != 0 {
		t.Fatal("machines are for the admin view")
	}

	// Renaming: real machines yes, legacy ones say what to do.
	if err := h.admin().RenameMachine(c, mac.ID, "Alice 的 Mac"); err != nil {
		t.Fatal(err)
	}
	err = h.admin().RenameMachine(c, m["srv1"].ID, "VPS")
	if e, ok := client.AsError(err); !ok || e.Code != "invalid_state" {
		t.Fatalf("renaming a legacy machine: %v", err)
	}
	if err := h.client(tok["mac-claude"]).RenameMachine(c, mac.ID, "x"); err == nil {
		t.Fatal("an agent renamed a machine")
	}
	// A legacy machine (known only by its agents' host name) is removed by
	// removing its agents: a dry run names them, then they are gone.
	dry, err := h.admin().RemoveMachine(c, m["srv1"].ID, true)
	if err != nil || len(dry.Removed) != 1 || dry.Removed[0] != "vps-shell" {
		t.Fatalf("dry run removing a legacy machine: %v %+v", err, dry)
	}
	if _, err := h.admin().RemoveMachine(c, m["srv1"].ID, false); err != nil {
		t.Fatalf("removing a legacy machine: %v", err)
	}
	if _, err := h.admin().GetAgent(c, "vps-shell"); err == nil {
		t.Fatal("the legacy machine's agent is still there")
	}
	// No machine node: sessions cannot be started there.
	_, err = h.admin().SpawnOnMachine(c, mac.ID, api.SpawnRequest{CLI: "claude", Dir: "~"}, 5*time.Second)
	if e, ok := client.AsError(err); !ok || e.Code != "invalid_state" || !strings.Contains(e.Suggestion, "runner") {
		t.Fatalf("spawn without a machine node: %v", err)
	}
}

// `myco console link` prints one link with the hub's address and a fresh
// console token; opened in a browser the hub explains how to use it.
func TestConsoleAppLink(t *testing.T) {
	home := isolatedHome(t)
	c := ctx(t)
	h := startHub(t, filepath.Join(t.TempDir(), "hub.db"), app.DefaultMessagePolicy())
	adminCLI := newCLI(t, h, filepath.Join(home, "admin.yaml"))
	out := adminCLI.must(c, "console", "link", "--name", "work-mac")
	var res struct{ Link, Hub string }
	if err := json.Unmarshal([]byte(out), &res); err != nil {
		t.Fatalf("console link: %s", out)
	}
	base, tok, ok := strings.Cut(res.Link, "/c/")
	if !ok || base != h.url || !strings.HasPrefix(tok, app.PairingCodePrefix) {
		t.Fatalf("link %q", res.Link)
	}
	// The link carries a one-time code: the app trades it for its own token.
	paired, err := h.client("").Pair(c, tok, "work-mac")
	if err != nil {
		t.Fatalf("pairing: %v", err)
	}
	if _, err := h.client(paired.Token).ListEnrollments(c); err != nil {
		t.Fatalf("the paired token must work: %v", err)
	}
	if _, err := h.client("").Pair(c, tok, "again"); err == nil {
		t.Fatal("the link must work only once")
	}
	for _, path := range []string{"/c/" + tok, "/c/" + app.ConsoleTokenPrefix + "made-up"} {
		req, _ := http.NewRequest("GET", h.url+path, nil)
		req.Header.Set("Accept", "text/html")
		resp, err := http.DefaultClient.Do(req)
		if err != nil {
			t.Fatal(err)
		}
		body, _ := io.ReadAll(resp.Body)
		resp.Body.Close()
		if resp.StatusCode != 200 || !strings.Contains(string(body), "myco://add-hub?link=") || resp.Header.Get("Cache-Control") != "no-store" {
			t.Fatalf("%s: %d %s", path, resp.StatusCode, body)
		}
	}
}

// The administrator talks to agents from the console app: as
// "@console:<device>", past allow_from; conversations list the threads,
// with search and an agent filter; tasks can be corrected (steer).
func TestConsoleConversations(t *testing.T) {
	c := ctx(t)
	h := startHub(t, filepath.Join(t.TempDir(), "hub.db"), app.DefaultMessagePolicy())
	workerTok := h.register(api.RegisterRequest{Name: "worker", AllowFrom: []string{"lead"}})
	otherTok := h.register(api.RegisterRequest{Name: "other"})
	h.register(api.RegisterRequest{Name: "lead"})
	ct, err := h.admin().CreateConsoleToken(c, "alice-mac")
	if err != nil {
		t.Fatal(err)
	}
	con := h.client(ct.Token)
	worker, other := h.client(workerTok), h.client(otherTok)

	sent, err := con.ConsoleSend(c, api.SendRequest{To: "worker", Body: "请把 README 的安装一节改短"})
	if err != nil || sent.Message.From != "@console:owner" {
		t.Fatalf("console send (worker only allows lead): %v %+v", err, sent)
	}
	if _, err := con.ConsoleSend(c, api.SendRequest{To: "other", Body: "检查一下 CI"}); err != nil {
		t.Fatal(err)
	}
	msgs, err := worker.Pull(c, 10, 0)
	if err != nil || len(msgs) != 1 || msgs[0].From != "@console:owner" {
		t.Fatalf("worker pull: %v %+v", err, msgs)
	}
	if _, err := con.ConsoleSteer(c, sent.Message.ID, "只改安装一节"); err != nil {
		t.Fatalf("steer: %v", err)
	}
	if _, err := worker.Reply(c, sent.Message.ID, "改好了：```bash\nmyco join\n```", false); err != nil {
		t.Fatal(err)
	}

	cs, err := con.Conversations(c, "", "", 0, 0)
	if err != nil || len(cs) != 2 || cs[0].Agent != "worker" || cs[0].Messages != 3 || cs[0].Last.Type != "reply" || cs[0].First.Body != "请把 README 的安装一节改短" {
		t.Fatalf("conversations: %v %+v", err, cs)
	}
	if cs, _ := con.Conversations(c, "other", "", 0, 0); len(cs) != 1 || cs[0].Agent != "other" {
		t.Fatalf("agent filter: %+v", cs)
	}
	if cs, _ := con.Conversations(c, "", "myco join", 0, 0); len(cs) != 1 || cs[0].Agent != "worker" {
		t.Fatalf("search: %+v", cs)
	}
	if cs, _ := con.Conversations(c, "", "100%", 0, 0); len(cs) != 0 {
		t.Fatalf("LIKE wildcards must be literal: %+v", cs)
	}
	// Same conversation, next message: the same thread.
	next, err := con.ConsoleSend(c, api.SendRequest{To: "worker", Body: "再加一个例子", ThreadID: sent.Message.ThreadID})
	if err != nil || next.Message.ThreadID != sent.Message.ThreadID {
		t.Fatalf("follow-up: %v %+v", err, next)
	}

	// Agents cannot use the console routes, nor write to the console.
	if _, err := other.ConsoleSend(c, api.SendRequest{To: "worker", Body: "x"}); err == nil {
		t.Fatal("an agent sent as the console")
	}
	if _, err := other.Send(c, api.SendRequest{To: "@console:owner", Body: "x"}, false); err == nil {
		t.Fatal("an agent messaged the console directly")
	}
	lead := h.client(h.register(api.RegisterRequest{Name: "lead2"}))
	task, _ := lead.Send(c, api.SendRequest{To: "other", Body: "y"}, false)
	if _, err := con.ConsoleSteer(c, task.Message.ID, "z"); err == nil {
		t.Fatal("the console corrected an agent's task")
	}
	if _, err := con.ConsoleStop(c, task.Message.ID); err == nil {
		t.Fatal("the console stopped an agent's task")
	}

	// Stop: the task is closed as failed, once.
	run, _ := con.ConsoleSend(c, api.SendRequest{To: "worker", Body: "跑很久的任务"})
	if m, err := con.ConsoleStop(c, run.Message.ID); err != nil || m.Status != "failed" || m.Error != "stopped by the sender" {
		t.Fatalf("stop: %v %+v", err, m)
	}
	if _, err := con.ConsoleStop(c, run.Message.ID); err == nil {
		t.Fatal("stopped a finished task")
	}
}

// A task acked earlier and never closed is named on the next pull, with a
// hint to close it; once replied it is no longer named.
func TestInboxPullNamesTasksLeftOpen(t *testing.T) {
	home := isolatedHome(t)
	c := ctx(t)
	h := startHub(t, filepath.Join(t.TempDir(), "hub.db"), app.DefaultMessagePolicy())
	alice := newCLI(t, h, filepath.Join(home, "alice.yaml"))
	bob := newCLI(t, h, filepath.Join(home, "bob.yaml"))
	alice.must(c, "agent", "register", "--name", "alice")
	bob.must(c, "agent", "register", "--name", "bob")
	var sent api.SendResponse
	if err := json.Unmarshal([]byte(alice.must(c, "message", "send", "--to", "bob", "--body", "first job")), &sent); err != nil {
		t.Fatal(err)
	}
	bob.must(c, "inbox", "pull")
	bob.must(c, "message", "ack", "--id", sent.Message.ID)
	alice.must(c, "message", "send", "--to", "bob", "--body", "second job")
	var pulled struct {
		Messages []api.Message `json:"messages"`
		Open     []struct {
			ID string `json:"id"`
		} `json:"open"`
		Hint string `json:"hint"`
	}
	if err := json.Unmarshal([]byte(bob.must(c, "inbox", "pull")), &pulled); err != nil {
		t.Fatal(err)
	}
	if len(pulled.Messages) != 1 || len(pulled.Open) != 1 || pulled.Open[0].ID != sent.Message.ID || !strings.Contains(pulled.Hint, sent.Message.ID) {
		t.Fatalf("pull: %+v", pulled)
	}
	bob.must(c, "message", "reply", "--id", sent.Message.ID, "--body", "done")
	pulled.Open = nil
	if err := json.Unmarshal([]byte(bob.must(c, "inbox", "pull")), &pulled); err != nil {
		t.Fatal(err)
	}
	if len(pulled.Open) != 0 {
		t.Fatalf("still open after the reply: %+v", pulled.Open)
	}
}

// Waiting for messages is what a session does when it thinks it is done:
// a task it acked and never closed is named with what the wait returns,
// and on a timeout, so it gets closed instead of looking stuck.
func TestInboxWaitNamesTasksLeftOpen(t *testing.T) {
	home := isolatedHome(t)
	c := ctx(t)
	h := startHub(t, filepath.Join(t.TempDir(), "hub.db"), app.DefaultMessagePolicy())
	alice := newCLI(t, h, filepath.Join(home, "alice.yaml"))
	bob := newCLI(t, h, filepath.Join(home, "bob.yaml"))
	alice.must(c, "agent", "register", "--name", "alice")
	bob.must(c, "agent", "register", "--name", "bob")
	var sent api.SendResponse
	if err := json.Unmarshal([]byte(alice.must(c, "message", "send", "--to", "bob", "--body", "first job")), &sent); err != nil {
		t.Fatal(err)
	}
	bob.must(c, "inbox", "pull")
	bob.must(c, "message", "ack", "--id", sent.Message.ID)
	if code, _, e := bob.run(c, "inbox", "wait", "--timeout", "1s"); code == 0 || !strings.Contains(e, sent.Message.ID) {
		t.Fatalf("a timed-out wait should name the task left open: %d %s", code, e)
	}
	alice.must(c, "message", "send", "--to", "bob", "--body", "second job")
	var waited struct {
		Open []struct {
			ID string `json:"id"`
		} `json:"open"`
		Hint string `json:"hint"`
	}
	if err := json.Unmarshal([]byte(bob.must(c, "inbox", "wait", "--timeout", "5s")), &waited); err != nil {
		t.Fatal(err)
	}
	if len(waited.Open) != 1 || waited.Open[0].ID != sent.Message.ID || !strings.Contains(waited.Hint, sent.Message.ID) {
		t.Fatalf("wait: %+v", waited)
	}
}

// A message sent to whoever gave you a task you acked and never closed
// carries a hint: a send does not close the task, a reply does.
func TestSendToTaskSenderHintsReply(t *testing.T) {
	home := isolatedHome(t)
	c := ctx(t)
	h := startHub(t, filepath.Join(t.TempDir(), "hub.db"), app.DefaultMessagePolicy())
	alice := newCLI(t, h, filepath.Join(home, "alice.yaml"))
	bob := newCLI(t, h, filepath.Join(home, "bob.yaml"))
	carol := newCLI(t, h, filepath.Join(home, "carol.yaml"))
	alice.must(c, "agent", "register", "--name", "alice")
	bob.must(c, "agent", "register", "--name", "bob")
	carol.must(c, "agent", "register", "--name", "carol")
	var sent api.SendResponse
	if err := json.Unmarshal([]byte(alice.must(c, "message", "send", "--to", "bob", "--body", "a job")), &sent); err != nil {
		t.Fatal(err)
	}
	bob.must(c, "inbox", "pull")
	bob.must(c, "message", "ack", "--id", sent.Message.ID)
	var out struct {
		Message api.Message `json:"message"`
		Hint    string      `json:"hint"`
	}
	if err := json.Unmarshal([]byte(bob.must(c, "message", "send", "--to", "alice", "--type", "note", "--body", "done, here it is")), &out); err != nil {
		t.Fatal(err)
	}
	if out.Message.ID == "" || !strings.Contains(out.Hint, sent.Message.ID) || !strings.Contains(out.Hint, "message reply") {
		t.Fatalf("send to the task's sender: %+v", out)
	}
	out.Hint = ""
	if err := json.Unmarshal([]byte(bob.must(c, "message", "send", "--to", "carol", "--type", "note", "--body", "fyi")), &out); err != nil {
		t.Fatal(err)
	}
	if out.Hint != "" {
		t.Fatalf("hint on a send to someone else: %q", out.Hint)
	}
	bob.must(c, "message", "reply", "--id", sent.Message.ID, "--body", "done")
	out.Hint = ""
	if err := json.Unmarshal([]byte(bob.must(c, "message", "send", "--to", "alice", "--type", "note", "--body", "one more thing")), &out); err != nil {
		t.Fatal(err)
	}
	if out.Hint != "" {
		t.Fatalf("hint after the task was replied: %q", out.Hint)
	}
}
