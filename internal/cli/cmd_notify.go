package cli

import (
	"fmt"
	"io"
	"strings"
	"time"

	"github.com/myco-ai/myco/internal/api"
	. "github.com/myco-ai/myco/internal/cli/cmdkit"
)

func notifyCommands() *Command {
	root := &Command{Name: "notify", Summary: "Ask to notify your owner"}
	call := &Command{Name: "call", Summary: "Request an owner-authorized call for your task", Mutating: true, Flags: []Flag{
		{Name: "task", Kind: String, Env: "MYCO_MESSAGE_ID", Help: "Your task ID (defaults to the current task)"},
		{Name: "reason", Kind: String, Required: true, Help: "One-line reason, without secrets"},
		{Name: "channel", Kind: Enum, Values: []string{"auto", "app_call", "phone"}, Default: "auto", Help: "Delivery channel (phone is not configured yet)"},
		{Name: "urgency", Kind: Enum, Values: []string{"normal", "urgent"}, Default: "normal", Help: "Requested priority; only your owner's policy can authorize urgent delivery"},
	}, Run: handler(func(e *env) error {
		task := e.in.String("task")
		if task == "" {
			return errorf("invalid_argument", ExitUsage, "use --task ID or run from a myco task", "a task is required")
		}
		c, err := e.watchClient()
		if err != nil {
			return err
		}
		out, err := c.RequestCall(e.in.Ctx, api.CallRequest{TaskID: task, Reason: e.in.String("reason"), Channel: e.in.String("channel"), Urgency: e.in.String("urgency")}, e.in.Bool("dry-run"))
		if err != nil {
			return err
		}
		if e.in.Bool("dry-run") {
			return e.dryRun(out)
		}
		if out.State == "failed" && out.Detail == "quiet_hours" {
			hint := "Quiet hours: call not placed. Ask your owner when calls are allowed."
			if !out.QuietUntil.IsZero() {
				hint = fmt.Sprintf("Quiet hours: call not placed. You may request a new call after %s (%s), subject to current policy and limits.", out.QuietUntil.Format(time.RFC3339), out.QuietZone)
			}
			result := struct {
				*api.Call
				Summary string `json:"summary"`
			}{out, hint}
			return e.p.Print(result, func(w io.Writer) { fmt.Fprintf(w, "%s  failed  quiet_hours\n%s\n", out.ID, hint) })
		}
		return e.p.Print(out, func(w io.Writer) { fmt.Fprintf(w, "%s  %s  %s\n", out.ID, out.State, out.Detail) })
	})}
	root.Add(call)
	call.Add(&Command{Name: "status", Summary: "Read the outcome and timestamps of a call you requested", Flags: []Flag{
		{Name: "id", Kind: String, Required: true, Help: "Call ID returned by notify call"},
	}, Run: handler(func(e *env) error {
		c, err := e.watchClient()
		if err != nil {
			return err
		}
		out, err := c.CallStatus(e.in.Ctx, e.in.String("id"))
		if err != nil {
			return err
		}
		return e.p.Print(out, func(w io.Writer) {
			fmt.Fprintf(w, "%s  %s  %s\n%s\nOutcome at: %s\nCreated at: %s\n", out.ID, out.Outcome, out.Detail, out.Summary, out.OutcomeAt.Format(time.RFC3339Nano), out.CreatedAt.Format(time.RFC3339Nano))
			if !out.RangAt.IsZero() {
				fmt.Fprintf(w, "Rang at: %s\n", out.RangAt.Format(time.RFC3339Nano))
			}
			if !out.ConnectedAt.IsZero() {
				fmt.Fprintf(w, "Connected at: %s\n", out.ConnectedAt.Format(time.RFC3339Nano))
			}
		})
	})})
	policy := &Command{Name: "policy", Summary: "Read or change your owner's call quiet hours"}
	policy.Add(&Command{Name: "get", Summary: "Show call quiet hours and whether your owner lets you edit them", Run: handler(func(e *env) error {
		c, err := e.watchClient()
		if err != nil {
			return err
		}
		out, err := c.CallQuietPolicy(e.in.Ctx)
		if err != nil {
			return err
		}
		return printCallQuietPolicy(e, out)
	})})
	policy.Add(&Command{Name: "set", Summary: "Change only call quiet hours with your owner's explicit permission", Mutating: true, Flags: []Flag{
		{Name: "quiet-hours", Kind: String, Required: true, Help: "HH:MM-HH:MM in the owner's zone, or off"},
	}, Run: handler(func(e *env) error {
		bounds := e.in.String("quiet-hours")
		from, to := 0, 0
		if bounds != "off" {
			parts := strings.Split(bounds, "-")
			if len(parts) != 2 {
				return errorf("invalid_argument", ExitUsage, "use HH:MM-HH:MM or off", "invalid quiet hours")
			}
			a, err := time.Parse("15:04", parts[0])
			b, err2 := time.Parse("15:04", parts[1])
			if err != nil || err2 != nil || len(parts[0]) != 5 || len(parts[1]) != 5 {
				return errorf("invalid_argument", ExitUsage, "use HH:MM-HH:MM or off", "invalid quiet hours")
			}
			from, to = a.Hour()*60+a.Minute(), b.Hour()*60+b.Minute()
		}
		c, err := e.watchClient()
		if err != nil {
			return err
		}
		old, err := c.CallQuietPolicy(e.in.Ctx)
		if err != nil {
			return err
		}

		out, err := c.SetCallQuietHours(e.in.Ctx, api.SetCallQuietHours{Version: old.Version, QuietFrom: from, QuietTo: to}, e.in.Bool("dry-run"))
		if err != nil {
			return err
		}
		if e.in.Bool("dry-run") {
			return e.dryRun(out)
		}
		return printCallQuietPolicy(e, out)
	})})
	root.Add(policy)
	return root
}

func printCallQuietPolicy(e *env, p *api.CallQuietPolicy) error {
	return e.p.Print(p, func(w io.Writer) {
		bounds := "off"
		if p.QuietFrom != p.QuietTo {
			bounds = fmt.Sprintf("%02d:%02d-%02d:%02d", p.QuietFrom/60, p.QuietFrom%60, p.QuietTo/60, p.QuietTo%60)
		}
		fmt.Fprintf(w, "Call quiet hours: %s (%s); permission to edit: %t\n", bounds, p.Zone, p.CanEdit)
	})
}
