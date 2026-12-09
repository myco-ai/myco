package cli

import (
	"errors"
	"fmt"
	"io"
	"os"
	"path/filepath"
	"runtime"
	"strconv"
	"strings"
	"time"

	"github.com/myco-ai/myco/internal/api"
	. "github.com/myco-ai/myco/internal/cli/cmdkit"
	"github.com/myco-ai/myco/internal/config"
	"github.com/myco-ai/myco/internal/runcontext"
	"github.com/myco-ai/myco/internal/runnerupdate"
	"github.com/myco-ai/myco/internal/service"
)

// serviceEnvKeys are copied into the service definition when set: they
// decide where CLIs and sessions are found. Tokens are never copied.
var serviceEnvKeys = []string{"PATH", "CLAUDE_CONFIG_DIR", "CODEX_HOME", config.EnvConfig, "MYCO_LAN_ADDR"}

// proxyEnvKeys are copied too: a service does not read the shell profile
// that usually sets them, and without them agent CLIs behind a proxy cannot
// reach their model API. A proxy URL with a user name or password is not
// copied (service definitions are readable by other local users).
var proxyEnvKeys = []string{"HTTPS_PROXY", "HTTP_PROXY", "ALL_PROXY", "NO_PROXY",
	"https_proxy", "http_proxy", "all_proxy", "no_proxy"}

// serviceEnv is the environment written into a service definition, and
// notes about what was left out.
func serviceEnv(getenv func(string) string) (map[string]string, []string) {
	env := map[string]string{}
	for _, k := range serviceEnvKeys {
		if v := getenv(k); v != "" {
			env[k] = v
		}
	}
	var notes []string
	for _, k := range proxyEnvKeys {
		v := getenv(k)
		if v == "" {
			continue
		}
		if proxyHasCredentials(v) {
			notes = append(notes, fmt.Sprintf("%s has a user name or password, so it was not written into the service definition: put it in the agents' runner.env_file (mode 600) instead", k))
			continue
		}
		env[k] = v
	}
	return env, notes
}

// proxyHasCredentials reports whether a proxy setting carries userinfo
// (scheme://user:pass@host).
func proxyHasCredentials(v string) bool {
	if i := strings.Index(v, "://"); i >= 0 {
		v = v[i+3:]
	}
	host, _, _ := strings.Cut(v, "/")
	return strings.Contains(host, "@")
}

func serviceCommands() *Command {
	manager := func(e *env) (service.Manager, error) {
		home, err := os.UserHomeDir()
		if err != nil {
			return nil, err
		}
		m, err := service.Detect(home, service.ExecRunner{})
		if err != nil {
			return nil, errorf("unsupported", ExitError, "run `myco runner start --all` under your own process manager", "%v", err)
		}
		return m, nil
	}

	install := &Command{
		Name:     "install",
		Summary:  "Run `myco runner start --all` in the background, at login and after crashes",
		Mutating: true,
		Long: `macOS: a LaunchAgent (~/Library/LaunchAgents/ai.myco.runner.plist). Linux: a systemd user unit
(~/.config/systemd/user/myco-runner.service); when the login has no user bus (root over some SSH or
web terminals), linger is turned on to start the user's manager, and if that still cannot be
reached, root gets a system unit instead (/etc/systemd/system/myco-runner.service, User=root).
Your current PATH is recorded so the service finds claude/codex (e.g. under nvm); re-run install
after changing it. Re-running is safe.`,
		Examples: []string{
			"myco runner service install --dry-run   # show the file and commands",
			"myco runner service install --max-concurrent 2",
		},
		Flags: []Flag{
			{Name: "max-concurrent", Kind: Int, Help: "Max agent CLIs running at once (default: runner.max_concurrent in ~/.myco/machine.yaml, else 10); also kept there as the setting"},
			{Name: "log-level", Kind: Enum, Values: []string{"debug", "info", "warn", "error"}, Default: "info", Help: "Runner log verbosity"},
		},
		Run: handler(func(e *env) error {
			n := 0
			if e.in.IsSet("max-concurrent") {
				if n = e.in.Int("max-concurrent"); n < 1 || n > config.MaxConcurrentCeiling {
					return errorf("invalid_argument", ExitUsage, fmt.Sprintf("pass a number from 1 to %d", config.MaxConcurrentCeiling), "--max-concurrent %d is out of range", n)
				}
			}
			res, err := e.installService(n, e.in.String("log-level"), e.in.Bool("dry-run"))
			if err != nil {
				return err
			}
			if n > 0 && !e.in.Bool("dry-run") {
				// The number chosen now is the setting too: a later install
				// without the flag (myco join does one) keeps it, and the App
				// shows and changes the same number.
				if err := config.SetRunnerConcurrency(e.defaultPath, n, time.Now()); err != nil && !errors.Is(err, config.ErrNotJoined) {
					return err
				}
			}
			if e.in.Bool("dry-run") {
				return e.dryRun(map[string]any{"action": "install_service", "plan": res.Plan})
			}
			// The hub shows how this computer's runner runs (it may have
			// said the install failed when the machine joined).
			e.reportServiceEverywhere(&api.MachineService{Manager: res.Plan.Manager})
			return e.p.Print(map[string]any{"installed": true, "plan": res.Plan, "status": res.Status}, func(w io.Writer) {
				fmt.Fprintf(w, "runner service installed (%s)\nfile: %s\nlogs: %s\n", res.Plan.Manager, res.Plan.File, res.LogPath)
				printStatus(w, res.Status)
				for _, n := range res.Plan.Notes {
					fmt.Fprintln(w, "note:", n)
				}
			})
		}),
	}

	uninstall := &Command{
		Name:     "uninstall",
		Summary:  "Stop the background runner and remove its service definition",
		Mutating: true,
		Examples: []string{"myco runner service uninstall"},
		Run: handler(func(e *env) error {
			m, err := manager(e)
			if err != nil {
				return err
			}
			plan := m.PlanUninstall()
			if e.in.Bool("dry-run") {
				return e.dryRun(map[string]any{"action": "uninstall_service", "plan": plan})
			}
			if err := service.Apply(plan, service.ExecRunner{}); err != nil {
				return err
			}
			if err := service.RemoveFile(plan); err != nil {
				return err
			}
			return e.p.Print(map[string]any{"uninstalled": true, "file": plan.File}, func(w io.Writer) {
				fmt.Fprintf(w, "runner service removed (%s)\n", plan.File)
			})
		}),
	}

	status := &Command{
		Name:     "status",
		Summary:  "Show whether the background runner is installed and running",
		Examples: []string{"myco runner service status"},
		Run: handler(func(e *env) error {
			m, err := manager(e)
			if err != nil {
				return err
			}
			st, err := m.Status()
			if err != nil {
				return err
			}
			st.LogPath = filepath.Join(config.Dir(e.defaultPath), "runner.log")
			return e.p.Print(st, func(w io.Writer) { printStatus(w, st) })
		}),
	}

	restart := &Command{
		Name:     "restart",
		Mutating: true,
		Flags:    []Flag{{Name: "idle-request", Kind: String, Help: "Internal: idle restart request receipt"}, {Name: "idle-instance", Kind: String, Help: "Internal: runner instance that paused claims"}},
		Summary:  "Restart the background runner (e.g. after upgrading myco)",
		Examples: []string{"myco runner service restart"},
		Run: handler(func(e *env) error {
			m, err := manager(e)
			if err != nil {
				return err
			}
			if e.in.Bool("dry-run") {
				return e.dryRun(map[string]any{"action": "restart_runner"})
			}
			if e.in.String("idle-request") != "" {
				st, err := m.Status()
				if err != nil {
					return err
				}
				if err := e.verifyIdleRestart(st); err != nil {
					return err
				}
			}
			e.announceRunnerRestart()
			if e.in.String("idle-request") != "" {
				st, err := m.Status()
				if err != nil {
					return err
				}
				if err := e.verifyIdleRestart(st); err != nil {
					return err
				}
			}

			if e.in.String("idle-request") != "" {
				attempt := runnerupdate.Runtime{RequestID: e.in.String("idle-request"), Instance: e.in.String("idle-instance"), State: "service_call", At: time.Now().UTC()}
				if err := runnerupdate.Write(config.Dir(e.defaultPath), "attempt", attempt); err != nil {
					return err
				}
			}

			if err := m.Restart(); err != nil {
				return errorf("service_failed", ExitError, "is it installed? myco runner service status", "%v", err)
			}
			st := waitRunning(m)
			return e.p.Print(map[string]any{"restarted": true, "status": st}, func(w io.Writer) { printStatus(w, st) })
		}),
	}

	logs := &Command{
		Name:     "logs",
		Summary:  "Print the last lines of the background runner log",
		Examples: []string{"myco runner service logs --lines 100"},
		Flags:    []Flag{{Name: "lines", Kind: Int, Default: "50", Help: "Number of lines"}},
		Run: handler(func(e *env) error {
			path := filepath.Join(config.Dir(e.defaultPath), "runner.log")
			b, err := os.ReadFile(path)
			if err != nil {
				return errorf("not_found", ExitNotFound, "is the service installed? myco runner service status", "cannot read %s: %v", path, err)
			}
			lines := strings.Split(strings.TrimRight(string(b), "\n"), "\n")
			if n := e.in.Int("lines"); n > 0 && len(lines) > n {
				lines = lines[len(lines)-n:]
			}
			return e.p.Print(map[string]any{"path": path, "lines": lines}, func(w io.Writer) {
				fmt.Fprintln(w, strings.Join(lines, "\n"))
			})
		}),
	}

	return (&Command{Name: "service", Summary: "Run the runner in the background (launchd / systemd)"}).Add(install, status, restart, logs, uninstall)
}

// waitRunning polls briefly: launchd/systemd report transient states
// (xpcproxy, activating) right after a start.
// serviceResult describes an (attempted) runner service install.
type serviceResult struct {
	Plan    service.Plan
	Status  service.Status
	LogPath string
}

// installService installs (or re-installs, which is safe) the background
// `myco runner start --all` service for this user. With dry it only plans.
func (e *env) installService(maxConcurrent int, logLevel string, dry bool) (*serviceResult, error) {
	home, err := os.UserHomeDir()
	if err != nil {
		return nil, err
	}
	m, err := service.Detect(home, service.ExecRunner{})
	if err != nil {
		return nil, errorf("unsupported", ExitError, "run `myco runner start --all` under your own process manager", "%v", err)
	}
	bin, err := runcontext.Executable(e.in.Getenv)
	if err != nil {
		return nil, err
	}
	if real, err := filepath.EvalSymlinks(bin); err == nil {
		bin = real
	}
	spec := service.Spec{
		Binary:  bin,
		Args:    []string{"runner", "start", "--all", "--log-level", logLevel},
		LogPath: filepath.Join(config.Dir(e.defaultPath), "runner.log"),
	}
	if maxConcurrent > 0 {
		// Only a number chosen here: without it the runner follows
		// machine.yaml's setting, else the default.
		spec.Args = append(spec.Args, "--max-concurrent", strconv.Itoa(maxConcurrent))
	}
	var envNotes []string
	spec.Env, envNotes = serviceEnv(e.in.Getenv)
	if sd, ok := m.(*service.Systemd); ok && !dry {
		// Reach a manager before writing anything: the user's (through its
		// bus under /run/user, turning linger on when the login did not
		// start it), else, for root on a server, the system manager.
		if err := sd.Prepare(); err != nil {
			return nil, errorf("service_unavailable", ExitError, "run `"+runnerStartCmd+"` under your own process manager (e.g. tmux)", "%v", err)
		}
	}
	plan, err := m.PlanInstall(spec)
	if err != nil {
		return nil, err
	}
	plan.Notes = append(plan.Notes, envNotes...)
	profiles, _ := config.ListProfiles(config.ProfilesDir(e.defaultPath))
	if len(profiles) == 0 {
		plan.Notes = append(plan.Notes, "no agent profiles yet; the runner will pick them up as sessions join (myco join)")
	}
	if strings.HasPrefix(bin, os.TempDir()) {
		plan.Notes = append(plan.Notes, "warning: myco runs from a temporary directory ("+bin+"); install it permanently first")
	}
	res := &serviceResult{Plan: plan, LogPath: spec.LogPath}
	if dry {
		return res, nil
	}
	if err := os.MkdirAll(filepath.Dir(spec.LogPath), 0o700); err != nil {
		return nil, err
	}
	if st, _ := m.Status(); st.Running {
		e.announceRunnerRestart()
	}
	if err := service.Apply(plan, service.ExecRunner{}); err != nil {
		return nil, errorf("service_failed", ExitError, "inspect with `myco runner service install --dry-run` and the system logs", "%v", err)
	}
	// A runner a join started detached (no service manager could be
	// reached then) would serve the same agents as the service.
	if runtime.GOOS == "linux" && stopDetachedRunner(config.Dir(e.defaultPath), "/proc") {
		res.Plan.Notes = append(res.Plan.Notes, "stopped the runner that was started without a service")
	}
	res.Status = waitRunning(m)
	if !res.Status.Running && strings.HasPrefix(res.Status.Detail, "deactivating") {
		res.Plan.Notes = append(res.Plan.Notes, "the runner is restarting; interrupted agent tasks are recovered after it starts (service stop is bounded to 30 seconds)")
	}
	if sd, ok := m.(*service.Systemd); ok && !sd.System() && !sd.Linger() {
		res.Plan.Notes = append(res.Plan.Notes, sd.LingerNote())
	}
	return res, nil
}

func waitRunning(m service.Manager) service.Status {
	st, _ := m.Status()
	for i := 0; i < 10 && !st.Running; i++ {
		time.Sleep(500 * time.Millisecond)
		st, _ = m.Status()
	}
	return st
}

func printStatus(w io.Writer, st service.Status) {
	state := "not installed"
	switch {
	case st.Running:
		state = fmt.Sprintf("running (pid %d)", st.PID)
	case st.Installed:
		state = "installed, not running"
	}
	fmt.Fprintf(w, "status: %s [%s%s]\n", state, st.Manager, map[bool]string{true: ", " + st.Detail, false: ""}[st.Detail != ""])
}

func (e *env) verifyIdleRestart(st service.Status) error {
	var rt runnerupdate.Runtime
	err := runnerupdate.Read(config.Dir(e.defaultPath), "runtime", &rt)
	if err != nil || !validIdleHandoff(rt, st, e.in.String("idle-request"), e.in.String("idle-instance"), time.Now()) {
		return errorf("invalid_state", ExitConflict, "request another restart when idle", "idle restart handoff is stale or belongs to another runner")
	}
	return nil
}

func validIdleHandoff(rt runnerupdate.Runtime, st service.Status, request, instance string, now time.Time) bool {
	return runnerupdate.Fresh(&rt, now) && rt.State == "restarting" && rt.RequestID == request && rt.Instance == instance && st.Running && st.PID > 0 && rt.PID == st.PID
}
