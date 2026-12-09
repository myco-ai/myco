package cli

import (
	"context"
	"errors"
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
	"runtime"
	"strconv"
	"strings"
	"syscall"
	"time"

	"github.com/myco-ai/myco/internal/api"
	"github.com/myco-ai/myco/internal/client"
	"github.com/myco-ai/myco/internal/config"
	"github.com/myco-ai/myco/internal/domain"
	"github.com/myco-ai/myco/internal/machineid"
	"github.com/myco-ai/myco/internal/runcontext"
	"github.com/myco-ai/myco/internal/runnerupdate"
)

// The command that serves this machine's agents in the foreground.
const runnerStartCmd = "myco runner start --all"

// Background-service managers that are not a service manager.
const (
	managerDetached = "detached" // started here, without a service manager
	managerNone     = "none"     // not running
)

// runnerOutcome is how a join left this machine's runner.
type runnerOutcome struct {
	Running bool   `json:"running"`
	Manager string `json:"manager"`
	PID     int    `json:"pid,omitempty"`
	// Error is why no background service could be installed.
	Error string `json:"error,omitempty"`
	// Command is what to run when the runner is not running (or will not
	// survive a reboot).
	Command string `json:"command,omitempty"`
}

// service is the outcome as the hub keeps it.
func (o runnerOutcome) service() *api.MachineService {
	return &api.MachineService{Manager: o.Manager, Error: o.Error}
}

// line is the last line of a join: whether the runner runs, and if not
// (or not for good), the exact command.
func (o runnerOutcome) line() string {
	switch {
	case o.Manager == managerDetached && o.Running && o.PID > 0:
		return fmt.Sprintf("runner: running (pid %d), but not as a service: it stops at reboot; then run `%s` (e.g. in tmux)", o.PID, o.Command)
	case o.Manager == managerDetached && o.Running:
		return "runner: already running here (not as a service); if it stops, run `" + o.Command + "`"
	case o.Running:
		return "runner: running in the background (" + o.Manager + "), also after a reboot"
	case o.Manager != managerNone && o.Manager != "":
		return "runner: installed (" + o.Manager + ") but not running yet; check `" + o.Command + "`"
	}
	return "runner: NOT running; run `" + o.Command + "` (e.g. in tmux) to serve this machine's agents"
}

// setUpRunner installs the background service and, when that cannot be
// done here (no usable service manager: a container, WSL without systemd),
// starts the runner detached so the machine works now.
func (e *env) setUpRunner() runnerOutcome {
	sr, err := e.installService(0, "info", false)
	if err == nil {
		o := runnerOutcome{Manager: sr.Plan.Manager, Running: sr.Status.Running, PID: sr.Status.PID}
		if !o.Running {
			o.Command = "myco runner service status; myco runner service logs"
		}
		return o
	}
	o := runnerOutcome{Manager: managerNone, Error: toError(err, "").Message, Command: runnerStartCmd}
	pid, already, derr := e.startDetachedRunner()
	switch {
	case derr != nil:
		o.Error += "; starting it in the background failed too: " + derr.Error()
	case already:
		o.Manager, o.Running = managerDetached, true
	default:
		o.Manager, o.Running, o.PID = managerDetached, true, pid
	}
	return o
}

// startDetachedRunner starts `myco runner start --all` in its own session
// (like nohup/setsid), logging to runner.log. A runner already running
// here is left alone (already true): two would serve the same agents.
func (e *env) startDetachedRunner() (pid int, already bool, err error) {
	base := config.Dir(e.defaultPath)
	if runnerAlreadyRunning(base, os.Getpid()) {
		return 0, true, nil
	}
	bin, err := runcontext.Executable(e.in.Getenv)
	if err != nil {
		return 0, false, err
	}
	if err := os.MkdirAll(base, 0o700); err != nil {
		return 0, false, err
	}
	logPath := filepath.Join(base, "runner.log")
	log, err := os.OpenFile(logPath, os.O_CREATE|os.O_WRONLY|os.O_APPEND, 0o600)
	if err != nil {
		return 0, false, err
	}
	defer log.Close()
	cmd := exec.Command(bin, "runner", "start", "--all", "--log-level", "info")
	cmd.Stdout, cmd.Stderr = log, log
	detachProcess(cmd)
	if err := cmd.Start(); err != nil {
		return 0, false, err
	}
	// Remembered so that a later `myco runner service install` stops it:
	// two runners would serve the same agents.
	_ = os.WriteFile(filepath.Join(base, detachedPIDFile), []byte(strconv.Itoa(cmd.Process.Pid)), 0o600)
	exited := make(chan error, 1)
	go func() { exited <- cmd.Wait() }()
	// A runner that cannot start (a broken profile, no network) exits
	// at once: say so instead of claiming it runs.
	select {
	case err := <-exited:
		return 0, false, fmt.Errorf("the runner exited right away (%v); see %s", err, logPath)
	case <-time.After(detachSettle):
	}
	return cmd.Process.Pid, false, nil
}

// detachedPIDFile names the runner a join started without a service manager.
const detachedPIDFile = "runner-detached.pid"

// stopDetachedRunner stops the runner a join started detached, once a
// service runs this machine's runner instead. Only that process, and only
// while it still is a `myco runner start --all` (Linux; pids are reused).
func stopDetachedRunner(base, proc string) bool {
	file := filepath.Join(base, detachedPIDFile)
	b, err := os.ReadFile(file)
	if err != nil {
		return false
	}
	defer os.Remove(file)
	pid, err := strconv.Atoi(strings.TrimSpace(string(b)))
	if err != nil || pid <= 0 || pid == os.Getpid() {
		return false
	}
	cmdline, err := os.ReadFile(filepath.Join(proc, strconv.Itoa(pid), "cmdline"))
	if err != nil || !isRunnerAll(strings.Split(strings.TrimRight(string(cmdline), "\x00"), "\x00")) {
		return false
	}
	p, err := os.FindProcess(pid)
	if err != nil {
		return false
	}
	return p.Signal(syscall.SIGTERM) == nil
}

// How long a detached runner must stay up to count as started (tests
// shorten it).
var detachSettle = 1500 * time.Millisecond

// runnerAlreadyRunning tells whether a runner serves this machine already:
// one that keeps its status file fresh (every second), or, on Linux, a
// `myco runner start --all` process (an older myco that does not write it).
func runnerAlreadyRunning(base string, self int) bool {
	var rt runnerupdate.Runtime
	if runnerupdate.Read(base, "runtime", &rt) == nil && rt.PID != self && runnerupdate.Fresh(&rt, time.Now()) {
		return true
	}
	return runnerProcessRunning("/proc", self)
}

// runnerProcessRunning scans proc (Linux's /proc) for a process whose
// command line is a myco runner serving every agent.
func runnerProcessRunning(proc string, self int) bool {
	if runtime.GOOS != "linux" && proc == "/proc" {
		return false
	}
	entries, err := os.ReadDir(proc)
	if err != nil {
		return false
	}
	for _, en := range entries {
		pid, err := strconv.Atoi(en.Name())
		if err != nil || pid == self {
			continue
		}
		b, err := os.ReadFile(filepath.Join(proc, en.Name(), "cmdline"))
		if err != nil || len(b) == 0 {
			continue
		}
		args := strings.Split(strings.TrimRight(string(b), "\x00"), "\x00")
		if isRunnerAll(args) {
			return true
		}
	}
	return false
}

// isRunnerAll: myco ... runner start ... --all.
func isRunnerAll(args []string) bool {
	if len(args) < 4 || !strings.HasPrefix(filepath.Base(args[0]), "myco") {
		return false
	}
	for i := 1; i+1 < len(args); i++ {
		if args[i] == "runner" && args[i+1] == "start" {
			for _, a := range args[i+2:] {
				if a == "--all" || a == "--all=true" {
					return true
				}
			}
		}
	}
	return false
}

// reportMachineAs tells hub about this computer right away, as agent (its
// machine node or exec node), with its background-service state: the
// Computers page shows it even when no runner ever starts here. The same
// report a runner sends at startup; a claude.ai cloud sandbox is no
// computer and reports nothing.
func (e *env) reportMachineAs(hub, agent, machine string, svc *api.MachineService) error {
	if e.in.Getenv("CLAUDE_CODE_REMOTE_SESSION_ID") != "" || agent == "" {
		return nil
	}
	cfg, err := config.Load(profilePathFor(e.defaultPath, hub, agent))
	if err != nil {
		return err
	}
	if cfg.Token == "" {
		return errors.New("no credentials saved for " + agent)
	}
	c, err := client.New(hub, cfg.Token)
	if err != nil {
		return err
	}
	ctx, cancel := context.WithTimeout(e.in.Ctx, 15*time.Second)
	defer cancel()
	host, _ := os.Hostname()
	return c.ReportMachine(ctx, api.MachineReport{Fingerprint: machineid.Fingerprint(), Name: machine, Hostname: host,
		OS: runtime.GOOS, Arch: runtime.GOARCH, MycoVersion: Version, Service: svc})
}

// reportServiceEverywhere tells every hub this machine joined (through its
// machine node) how its runner now runs in the background. Best effort.
func (e *env) reportServiceEverywhere(svc *api.MachineService) {
	m, hubs, err := e.machineNodeHubs()
	if err != nil || m == nil {
		return
	}
	for _, h := range hubs {
		_ = e.reportMachineAs(h.Hub, string(domain.MachineNodeName(h.NamePrefix)), h.Machine, svc)
	}
}
