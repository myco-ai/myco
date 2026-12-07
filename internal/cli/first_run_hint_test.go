package cli

import (
	"path/filepath"
	"strings"
	"testing"

	"github.com/myco-ai/myco/internal/config"
)

// Before any agent joined, an agent command says the next step of a first
// run, not which environment variables to set.
func TestNoAgentTokenSaysHowToJoin(t *testing.T) {
	home := t.TempDir()
	t.Setenv("HOME", home)
	t.Setenv("USERPROFILE", home)
	h := &harnessT{t, map[string]string{"MYCO_HUB": "http://127.0.0.1:1"}}
	code, _, stderr := h.run("inbox", "pull")
	if code != ExitUsage || !strings.Contains(stderr, "join link") || !strings.Contains(stderr, "myco join") {
		t.Fatalf("no machine yet: %d %s", code, stderr)
	}
	m := &config.Machine{}
	m.Put(config.MachineHub{Hub: "http://127.0.0.1:1", Machine: "box", EnrollToken: "fixture-enroll"})
	if err := config.SaveMachine(filepath.Join(home, ".myco", "config.yaml"), m); err != nil {
		t.Fatal(err)
	}
	code, _, stderr = h.run("inbox", "pull")
	if code != ExitUsage || !strings.Contains(stderr, "has joined http://127.0.0.1:1") || !strings.Contains(stderr, "myco join") {
		t.Fatalf("machine joined, no agent: %d %s", code, stderr)
	}
}
