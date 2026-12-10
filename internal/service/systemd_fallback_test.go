package service

import (
	"errors"
	"os"
	"path/filepath"
	"runtime"
	"strings"
	"testing"
	"time"
)

// busRunner answers systemctl --user only through the bus under
// /run/user/<uid>, once linger has created it (a root login whose terminal
// did not set XDG_RUNTIME_DIR).
type busRunner struct {
	fakeRunner
	runtime   string // RuntimeRoot/<uid>
	makeBus   bool   // enable-linger brings the user manager up
	userWorks bool   // the user manager answers through its bus
}

func (b *busRunner) Run(name string, args ...string) (string, error) {
	call := strings.Join(append([]string{name}, args...), " ")
	b.calls = append(b.calls, append([]string{name}, args...))
	switch {
	case strings.HasPrefix(call, "loginctl enable-linger"):
		if b.makeBus {
			os.MkdirAll(b.runtime, 0o755)
			os.WriteFile(filepath.Join(b.runtime, "bus"), nil, 0o600)
		}
		return "", nil
	case strings.HasPrefix(call, "loginctl show-user"):
		return "Linger=no\n", nil
	case strings.Contains(call, "systemctl --user"):
		if b.userWorks && strings.HasPrefix(call, "env XDG_RUNTIME_DIR="+b.runtime+" DBUS_SESSION_BUS_ADDRESS=unix:path="+b.runtime+"/bus ") {
			return "", nil
		}
		return "Failed to get D-Bus connection: No such file or directory", errors.New("exit status 1")
	}
	return "", nil
}

func fastBus(t *testing.T) {
	busWait, busPoll = 50*time.Millisecond, time.Millisecond
	t.Cleanup(func() { busWait, busPoll = 5*time.Second, 200*time.Millisecond })
}

func newFallback(t *testing.T, r Runner, uid int) *Systemd {
	root := t.TempDir()
	return &Systemd{Home: filepath.Join(root, "home"), R: r, User: "root", UID: uid,
		Getenv:      func(string) string { return "" },
		RuntimeRoot: filepath.Join(root, "run/user"), SystemDir: filepath.Join(root, "etc/systemd/system"),
		SystemdRun: filepath.Join(root, "run/systemd/system")}
}

// No D-Bus in the login: linger brings up the user's manager, and every
// systemctl --user command then names its bus.
func TestSystemdPrepareReachesUserBusThroughLinger(t *testing.T) {
	linuxOnly(t)
	fastBus(t)
	r := &busRunner{makeBus: true, userWorks: true}
	s := newFallback(t, r, 0)
	r.runtime = s.runtimeDir()
	os.MkdirAll(s.SystemdRun, 0o755)
	if err := s.Prepare(); err != nil {
		t.Fatal(err)
	}
	if s.System() || s.Name() != "systemd" {
		t.Fatalf("want the user unit, got %s", s.Name())
	}
	p, _ := s.PlanInstall(spec)
	if err := Apply(p, r); err != nil {
		t.Fatalf("apply: %v", err)
	}
	want := "env XDG_RUNTIME_DIR=" + r.runtime + " DBUS_SESSION_BUS_ADDRESS=unix:path=" + r.runtime + "/bus systemctl --user restart --no-block myco-runner.service"
	if got := strings.Join(p.Commands[len(p.Commands)-1], " "); got != want {
		t.Fatalf("restart: %q\nwant %q", got, want)
	}
	if !strings.Contains(p.Content, "WantedBy=default.target") || strings.Contains(p.Content, "User=") {
		t.Fatalf("user unit:\n%s", p.Content)
	}
}

// Root on a server whose user manager never answers (no user bus at all):
// a system unit, run as root, enabled at boot.
func TestSystemdPrepareFallsBackToSystemUnitForRoot(t *testing.T) {
	linuxOnly(t)
	fastBus(t)
	r := &busRunner{}
	s := newFallback(t, r, 0)
	r.runtime = s.runtimeDir()
	os.MkdirAll(s.SystemdRun, 0o755)
	// A user unit from an earlier attempt that never ran.
	os.MkdirAll(filepath.Dir(s.userFile()), 0o755)
	os.WriteFile(s.userFile(), []byte("[Service]\n"), 0o644)
	if err := s.Prepare(); err != nil {
		t.Fatal(err)
	}
	if !s.System() || s.Name() != "systemd-system" {
		t.Fatalf("want the system unit, got %s", s.Name())
	}
	if exists(s.userFile()) {
		t.Fatal("the stale user unit must go")
	}
	p, _ := s.PlanInstall(spec)
	for _, want := range []string{"User=root\n", "Environment=HOME=" + s.Home + "\n", "WantedBy=multi-user.target", "ExecStart=/Users/me/.local/bin/myco runner start --all"} {
		if !strings.Contains(p.Content, want) {
			t.Fatalf("system unit missing %q:\n%s", want, p.Content)
		}
	}
	if p.File != filepath.Join(s.SystemDir, "myco-runner.service") {
		t.Fatalf("file %s", p.File)
	}
	var got []string
	for _, c := range p.Commands {
		got = append(got, strings.Join(c, " "))
	}
	if want := "systemctl daemon-reload|systemctl enable myco-runner.service|systemctl restart --no-block myco-runner.service"; strings.Join(got, "|") != want {
		t.Fatalf("commands %v", got)
	}
	if err := Apply(p, r); err != nil {
		t.Fatal(err)
	}

	// Later commands (status, restart, uninstall) find the system unit
	// without being told.
	later := newFallback(t, &fakeRunner{output: map[string]string{
		"systemctl show myco-runner.service --property=ActiveState,SubState,MainPID": "ActiveState=active\nSubState=running\nMainPID=7\n"}}, 0)
	later.Home, later.SystemDir, later.RuntimeRoot = s.Home, s.SystemDir, s.RuntimeRoot
	st, _ := later.Status()
	if !st.Installed || !st.Running || st.PID != 7 || st.Manager != "systemd-system" {
		t.Fatalf("status %+v", st)
	}
	if err := Reachable(later); err != nil {
		t.Fatalf("a system unit needs no user bus: %v", err)
	}
	u := later.PlanUninstall()
	if strings.Join(u.Commands[0], " ") != "-systemctl disable --now myco-runner.service" || u.File != p.File {
		t.Fatalf("uninstall %+v", u)
	}
	if err := later.Restart(); err != nil {
		t.Fatal(err)
	}
	calls := later.R.(*fakeRunner).calls
	if last := strings.Join(calls[len(calls)-1], " "); last != "systemctl restart myco-runner.service" {
		t.Fatalf("restart %q", last)
	}

	// Re-installing keeps the system unit instead of trying the user one.
	again := newFallback(t, &fakeRunner{}, 0)
	again.Home, again.SystemDir = s.Home, s.SystemDir
	if err := again.Prepare(); err != nil || !again.System() {
		t.Fatalf("re-install: %v system=%v", err, again.System())
	}
}

// Without systemd running (a container, WSL without systemd), or for a
// user who is not root, there is nothing to install into.
func TestSystemdPrepareNoManager(t *testing.T) {
	linuxOnly(t)
	fastBus(t)
	for _, uid := range []int{0, 1000} {
		r := &busRunner{}
		s := newFallback(t, r, uid)
		r.runtime = s.runtimeDir()
		if uid != 0 {
			os.MkdirAll(s.SystemdRun, 0o755) // systemd runs, but this user cannot install system units
		}
		if err := s.Prepare(); !errors.Is(err, ErrNoUserManager) {
			t.Fatalf("uid %d: %v", uid, err)
		}
		if uid == 0 && len(r.calls) != 1 {
			t.Fatalf("without systemd running, nothing to bring up: %v", r.calls)
		}
		if s.System() {
			t.Fatalf("uid %d: no system unit without root and systemd", uid)
		}
	}
}

// A login that did set XDG_RUNTIME_DIR talks to its manager as before.
func TestSystemdCommandsUnchangedWithSessionBus(t *testing.T) {
	linuxOnly(t)
	s := newFallback(t, &fakeRunner{}, 1000)
	s.Getenv = func(k string) string { return map[string]string{"XDG_RUNTIME_DIR": "/run/user/1000"}[k] }
	os.MkdirAll(s.runtimeDir(), 0o755)
	os.WriteFile(filepath.Join(s.runtimeDir(), "bus"), nil, 0o600)
	if err := s.Prepare(); err != nil {
		t.Fatal(err)
	}
	if got := strings.Join(s.ctl("daemon-reload"), " "); got != "systemctl --user daemon-reload" {
		t.Fatalf("%q", got)
	}
}

// systemd runs only on Linux; its paths and units are Linux paths.
func linuxOnly(t *testing.T) {
	t.Helper()
	if runtime.GOOS != "linux" {
		t.Skip("systemd is Linux only")
	}
}
