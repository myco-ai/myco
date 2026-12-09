package service

import (
	"fmt"
	"os"
	"os/user"
	"path/filepath"
	"regexp"
	"strconv"
	"strings"
	"time"
)

// Systemd manages a systemd --user unit on Linux, or, for root on a server
// whose user manager cannot be reached, a system unit that runs as root.
type Systemd struct {
	Home string
	R    Runner
	// ID names the service (default: the runner's).
	ID ID
	// User is the account the unit belongs to (default: the current one).
	User string
	// UID is that account's numeric id (Detect sets it).
	UID int
	// Mode is ModeUser (systemctl --user) or ModeSystem (a unit under
	// SystemDir run by the system manager). "" picks the one installed:
	// the system unit when only it exists, else the user unit.
	Mode string
	// Getenv reads the environment (default os.Getenv).
	Getenv func(string) string
	// RuntimeRoot holds the users' runtime directories (default /run/user).
	RuntimeRoot string
	// SystemDir holds system units (default /etc/systemd/system).
	SystemDir string
	// SystemdRun exists when systemd is the running init (default
	// /run/systemd/system).
	SystemdRun string

	// busEnv: reach the user manager through RuntimeRoot/<uid>/bus even
	// though the environment does not say where it is (set by Prepare).
	busEnv bool
}

// Systemd modes.
const (
	ModeUser   = "user"
	ModeSystem = "system"
)

// Waiting for the user's bus to appear once linger is on (tests shorten it).
var (
	busWait = 5 * time.Second
	busPoll = 200 * time.Millisecond
)

func (s *Systemd) getenv(k string) string {
	if s.Getenv != nil {
		return s.Getenv(k)
	}
	return os.Getenv(k)
}

func orPath(v, def string) string {
	if v != "" {
		return v
	}
	return def
}

func (s *Systemd) runtimeDir() string {
	return filepath.Join(orPath(s.RuntimeRoot, "/run/user"), strconv.Itoa(s.UID))
}

func (s *Systemd) userFile() string {
	return filepath.Join(s.Home, ".config", "systemd", "user", s.unit())
}

func (s *Systemd) systemFile() string {
	return filepath.Join(orPath(s.SystemDir, "/etc/systemd/system"), s.unit())
}

// System reports whether the service is (or is to be) a system unit.
func (s *Systemd) System() bool {
	switch s.Mode {
	case ModeSystem:
		return true
	case ModeUser:
		return false
	}
	return !exists(s.userFile()) && exists(s.systemFile())
}

// useBusEnv: the environment does not name the user's runtime directory
// (root over some SSH or web terminals, su, sudo), but the bus is there.
func (s *Systemd) useBusEnv() bool {
	if s.busEnv {
		return true
	}
	return s.getenv("XDG_RUNTIME_DIR") == "" && exists(filepath.Join(s.runtimeDir(), "bus"))
}

// ctl is a systemctl command line for this unit's manager.
func (s *Systemd) ctl(args ...string) []string {
	if s.System() {
		return append([]string{"systemctl"}, args...)
	}
	c := append([]string{"systemctl", "--user"}, args...)
	if s.useBusEnv() {
		dir := s.runtimeDir()
		c = append([]string{"env", "XDG_RUNTIME_DIR=" + dir, "DBUS_SESSION_BUS_ADDRESS=unix:path=" + filepath.Join(dir, "bus")}, c...)
	}
	return c
}

func (s *Systemd) run(c []string) (string, error) { return s.R.Run(c[0], c[1:]...) }

// optional marks a command that may fail (see Apply).
func optional(c []string) []string { return append([]string{"-" + c[0]}, c[1:]...) }

// probeUser asks the user's manager for its environment: it answers only
// when its bus can be reached.
func (s *Systemd) probeUser() error {
	c := s.ctl("show-environment")
	if out, err := s.run(c); err != nil {
		detail := strings.TrimSpace(out)
		if detail == "" {
			detail = err.Error()
		}
		return fmt.Errorf("%w: systemctl --user: %s", ErrNoUserManager, detail)
	}
	return nil
}

// Prepare picks, before an install, the manager the unit goes to, doing
// what it takes to reach one:
//   - the user's manager when it answers;
//   - else it turns linger on (which starts the user's manager, also at
//     boot), waits briefly for its bus under /run/user/<uid>, and asks
//     again through it;
//   - else, for root on a host that runs systemd, the system manager.
//
// It returns an error wrapping ErrNoUserManager when none can be used
// (a container or WSL without systemd). A system unit already installed
// (and no user unit) stays the choice, so re-installing never adds a
// second runner.
func (s *Systemd) Prepare() error {
	if s.Mode == ModeSystem || (s.Mode == "" && s.System()) {
		s.Mode = ModeSystem
		return nil
	}
	s.Mode = ModeUser
	err := s.probeUser()
	if err == nil {
		return nil
	}
	booted := exists(orPath(s.SystemdRun, "/run/systemd/system"))
	if !booted {
		// systemd is not the running init (a container, WSL without
		// systemd): no manager to bring up or install into.
		return err
	}
	s.R.Run("loginctl", "enable-linger", s.user())
	if s.UID == 0 {
		// Linger starts it too; asking directly saves the wait.
		s.R.Run("systemctl", "start", "user@0.service")
	}
	bus := filepath.Join(s.runtimeDir(), "bus")
	for deadline := time.Now().Add(busWait); !exists(bus) && time.Now().Before(deadline); {
		time.Sleep(busPoll)
	}
	s.busEnv = true
	if exists(bus) {
		if err = s.probeUser(); err == nil {
			return nil
		}
	}
	s.busEnv = false
	if s.UID == 0 {
		s.Mode = ModeSystem
		// A user unit written by an earlier install never ran (its manager
		// cannot be reached); left there, it would start a second runner
		// the day that manager comes up.
		if err := os.Remove(s.userFile()); err != nil && !os.IsNotExist(err) {
			return err
		}
		return nil
	}
	return err
}

func (s *Systemd) user() string {
	if s.User != "" {
		return s.User
	}
	if u, err := user.Current(); err == nil && u.Username != "" {
		return u.Username
	}
	return os.Getenv("USER")
}

// Linger tells whether systemd keeps this user's services running while
// they are logged out. Without it the runner stops a while after the last
// session ends: closing the last SSH or WSL window.
func (s *Systemd) Linger() bool {
	out, err := s.R.Run("loginctl", "show-user", s.user(), "--property=Linger")
	return err == nil && strings.Contains(out, "Linger=yes")
}

// LingerNote is what to run when Linger could not be turned on.
func (s *Systemd) LingerNote() string {
	return "the runner stops when you log out (closing the last SSH or WSL window): run sudo loginctl enable-linger " + s.user()
}

func (s *Systemd) unit() string { return s.ID.orDefault().Unit }

// Name is "systemd" for a user unit, "systemd-system" for a system unit.
func (s *Systemd) Name() string {
	if s.System() {
		return "systemd-system"
	}
	return "systemd"
}

func (s *Systemd) file() string {
	if s.System() {
		return s.systemFile()
	}
	return s.userFile()
}

// quote escapes a value for an ExecStart/Environment line.
func quote(v string) string {
	if v != "" && !strings.ContainsAny(v, " \t\"\\'$%") {
		return v
	}
	r := strings.NewReplacer(`\`, `\\`, `"`, `\"`, `%`, `%%`, `$`, `$$`)
	return `"` + r.Replace(v) + `"`
}

// Unit renders the service unit.
func (s *Systemd) Unit(sp Spec) string {
	var b strings.Builder
	b.WriteString("[Unit]\nDescription=" + s.ID.orDefault().Description + "\nAfter=network-online.target\n\n[Service]\n")
	system := s.System()
	if system {
		// The system manager starts it at boot, as this user, in this home.
		b.WriteString("User=" + quote(s.user()) + "\n")
		if _, ok := sp.Env["HOME"]; !ok && s.Home != "" {
			b.WriteString("Environment=" + quote("HOME="+s.Home) + "\n")
		}
	}
	parts := []string{quote(sp.Binary)}
	for _, a := range sp.Args {
		parts = append(parts, quote(a))
	}
	b.WriteString("ExecStart=" + strings.Join(parts, " ") + "\n")
	for _, k := range sortedKeys(sp.Env) {
		b.WriteString("Environment=" + quote(k+"="+sp.Env[k]) + "\n")
	}
	stop := "600"
	if s.ID.orDefault() == RunnerID {
		stop = "30"
	}
	b.WriteString("Restart=always\nRestartSec=5\nTimeoutStopSec=" + stop + "\nKillMode=mixed\n")
	b.WriteString("StandardOutput=append:" + sp.LogPath + "\nStandardError=append:" + sp.LogPath + "\n")
	target := "default.target"
	if system {
		target = "multi-user.target"
	}
	b.WriteString("\n[Install]\nWantedBy=" + target + "\n")
	return b.String()
}

func (s *Systemd) PlanInstall(sp Spec) (Plan, error) {
	cmds := [][]string{
		s.ctl("daemon-reload"),
		s.ctl("enable", s.unit()),
		// Queue the restart before returning; the runner cancels unfinished
		// work and its next process recovers the persisted tasks.
		s.ctl("restart", "--no-block", s.unit()),
	}
	// Keep it running after logout. Turning linger on for yourself needs no
	// password on most systems; when it does, the install says what to run.
	// A system unit does not depend on anyone being logged in.
	if !s.System() && !s.Linger() {
		cmds = append([][]string{{"-loginctl", "enable-linger", s.user()}}, cmds...)
	}
	return Plan{Manager: s.Name(), File: s.file(), Content: s.Unit(sp), Commands: cmds}, nil
}

func (s *Systemd) PlanUninstall() Plan {
	return Plan{Manager: s.Name(), File: s.file(), Commands: [][]string{
		optional(s.ctl("disable", "--now", s.unit())),
		optional(s.ctl("daemon-reload")),
	}}
}

func (s *Systemd) Status() (Status, error) {
	st := Status{Manager: s.Name(), File: s.file(), Installed: exists(s.file())}
	out, err := s.run(s.ctl("show", s.unit(), "--property=ActiveState,SubState,MainPID"))
	if err != nil {
		st.Detail = strings.TrimSpace(out)
		return st, nil
	}
	props := map[string]string{}
	for _, line := range strings.Split(out, "\n") {
		if k, v, ok := strings.Cut(strings.TrimSpace(line), "="); ok {
			props[k] = v
		}
	}
	st.Running = props["ActiveState"] == "active"
	st.PID, _ = strconv.Atoi(props["MainPID"])
	st.Detail = strings.Trim(props["ActiveState"]+"/"+props["SubState"], "/")
	return st, nil
}

func (s *Systemd) Restart() error {
	// Apply the bound to already-installed units too, before stopping an old
	// binary that still drains tasks indefinitely. Preserve args/environment.
	if s.ID.orDefault() == RunnerID {
		b, err := os.ReadFile(s.file())
		if err != nil && !os.IsNotExist(err) {
			return err
		}
		if err == nil {
			re := regexp.MustCompile(`(?m)^TimeoutStopSec=.*$`)
			updated := re.ReplaceAllString(string(b), "TimeoutStopSec=30")
			if !re.Match(b) {
				updated = strings.Replace(updated, "[Service]\n", "[Service]\nTimeoutStopSec=30\n", 1)
			}
			if updated != string(b) {
				if err := os.WriteFile(s.file(), []byte(updated), 0o644); err != nil {
					return err
				}
				if _, err := s.run(s.ctl("daemon-reload")); err != nil {
					return err
				}
			}
		}
	}
	_, err := s.run(s.ctl("restart", s.unit()))
	return err
}
