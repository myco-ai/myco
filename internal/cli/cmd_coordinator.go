package cli

import (
	"fmt"
	"io"
	"time"

	"github.com/myco-ai/myco/internal/api"
	. "github.com/myco-ai/myco/internal/cli/cmdkit"
)

// coordinatorCommands: a project coordinator's state card and the
// heartbeat that wakes it while work is open (docs/coordinator-card.md).
func coordinatorCommands() *Command {
	root := &Command{Name: "coordinator", Summary: "A project coordinator's state card and heartbeat"}
	root.Add(&Command{Name: "card", Summary: "Your state card: goal, open tasks you sent, decisions waiting, free members, done in 24h",
		Long: `The Hub builds it from its task board, the one source of truth; runners and
myco inbox wait put it in front of every wake of a coordinator. Without --project, one
card per project you coordinate. Metadata only: no task bodies.`,
		Examples: []string{"myco coordinator card --project myco", "myco coordinator card --format json"},
		Flags:    []Flag{{Name: "project", Kind: String, Env: "MYCO_PROJECT", Help: "Project you coordinate (default: all of them)"}},
		Run: handler(func(e *env) error {
			c, err := e.agentClient()
			if err != nil {
				return err
			}
			out, err := c.CoordinatorCards(e.in.Ctx, e.in.String("project"))
			if err != nil {
				return taskCommandError(err)
			}
			return e.p.Print(out, func(w io.Writer) {
				for _, card := range out.Cards {
					fmt.Fprint(w, card.Text)
				}
				if len(out.Cards) == 0 {
					if p := e.in.String("project"); p != "" {
						fmt.Fprintf(w, "You do not coordinate project %s: no state card.\n", p)
					} else {
						fmt.Fprintln(w, "You coordinate no project: no state card.")
					}
				}
			})
		}),
	})
	hb := &Command{Name: "heartbeat", Summary: "How often the Hub wakes a project's coordinators while tasks or questions are open"}
	project := Flag{Name: "project", Kind: String, Required: true, Help: "Project name"}
	print := func(w io.Writer, out *api.CoordinatorHeartbeat) {
		if out.EverySec == 0 {
			fmt.Fprintf(w, "%s heartbeat=off\n", out.Project)
			return
		}
		def := ""
		if out.Default {
			def = " (default)"
		}
		fmt.Fprintf(w, "%s heartbeat=%s%s\n", out.Project, time.Duration(out.EverySec)*time.Second, def)
	}
	hb.Add(&Command{Name: "show", Summary: "Show a project's coordinator heartbeat interval", Flags: []Flag{project},
		Examples: []string{"myco coordinator heartbeat show --project myco"},
		Run: handler(func(e *env) error {
			if err := e.in.Require("project"); err != nil {
				return err
			}
			c, err := e.projectClient()
			if err != nil {
				return err
			}
			out, err := c.CoordinatorHeartbeat(e.in.Ctx, e.in.String("project"), nil, false)
			if err != nil {
				return taskCommandError(err)
			}
			return e.p.Print(out, func(w io.Writer) { print(w, out) })
		}),
	})
	hb.Add(&Command{Name: "set", Summary: "Set a project's coordinator heartbeat interval (10m–24h) or turn it off", Mutating: true,
		Long:     "Project owner or coordinators only. The default is 45m. A coordinator with nothing open is never woken.",
		Examples: []string{"myco coordinator heartbeat set --project myco --every 1h", "myco coordinator heartbeat set --project myco --off --dry-run"},
		Flags: []Flag{project, {Name: "every", Kind: Duration, Help: "Interval, 10m to 24h"},
			{Name: "off", Kind: Bool, Help: "Turn heartbeats off for this project"}},
		Run: handler(func(e *env) error {
			if err := e.in.Require("project"); err != nil {
				return err
			}
			off, every := e.in.Bool("off"), e.in.Duration("every")
			if off == e.in.IsSet("every") {
				return errorf("invalid_argument", ExitUsage, "use --every 45m, or --off", "give exactly one of --every and --off")
			}
			if !off && (every < 10*time.Minute || every > 24*time.Hour || every%time.Second != 0) {
				return errorf("invalid_argument", ExitUsage, "use a duration from 10m to 24h", "invalid heartbeat interval")
			}
			c, err := e.projectClient()
			if err != nil {
				return err
			}
			dry := e.in.Bool("dry-run")
			out, err := c.CoordinatorHeartbeat(e.in.Ctx, e.in.String("project"), &api.CoordinatorHeartbeatRequest{EverySec: int(every / time.Second)}, dry)
			if err != nil {
				return taskCommandError(err)
			}
			if dry {
				return e.dryRun(out)
			}
			return e.p.Print(out, func(w io.Writer) { print(w, out) })
		}),
	})
	root.Add(hb)
	return root
}
