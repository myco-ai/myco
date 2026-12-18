package integration_test

import (
	"bytes"
	"context"
	"encoding/json"
	"net/http"
	"os"
	"path/filepath"
	"runtime"
	"strings"
	"testing"

	"github.com/myco-ai/myco/internal/api"
	"github.com/myco-ai/myco/internal/app"
	"github.com/myco-ai/myco/internal/cli"
	"github.com/myco-ai/myco/internal/client"
	"github.com/myco-ai/myco/internal/e2e"
)

// sealFor does what the App does when its owner enters a value.
func sealFor(t *testing.T, c context.Context, owner *client.Client, approvalID, secretID, value string) {
	t.Helper()
	sec, err := owner.OwnedSecret(c, secretID)
	if err != nil {
		t.Fatal(err)
	}
	sender, err := e2e.NewIdentity()
	if err != nil {
		t.Fatal(err)
	}
	v := sec.Version + 1
	sealed, err := e2e.Seal(sender, e2e.SecretHeader(sec.OwnerID, sec.Agent, sec.ID, v), []byte(value), []string{sec.Recipient.Enc})
	if err != nil {
		t.Fatal(err)
	}
	if _, err := owner.ApproveWith(c, approvalID, api.SecretValue{Sealed: sealed, SignKey: sender.Public().Sign, Version: v}); err != nil {
		t.Fatal(err)
	}
}

func (e *cliEnv) runIn(c context.Context, stdin string, args ...string) (int, string, string) {
	var out, errb bytes.Buffer
	code := cli.Run(c, args, strings.NewReader(stdin), &out, &errb, func(k string) string { return e.env[k] }, false)
	return code, out.String(), errb.String()
}

// The CLI's way: request, the owner enters it, run a command with it (its
// output masked), a command not allowed yet waits for the owner, revoke
// deletes this computer's copy.
func TestSecretCLIEndToEnd(t *testing.T) {
	if runtime.GOOS == "windows" {
		t.Skip("uses a POSIX shell")
	}
	home := isolatedHome(t)
	c := ctx(t)
	h := startHub(t, filepath.Join(t.TempDir(), "hub.db"), app.DefaultMessagePolicy())
	console, err := h.admin().CreateConsoleToken(c, "owner-app")
	if err != nil {
		t.Fatal(err)
	}
	owner := h.client(console.Token)
	worker := newCLI(t, h, filepath.Join(home, "worker.yaml"))
	worker.env[agentsecretEnv] = "file"
	worker.must(c, "agent", "register", "--name", "worker")

	if code, _, errb := worker.run(c, "secret", "run", "--with", "API_KEY", "--", "sh", "-c", "true"); code != 3 {
		t.Fatalf("run before any secret: exit %d %s", code, errb)
	}
	if code, _, _ := worker.run(c, "secret", "request", "API_KEY", "--for-command", "sh", "--reason", "call the API", "--dry-run"); code != 10 {
		t.Fatalf("dry run exit %d", code)
	}
	out := worker.must(c, "secret", "request", "API_KEY", "--for-command", "sh", "--reason", "call the API")
	var sec api.Secret
	if err := json.Unmarshal([]byte(out), &sec); err != nil || sec.State != "pending" || sec.ApprovalID == "" {
		t.Fatalf("request %s %v", out, err)
	}
	if code, _, errb := worker.run(c, "secret", "run", "--with", "API_KEY", "--", "sh", "-c", "true"); code != 5 || !strings.Contains(errb, "waiting for its owner") {
		t.Fatalf("run before it was entered: exit %d %s", code, errb)
	}
	sealFor(t, c, owner, sec.ApprovalID, sec.ID, fakeSecretValue)

	// Run: the value reaches the command, masked in what it prints, in
	// the clear and in base64; its exit status passes through.
	code, stdout, stderr := worker.run(c, "secret", "run", "--with", "API_KEY", "--", "sh", "-c",
		`echo "key=$API_KEY"; printf %s "$API_KEY" | base64; echo "err $API_KEY" >&2; test "$API_KEY" = "`+fakeSecretValue+`" && exit 3`)
	if code != 3 {
		t.Fatalf("exit %d (the value did not arrive intact?) %s %s", code, stdout, stderr)
	}
	if strings.Contains(stdout+stderr, fakeSecretValue) || strings.Count(stdout, "[redacted:API_KEY]") != 2 || !strings.Contains(stderr, "err [redacted:API_KEY]") {
		t.Fatalf("output not masked:\n%s\n%s", stdout, stderr)
	}
	// It is on this computer, encrypted.
	if out := worker.must(c, "secret", "list"); !strings.Contains(out, `"on_this_computer": true`) {
		t.Fatalf("list %s", out)
	}
	files, _ := filepath.Glob(filepath.Join(home, ".myco", "secrets", "values", "*", "worker", "API_KEY.json"))
	if len(files) != 1 {
		t.Fatalf("stored files %v", files)
	}
	if b, _ := os.ReadFile(files[0]); bytes.Contains(b, []byte(fakeSecretValue)) {
		t.Fatal("stored in the clear")
	}

	// Another program: stopped and put to the owner; allowed once, it runs once.
	code, _, stderr = worker.run(c, "secret", "run", "--with", "API_KEY=TOKEN", "--", "env")
	if code != 4 || !strings.Contains(stderr, "approval_pending") {
		t.Fatalf("env not stopped: exit %d %s", code, stderr)
	}
	ap := pendingApproval(t, c, owner, "secret_command")
	if _, err := owner.ApproveWith(c, ap.ID, api.SecretCommandNarrow{}); err != nil {
		t.Fatal(err)
	}
	code, stdout, _ = worker.run(c, "secret", "run", "--with", "API_KEY=TOKEN", "--", "env")
	if code != 0 || !strings.Contains(stdout, "TOKEN=[redacted:API_KEY]") || strings.Contains(stdout, fakeSecretValue) {
		t.Fatalf("env once: exit %d %s", code, stdout)
	}
	if code, _, _ := worker.run(c, "secret", "run", "--with", "API_KEY", "--", "env"); code != 4 {
		t.Fatalf("allowed once ran twice: exit %d", code)
	}
	// Variables that change how programs run are refused.
	if code, _, _ := worker.run(c, "secret", "run", "--with", "API_KEY=PATH", "--", "sh", "-c", "true"); code != 2 {
		t.Fatalf("PATH accepted: exit %d", code)
	}

	// Revoked in the App: refused, and this computer's copy is deleted.
	if _, err := owner.RevokeOwnedSecret(c, sec.ID); err != nil {
		t.Fatal(err)
	}
	if code, _, errb := worker.run(c, "secret", "run", "--with", "API_KEY", "--", "sh", "-c", "true"); code != 5 || !strings.Contains(errb, "revoked") {
		t.Fatalf("revoked still ran: exit %d %s", code, errb)
	}
	if _, err := os.Stat(files[0]); !os.IsNotExist(err) {
		t.Fatalf("this computer kept a revoked secret: %v", err)
	}

	// A value typed at this computer: stored here, the hub learns its name only.
	code, out, errb := worker.runIn(c, fakeSecretValue+"\n", "secret", "set", "LOCAL_TOKEN", "--for-command", "sh", "--file", "-")
	if code != 0 || strings.Contains(out, fakeSecretValue) {
		t.Fatalf("set: exit %d %s %s", code, out, errb)
	}
	code, stdout, _ = worker.run(c, "secret", "run", "--with", "LOCAL_TOKEN", "--", "sh", "-c", `test "$LOCAL_TOKEN" = "`+fakeSecretValue+`" && echo same`)
	if code != 0 || strings.TrimSpace(stdout) != "same" {
		t.Fatalf("local value: exit %d %q", code, stdout)
	}
	if out := worker.must(c, "secret", "revoke", "LOCAL_TOKEN"); !strings.Contains(out, `"state": "revoked"`) {
		t.Fatalf("revoke %s", out)
	}

	// An older hub (no secret routes) is named as such.
	rewrite := func(r *http.Request) {
		if strings.Contains(r.URL.Path, "/secret") {
			r.URL.Path = "/v1/me/old-hub-has-no-such-route"
		}
	}
	h.rewrite.Store(&rewrite)
	if code, _, errb := worker.run(c, "secret", "list"); code != 12 || !strings.Contains(errb, "upgrad") {
		t.Fatalf("old hub: exit %d %s", code, errb)
	}
}

const agentsecretEnv = "MYCO_SECRET_STORE"
