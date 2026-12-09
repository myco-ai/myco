package cli

import (
	"os"
	"path/filepath"
	"strings"
	"testing"
)

func TestIsRunnerAll(t *testing.T) {
	for args, want := range map[string]bool{
		"/usr/local/bin/myco runner start --all --log-level info": true,
		"myco runner start --all=true":                            true,
		"/home/u/.local/bin/myco runner start --agent x":          false,
		"myco runner service install":                             false,
		"/usr/bin/python runner start --all":                      false,
		"myco":                                                    false,
	} {
		if got := isRunnerAll(strings.Fields(args)); got != want {
			t.Errorf("%q: %v", args, got)
		}
	}
}

func TestRunnerProcessRunningScansProc(t *testing.T) {
	proc := t.TempDir()
	write := func(pid, cmdline string) {
		os.MkdirAll(filepath.Join(proc, pid), 0o755)
		os.WriteFile(filepath.Join(proc, pid, "cmdline"), []byte(cmdline), 0o644)
	}
	write("1", "/sbin/init\x00")
	write("self", "ignored")
	write("42", "/usr/local/bin/myco\x00runner\x00start\x00--agent\x00x\x00")
	if runnerProcessRunning(proc, 0) {
		t.Fatal("no runner --all yet")
	}
	write("77", "/usr/local/bin/myco\x00runner\x00start\x00--all\x00--log-level\x00info\x00")
	if !runnerProcessRunning(proc, 0) {
		t.Fatal("runner --all not found")
	}
	if runnerProcessRunning(proc, 77) {
		t.Fatal("this process is not another runner")
	}
}

// The join's last line says whether the runner runs and, when it does not
// (or not for good), the exact command.
func TestRunnerOutcomeLine(t *testing.T) {
	for _, tc := range []struct {
		o    runnerOutcome
		want string
	}{
		{runnerOutcome{Manager: "systemd-system", Running: true}, "running in the background (systemd-system)"},
		{runnerOutcome{Manager: managerDetached, Running: true, PID: 9, Command: runnerStartCmd}, "stops at reboot; then run `myco runner start --all`"},
		{runnerOutcome{Manager: managerDetached, Running: true, Command: runnerStartCmd}, "already running"},
		{runnerOutcome{Manager: "systemd", Command: "myco runner service status"}, "installed (systemd) but not running yet"},
		{runnerOutcome{Manager: managerNone, Command: runnerStartCmd}, "NOT running; run `myco runner start --all`"},
	} {
		if got := tc.o.line(); !strings.Contains(got, tc.want) {
			t.Errorf("%+v: %q, want %q", tc.o, got, tc.want)
		}
	}
}
