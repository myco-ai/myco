package cli

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net/http"
	"os"
	"os/exec"
	"path/filepath"
	"runtime"
	"strings"
	"time"

	. "github.com/myco-ai/myco/internal/cli/cmdkit"
	"github.com/myco-ai/myco/internal/config"
	"github.com/myco-ai/myco/internal/release"
	"github.com/myco-ai/myco/internal/runcontext"
	"github.com/myco-ai/myco/internal/service"
)

// EnvUpgradeTarget replaces a different file than the running binary
// (packagers, tests).
const EnvUpgradeTarget = "MYCO_UPGRADE_TARGET"

func upgradeCommand() *Command {
	return &Command{
		Name:     "upgrade",
		Summary:  "Upgrade this machine's myco to the latest release and restart its services",
		Mutating: true,
		Long: `Downloads the release for this OS and architecture, checks it against the release's SHA256SUMS,
replaces this myco binary atomically and restarts the services on this machine that run it: the
runner service, a hub started with 'myco hub up', and (when run with sudo on a server) the system
myco-* services such as myco-hub from install-hub.sh (there it also gives install-hub.sh's own Caddy
sites the 360s proxy timeout it writes now). The hub keeps its database and tokens; its
schema migrates on start. Nothing is upgraded automatically: run this when 'myco version',
'myco doctor' or a notice says a new release is out.`,
		Examples: []string{
			"myco upgrade --check              # is there a newer release?",
			"myco upgrade                      # upgrade and restart this machine's runner / hub",
			"sudo myco upgrade                 # on a server installed with install-hub.sh",
			"myco upgrade --version v0.16.5    # install a specific release (also to roll back)",
		},
		Flags: []Flag{
			{Name: "check", Kind: Bool, Help: "Only report whether a newer release exists"},
			{Name: "version", Kind: String, Help: "Release to install, e.g. v0.16.5 (default: latest)"},
			{Name: "restart-when-idle", Kind: Bool, Help: "Ask the local runner to restart only when no work is claimed or running (up to 6 hours); leave other services alone"},
			{Name: "result-file", Kind: String, Help: "Keep a private JSON upgrade receipt at this path (for the App)"},
			{Name: "no-restart", Kind: Bool, Help: "Replace the binary but do not restart services"},
		},
		Run: handler(func(e *env) (runErr error) {
			if e.in.Bool("restart-when-idle") || e.in.String("result-file") != "" {
				ctx, stopUpgrade := context.WithTimeout(e.in.Ctx, 30*time.Minute)
				defer stopUpgrade()
				invocation := *e.in
				invocation.Ctx = ctx
				copyEnv := *e
				copyEnv.in = &invocation
				e = &copyEnv
			}

			if e.in.Bool("no-restart") && e.in.Bool("restart-when-idle") {
				return errorf("invalid_argument", ExitUsage, "choose one restart policy", "--no-restart and --restart-when-idle cannot be combined")
			}
			hc := &http.Client{Timeout: 30 * time.Minute} // slow links: 15 MB at 40 KB/s is ~7 minutes
			target := e.in.String("version")
			var found *release.Discovery // how the latest release was found (not with --version)
			if target != "" {
				if _, ok := release.Parse(target); !ok {
					return errorf("invalid_argument", ExitUsage, "use a release tag such as v0.16.5", "not a release version: %q", target)
				}
				if !strings.HasPrefix(target, "v") {
					target = "v" + target
				}
			} else {
				ctx, cancel := context.WithTimeout(e.in.Ctx, 20*time.Second)
				d, err := release.Discover(ctx, &http.Client{Timeout: 20 * time.Second}, release.APIURL(e.in.Getenv))
				cancel()
				if err != nil {
					return errorf("unavailable", ExitUnavailable, "check the network, or pass --version vX.Y.Z (a release you know of; it is still checked against SHA256SUMS)", "cannot find the latest release: %v", err)
				}
				target, found = d.Tag, &d
			}
			_, known := release.Parse(Version)
			newer := release.Newer(target, Version)
			out := map[string]any{"current": Version, "target": target, "update_available": newer}
			if found != nil {
				out["source"], out["confirmed"] = found.Source, found.Confirmed
				if found.OfficialError != "" {
					out["official_error"] = found.OfficialError
				}
				if found.Behind(Version) {
					out["source_behind"] = true
				}
			}
			if e.in.Bool("check") {
				return e.p.Print(out, func(w io.Writer) {
					switch {
					case !known:
						fmt.Fprintf(w, "this is a development build (%s); the latest release is %s\n", Version, target)
						if found != nil && !found.Confirmed {
							fmt.Fprintln(w, unconfirmedNote())
						}
					case newer:
						fmt.Fprintf(w, "myco %s is available (this machine has %s): run `myco upgrade`\n", target, Version)
						if found != nil && !found.Confirmed {
							fmt.Fprintln(w, unconfirmedNote())
						}
					default:
						fmt.Fprintln(w, upToDateText(found, Version))
					}
				})
			}
			if e.in.String("version") == "" && !newer {
				if !known {
					return errorf("invalid_argument", ExitUsage, "pass --version "+target+" to install that release",
						"this is a development build (%s); not replacing it automatically", Version)
				}
				if e.in.Bool("restart-when-idle") && !e.in.Bool("dry-run") {
					req, err := e.requestIdleRestart(target)
					if err != nil {
						return err
					}
					out["runner_restart"] = req
				}
				return e.p.Print(out, func(w io.Writer) { fmt.Fprintln(w, upToDateText(found, Version)) })
			}
			path, err := upgradeTarget(e.in.Getenv)
			if err != nil {
				return err
			}
			release.CleanupOld(path)
			out["path"] = path
			if e.in.Bool("dry-run") {
				return e.dryRun(out)
			}
			fmt.Fprintf(e.in.Stderr, "==> downloading myco %s for %s/%s (checked against SHA256SUMS; on a slow link this takes a few minutes)\n", target, runtime.GOOS, runtime.GOARCH)
			bin, err := release.FetchFrom(e.in.Ctx, hc, release.DownloadURLs(e.in.Getenv), target, runtime.GOOS, runtime.GOARCH)
			if err != nil {
				return errorf("upgrade_failed", ExitError, "nothing was changed; try again, or pass --version", "%v", err)
			}
			if err := release.Replace(path, bin); err != nil {
				if errors.Is(err, release.ErrNotWritable) {
					return errorf("permission_denied", ExitPermission, "run it with sudo: sudo myco upgrade", "cannot replace %s: %v", path, err)
				}
				return err
			}
			var restarted, notes []string
			// The skill the agent CLIs here read becomes the new version's
			// (written by the new binary, which carries it).
			if b, err := exec.CommandContext(e.in.Ctx, path, "skill", "install", "--format", "json").Output(); err == nil {
				var r struct {
					Written []string `json:"written"`
				}
				if json.Unmarshal(b, &r) == nil && len(r.Written) > 0 {
					out["skill_updated"] = r.Written
					notes = append(notes, "installed the myco skill of this version: "+strings.Join(r.Written, ", "))
				}
			}
			switch {
			case e.in.Bool("restart-when-idle"):
				req, err := e.requestIdleRestart(target)
				if err != nil {
					return err
				}
				out["runner_restart"] = req
				notes = append(notes, "runner restart pending until idle (up to 6 hours); other services were not restarted")
			case e.in.Bool("no-restart"):
				notes = append(notes, "services not restarted (--no-restart): restart them to use the new version")
			case e.in.Getenv("MYCO_MESSAGE_ID") != "":
				// Running inside a runner-driven agent turn: restarting the
				// runner would kill this very turn.
				notes = append(notes, "running inside an agent turn, so services were not restarted: run `myco runner service restart` (and restart the hub) when this turn is done")
			default:
				restarted, notes = e.restartMycoServices()
			}
			out["restarted"], out["notes"] = restarted, notes
			return e.p.Print(out, func(w io.Writer) {
				fmt.Fprintf(w, "upgraded %s: %s -> %s\n", path, Version, target)
				for _, r := range restarted {
					fmt.Fprintf(w, "restarted %s\n", r)
				}
				for _, n := range notes {
					fmt.Fprintln(w, n)
				}
			})
		}),
	}
}

// upgradeTarget is the binary to replace: this executable (symlinks
// resolved) unless MYCO_UPGRADE_TARGET says otherwise.
func upgradeTarget(getenv func(string) string) (string, error) {
	if t := strings.TrimSpace(getenv(EnvUpgradeTarget)); t != "" {
		return filepath.Abs(t)
	}
	self, err := runcontext.Executable(getenv)
	if err != nil {
		return "", err
	}
	if real, err := filepath.EvalSymlinks(self); err == nil {
		self = real
	}
	return self, nil
}

// restartMycoServices restarts what runs myco on this machine: the user's
// runner and `hub up` services, and, as root on systemd, active myco-*
// system units (install-hub.sh's myco-hub, exec nodes, ...).
func (e *env) restartMycoServices() (restarted, notes []string) {
	if home, err := os.UserHomeDir(); err == nil {
		for _, id := range localHubServiceIDs(config.Dir(config.DefaultPath())) {
			m, err := service.DetectID(home, service.ExecRunner{}, id)
			if err != nil {
				continue
			}
			st, err := m.Status()
			if err != nil || !st.Installed || !st.Running {
				continue
			}
			if id == service.RunnerID {
				e.announceRunnerRestart()
			}
			if err := m.Restart(); err != nil {
				notes = append(notes, fmt.Sprintf("could not restart %s: %v", id.Description, err))
			} else {
				restarted = append(restarted, id.Description)
			}
		}
	}
	if runtime.GOOS == "windows" {
		// No service manager integration on Windows yet: the runner and hub
		// run in a terminal, and keep the old binary until restarted.
		if len(restarted) == 0 {
			notes = append(notes, "restart any running `myco runner start` / `myco hub` processes to use the new version")
		}
		return restarted, notes
	}
	if runtime.GOOS == "linux" && os.Geteuid() == 0 {
		if _, err := exec.LookPath("systemctl"); err == nil {
			out, err := exec.Command("systemctl", "list-units", "--type=service", "--state=active", "--plain", "--no-legend", "myco*").Output()
			if err == nil {
				for _, line := range strings.Split(string(out), "\n") {
					unit := strings.Fields(line)
					if len(unit) == 0 || !strings.HasSuffix(unit[0], ".service") {
						continue
					}
					if b, err := exec.Command("systemctl", "restart", unit[0]).CombinedOutput(); err != nil {
						notes = append(notes, fmt.Sprintf("could not restart %s: %v %s", unit[0], err, strings.TrimSpace(string(b))))
					} else {
						restarted = append(restarted, unit[0])
					}
				}
			}
			// install-hub.sh's own Caddy sites from before its proxy
			// timeout grew to 360s.
			r, n := upgradeCaddySites()
			restarted, notes = append(restarted, r...), append(notes, n...)
			// Hubs set up before the App could upgrade them.
			r, n = ensureUpgradeUnits()
			restarted, notes = append(restarted, r...), append(notes, n...)
		}
	} else if runtime.GOOS == "linux" {
		if _, err := os.Stat("/etc/systemd/system/myco-hub.service"); err == nil {
			notes = append(notes, "a system myco-hub service exists: run `sudo myco upgrade` (or `sudo systemctl restart myco-hub`) to restart it")
		}
	}
	if len(restarted) == 0 && len(notes) == 0 {
		notes = append(notes, "no running myco services found here; restart any myco processes you started by hand")
	}
	return restarted, notes
}

func localHubServiceIDs(base string) []service.ID {
	ids := []service.ID{service.RunnerID, service.HubID}
	for _, hub := range localHubDirs(base) {
		if hub.Name != "" {
			ids = append(ids, service.HubIDFor(hub.Name))
		}
	}
	return ids
}

// upToDateText says that no newer release was found, and how sure that is:
// "up to date" only when GitHub answered. When only the mirror did, the
// official latest is unknown, and a mirror tag older than this build is
// the mirror lagging, never a reason to go back.
func upToDateText(d *release.Discovery, current string) string {
	if d == nil || d.Confirmed {
		return fmt.Sprintf("myco %s is up to date", current)
	}
	head := fmt.Sprintf("could not confirm the official latest release: GitHub did not answer, and the mirror's latest is %s", d.Tag)
	if d.Behind(current) {
		head += fmt.Sprintf(", older than this machine's %s (the mirror is behind)", current)
	} else {
		head += ", the same as this machine's"
	}
	return head + ".\nTo install a newer release you know of: myco upgrade --version vX.Y.Z (still checked against SHA256SUMS)."
}

// unconfirmedNote follows a release found only on the mirror.
func unconfirmedNote() string {
	return "(found on the mirror only: GitHub did not answer, so a newer release may exist; myco upgrade --version vX.Y.Z installs a release you know of)"
}
