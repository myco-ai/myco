package cli

import (
	"encoding/json"
	"io"
	"time"

	"github.com/myco-ai/myco/internal/api"
	. "github.com/myco-ai/myco/internal/cli/cmdkit"
	"github.com/myco-ai/myco/internal/client"
)

func wakePrint(e *env, v any, err error) error {
	if err != nil {
		if ce, ok := client.AsError(err); ok && ce.Code == "unsupported" {
			return errorf("unsupported", ExitUsage, ce.Suggestion, "%s", ce.Message)
		}
		return err
	}
	if e.in.Bool("dry-run") {
		return e.dryRun(v)
	}
	return e.p.Print(v, func(w io.Writer) { encoder := json.NewEncoder(w); encoder.SetIndent("", "  "); _ = encoder.Encode(v) })
}
func wakeCommands() *Command {
	root := &Command{Name: "wake", Summary: "Schedule your own self-contained note for later", Long: "Wake tasks are sent from you to yourself, never on behalf of your owner. Use hold or watch for a bounded wait within the current task."}
	admin := Flag{Name: "admin-token-file", Kind: String, Help: "Owner/admin token file (people only)"}
	agent := Flag{Name: "agent", Kind: String, Help: "Target/filter agent (people only; agents create for themselves)"}
	root.Add(&Command{Name: "add", Summary: "Schedule a self wakeup (cron, at, or in)", Mutating: true, Flags: []Flag{admin, agent, {Name: "note", Kind: String, Required: true, Help: "Self-contained earlier note"}, {Name: "name", Kind: String, Help: "Short name"}, {Name: "cron", Kind: String, Help: "Five-field cron, at least 30 minutes apart"}, {Name: "tz", Kind: String, Help: "IANA time zone for cron (default UTC)"}, {Name: "at", Kind: String, Help: "RFC3339 time with zone, 1 minute to 90 days ahead"}, {Name: "in", Kind: Duration, Help: "Delay, 1m to 2160h"}, {Name: "starts", Kind: String, Help: "RFC3339 start of cron's active period"}, {Name: "ends", Kind: String, Help: "RFC3339 end of active period"}, {Name: "busy", Kind: Enum, Values: []string{"skip", "queue"}, Default: "skip", Help: "Skip while busy, or queue"}, {Name: "project", Kind: String, Help: "Optional project"}}, Run: handler(func(e *env) error {
		n := 0
		for _, f := range []string{"cron", "at", "in"} {
			if e.in.IsSet(f) {
				n++
			}
		}
		if n != 1 {
			return errorf("invalid_argument", ExitUsage, "choose exactly one --cron, --at, or --in", "one schedule is required")
		}
		in := api.WakeInput{Name: e.in.String("name"), Note: e.in.String("note"), Cron: e.in.String("cron"), TZ: e.in.String("tz"), At: e.in.String("at"), Starts: e.in.String("starts"), Ends: e.in.String("ends"), Busy: e.in.String("busy"), Project: e.in.String("project")}
		if e.in.IsSet("in") {
			d := e.in.Duration("in")
			if d < time.Minute || d > 90*24*time.Hour {
				return errorf("invalid_argument", ExitUsage, "use --in 1m..2160h", "invalid wake delay")
			}
			in.InSec = int((d + time.Second - 1) / time.Second)
		}
		c, err := e.watchClient()
		if err != nil {
			return err
		}
		v, err := c.AddWake(e.in.Ctx, e.in.String("agent"), in, e.in.Bool("dry-run"))
		return wakePrint(e, v, err)
	})})
	root.Add(&Command{Name: "list", Summary: "List your visible wakeups", Flags: []Flag{admin, agent}, Run: handler(func(e *env) error {
		c, err := e.watchClient()
		if err != nil {
			return err
		}
		v, err := c.Wakes(e.in.Ctx, e.in.String("agent"))
		return wakePrint(e, v, err)
	})})
	for _, a := range []string{"show", "pause", "resume", "remove", "run"} {
		action := a
		root.Add(&Command{Name: action, Summary: action + " a wakeup", Args: "ID", Mutating: action != "show", Flags: []Flag{admin}, Run: handler(func(e *env) error {
			if len(e.in.Args) != 1 {
				return errorf("invalid_argument", ExitUsage, "use myco wake "+action+" <id>", "one wakeup ID is required")
			}
			c, err := e.watchClient()
			if err != nil {
				return err
			}
			if action == "show" {
				v, err := c.Wake(e.in.Ctx, e.in.Args[0])
				return wakePrint(e, v, err)
			}
			v, err := c.ChangeWake(e.in.Ctx, e.in.Args[0], action, e.in.Bool("dry-run"))
			return wakePrint(e, v, err)
		})})
	}
	return root
}
