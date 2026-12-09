package console

import (
	"bytes"
	"context"
	"errors"
	"fmt"
	"net/http"
	"os"
	"os/exec"
	"path/filepath"
	"regexp"
	"runtime"
	"strings"
	"sync"
	"time"

	"github.com/myco-ai/myco/internal/api"
	"github.com/myco-ai/myco/internal/client"
	"github.com/myco-ai/myco/internal/harness/machinenode"
)

// Installing an agent CLI on this computer for its owner, asked through
// the workspace from the App (the computer's AI tab): our own install
// command for that CLI, never one from the request, run in the
// background; the App asks for its progress until it is done.

// aiInstallTimeout bounds one install.
const aiInstallTimeout = 10 * time.Minute

// aiInstallTail is how much of what it printed is kept, and shown.
const (
	aiInstallKeep = 32 << 10
	aiInstallShow = 4 << 10
)

type aiJob struct {
	mu       sync.Mutex
	cli      string
	command  string
	out      []byte
	err      string
	started  time.Time
	finished time.Time
	running  bool
}

var (
	aiJobsMu sync.Mutex
	aiJobs   = map[string]*aiJob{} // by home + cli
)

// aiInstallRun runs an install command; tests replace it.
var aiInstallRun = func(ctx context.Context, l *Local, command string, out *jobWriter) error {
	var cmd *exec.Cmd
	if runtime.GOOS == "windows" {
		cmd = exec.CommandContext(ctx, "powershell", "-NoProfile", "-NonInteractive", "-ExecutionPolicy", "Bypass", "-Command", command)
	} else {
		cmd = exec.CommandContext(ctx, "/bin/sh", "-c", command)
	}
	cmd.Dir = l.Home
	cmd.Env = append(l.env(), "CI=1", "NONINTERACTIVE=1", "npm_config_yes=true")
	cmd.Stdout, cmd.Stderr = out, out
	cmd.WaitDelay = 5 * time.Second
	return cmd.Run()
}

// InstallAI starts installing cli here (or answers the install already
// running) and returns its progress.
func (l *Local) InstallAI(cli string) (*api.MachineAIInstall, error) {
	a, ok := findAgentCLI(cli)
	if !ok {
		return nil, fmt.Errorf("myco does not know an AI called %q", cli)
	}
	install, _, needs := a.commands()
	if install == "" {
		return nil, fmt.Errorf("%s has no install command for this system; install it by hand", a.name)
	}
	if needs == "npm" && !l.hasCommand("npm") {
		return nil, fmt.Errorf("%s installs with npm, and Node.js (npm) is not installed on this computer: install Node.js first", a.name)
	}
	key := l.Home + "\x00" + cli
	aiJobsMu.Lock()
	j := aiJobs[key]
	if j != nil && j.isRunning() {
		aiJobsMu.Unlock()
		return j.status(), nil
	}
	j = &aiJob{cli: cli, command: install, started: time.Now(), running: true}
	aiJobs[key] = j
	aiJobsMu.Unlock()
	go func() {
		ctx, cancel := context.WithTimeout(context.Background(), aiInstallTimeout)
		defer cancel()
		err := aiInstallRun(ctx, l, install, &jobWriter{j: j})
		j.mu.Lock()
		j.running, j.finished = false, time.Now()
		switch {
		case errors.Is(ctx.Err(), context.DeadlineExceeded):
			j.err = "it took longer than 10 minutes and was stopped"
		case err != nil:
			j.err = err.Error()
		}
		j.mu.Unlock()
		// What is installed changed: the next ask reads it again.
		forgetInventoryOf(l.Home)
	}()
	return j.status(), nil
}

// AIInstallStatus is the progress of the last install of cli here.
func (l *Local) AIInstallStatus(cli string) *api.MachineAIInstall {
	aiJobsMu.Lock()
	j := aiJobs[l.Home+"\x00"+cli]
	aiJobsMu.Unlock()
	if j == nil {
		return &api.MachineAIInstall{CLI: cli, State: "none"}
	}
	return j.status()
}

func (l *Local) hasCommand(name string) bool {
	for _, kv := range l.env() {
		if p, ok := strings.CutPrefix(kv, "PATH="); ok {
			for _, d := range filepath.SplitList(p) {
				for _, n := range []string{name, name + ".cmd", name + ".exe"} {
					if st, err := os.Stat(filepath.Join(d, n)); err == nil && !st.IsDir() {
						return true
					}
				}
			}
		}
	}
	return false
}

func (j *aiJob) isRunning() bool {
	j.mu.Lock()
	defer j.mu.Unlock()
	return j.running
}

func (j *aiJob) status() *api.MachineAIInstall {
	j.mu.Lock()
	defer j.mu.Unlock()
	st := &api.MachineAIInstall{CLI: j.cli, Command: j.command, Output: tailText(j.out), Error: j.err}
	started := j.started
	st.StartedAt = &started
	switch {
	case j.running:
		st.State = "running"
	case j.err != "":
		st.State = "failed"
	default:
		st.State = "done"
	}
	if !j.running {
		f := j.finished
		st.FinishedAt = &f
	}
	return st
}

// jobWriter keeps the last aiInstallKeep bytes an install printed.
type jobWriter struct{ j *aiJob }

func (w *jobWriter) Write(p []byte) (int, error) {
	w.j.mu.Lock()
	defer w.j.mu.Unlock()
	w.j.out = append(w.j.out, p...)
	if over := len(w.j.out) - aiInstallKeep; over > 0 {
		w.j.out = append([]byte(nil), w.j.out[over:]...)
	}
	return len(p), nil
}

var ansiEscape = regexp.MustCompile(`\x1b\[[0-9;?]*[ -/]*[@-~]|\x1b\][^\x07\x1b]*(\x07|\x1b\\)|\x1b[@-_]`)

// tailText is the end of what was printed, as it reads on a terminal:
// colours dropped, progress redrawn with \r kept at its last state.
func tailText(b []byte) string {
	s := ansiEscape.ReplaceAllString(string(bytes.ToValidUTF8(b, nil)), "")
	lines := strings.Split(strings.ReplaceAll(s, "\r\n", "\n"), "\n")
	for i, ln := range lines {
		if k := strings.LastIndex(strings.TrimRight(ln, "\r"), "\r"); k >= 0 {
			ln = ln[k+1:]
		}
		lines[i] = strings.TrimRight(ln, " \t\r")
	}
	out := strings.TrimSpace(strings.Join(lines, "\n"))
	if len(out) > aiInstallShow {
		out = out[len(out)-aiInstallShow:]
		if k := strings.IndexByte(out, '\n'); k >= 0 {
			out = out[k+1:]
		}
	}
	return out
}

// forgetInventoryOf drops every inventory read of this home.
func forgetInventoryOf(home string) {
	inventoryMu.Lock()
	for k := range inventoryCache {
		if strings.HasPrefix(k, home+"\x00") {
			delete(inventoryCache, k)
		}
	}
	inventoryMu.Unlock()
}

// machineAIInstall asks a computer, through the workspace, to install an
// AI (op AIInstallCLI) or how its install goes (AIInstallStatusCLI).
func (b *Backend) machineAIInstall(w http.ResponseWriter, r *http.Request, c *client.Client, op string) {
	tooOld := func() {
		writeErr(w, &client.Error{Status: http.StatusConflict, Code: "too_old",
			Message: "that computer's myco is too old to install AIs from here", Suggestion: "run myco upgrade on it"})
	}
	res, err := c.SpawnOnMachine(r.Context(), r.PathValue("mid"), api.SpawnRequest{CLI: op, Target: r.PathValue("cli")}, 40*time.Second)
	if err != nil {
		if e, ok := client.AsError(err); ok && strings.Contains(e.Message, "cannot spawn \""+op+"\"") {
			tooOld()
			return
		} else if ok && (strings.Contains(e.Message, machinenode.NoInstallTarget) || hubRefusedField(e, "target")) {
			// A hub older than installs drops the AI's name, or refuses it
			// as a field it does not know.
			writeErr(w, &client.Error{Status: http.StatusConflict, Code: "hub_too_old",
				Message: "the workspace is too old to install AIs on a computer", Suggestion: "upgrade the workspace"})
			return
		}
		writeErr(w, err)
		return
	}
	switch {
	case res.Denied && strings.Contains(res.Error, "cannot spawn \""+op+"\""):
		tooOld()
	case res.Denied:
		writeErr(w, &client.Error{Status: http.StatusForbidden, Code: "permission_denied", Message: res.Error})
	case res.Error == machinenode.NoInstallTarget || (res.Error == "" && res.AIInstall == nil):
		// A hub older than installs drops the AI's name and the answer.
		writeErr(w, &client.Error{Status: http.StatusConflict, Code: "hub_too_old",
			Message: "the workspace is too old to install AIs on a computer", Suggestion: "upgrade the workspace"})
	case res.Error != "":
		writeErr(w, &client.Error{Status: http.StatusBadRequest, Code: "invalid_argument", Message: res.Error})
	default:
		writeJSON(w, http.StatusOK, res.AIInstall)
	}
}

// hubRefusedField reports whether the hub refused a request body because it
// does not know field: hubs decode strictly, so one older than the field
// answers 400 "invalid JSON body: json: unknown field".
func hubRefusedField(e *client.Error, field string) bool {
	return e.Status == http.StatusBadRequest && strings.Contains(e.Message, "unknown field \""+field+"\"")
}
