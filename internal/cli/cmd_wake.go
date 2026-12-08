package cli

import (
	"encoding/json"
	"fmt"
	"io"
	"strconv"
	"strings"
	"text/tabwriter"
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
	return e.p.Print(v, func(w io.Writer) { printWakeText(w, v) })
}
func wakeIntervalText(seconds int) string {
	if seconds >= 3600 && seconds%3600 == 0 {
		return fmt.Sprintf("%d hr", seconds/3600)
	}
	if seconds >= 60 {
		return strings.TrimRight(strings.TrimRight(strconv.FormatFloat(float64(seconds)/60, 'f', 2, 64), "0"), ".") + " min"
	}
	return fmt.Sprintf("%d sec", seconds)
}
func wakeScheduleText(w api.Wake) string {
	if w.Command != "" {
		return "check condition every " + wakeIntervalText(w.EverySec)
	}
	if w.Cron != "" {
		return w.Cron + " · " + w.TZ
	}
	if w.At != nil {
		return w.At.Format(time.RFC3339)
	}
	return ""
}
func printWakeText(out io.Writer, v any) {
	switch x := v.(type) {
	case *api.WakeList:
		tw := tabwriter.NewWriter(out, 0, 4, 2, ' ', 0)
		fmt.Fprintln(tw, "ID\tNAME\tSTATE\tSCHEDULE")
		for _, w := range x.Wakes {
			state := "paused"
			if w.Enabled {
				state = "enabled"
			}
			fmt.Fprintf(tw, "%s\t%s\t%s\t%s\n", w.ID, w.Name, state, wakeScheduleText(w))
		}
		_ = tw.Flush()
	case *api.Wake:
		fmt.Fprintf(out, "%s · %s\nAgent: %s\nSchedule: %s\nEnabled: %t\nNote: %s\n", x.ID, x.Name, x.Agent, wakeScheduleText(*x), x.Enabled, x.Note)
		fmt.Fprintf(out, "Busy: %s\n", x.Busy)
		if x.StartsAt != nil {
			fmt.Fprintf(out, "Starts: %s\n", x.StartsAt.Format(time.RFC3339))
		}
		if x.EndsAt != nil {
			fmt.Fprintf(out, "Ends: %s\n", x.EndsAt.Format(time.RFC3339))
		}
		if x.CreatedBy != "" && x.CreatedBy != x.Agent {
			fmt.Fprintf(out, "Created by: %s\n", x.CreatedBy)
		}
		if x.Project != "" {
			fmt.Fprintf(out, "Project: %s\n", x.Project)
		}
		if x.Command != "" {
			fmt.Fprintf(out, "Command: %s\nMatch: %s\nMode: %s\nCooldown: %s\n", x.Command, x.Match, x.Mode, wakeIntervalText(x.CooldownSec))
		}
		if x.NextRunAt != nil {
			fmt.Fprintf(out, "Next: %s\n", x.NextRunAt.Format(time.RFC3339))
		}
		if x.DisabledReason != "" {
			fmt.Fprintf(out, "Disabled: %s\n", x.DisabledReason)
		}
		if x.WaitingReason != "" {
			fmt.Fprintf(out, "Waiting: %s\n", x.WaitingReason)
		}
		if x.LastCheck != nil {
			fmt.Fprintf(out, "Last check: %s · matched=%t · %s\n", x.LastCheck.At.Format(time.RFC3339), x.LastCheck.Matched, x.LastCheck.Result)
		}
		if x.LastRun != nil {
			encoder := json.NewEncoder(out)
			_ = encoder.Encode(x.LastRun)
		}
	default:
		encoder := json.NewEncoder(out)
		encoder.SetIndent("", "  ")
		_ = encoder.Encode(v)
	}
}
func wakeCommands() *Command {
	root := &Command{Name: "wake", Summary: "Schedule a self-contained note for later", Long: "Wake tasks are sent from the member to itself. With project-owner permission, a coordinator may set up a member's own wakeup. Use hold or watch for a bounded wait within the current task."}
	admin := Flag{Name: "admin-token-file", Kind: String, Help: "Owner/admin token file (people only)"}
	agent := Flag{Name: "agent", Kind: String, Help: "Target/filter agent (coordinators need --project to target a member)"}
	root.Add(&Command{Name: "add", Summary: "Schedule a wakeup (cron, at, in, or own command condition)", Mutating: true, Flags: []Flag{admin, agent,
		{Name: "cmd", Kind: String, Help: "Standing shell condition (full-access local runner only)"},
		{Name: "every", Kind: Duration, Help: "Condition check interval (at least 1m)"},
		{Name: "match", Kind: String, Help: "RE2 match on command output (default: exit 0)"},
		{Name: "cooldown", Kind: Duration, Help: "Minimum time between condition wakeups (default 30m)"},
		{Name: "each-match", Kind: Bool, Help: "Wake on each match instead of the false-to-true edge"},
		{Name: "note", Kind: String, Required: true, Help: "Self-contained earlier note"}, {Name: "name", Kind: String, Help: "Short name"}, {Name: "cron", Kind: String, Help: "Five-field cron, at least 30 minutes apart"}, {Name: "tz", Kind: String, Help: "IANA time zone for cron (default UTC)"}, {Name: "at", Kind: String, Help: "RFC3339 time with zone, 1 minute to 90 days ahead"}, {Name: "in", Kind: Duration, Help: "Delay, 1m to 2160h"}, {Name: "starts", Kind: String, Help: "RFC3339 start of active period"}, {Name: "ends", Kind: String, Help: "RFC3339 end of active period"}, {Name: "busy", Kind: Enum, Values: []string{"queue", "steer", "skip"}, Default: "queue", Help: "While it is busy: queue (delivered now, taken when free), steer (into the task it is working on), or skip (put off)"}, {Name: "project", Kind: String, Help: "Optional project"}}, Run: handler(func(e *env) error {
		n := 0
		for _, f := range []string{"cron", "at", "in", "cmd"} {
			if e.in.IsSet(f) {
				n++
			}
		}
		if n != 1 {
			return errorf("invalid_argument", ExitUsage, "choose exactly one --cron, --at, --in, or --cmd", "one schedule is required")
		}
		in := api.WakeInput{Name: e.in.String("name"), Note: e.in.String("note"), Cron: e.in.String("cron"), TZ: e.in.String("tz"), At: e.in.String("at"), Starts: e.in.String("starts"), Ends: e.in.String("ends"), Busy: e.in.String("busy"), Project: e.in.String("project")}
		if e.in.IsSet("in") {
			d := e.in.Duration("in")
			if d < time.Minute || d > 90*24*time.Hour {
				return errorf("invalid_argument", ExitUsage, "use --in 1m..2160h", "invalid wake delay")
			}
			in.InSec = int((d + time.Second - 1) / time.Second)
		}
		if e.in.IsSet("cmd") {
			in.Command, in.Match, in.EachMatch = e.in.String("cmd"), e.in.String("match"), e.in.Bool("each-match")
			d := e.in.Duration("every")
			if d < time.Minute || d > time.Duration(1<<63-1)/2 {
				return errorf("invalid_argument", ExitUsage, "use --cmd with --every of at least 1m", "invalid condition interval")
			}
			in.EverySec = int(d / time.Second)
			if d%time.Second != 0 {
				in.EverySec++
			}
			if e.in.IsSet("cooldown") {
				d = e.in.Duration("cooldown")
				if d < 0 {
					return errorf("invalid_argument", ExitUsage, "use a nonnegative --cooldown", "invalid cooldown")
				}
				v := int(d / time.Second)
				if d%time.Second != 0 {
					v++
				}
				in.CooldownSec = &v
			}
		} else if e.in.IsSet("every") || e.in.IsSet("match") || e.in.IsSet("cooldown") || e.in.IsSet("each-match") {
			return errorf("invalid_argument", ExitUsage, "these flags require --cmd", "condition options need a command")
		}
		c, err := e.watchClient()
		if err != nil {
			return err
		}
		v, err := c.AddWake(e.in.Ctx, e.in.String("agent"), in, e.in.Bool("dry-run"))
		return wakePrint(e, v, err)
	})})
	root.Add(&Command{Name: "list", Summary: "List your visible wakeups", Flags: []Flag{admin, agent, {Name: "project", Kind: String, Help: "Filter by project"}}, Run: handler(func(e *env) error {
		c, err := e.watchClient()
		if err != nil {
			return err
		}
		v, err := c.WakesInProject(e.in.Ctx, e.in.String("agent"), e.in.String("project"))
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
