package service

import (
	"bytes"
	"context"
	"errors"
	"fmt"
	"html"
	"os"
	"path/filepath"
	"regexp"
	"strconv"
	"strings"
	"time"
)

// Launchd manages a per-user LaunchAgent on macOS.
type Launchd struct {
	Home string
	UID  int
	R    Runner
	// ID names the service (default: the runner's).
	ID ID
}

func (l *Launchd) label() string { return l.ID.orDefault().Label }

func (l *Launchd) Name() string { return "launchd" }

func (l *Launchd) file() string {
	return filepath.Join(l.Home, "Library", "LaunchAgents", l.label()+".plist")
}
func (l *Launchd) domain() string  { return fmt.Sprintf("gui/%d", l.UID) }
func (l *Launchd) service() string { return l.domain() + "/" + l.label() }

// Plist renders the LaunchAgent definition.
func (l *Launchd) Plist(s Spec) string {
	x := html.EscapeString
	stop := "600"
	if l.ID.orDefault() == RunnerID {
		stop = "30"
	}
	var b strings.Builder
	b.WriteString(`<?xml version="1.0" encoding="UTF-8"?>
<!DOCTYPE plist PUBLIC "-//Apple//DTD PLIST 1.0//EN" "http://www.apple.com/DTDs/PropertyList-1.0.dtd">
<plist version="1.0">
<dict>
  <key>Label</key><string>` + l.label() + `</string>
  <key>ProgramArguments</key>
  <array>
`)
	for _, a := range append([]string{s.Binary}, s.Args...) {
		b.WriteString("    <string>" + x(a) + "</string>\n")
	}
	b.WriteString("  </array>\n  <key>EnvironmentVariables</key>\n  <dict>\n")
	for _, k := range sortedKeys(s.Env) {
		b.WriteString("    <key>" + x(k) + "</key><string>" + x(s.Env[k]) + "</string>\n")
	}
	b.WriteString(`  </dict>
  <key>RunAtLoad</key><true/>
  <key>KeepAlive</key><true/>
  <key>ExitTimeOut</key><integer>` + stop + `</integer>
  <key>StandardOutPath</key><string>` + x(s.LogPath) + `</string>
  <key>StandardErrorPath</key><string>` + x(s.LogPath) + `</string>
</dict>
</plist>
`)
	return b.String()
}

func (l *Launchd) PlanInstall(s Spec) (Plan, error) {
	commands := [][]string{{"-launchctl", "bootout", l.service()}, {"launchctl", "bootstrap", l.domain(), l.file()}}
	// A loaded legacy job keeps its old 600s timeout even after its plist
	// is rewritten. Terminate that generation before bootout, once only.
	if l.ID.orDefault() == RunnerID {
		if b, err := os.ReadFile(l.file()); err == nil && strings.Contains(string(b), "<integer>600</integer>") {
			commands = append([][]string{{"-launchctl", "kill", "SIGKILL", l.service()}}, commands...)
		}
	}
	return Plan{
		Manager: l.Name(), File: l.file(), Content: l.Plist(s),
		Commands: commands,
		Notes:    []string{"starts now and at every login; restarts automatically if it exits"},
	}, nil
}

func (l *Launchd) PlanUninstall() Plan {
	return Plan{Manager: l.Name(), File: l.file(), Commands: [][]string{{"-launchctl", "bootout", l.service()}}}
}

var (
	launchdState = regexp.MustCompile(`(?m)^[\t ]*state = ([^\r\n]+)`)
	launchdPID   = regexp.MustCompile(`(?m)^\s*pid = (\d+)`)
	launchdExit  = regexp.MustCompile(`(?m)^[\t ]*last exit code = (-?\d+)`)
)

func (l *Launchd) Status() (Status, error) {
	st := Status{Manager: l.Name(), File: l.file(), Installed: exists(l.file())}
	r := l.R
	if real, ok := r.(ExecRunner); ok && real.Context == nil {
		ctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
		defer cancel()
		r = ExecRunner{Context: ctx}
	}
	out, err := r.Run("launchctl", "print", l.service())
	if err != nil {
		if real, ok := r.(ExecRunner); ok && real.Context != nil && real.Context.Err() != nil {
			return st, real.Context.Err()
		}
		st.Detail = "not loaded"
		return st, nil
	}
	if m := launchdState.FindStringSubmatch(out); m != nil {
		state := strings.TrimSpace(m[1])
		st.Detail = "state " + state
		st.Running = state == "running"
	}
	if m := launchdPID.FindStringSubmatch(out); m != nil {
		st.PID, _ = strconv.Atoi(m[1])
	}
	if m := launchdExit.FindStringSubmatch(out); m != nil {
		st.LastExitCode, _ = strconv.Atoi(m[1])
		if st.LastExitCode != 0 {
			st.Detail += fmt.Sprintf("; last exit code %d", st.LastExitCode)
		}
	}
	return st, nil
}

// Start loads the service when it is not (after a bootout) and starts it.
func (l *Launchd) Start() error {
	_, _ = l.R.Run("launchctl", "bootstrap", l.domain(), l.file()) // fails when already loaded
	_, err := l.R.Run("launchctl", "kickstart", l.service())
	return err
}

func (l *Launchd) Restart() error {
	// One deadline also bounds launchctl itself, including all reload retries.
	// A stuck service-manager command must not strand the restart helper.
	if r, ok := l.R.(ExecRunner); ok && r.Context == nil && l.ID.orDefault() == RunnerID {
		ctx, cancel := context.WithTimeout(context.Background(), 60*time.Second)
		defer cancel()
		copy := *l
		copy.R = ExecRunner{Context: ctx}
		return copy.restart()
	}
	return l.restart()
}

func (l *Launchd) restart() error {
	if l.ID.orDefault() == RunnerID {
		// Request cancellation explicitly, rather than depending on -k's
		// termination policy (or a loaded legacy plist's 600s timeout).
		// Signals target the old PID, never a replacement that KeepAlive started.
		before, err := l.Status()
		if err != nil {
			return err
		}
		if before.PID > 0 {
			if _, err := l.R.Run("kill", "-TERM", strconv.Itoa(before.PID)); err != nil {
				after, _ := l.Status()
				if after.PID == before.PID {
					return err
				}
				if after.PID > 0 {
					return l.finishRunnerRestart(false)
				}
			}
			deadline := time.Now().Add(launchdRestartGrace)
			for time.Now().Before(deadline) {
				after, _ := l.Status()
				if after.PID > 0 && after.PID != before.PID {
					return l.finishRunnerRestart(false)
				}
				if after.PID == 0 {
					break
				}
				time.Sleep(launchdRestartPoll)
			}
			after, _ := l.Status()
			if after.PID == before.PID {
				if _, err := l.R.Run("kill", "-KILL", strconv.Itoa(before.PID)); err != nil {
					after, _ := l.Status()
					if after.PID == before.PID {
						return err
					}
				}
			}
		}
		return l.finishRunnerRestart(true)
	}
	_, err := l.R.Run("launchctl", "kickstart", "-k", l.service())
	return err
}

var (
	launchdRestartGrace = 25 * time.Second
	launchdRestartPoll  = 100 * time.Millisecond
	// A failed job is throttled for 10s by default; observe its retry.
	launchdReadyGrace = 15 * time.Second
)

// A transient xpcproxy PID is not a successfully launched runner. Require
// the same running PID over several observations, and bound startup failure.
func (l *Launchd) waitRunnerStart() (Status, error) {
	deadline := time.Now().Add(launchdReadyGrace)
	var last Status
	pid, observations := 0, 0
	for {
		st, err := l.Status()
		if err != nil {
			return st, err
		}
		last = st
		if st.Running && st.PID > 0 {
			if pid == st.PID {
				observations++
			} else {
				pid, observations = st.PID, 1
			}
			if observations >= 10 {
				return st, nil
			}
		} else {
			pid, observations = 0, 0
			if st.LastExitCode == 78 {
				return st, fmt.Errorf("launchd rejected service startup (exit 78)")
			}
		}
		if !time.Now().Before(deadline) {
			return last, fmt.Errorf("runner startup deadline exceeded")
		}
		time.Sleep(launchdRestartPoll)
	}
}

func (l *Launchd) finishRunnerRestart(kick bool) error {
	var kickErr error
	if kick {
		_, kickErr = l.R.Run("launchctl", "kickstart", l.service())
	}
	st, readyErr := l.waitRunnerStart()
	if readyErr == nil {
		return nil
	}
	// macOS may retain the old executable's launch requirement after an
	// in-place CLI upgrade. xpcproxy then exits 78 before myco executes.
	// Re-register the installed definition once; never weaken constraints,
	// regenerate user options, or boot out a running replacement.
	if st.Running || st.LastExitCode != 78 || !exists(l.file()) {
		return fmt.Errorf("runner did not start (%s): %w", st.Detail, errors.Join(kickErr, readyErr))
	}
	current, err := l.Status()
	if err != nil {
		return err
	}
	if current.Running {
		_, err = l.waitRunnerStart()
		return err
	}
	// Match a reinstall's manifest refresh without discarding custom options
	// or constraints. Commit the identical bytes atomically, so write failure
	// cannot leave a truncated definition on a nearly full disk.
	if err := l.refreshRunnerDefinition(); err != nil {
		return fmt.Errorf("runner definition refresh failed: %w", err)
	}
	plan := Plan{File: l.file(), Commands: [][]string{{"-launchctl", "bootout", l.service()}, {"launchctl", "bootstrap", l.domain(), l.file()}}}
	if err := Apply(plan, l.R); err != nil {
		return fmt.Errorf("runner registration refresh failed: %w", err)
	}
	st, err = l.waitRunnerStart()
	if err != nil {
		return fmt.Errorf("runner still did not start after one registration refresh (%s): %w", st.Detail, err)
	}
	return nil
}

func (l *Launchd) refreshRunnerDefinition() error {
	name := l.file()
	info, err := os.Lstat(name)
	if err != nil {
		return err
	}
	if !info.Mode().IsRegular() {
		return fmt.Errorf("service definition is not a regular file; inspect it before reinstalling")
	}
	// Atomic replacement must not grant write access the caller did not have.
	permission, err := os.OpenFile(name, os.O_WRONLY, 0)
	if err != nil {
		return err
	}
	if err = permission.Close(); err != nil {
		return err
	}
	contents, err := os.ReadFile(name)
	if err != nil {
		return err
	}
	f, err := os.CreateTemp(filepath.Dir(name), "."+l.label()+".restart-*")
	if err != nil {
		return err
	}
	defer os.Remove(f.Name())
	if err = f.Chmod(info.Mode().Perm()); err == nil {
		_, err = f.Write(contents)
	}
	closeErr := f.Close()
	if err != nil {
		return err
	}
	if closeErr != nil {
		return closeErr
	}
	current, err := os.Lstat(name)
	if err != nil {
		return err
	}
	latest, err := os.ReadFile(name)
	if err != nil {
		return err
	}
	if !os.SameFile(info, current) || info.Mode() != current.Mode() || !info.ModTime().Equal(current.ModTime()) || !bytes.Equal(contents, latest) {
		return fmt.Errorf("service definition changed during restart; inspect it before retrying")
	}
	return os.Rename(f.Name(), name)
}
