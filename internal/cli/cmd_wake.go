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
	case *api.WakeRuns:
		if len(x.Runs) == 0 {
			fmt.Fprintln(out, "No runs yet.")
			return
		}
		tw := tabwriter.NewWriter(out, 0, 4, 2, ' ', 0)
		fmt.Fprintln(tw, "AT\tTRIGGER\tOUTCOME\tTASK / REASON")
		for _, r := range x.Runs {
			what := r.MessageID
			if r.Error != "" {
				what = r.Error
			}
			fmt.Fprintf(tw, "%s\t%s\t%s\t%s\n", r.At.Local().Format("2006-01-02 15:04"), r.Trigger, r.Outcome, what)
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
	root := &Command{Name: "wake", Summary: "Schedule a self-contained note for later", Long: "A wake is an agent's own later reminder or check-in: sent from the agent to itself, and it can pause it. Standing work handed to an agent or workflow on a schedule or a webhook is an automation (myco automation --help); a bounded wait inside the current task is myco message hold --until or myco watch.\n\nWith project-owner permission, a coordinator may set up a member's own wakeup."}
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
	root.Add(&Command{Name: "get", Summary: "Read your own wakeup instructions", Flags: []Flag{{Name: "id", Kind: String, Required: true, Help: "Wakeup ID"}}, Run: handler(func(e *env) error {
		c, err := e.watchClient()
		if err != nil {
			return err
		}
		v, err := c.WakeNote(e.in.Ctx, e.in.String("id"))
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
	root.Add(&Command{Name: "runs", Summary: "Show what a wakeup did: each time it sent its note, or skipped or failed to", Args: "ID", Flags: []Flag{admin, {Name: "limit", Kind: Int, Default: "20", Help: "At most this many, newest first (up to 200)"}}, Run: handler(func(e *env) error {
		if len(e.in.Args) != 1 {
			return errorf("invalid_argument", ExitUsage, "use myco wake runs <id>", "one wakeup ID is required")
		}
		c, err := e.watchClient()
		if err != nil {
			return err
		}
		v, err := c.WakeRuns(e.in.Ctx, e.in.Args[0], e.in.Int("limit"))
		return wakePrint(e, v, err)
	})})
	root.Add(&Command{Name: "edit", Summary: "Change a wakeup in place (people only); what you leave out stays as it is",
		Long: "Changes a wakeup's name, note, busy rule or schedule, keeping its id and runs. Only a person who manages its agent can edit (pass --admin-token-file); an agent removes its wakeup and adds a new one. A paused wakeup stays paused. A conditional wakeup keeps its condition and dates: add a new one to change those.",
		Args: "ID", Mutating: true, Flags: []Flag{admin,
			{Name: "name", Kind: String, Help: "New short name"}, {Name: "note", Kind: String, Help: "New self-contained note"},
			{Name: "cron", Kind: String, Help: "New five-field cron, at least 30 minutes apart"}, {Name: "tz", Kind: String, Help: "IANA time zone for cron"},
			{Name: "at", Kind: String, Help: "New RFC3339 time with zone, 1 minute to 90 days ahead"}, {Name: "in", Kind: Duration, Help: "New delay from now, 1m to 2160h"},
			{Name: "starts", Kind: String, Help: "RFC3339 start of active period"}, {Name: "ends", Kind: String, Help: "RFC3339 end of active period"},
			{Name: "busy", Kind: Enum, Values: []string{"skip", "queue"}, Help: "Skip while busy, or queue"}}, Run: handler(func(e *env) error {
			if len(e.in.Args) != 1 {
				return errorf("invalid_argument", ExitUsage, "use myco wake edit <id> --note ... (or --name, --cron, --at, --in, --busy)", "one wakeup ID is required")
			}
			n := 0
			for _, f := range []string{"cron", "at", "in"} {
				if e.in.IsSet(f) {
					n++
				}
			}
			if n > 1 {
				return errorf("invalid_argument", ExitUsage, "choose at most one of --cron, --at, --in", "one schedule at a time")
			}
			c, err := e.watchClient()
			if err != nil {
				return err
			}
			w, err := c.Wake(e.in.Ctx, e.in.Args[0])
			if err != nil {
				return wakePrint(e, nil, err)
			}
			in := wakeInputOf(w)
			if e.in.IsSet("name") {
				in.Name = e.in.String("name")
			}
			if e.in.IsSet("note") {
				in.Note = e.in.String("note")
			}
			if e.in.IsSet("busy") {
				in.Busy = e.in.String("busy")
			}
			if e.in.IsSet("starts") {
				in.Starts = e.in.String("starts")
			}
			if e.in.IsSet("ends") {
				in.Ends = e.in.String("ends")
			}
			if n == 1 || e.in.IsSet("tz") {
				if w.Command != "" {
					return errorf("invalid_argument", ExitUsage, "remove this wakeup and add a new one", "a conditional wakeup keeps its condition")
				}
				switch {
				case e.in.IsSet("cron"):
					in.Cron, in.At = e.in.String("cron"), ""
				case e.in.IsSet("at"):
					in.Cron, in.TZ, in.At, in.Starts = "", "", e.in.String("at"), ""
				case e.in.IsSet("in"):
					d := e.in.Duration("in")
					if d < time.Minute || d > 90*24*time.Hour {
						return errorf("invalid_argument", ExitUsage, "use --in 1m..2160h", "invalid wake delay")
					}
					in.Cron, in.TZ, in.At, in.Starts = "", "", "", ""
					in.InSec = int((d + time.Second - 1) / time.Second)
				}
				if e.in.IsSet("tz") {
					if in.Cron == "" {
						return errorf("invalid_argument", ExitUsage, "--tz goes with a cron schedule", "no cron to set a time zone for")
					}
					in.TZ = e.in.String("tz")
				}
			}
			v, err := c.EditWake(e.in.Ctx, e.in.Args[0], in, e.in.Bool("dry-run"))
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

// wakeInputOf is a wake as it stands, as the input that would set it up
// again (what myco wake edit starts from).
func wakeInputOf(w *api.Wake) api.WakeInput {
	in := api.WakeInput{Name: w.Name, Note: w.Note, Busy: w.Busy, Cron: w.Cron, TZ: w.TZ}
	if w.At != nil {
		in.At = w.At.Format(time.RFC3339)
	}
	if w.StartsAt != nil {
		in.Starts = w.StartsAt.Format(time.RFC3339)
	}
	if w.EndsAt != nil {
		in.Ends = w.EndsAt.Format(time.RFC3339)
	}
	if w.Command != "" {
		cooldown := w.CooldownSec
		in.Command, in.Match, in.EverySec, in.CooldownSec, in.EachMatch = w.Command, w.Match, w.EverySec, &cooldown, w.Mode == "each"
	}
	return in
}
