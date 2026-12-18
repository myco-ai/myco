package cli

import (
	"encoding/json"
	"fmt"
	"io"
	"slices"
	"strings"
	"time"

	"github.com/myco-ai/myco/internal/api"
	. "github.com/myco-ai/myco/internal/cli/cmdkit"
	"github.com/myco-ai/myco/internal/client"
)

// machineInfoCommand asks another computer's machine node what it has:
// the agent CLIs installed and signed in, their models, the highest access
// and the folders sessions may start in. It is what agent spawn checks
// --model and --effort against.
func machineInfoCommand() *Command {
	return &Command{Name: "info", Summary: "Show what another computer can run: its agent CLIs, models, highest access and folders",
		Long: `Asks a computer's machine node (the one agent spawn uses) what it has: each agent CLI installed there,
whether it is signed in, its version and models (with the efforts each takes), the highest access a new
session may get, the folders sessions may start in, and how many agent CLIs it runs at once. Use it
before myco agent spawn to choose --cli, --model, --effort, --access and --dir.

Lists installed CLIs only; --all adds the missing ones. A model list that is empty means the CLI did not
say: any name may work. Computers older than this ask say so; upgrade myco on them.`,
		Examples: []string{"myco machine info --on mac", "myco machine info --on wsl --all"},
		Flags: []Flag{
			{Name: "on", Kind: String, Required: true, Help: "Machine name (as in its machine=<name> label) or the machine node's agent name"},
			{Name: "all", Kind: Bool, Help: "Also list the agent CLIs not installed there"},
			{Name: "timeout", Kind: Duration, Default: "1m", Help: "How long to wait for the machine to answer"},
		},
		Run: handler(func(e *env) error {
			if err := e.in.Require("on"); err != nil {
				return err
			}
			c, err := e.agentClient()
			if err != nil {
				return err
			}
			on := strings.TrimSpace(e.in.String("on"))
			node, err := findMachineNode(e, on)
			if err != nil {
				return err
			}
			info, err := askMachineInfo(e, c, node, e.in.Duration("timeout"))
			if err != nil {
				return err
			}
			ais := info.AIs
			if !e.in.Bool("all") {
				ais = installedAIs(ais)
			}
			out := map[string]any{"machine": on, "machine_node": node.Name, "online": node.Online,
				"dirs": info.Dirs, "new_dir": info.NewDir, "max_access": info.MaxAccess, "ais": ais, "sessions": len(info.Sessions)}
			if info.Concurrency != nil {
				out["concurrency"] = info.Concurrency
			}
			if info.System != nil {
				out["system"] = info.System
			}
			return e.p.Print(out, func(w io.Writer) { printMachineInfo(w, on, node, info, ais) })
		}),
	}
}

// askMachineInfo sends node an info request and waits for its answer.
func askMachineInfo(e *env, c *client.Client, node *api.Agent, wait time.Duration) (*api.MachineInfo, error) {
	body, err := json.Marshal(api.SpawnRequest{CLI: api.InfoCLI})
	if err != nil {
		return nil, err
	}
	sent, err := c.Send(e.in.Ctx, api.SendRequest{To: node.Name, Type: "task", Body: string(body)}, false)
	if err != nil {
		return nil, err
	}
	reply, err := c.WaitReply(e.in.Ctx, sent.Message.ID, wait)
	if err != nil {
		return nil, err
	}
	if reply == nil {
		hint := ""
		if !node.Online {
			hint = " (the machine is offline: is its runner running?)"
		}
		return nil, &Error{Code: "timeout", Message: fmt.Sprintf("no answer from %s within %s%s", node.Name, wait, hint),
			Suggestion: "try again with a longer --timeout, or check that myco runs on that computer", Retryable: true, Exit: ExitTimeout}
	}
	var res api.SpawnResult
	if reply.Type != "reply" || json.Unmarshal([]byte(reply.Body), &res) != nil {
		return nil, &Error{Code: "unsupported", Message: fmt.Sprintf("%s did not answer the info request: %s", node.Name, truncate(reply.Body, 300)),
			Suggestion: "upgrade myco on that computer (myco upgrade there) and restart its runner", Exit: ExitError}
	}
	if res.Info == nil && res.Error == "" && strings.HasPrefix(strings.TrimSpace(res.Reply), "{") {
		var info api.MachineInfo
		if json.Unmarshal([]byte(res.Reply), &info) == nil {
			res.Info = &info
		}
	}
	switch {
	case res.Info != nil:
		return res.Info, nil
	case strings.Contains(res.Error, "cannot spawn"):
		return nil, &Error{Code: "unsupported", Message: fmt.Sprintf("%s is too old to say what it has", node.Name),
			Suggestion: "upgrade myco on that computer (myco upgrade there)", Exit: ExitError}
	case res.Denied:
		return nil, &Error{Code: "permission_denied", Message: res.Error, Exit: ExitPermission,
			Suggestion: "the machine's own rules decide who may ask it (allow_from of " + node.Name + ")"}
	case res.Error != "":
		return nil, &Error{Code: "machine_error", Message: res.Error, Exit: ExitError, Suggestion: "see that computer's runner logs (myco runner service logs)"}
	}
	return nil, &Error{Code: "unsupported", Message: fmt.Sprintf("%s did not say what it has", node.Name),
		Suggestion: "upgrade myco on that computer (myco upgrade there)", Exit: ExitError}
}

// installedAIs keeps the agent CLIs installed on the computer.
func installedAIs(ais []api.MachineAI) []api.MachineAI {
	out := []api.MachineAI{}
	for _, a := range ais {
		if a.State != "missing" {
			out = append(out, a)
		}
	}
	return out
}

// aiStateText says what a state means for starting a session.
func aiStateText(state string) string {
	switch state {
	case "ready":
		return "ready"
	case "signed_out":
		return "signed out (sign in there first)"
	case "missing":
		return "not installed"
	case "unknown":
		return "installed (sign-in unknown)"
	}
	return state
}

func printMachineInfo(w io.Writer, on string, node *api.Agent, info *api.MachineInfo, ais []api.MachineAI) {
	online := "offline"
	if node.Online {
		online = "online"
	}
	fmt.Fprintf(w, "%s (%s, %s)\n", on, node.Name, online)
	if s := info.System; s != nil {
		sys := strings.TrimSpace(s.Name + " " + s.Version)
		if s.WSL {
			sys += " (WSL)"
		}
		if sys != "" {
			fmt.Fprintf(w, "  system:      %s\n", sys)
		}
	}
	fmt.Fprintf(w, "  max access:  %s\n", orDash(info.MaxAccess))
	fmt.Fprintf(w, "  folders:     %s", strings.Join(info.Dirs, ", "))
	if info.NewDir != "" {
		fmt.Fprintf(w, " (new conversations: %s)", info.NewDir)
	}
	fmt.Fprintln(w)
	if c := info.Concurrency; c != nil {
		fmt.Fprintf(w, "  at once:     %d agent CLIs (%d running, %d waiting)\n", c.Limit, c.InUse, c.Waiting)
	}
	if len(ais) == 0 {
		fmt.Fprintln(w, "  no agent CLI installed (myco machine info --all lists what can be)")
		return
	}
	fmt.Fprintln(w, "  agent CLIs:")
	for _, a := range ais {
		line := fmt.Sprintf("    %-10s %s", a.CLI, aiStateText(a.State))
		if a.Version != "" {
			line += ", " + a.Version
		}
		fmt.Fprintln(w, line)
		if len(a.Models) == 0 {
			if a.State != "missing" {
				fmt.Fprintln(w, "      models: not listed (any name it takes)")
			}
			continue
		}
		ids := make([]string, len(a.Models))
		for i, m := range a.Models {
			ids[i] = m.ID
		}
		fmt.Fprintf(w, "      models: %s\n", strings.Join(ids, ", "))
		if ef := commonEfforts(a.Models); len(ef) > 0 {
			fmt.Fprintf(w, "      efforts: %s\n", strings.Join(ef, ", "))
		}
	}
}

// commonEfforts are the efforts every listed model takes (each model's own
// are in the JSON).
func commonEfforts(ms []api.RuntimeModel) []string {
	var out []string
	for i, m := range ms {
		if i == 0 {
			out = slices.Clone(m.Efforts)
			continue
		}
		out = slices.DeleteFunc(out, func(e string) bool { return !slices.Contains(m.Efforts, e) })
	}
	return out
}
