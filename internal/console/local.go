package console

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"net"
	"net/http"
	"os"
	"os/exec"
	"path/filepath"
	"runtime"
	"sort"
	"strings"
	"sync"
	"time"

	"github.com/myco-ai/myco/internal/client"
	"github.com/myco-ai/myco/internal/config"
	"github.com/myco-ai/myco/internal/osutil"
	"github.com/myco-ai/myco/internal/release"
	"github.com/myco-ai/myco/internal/runnerupdate"
	"github.com/myco-ai/myco/internal/service"
)

// Local runs a hub on this computer through the myco CLI (`myco hub up`),
// so the app can create a hub without a server. A GUI app starts with a
// minimal PATH, so the CLI and the tunnel tools are also looked for in the
// usual install locations.
type Local struct {
	// Home is the user's home directory (tests point it elsewhere).
	Home string
	// Run executes a command and returns its stdout (tests replace it).
	Run func(ctx context.Context, env []string, name string, args ...string) ([]byte, error)
	// LookPath finds a program (tests replace it); default exec.LookPath.
	LookPath func(string) (string, error)
	// ToolStat checks fallback install locations; default os.Stat. Tests can
	// isolate discovery from tools installed outside their fixture PATH.
	ToolStat func(string) (os.FileInfo, error)
	// Remote runs ssh or wsl.exe for reaching another computer (remote.go;
	// tests replace it).
	Remote remoteExec
	// EnsureTool gets cloudflared when it is missing (tests replace it);
	// default EnsureCloudflared.
	EnsureTool func(ctx context.Context) (string, error)
	// versions remembers agent CLIs' --version by file (agents.go).
	versions sync.Map
	// Install downloads the myco CLI into dir (tests replace it).
	Install func(ctx context.Context, dir string) (string, error)
	// Device names console tokens this app creates ("<device>-app").
	Device string
	// Dirs are searched after PATH (default: ~/.local/bin, Homebrew's and
	// /usr/local/bin).
	Dirs []string
	// BundledAgentPaths overrides desktop agent bundle discovery (tests).
	BundledAgentPaths func(string) []string
	// Bundled is the myco CLI shipped inside the app ("" = none): used when
	// no other is installed, and installed into ~/.local/bin by EnsureCLI.
	Bundled string
	// ServiceFile returns the local hub's service definition (tests replace
	// it); default: from the service manager.
	ServiceFile func() string
	// NoServiceManager: this computer has no service manager myco can use
	// (Windows), so the app runs the local hub itself (apphub.go).
	NoServiceManager bool
	// StartProcess starts a background process (tests replace it).
	StartProcess func(command []string, logPath string, env []string) (pid int, err error)

	// ShellPath returns the PATH a login shell of this user has: the App
	// sets LoginShellPath; nil (tests) asks nothing.
	ShellPath func() string
	// ShellEnv returns the environment (KEY=VALUE) a login shell of this
	// user has: the App sets LoginShellEnv; nil (tests) asks nothing.
	ShellEnv func() []string
	// OpenTerminal opens a terminal window running command (tests replace
	// it); default openTerminal.
	OpenTerminal func(command string, env []string) error

	shellEnvCache shellEnvCache
	shellPathOnce sync.Once
	shellPathVal  string

	appHubMu      sync.Mutex
	appHubStarted map[string]bool

	lanOnce sync.Once
	// hubStarts: when a stopped hub service was last started (by name).
	hubStarts sync.Map
	// Remember which local hubs we already tried to join during this App run.
	joinMu    sync.Mutex
	joinRunMu sync.Mutex
	joined    map[string]bool
}

// EnsureCLI installs the app's bundled myco CLI into ~/.local/bin when no
// myco is installed, so the local hub, local agents and the terminal all
// have one. It returns the installed path ("" if nothing was done).
func (l *Local) EnsureCLI() (string, error) {
	if l.Bundled == "" || l.find("myco", l.in(l.binDirs(), "myco")...) != "" {
		return "", nil
	}
	b, err := os.ReadFile(l.Bundled)
	if err != nil {
		return "", err
	}
	dir := filepath.Join(l.Home, ".local", "bin")
	if err := os.MkdirAll(dir, 0o755); err != nil {
		return "", err
	}
	target := filepath.Join(dir, exeName("myco"))
	return target, release.Replace(target, b)
}

func (l *Local) lookPath(name string) (string, error) {
	if l.LookPath != nil {
		return l.LookPath(name)
	}
	return exec.LookPath(name)
}

// find returns the first existing program among PATH and extra locations.
func (l *Local) find(name string, extra ...string) string {
	if p, err := l.lookPath(name); err == nil {
		return p
	}
	stat := l.ToolStat
	if stat == nil {
		stat = os.Stat
	}
	for _, p := range extra {
		// Windows has no executable bit: any file there counts.
		if st, err := stat(p); err == nil && !st.IsDir() && (!osutil.UnixPermissions || st.Mode()&0o111 != 0) {
			return p
		}
	}
	return ""
}

func (l *Local) binDirs() []string {
	if l.Dirs != nil {
		return l.Dirs
	}
	return []string{filepath.Join(l.Home, ".local", "bin"), "/opt/homebrew/bin", "/usr/local/bin"}
}

func (l *Local) in(dirs []string, name string) []string {
	var out []string
	for _, d := range dirs {
		out = append(out, filepath.Join(d, exeName(name)))
	}
	return out
}

// exeName adds .exe on Windows.
func exeName(name string) string {
	if runtime.GOOS == "windows" {
		return name + ".exe"
	}
	return name
}

func (l *Local) mycoPath() string {
	if p := l.find("myco", l.in(l.binDirs(), "myco")...); p != "" {
		return p
	}
	if l.Bundled != "" {
		if _, err := os.Stat(l.Bundled); err == nil {
			return l.Bundled
		}
	}
	return ""
}

func (l *Local) cloudflaredPath() string {
	return l.find("cloudflared", l.in(l.binDirs(), "cloudflared")...)
}

func (l *Local) tailscalePath() string {
	paths := append(l.in(l.binDirs(), "tailscale"), "/Applications/Tailscale.app/Contents/MacOS/Tailscale")
	if runtime.GOOS == "windows" && l.Dirs == nil {
		paths = append(paths, windowsTailscalePaths(os.Getenv)...)
	}
	return l.find("tailscale", paths...)
}

// loginShellPath is the PATH this user's login shell sets up, through
// ShellPath (the App sets it to LoginShellPath; nil asks nothing, as in
// tests). Asked once.
func (l *Local) loginShellPath() string {
	l.shellPathOnce.Do(func() {
		if l.ShellPath != nil {
			l.shellPathVal = l.ShellPath()
		}
	})
	return l.shellPathVal
}

// LoginShellPath is the PATH this user's login shell sets up (~/.zshrc,
// nvm, Homebrew, ...). A GUI app starts with a minimal PATH, so claude or
// codex installed with npm, nvm, volta or bun would not be found by what
// the App runs (myco join --fork, and the runner service it installs).
// With a deadline; "" on Windows or when the shell does not answer.
func LoginShellPath() string {
	if runtime.GOOS == "windows" {
		return ""
	}
	sh := os.Getenv("SHELL")
	if sh == "" {
		sh = "/bin/zsh"
		if runtime.GOOS != "darwin" {
			sh = "/bin/bash"
		}
	}
	ctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
	defer cancel()
	// A marker, since rc files may print their own lines.
	out, _ := exec.CommandContext(ctx, sh, "-ilc", `printf '\n__MYCO_PATH__%s\n' "$PATH"`).Output()
	path := ""
	for _, line := range strings.Split(string(out), "\n") {
		if v, ok := strings.CutPrefix(line, "__MYCO_PATH__"); ok {
			path = strings.TrimSpace(v)
		}
	}
	return path
}

// agentDirs are where agent CLIs are often installed without being on a
// GUI app's PATH: Claude Code's own installer, npm, volta, bun, asdf, mise,
// pnpm, and the newest nvm node.
func (l *Local) agentDirs() []string {
	h := l.Home
	dirs := []string{
		filepath.Join(h, ".opencode", "bin"), filepath.Join(h, ".cursor", "bin"),
		filepath.Join(h, ".claude", "local"), filepath.Join(h, ".npm-global", "bin"),
		filepath.Join(h, ".volta", "bin"), filepath.Join(h, ".bun", "bin"),
		filepath.Join(h, ".asdf", "shims"), filepath.Join(h, ".local", "share", "mise", "shims"),
		filepath.Join(h, "Library", "pnpm"),
		filepath.Join(h, "AppData", "Local", "agy", "bin"),
	}
	if nodes, _ := filepath.Glob(filepath.Join(h, ".nvm", "versions", "node", "*", "bin")); len(nodes) > 0 {
		sort.Strings(nodes)
		dirs = append(dirs, nodes[len(nodes)-1])
	}
	return dirs
}

// env is the environment for running myco: PATH extended with the
// directories of the tools it may need (myco hub up runs cloudflared or
// tailscale by name; join --fork and the runner run claude or codex), the
// login shell's PATH, and the usual places agent CLIs are installed.
func (l *Local) env() []string {
	dirs := l.binDirs()
	for _, p := range []string{l.cloudflaredPath(), l.tailscalePath(), l.mycoPath()} {
		if p != "" {
			dirs = append([]string{filepath.Dir(p)}, dirs...)
		}
	}
	if sp := l.loginShellPath(); sp != "" {
		dirs = append(dirs, filepath.SplitList(sp)...)
	}
	if cur := os.Getenv("PATH"); cur != "" {
		dirs = append(dirs, filepath.SplitList(cur)...)
	}
	dirs = append(dirs, l.agentDirs()...)
	seen := map[string]bool{}
	var keep []string
	for _, d := range dirs {
		if d != "" && !seen[d] {
			seen[d] = true
			keep = append(keep, d)
		}
	}
	path := strings.Join(keep, string(os.PathListSeparator))
	var env []string
	for _, kv := range os.Environ() {
		if !strings.HasPrefix(kv, "PATH=") && !strings.HasPrefix(kv, "MYCO_") {
			env = append(env, kv)
		}
	}
	return append(env, "PATH="+path, "MYCO_NO_UPDATE_CHECK=1")
}

func (l *Local) run(ctx context.Context, args ...string) ([]byte, error) {
	return l.runIn(ctx, "", nil, args...)
}

// runIn runs myco in dir ("" = the app's) with extra environment variables.
func (l *Local) runIn(ctx context.Context, dir string, extra []string, args ...string) ([]byte, error) {
	bin := l.mycoPath()
	if bin == "" {
		return nil, &client.Error{Status: http.StatusConflict, Code: "not_configured", Message: "the myco command line is not installed on this computer",
			Suggestion: "install it from this page first"}
	}
	runner := l.Run
	if runner == nil {
		runner = runCommand
	}
	env := append(l.env(), extra...)
	if dir != "" {
		env = append(env, "MYCO_APP_WORKDIR="+dir)
	}
	out, err := runner(ctx, env, bin, append(args, "--format", "json")...)
	if err != nil {
		return out, cliError(out, err)
	}
	return out, nil
}

func runCommand(ctx context.Context, env []string, name string, args ...string) ([]byte, error) {
	cmd := exec.CommandContext(ctx, name, args...)
	cmd.Env = env
	hideWindow(cmd)
	softCancel(cmd)
	for _, kv := range env {
		if d, ok := strings.CutPrefix(kv, "MYCO_APP_WORKDIR="); ok {
			cmd.Dir = d // myco join takes the session's directory from its own
		}
	}
	var stdout, stderr bytes.Buffer
	cmd.Stdout, cmd.Stderr = &stdout, &stderr
	err := cmd.Run()
	if err != nil && stdout.Len() == 0 {
		// myco prints its JSON error on stderr.
		return stderr.Bytes(), err
	}
	return stdout.Bytes(), err
}

// cliError turns a failed myco run into the API's error shape, keeping the
// CLI's own message and suggestion.
func cliError(out []byte, err error) error {
	var e struct{ Error, Message, Suggestion string }
	if i := bytes.IndexByte(out, '{'); i >= 0 && json.Unmarshal(out[i:], &e) == nil && e.Message != "" {
		return &client.Error{Status: http.StatusBadGateway, Code: orStr(e.Error, "cli_failed"), Message: e.Message, Suggestion: e.Suggestion}
	}
	return &client.Error{Status: http.StatusBadGateway, Code: "cli_failed", Message: strings.TrimSpace(err.Error() + " " + lastLine(out))}
}

func orStr(a, b string) string {
	if a != "" {
		return a
	}
	return b
}

func lastLine(b []byte) string {
	lines := strings.Split(strings.TrimSpace(string(b)), "\n")
	return lines[len(lines)-1]
}

func (l *Local) hubEnv() map[string]string {
	return l.hubEnvFor("")
}

func (l *Local) hubDir(name string) string {
	if name == "" {
		return filepath.Join(l.Home, ".myco", "hub")
	}
	return filepath.Join(l.Home, ".myco", "hubs", name)
}

func (l *Local) hubNames() []string {
	var names []string
	if _, err := os.Stat(filepath.Join(l.hubDir(""), "hub.env")); err == nil {
		names = append(names, "")
	}
	entries, _ := os.ReadDir(filepath.Join(l.Home, ".myco", "hubs"))
	for _, entry := range entries {
		if entry.IsDir() && service.ValidHubName(entry.Name()) {
			if _, err := os.Stat(filepath.Join(l.hubDir(entry.Name()), "hub.env")); err == nil {
				names = append(names, entry.Name())
			}
		}
	}
	return names
}

func (l *Local) hubEnvFor(name string) map[string]string {
	vals, err := config.ReadEnvFile(filepath.Join(l.hubDir(name), "hub.env"))
	if err != nil {
		return nil
	}
	out := map[string]string{}
	for _, kv := range vals {
		if k, v, ok := strings.Cut(kv, "="); ok {
			out[k] = v
		}
	}
	return out
}

// Tool is an installed program.
type Tool struct {
	Path    string `json:"path"`
	Version string `json:"version,omitempty"`
}

// LocalHub is the hub `myco hub up` runs on this computer.
type LocalHub struct {
	Name      string `json:"name"`
	Running   bool   `json:"running"`
	LocalURL  string `json:"local_url"`
	PublicURL string `json:"public_url,omitempty"`
	Version   string `json:"version,omitempty"`
	Added     bool   `json:"added"`
}

// LocalStatus is GET /app/local.
type LocalStatus struct {
	Myco   *Tool            `json:"myco"`
	Hub    *LocalHub        `json:"hub"`
	Hubs   []LocalHub       `json:"hubs"`
	Tools  map[string]*Tool `json:"tools"`
	Device string           `json:"device"`
	// Hostname is this computer's host name, as runners report it for
	// their machine (so the app can tell which nodes run here).
	Hostname string `json:"hostname,omitempty"`
	// Machines are this computer's machine names, one per hub it joined
	// (as it joined: a hub may have renamed it since). MachineNodes are its
	// machine nodes there, which name exactly which machine is this one.
	Machines     []string `json:"machines,omitempty"`
	MachineNodes []string `json:"machine_nodes,omitempty"`
	// ShellAllowed: this computer allows shell nodes (spawn.max_access:
	// full in machine.yaml).
	ShellAllowed bool `json:"shell_allowed"`
	// Addrs are this computer's own IP addresses (LAN, Tailscale…), so the
	// app knows a hub reached at one of them is on this computer.
	Addrs []string `json:"addrs,omitempty"`
}

// ownAddrs lists this computer's unicast IP addresses, loopback left out.
func ownAddrs() []string {
	addrs, err := net.InterfaceAddrs()
	if err != nil {
		return nil
	}
	var out []string
	for _, a := range addrs {
		n, ok := a.(*net.IPNet)
		if !ok || n.IP.IsLoopback() || n.IP.IsLinkLocalUnicast() || n.IP.IsMulticast() {
			continue
		}
		out = append(out, n.IP.String())
	}
	return out
}

func toolAt(p string) *Tool {
	if p == "" {
		return nil
	}
	return &Tool{Path: p}
}

func (b *Backend) localStatus(ctx context.Context) LocalStatus {
	l := b.Local
	st := LocalStatus{Tools: map[string]*Tool{"cloudflared": toolAt(l.cloudflaredPath()), "tailscale": toolAt(l.tailscalePath())}, Device: l.Device}
	st.Hostname, _ = os.Hostname()
	st.Machines, st.MachineNodes, st.ShellAllowed = l.localMachine()
	st.Addrs = ownAddrs()
	if p := l.mycoPath(); p != "" {
		st.Myco = &Tool{Path: p}
		if out, err := l.run(ctx, "version", "--offline"); err == nil {
			var v struct {
				Version string `json:"version"`
				Client  string `json:"client"`
			}
			if json.Unmarshal(out, &v) == nil {
				st.Myco.Version = orStr(v.Version, v.Client)
			}
		}
	}
	st.Hubs = []LocalHub{}
	if len(st.MachineNodes) > 0 {
		// This computer's agents are offline while its runner is stopped.
		l.startStopped(service.RunnerID)
	}
	stored, _ := b.Store.List()
	for _, name := range l.hubNames() {
		env := l.hubEnvFor(name)
		h := LocalHub{Name: name, LocalURL: env[config.EnvHub]}
		if name == "" {
			l.moveHubToLAN()
		}
		l.keepAppHubName(name)
		if c, err := client.New(h.LocalURL, ""); err == nil {
			cctx, cancel := context.WithTimeout(ctx, 3*time.Second)
			if hl, err := c.Health(cctx); err == nil {
				h.Running, h.PublicURL, h.Version = true, hl.PublicURL, hl.ServerVersion
				l.joinLocalHubOnceFor(name)
			} else {
				l.startStoppedHub(name)
			}
			cancel()
		}
		for _, x := range stored {
			if x.URL == h.LocalURL || (h.PublicURL != "" && x.URL == strings.TrimRight(h.PublicURL, "/")) {
				h.Added = true
			}
		}
		st.Hubs = append(st.Hubs, h)
		if name == "" {
			copy := h
			st.Hub = &copy
		}
	}
	return st
}

func (b *Backend) getLocal(w http.ResponseWriter, r *http.Request) {
	writeJSON(w, http.StatusOK, b.localStatus(r.Context()))
}

// installMyco downloads the latest myco CLI (checked against the release's
// SHA256SUMS) into ~/.local/bin.
func (b *Backend) installMyco(w http.ResponseWriter, r *http.Request) {
	l := b.Local
	if p := l.mycoPath(); p != "" {
		writeJSON(w, http.StatusOK, Tool{Path: p})
		return
	}
	dir := filepath.Join(l.Home, ".local", "bin")
	install := l.Install
	if install == nil {
		install = installLatest
	}
	ctx, cancel := context.WithTimeout(r.Context(), 5*time.Minute)
	defer cancel()
	p, err := install(ctx, dir)
	if err != nil {
		writeErr(w, &client.Error{Status: http.StatusBadGateway, Code: "install_failed", Message: err.Error(),
			Suggestion: "check the network, or install it in a terminal: curl -fsSL https://raw.githubusercontent.com/myco-ai/myco/main/deploy/install-client.sh | bash"})
		return
	}
	writeJSON(w, http.StatusOK, Tool{Path: p})
}

// UpgradeResult is POST /app/local/myco/upgrade.
type UpgradeResult struct {
	From      string   `json:"from"`
	Version   string   `json:"version"`
	Restarted []string `json:"restarted"`
}

// upgradeMyco brings this computer's myco CLI to the latest release and
// restarts its services (`myco upgrade`), so its nodes come back on the
// new version: the App does it instead of sending people to a terminal.
func (b *Backend) upgradeMyco(w http.ResponseWriter, r *http.Request) {
	l := b.Local
	if l.mycoPath() == "" {
		b.installMyco(w, r)
		return
	}
	ctx, cancel := context.WithTimeout(r.Context(), 10*time.Minute)
	defer cancel()
	out, err := l.run(ctx, "upgrade", "--restart-when-idle")
	receipt := runnerupdate.Receipt{At: time.Now().UTC(), State: "succeeded"}
	if err != nil {
		receipt.State = "failed"
		receipt.Error = runnerupdate.SafeMessage(err.Error())
	} else if json.Valid(out) {
		receipt.Result = append(json.RawMessage(nil), out...)
	}
	if saveErr := runnerupdate.Write(l.upgradeBase(), "cli", receipt); saveErr != nil && err == nil {
		writeErr(w, saveErr)
		return
	}
	if err != nil {
		writeErr(w, err)
		return
	}
	var up struct {
		Current   string   `json:"current"`
		Target    string   `json:"target"`
		Restarted []string `json:"restarted"`
	}
	if err := json.Unmarshal(out, &up); err != nil {
		receipt.State = "failed"
		receipt.Error = "unexpected output from CLI upgrade"
		_ = runnerupdate.Write(l.upgradeBase(), "cli", receipt)
		writeErr(w, fmt.Errorf("unexpected output from myco upgrade"))
		return
	}
	res := UpgradeResult{From: up.Current, Version: up.Target, Restarted: up.Restarted}
	if res.Restarted == nil {
		res.Restarted = []string{}
	}
	// The runner owns idle detection; never fall back to an immediate restart.

	writeJSON(w, http.StatusOK, res)
}

func installLatest(ctx context.Context, dir string) (string, error) {
	hc := &http.Client{Timeout: 30 * time.Minute} // slow links: 15 MB at 40 KB/s is ~7 minutes
	tag, err := release.Latest(ctx, hc, release.APIURL(os.Getenv))
	if err != nil {
		return "", err
	}
	bin, err := release.FetchFrom(ctx, hc, release.DownloadURLs(os.Getenv), tag, runtime.GOOS, runtime.GOARCH)
	if err != nil {
		return "", err
	}
	if err := os.MkdirAll(dir, 0o755); err != nil {
		return "", err
	}
	target := filepath.Join(dir, exeName("myco"))
	return target, release.Replace(target, bin)
}

// StartLocalResult is POST /app/local/hub.
type StartLocalResult struct {
	Hub       HubStatus `json:"hub"`
	PublicURL string    `json:"public_url"`
	JoinURL   string    `json:"join_url,omitempty"`
	Warnings  []string  `json:"warnings"`
}

// startLocal runs `myco hub up`, issues a console token with the local
// admin token (the app runs as the same user, so `myco` finds hub.env), and
// adds the hub to the app by its local address.
func (b *Backend) startLocal(w http.ResponseWriter, r *http.Request) {
	var in struct {
		Name     string `json:"name"`
		Tunnel   string `json:"tunnel"`
		Hostname string `json:"hostname"`
		// Display is the name the App shows it under, in the App's language
		// ("My workspace" when it is English); older Apps send none.
		Display string `json:"display"`
	}
	if !decode(w, r, &in) {
		return
	}
	if !service.ValidHubName(in.Name) {
		writeErr(w, &client.Error{Status: http.StatusBadRequest, Code: "invalid_argument", Message: "hub name must be 1–32 lowercase letters, digits or hyphens"})
		return
	}
	switch in.Tunnel {
	case "cloudflare", "tailscale", "none", "connect":
	default:
		writeErr(w, &client.Error{Status: http.StatusBadRequest, Code: "invalid_argument", Message: "tunnel must be connect, cloudflare, tailscale or none"})
		return
	}
	in.Hostname = strings.TrimSpace(in.Hostname)
	if in.Hostname != "" && in.Tunnel != "cloudflare" {
		writeErr(w, &client.Error{Status: http.StatusBadRequest, Code: "invalid_argument", Message: "a hostname is only used with the cloudflare tunnel"})
		return
	}
	l := b.Local
	ctx, cancel := context.WithTimeout(r.Context(), 10*time.Minute)
	defer cancel()
	// The hub is the myco CLI: install it first when it is missing.
	if l.mycoPath() == "" {
		install := l.Install
		if install == nil {
			install = installLatest
		}
		if _, err := install(ctx, filepath.Join(l.Home, ".local", "bin")); err != nil {
			writeErr(w, &client.Error{Status: http.StatusBadGateway, Code: "install_failed", Message: "cannot install the myco command line: " + err.Error(),
				Suggestion: "check the network and try again"})
			return
		}
	}
	// The temporary Cloudflare address needs only cloudflared: get it now
	// rather than send the person off to install it.
	if (in.Tunnel == "cloudflare" || in.Tunnel == "connect") && l.cloudflaredPath() == "" {
		ensure := l.EnsureTool
		if ensure == nil {
			ensure = l.EnsureCloudflared
		}
		if _, err := ensure(ctx); err != nil {
			writeErr(w, &client.Error{Status: http.StatusBadGateway, Code: "cloudflared_missing",
				Message: "could not get cloudflared: " + err.Error(), Suggestion: "brew install cloudflared, or download it from https://github.com/cloudflare/cloudflared/releases"})
			return
		}
	}
	args := []string{"hub", "up", "--tunnel", in.Tunnel}
	if in.Name != "" {
		args = append(args, "--name", in.Name)
	}
	if in.Hostname != "" {
		args = append(args, "--hostname", in.Hostname)
	}
	if l.NoServiceManager {
		// No service manager: prepare, then run the hub from the app.
		args = append(args, "--no-service")
		_ = l.stopAppHubName(in.Name)
	}
	out, err := l.run(ctx, args...)
	if err != nil {
		// A quick tunnel may fail before reporting its first public URL.
		// Preserve installation/authentication errors; only refine a CLI
		// readiness failure when the local Hub actually answers health.
		var ce *client.Error
		if errors.As(err, &ce) && ce.Code == "hub_not_ready" && (in.Tunnel == "cloudflare" || in.Tunnel == "connect") && localHubHealthy(ctx, l.hubEnvFor(in.Name)[config.EnvHub]) {
			writeTunnelNotReady(w, l.hubDir(in.Name), in.Tunnel, err)
		} else {
			writeErr(w, err)
		}
		return
	}
	if l.NoServiceManager {
		var prep struct {
			Command []string `json:"command"`
		}
		if json.Unmarshal(out, &prep) != nil || len(prep.Command) == 0 {
			writeErr(w, errors.New("unexpected output from myco hub up --no-service"))
			return
		}
		if err := l.startAppHubName(ctx, in.Name, &appHub{Command: prep.Command}); err != nil {
			writeErr(w, err)
			return
		}
		public := ""
		if in.Tunnel != "none" {
			public, err = waitPublicAccessRecovering(ctx, 30*time.Second, 60*time.Second, 250*time.Millisecond,
				func(c context.Context) string { return l.publicURLNowFor(c, in.Name) },
				func() bool { return cloudflareRecoveryPending(l.hubDir(in.Name), in.Tunnel) })
			if err != nil {
				writeTunnelNotReady(w, l.hubDir(in.Name), in.Tunnel, err)
				return
			}
		}
		out, _ = json.Marshal(map[string]any{"public_url": public, "reachable": true})
	}
	var up struct {
		PublicURL     string `json:"public_url"`
		Reachable     *bool  `json:"reachable"`
		JoinURL       string `json:"join_url"`
		JoinLinkError string `json:"join_link_error"`
	}
	if err := json.Unmarshal(out, &up); err != nil {
		writeErr(w, fmt.Errorf("unexpected output from myco hub up: %w", err))
		return
	}
	up.PublicURL = strings.TrimSpace(up.PublicURL)
	// Older CLIs may omit reachable; keep them usable by verifying here.
	if in.Tunnel != "none" && up.Reachable == nil && validPublicURL(up.PublicURL) {
		ready := probePublicHealth(ctx, up.PublicURL) == nil
		up.Reachable = &ready
	}
	if in.Tunnel != "none" && (!validPublicURL(up.PublicURL) || up.Reachable == nil || !*up.Reachable) {
		writeTunnelNotReady(w, l.hubDir(in.Name), in.Tunnel, errors.New("the public address is missing, invalid, or not reachable yet"))
		return
	}
	res := StartLocalResult{PublicURL: up.PublicURL, JoinURL: up.JoinURL, Warnings: []string{}}
	if in.Tunnel == "cloudflare" && in.Hostname == "" {
		res.Warnings = append(res.Warnings, "这是 Cloudflare 临时地址：隧道重启后地址会变，已加入的机器和链接会失效。长期使用请换成自己的域名或 Tailscale。")
	}
	if up.JoinLinkError != "" {
		res.Warnings = append(res.Warnings, "入网链接没有生成："+up.JoinLinkError)
	}

	env := l.hubEnvFor(in.Name)
	localURL := env[config.EnvHub]
	if localURL == "" {
		writeErr(w, fmt.Errorf("myco hub up finished but %s has no hub address", filepath.Join(l.hubDir(in.Name), "hub.env")))
		return
	}
	// This computer is the hub's first machine: sessions can be started on
	// it right away (添加节点 → 在机器上新建).
	if err := l.joinLocalHubName(ctx, in.Name); err != nil {
		res.Warnings = append(res.Warnings, "这台电脑没能加入本机工作区："+err.Error())
	}
	// Already in the app: nothing more to add.
	if hubs, err := b.Store.List(); err == nil {
		for _, h := range hubs {
			if h.URL == localURL {
				res.Hub = HubStatus{Hub: h, OK: true}
				writeJSON(w, http.StatusOK, res)
				return
			}
		}
	}
	tokOut, err := l.run(ctx, "console", "token", "create", "--name", orStr(l.Device, "this-mac")+"-app", "--hub", localURL)
	if err != nil {
		writeErr(w, err)
		return
	}
	var tok struct {
		Token string `json:"token"`
	}
	if json.Unmarshal(tokOut, &tok) != nil || tok.Token == "" {
		writeErr(w, errors.New("myco console token create did not return a token"))
		return
	}
	display := strings.TrimSpace(in.Display)
	if display == "" {
		display = in.Name
	}
	if display == "" {
		display = "我的工作区"
	}
	h, err := b.Store.Add(display, localURL)
	if err != nil {
		writeErr(w, err)
		return
	}
	if err := b.Secrets.Set(h.ID, tok.Token); err != nil {
		_, _ = b.Store.Remove(h.ID)
		writeErr(w, fmt.Errorf("cannot save the token in the keychain: %w", err))
		return
	}
	res.Hub = HubStatus{Hub: h, OK: true}
	writeJSON(w, http.StatusCreated, res)
}

func (b *Backend) stopLocal(w http.ResponseWriter, r *http.Request) {
	var in struct {
		Name string `json:"name"`
	}
	if r.ContentLength != 0 && !decode(w, r, &in) {
		return
	}
	if !service.ValidHubName(in.Name) {
		writeErr(w, &client.Error{Status: http.StatusBadRequest, Code: "invalid_argument", Message: "hub name must be 1–32 lowercase letters, digits or hyphens"})
		return
	}
	ctx, cancel := context.WithTimeout(r.Context(), time.Minute)
	defer cancel()
	if b.Local.NoServiceManager {
		if err := b.Local.stopAppHubName(in.Name); err != nil && !errors.Is(err, os.ErrNotExist) {
			writeErr(w, err)
			return
		}
		writeJSON(w, http.StatusOK, map[string]any{"stopped": true})
		return
	}
	args := []string{"hub", "down"}
	if in.Name != "" {
		args = append(args, "--name", in.Name)
	}
	if _, err := b.Local.run(ctx, args...); err != nil {
		writeErr(w, err)
		return
	}
	writeJSON(w, http.StatusOK, map[string]any{"stopped": true})
}

// ensureRunner makes sure this computer's runner service is running (it
// serves every local agent), installing it if needed. It returns "running"
// or why it is not.
// restartRunner starts this computer's runner service, or restarts it when
// it is running (it then picks up every agent profile here again).
func (l *Local) restartRunner(ctx context.Context) string {
	out, err := l.run(ctx, "runner", "service", "status")
	var st struct {
		Running bool `json:"running"`
	}
	if err == nil && json.Unmarshal(out, &st) == nil && st.Running {
		if _, err := l.run(ctx, "runner", "service", "restart"); err != nil {
			return "the runner service could not restart: " + errText(err) + " (run `myco runner service restart` in a terminal)"
		}
		return "running"
	}
	return l.ensureRunner(ctx)
}

func (b *Backend) postLocalRunner(w http.ResponseWriter, r *http.Request) {
	writeJSON(w, http.StatusOK, map[string]string{"runner": b.Local.restartRunner(r.Context())})
}

func (l *Local) ensureRunner(ctx context.Context) string {
	out, err := l.run(ctx, "runner", "service", "status")
	var st struct {
		Running bool `json:"running"`
	}
	if err == nil && json.Unmarshal(out, &st) == nil && st.Running {
		return "running"
	}
	if _, err := l.run(ctx, "runner", "service", "install"); err != nil {
		return "the runner service could not start: " + errText(err) + " (run `myco runner service install` in a terminal)"
	}
	return "running"
}

// publicURLNow is the running local hub's public URL ("" when it has none).
func (l *Local) publicURLNow(ctx context.Context) string {
	return l.publicURLNowFor(ctx, "")
}

func (l *Local) publicURLNowFor(ctx context.Context, name string) string {
	u := l.hubEnvFor(name)[config.EnvHub]
	c, err := client.New(u, "")
	if err != nil {
		return ""
	}
	cctx, cancel := context.WithTimeout(ctx, 3*time.Second)
	defer cancel()
	h, err := c.Health(cctx)
	if err != nil {
		return ""
	}
	return h.PublicURL
}
