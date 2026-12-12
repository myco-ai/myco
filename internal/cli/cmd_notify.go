package cli

import (
	"fmt"
	"io"

	"github.com/myco-ai/myco/internal/api"
	. "github.com/myco-ai/myco/internal/cli/cmdkit"
)

func notifyCommands() *Command {
	root := &Command{Name: "notify", Summary: "Ask to notify your owner"}
	root.Add(&Command{Name: "call", Summary: "Request an owner-authorized call for your task", Mutating: true, Flags: []Flag{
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
		return e.p.Print(out, func(w io.Writer) { fmt.Fprintf(w, "%s  %s  %s\n", out.ID, out.State, out.Detail) })
	})})
	return root
}
