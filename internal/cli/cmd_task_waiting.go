package cli

import (
	"fmt"
	. "github.com/myco-ai/myco/internal/cli/cmdkit"
	"io"
)

func taskWaitingCommand() *Command {
	return &Command{Name: "waiting", Summary: "Project tasks waiting for an answer, approval or secret", Examples: []string{"myco task waiting --project acme", "myco task waiting --project acme --for @console:glenn --format json"},
		Flags: []Flag{{Name: "project", Kind: String, Required: true, Help: "Project name"}, {Name: "for", Kind: String, Help: "Waiting recipient: agent name or @console:member (defaults to caller)"}, {Name: "limit", Kind: Int, Default: "100", Help: "Maximum waiting items (1–500), oldest first"}},
		Run: handler(func(e *env) error {
			if err := e.in.Require("project"); err != nil {
				return err
			}
			n := e.in.Int("limit")
			if n < 1 || n > 500 {
				return errorf("invalid_argument", ExitUsage, "use --limit 1..500", "invalid waiting limit")
			}
			c, err := e.projectClient()
			if err != nil {
				return err
			}
			out, err := c.TaskWaiting(e.in.Ctx, e.in.String("project"), e.in.String("for"), n)
			if err != nil {
				return taskCommandError(err)
			}
			return e.p.Print(out, func(w io.Writer) {
				for _, v := range out.Items {
					fmt.Fprintf(w, "%s  %-9s %s → %s  since=%s  %s\n", v.TaskID, v.Kind, v.To, v.WaitingFor, v.Since.Format("2006-01-02T15:04:05Z07:00"), v.Summary)
				}
				if len(out.Items) == 0 {
					fmt.Fprintln(w, "No tasks waiting for this recipient.")
				}
				if out.Truncated {
					fmt.Fprintln(w, "More items exist; increase --limit (up to 500).")
				}
			})
		})}
}
