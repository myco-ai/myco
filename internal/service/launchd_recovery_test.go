package service

import (
	"context"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"
)

func TestServiceCommandHonorsRestartDeadline(t *testing.T) {
	ctx, cancel := context.WithCancel(t.Context())
	cancel()
	binary, err := os.Executable()
	if err != nil {
		t.Fatal(err)
	}
	if _, err := (ExecRunner{Context: ctx}).Run(binary, "-test.run=^$"); err == nil {
		t.Fatal("service command ignored expired restart context")
	}
}

// Models xpcproxy rejecting the updated executable before myco can run.
type rejectedLaunch struct {
	prints, reviveAt             int
	calls                        [][]string
	stopped, reloaded, failAgain bool
	code                         int
}

func (r *rejectedLaunch) Run(name string, args ...string) (string, error) {
	r.calls = append(r.calls, append([]string{name}, args...))
	if name == "kill" {
		r.stopped = true
	}
	if len(args) > 0 && args[0] == "bootout" {
		r.stopped = true
	}
	if len(args) > 0 && args[0] == "bootstrap" {
		r.reloaded = true
	}
	if len(args) > 0 && args[0] == "print" {
		r.prints++
		if !r.stopped {
			return "state = running\npid = 42\n", nil
		}
		if (r.reloaded && !r.failAgain) || (r.reviveAt > 0 && r.prints >= r.reviveAt) {
			return "state = running\npid = 84\n", nil
		}
		return "state = spawn scheduled\nlast exit code = " + map[int]string{78: "78: EX_CONFIG", 1: "1"}[r.code] + "\n", nil
	}
	return "", nil
}

func TestLaunchdRestartReregistersRejectedJobOncePreservingPlist(t *testing.T) {
	r := &rejectedLaunch{code: 78}
	l := &Launchd{Home: t.TempDir(), UID: 501, R: r}
	contents := strings.Replace(l.Plist(spec), "<key>RunAtLoad</key>", "<key>SpawnConstraint</key><dict><key>validation-category</key><integer>6</integer></dict>\n<key>RunAtLoad</key>", 1)
	if err := os.MkdirAll(filepath.Dir(l.file()), 0700); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(l.file(), []byte(contents), 0600); err != nil {
		t.Fatal(err)
	}
	oldTime := time.Now().Add(-time.Hour)
	if err := os.Chtimes(l.file(), oldTime, oldTime); err != nil {
		t.Fatal(err)
	}
	if err := l.Restart(); err != nil {
		t.Fatal(err)
	}
	boots := 0
	for _, c := range r.calls {
		if len(c) > 1 && c[0] == "launchctl" && c[1] == "bootstrap" {
			boots++
		}
	}
	if boots != 1 {
		t.Fatalf("rejected registration was not refreshed exactly once: %v", r.calls)
	}
	b, err := os.ReadFile(l.file())
	if err != nil || string(b) != contents {
		t.Fatal("recovery rewrote installed configuration")
	}
	info, err := os.Stat(l.file())
	if err != nil || !info.ModTime().After(oldTime) {
		t.Fatal("recovery did not refresh installed manifest metadata")
	}
}

func TestLaunchdRestartReportsRepeatedRejectionWithoutReloadLoop(t *testing.T) {
	r := &rejectedLaunch{code: 78, failAgain: true}
	l := &Launchd{Home: t.TempDir(), UID: 501, R: r}
	if err := os.MkdirAll(filepath.Dir(l.file()), 0700); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(l.file(), []byte(l.Plist(spec)), 0600); err != nil {
		t.Fatal(err)
	}
	if err := l.Restart(); err == nil || !strings.Contains(err.Error(), "78") {
		t.Fatalf("rejection was reported as success: %v", err)
	}
	boots := 0
	for _, c := range r.calls {
		if len(c) > 1 && c[1] == "bootstrap" {
			boots++
		}
	}
	if boots != 1 {
		t.Fatalf("unbounded recovery: %v", r.calls)
	}
}

func TestLaunchdStatusIncludesSpawnFailure(t *testing.T) {
	l := &Launchd{Home: t.TempDir(), UID: 501, R: &rejectedLaunch{code: 78, stopped: true}}
	s, err := l.Status()
	if err != nil {
		t.Fatal(err)
	}
	if s.Running || !strings.Contains(s.Detail, "spawn scheduled") || !strings.Contains(s.Detail, "78") {
		t.Fatalf("failure hidden: %+v", s)
	}
}

func TestLaunchdRestartDoesNotReregisterApplicationFailure(t *testing.T) {
	oldGrace, oldPoll := launchdReadyGrace, launchdRestartPoll
	launchdReadyGrace, launchdRestartPoll = 5*time.Millisecond, time.Millisecond
	defer func() { launchdReadyGrace, launchdRestartPoll = oldGrace, oldPoll }()
	r := &rejectedLaunch{code: 1}
	l := &Launchd{Home: t.TempDir(), UID: 501, R: r}
	if err := l.Restart(); err == nil {
		t.Fatal("non-running application reported as restarted")
	}
	if r.reloaded {
		t.Fatal("application failure changed service registration")
	}
}

func TestLaunchdRecoveryDoesNotBootOutConcurrentHealthyReplacement(t *testing.T) {
	r := &rejectedLaunch{code: 78, reviveAt: 5}
	l := &Launchd{Home: t.TempDir(), UID: 501, R: r}
	if err := os.MkdirAll(filepath.Dir(l.file()), 0700); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(l.file(), []byte(l.Plist(spec)), 0600); err != nil {
		t.Fatal(err)
	}
	if err := l.Restart(); err != nil {
		t.Fatal(err)
	}
	for _, c := range r.calls {
		if len(c) > 1 && c[1] == "bootout" {
			t.Fatalf("booted out healthy replacement: %v", r.calls)
		}
	}
}

// The first rejection can be a signing termination rather than an exit code.
// launchd's next (throttled) spawn is where EX_CONFIG becomes observable.
type throttledRejectedLaunch struct {
	rejectedLaunch
	stoppedAt time.Time
}

func (r *throttledRejectedLaunch) Run(name string, args ...string) (string, error) {
	if name == "kill" && len(args) > 0 && args[0] == "-TERM" {
		r.stoppedAt = time.Now()
	}
	out, err := r.rejectedLaunch.Run(name, args...)
	if len(args) > 0 && args[0] == "print" && r.stopped && !r.reloaded && time.Since(r.stoppedAt) < 10500*time.Millisecond {
		return "state = waiting\n", nil
	}
	return out, err
}
func TestLaunchdRestartObservesEXCONFIGAfterThrottledSigningFailure(t *testing.T) {
	r := &throttledRejectedLaunch{rejectedLaunch: rejectedLaunch{code: 78}}
	l := &Launchd{Home: t.TempDir(), UID: 501, R: r}
	if err := os.MkdirAll(filepath.Dir(l.file()), 0700); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(l.file(), []byte(l.Plist(spec)), 0600); err != nil {
		t.Fatal(err)
	}
	if err := l.Restart(); err != nil {
		t.Fatalf("missed rejected retry after launchd's throttle: %v", err)
	}
	if !r.reloaded {
		t.Fatal("rejected job registration was not refreshed")
	}
}
