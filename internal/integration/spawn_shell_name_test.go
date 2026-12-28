package integration_test

import (
	"context"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/myco-ai/myco/internal/api"
	"github.com/myco-ai/myco/internal/app"
	"github.com/myco-ai/myco/internal/client"
	"github.com/myco-ai/myco/internal/config"
	"github.com/myco-ai/myco/internal/testutil"
)

// A computer the hub numbered ("mac-2", as another had its name) whose
// machine.yaml still says the old prefix: its terminal is added under the
// name the hub knows it by, and adding the same folder again makes another
// terminal instead of failing.
func TestShellNodeOnARenumberedMachine(t *testing.T) {
	testutil.NeedsPOSIXShell(t)
	home := isolatedHome(t)
	proj := filepath.Join(home, "proj")
	if err := os.MkdirAll(proj, 0o700); err != nil {
		t.Fatal(err)
	}
	c := ctx(t)
	h := startHub(t, filepath.Join(t.TempDir(), "hub.db"), app.DefaultMessagePolicy())
	link := func() *api.CreateEnrollmentResponse {
		t.Helper()
		l, err := h.admin().CreateEnrollment(c, api.CreateEnrollmentRequest{Kind: "link", AllowFrom: []string{"lead"}, MaxUses: 1, TTLSeconds: 3600}, false)
		if err != nil {
			t.Fatal(err)
		}
		return l
	}
	lead := newCLI(t, h, filepath.Join(home, "lead.yaml"))
	lead.must(c, "agent", "register", "--name", "lead")
	other, err := client.New(h.url, link().Token)
	if err != nil {
		t.Fatal(err)
	}
	if _, err := other.Join(c, "mac", false); err != nil {
		t.Fatal(err)
	}

	cfg := filepath.Join(home, ".myco", "config.yaml")
	box := newCLI(t, h, cfg)
	delete(box.env, "MYCO_HUB")
	delete(box.env, "MYCO_ADMIN_TOKEN")
	box.env["PATH"] = os.Getenv("PATH")
	box.must(c, "machine", "join", "--link", link().JoinURL, "--machine", "mac", "--allow-shell", "--no-service")
	start := func() func() {
		rctx, stop := context.WithCancel(c)
		done := make(chan struct{})
		go func() { defer close(done); box.run(rctx, "runner", "start", "--all", "--log-level", "error") }()
		return func() { stop(); <-done }
	}
	find := func() (id string) {
		t.Helper()
		for i := 0; i < 100; i++ {
			ms, err := h.admin().Machines(c)
			if err != nil {
				t.Fatal(err)
			}
			for _, m := range ms {
				if m.Node == "mac-2-machine" {
					return m.ID
				}
			}
			time.Sleep(100 * time.Millisecond)
		}
		t.Fatal("the computer's node never came up as mac-2-machine")
		return ""
	}
	stop := start()
	id := find()
	stop()
	mf, err := config.LoadMachine(cfg)
	if err != nil || mf == nil || mf.NamePrefix != "mac-2-" {
		t.Fatalf("machine.yaml: %+v %v", mf, err)
	}
	mf.NamePrefix = "mac-"
	if err := config.SaveMachine(cfg, mf); err != nil {
		t.Fatal(err)
	}
	t.Cleanup(start())
	for _, want := range []string{"mac-2-proj-shell", "mac-2-proj-shell-2"} {
		res, err := h.admin().SpawnOnMachine(c, id, api.SpawnRequest{CLI: "exec", Dir: proj, AllowFrom: []string{"lead"}}, 30*time.Second)
		if err != nil || res.Agent != want {
			t.Fatalf("want %s: %+v %v", want, res, err)
		}
	}
	// Both take commands.
	for _, name := range []string{"mac-2-proj-shell", "mac-2-proj-shell-2"} {
		if out := lead.must(c, "exec", "--to", name, "--cmd", "pwd", "--timeout", "30s"); !strings.Contains(out, "proj") {
			t.Fatalf("exec on %s: %s", name, out)
		}
	}
}
