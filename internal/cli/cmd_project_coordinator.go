package cli

import (
	"fmt"
	"io"
	"time"

	"github.com/myco-ai/myco/internal/api"
	. "github.com/myco-ai/myco/internal/cli/cmdkit"
	"github.com/myco-ai/myco/internal/client"
)

// projectCoordinatorCommands: a project's coordinators do not change its
// code themselves (runners and session hooks refuse it); its owner can
// lift that for a while.
func projectCoordinatorCommands() *Command {
	nameFlag := Flag{Name: "name", Kind: String, Required: true, Help: "The project's short name, e.g. myco"}
	agentFlag := Flag{Name: "agent", Kind: String, Required: true, Help: "The coordinator (name or alias)"}
	adminFile := Flag{Name: "admin-token-file", Kind: String, Help: "File containing the admin token"}
	unsupported := func(err error) error {
		if client.CoordinatorLimitsUnsupported(err) {
			return errorf("unsupported", ExitNotFound, "upgrade the workspace hub (Settings › Workspace in the App, or sudo myco upgrade on the server)", "this hub has no coordinator limits (v0.25.26 on)")
		}
		return err
	}
	unlock := &Command{
		Name: "unlock", Summary: "Let a coordinator change the code itself for a while (the project's owner)", Mutating: true,
		Long: `Coordinators hand code changes to members: in their sessions, edits inside code repositories and
git commit/push there are refused. In an emergency the project's owner lifts that for one
coordinator, for --for (1m to 24h); the limits come back by themselves. A new unlock replaces
the one in force. Every unlock counts in myco stats coordinator.`,
		Examples: []string{"myco project coordinator unlock --name myco --agent coord --for 30m --reason \"hotfix while members are offline\""},
		Flags: []Flag{nameFlag, agentFlag, {Name: "for", Kind: Duration, Default: "30m", Help: "How long (1m to 24h)"},
			{Name: "reason", Kind: String, Help: "Why (kept with the unlock)"}, adminFile},
		Run: handler(func(e *env) error {
			if err := e.in.Require("name", "agent"); err != nil {
				return err
			}
			d := e.in.Duration("for")
			if d < time.Minute || d > 24*time.Hour {
				return errorf("invalid_argument", ExitUsage, "use --for 30m", "--for must be between 1m and 24h")
			}
			req := api.CoordinatorUnlockRequest{Agent: e.in.String("agent"), Seconds: int(d / time.Second), Reason: e.in.String("reason")}
			if e.in.Bool("dry-run") {
				return e.dryRun(map[string]any{"action": "coordinator_unlock", "project": e.in.String("name"), "agent": req.Agent, "seconds": req.Seconds})
			}
			// The owner's credentials before an agent profile on this computer.
			c, err := e.adminClient()
			if err != nil {
				return err
			}
			u, err := c.UnlockCoordinator(e.in.Ctx, e.in.String("name"), req)
			if err != nil {
				return unsupported(err)
			}
			return e.p.Print(u, func(w io.Writer) {
				fmt.Fprintf(w, "%s may change the code of %s itself until %s (lock again: myco project coordinator lock --name %s --agent %s)\n",
					u.Agent, u.Project, u.Until.Local().Format("15:04 Jan 2"), u.Project, u.Agent)
			})
		}),
	}
	lock := &Command{
		Name: "lock", Summary: "Put a coordinator's limits back before its unlock lapses (the owner, or the coordinator)", Mutating: true,
		Examples: []string{"myco project coordinator lock --name myco --agent coord"},
		Flags:    []Flag{nameFlag, agentFlag, adminFile},
		Run: handler(func(e *env) error {
			if err := e.in.Require("name", "agent"); err != nil {
				return err
			}
			if e.in.Bool("dry-run") {
				return e.dryRun(map[string]any{"action": "coordinator_lock", "project": e.in.String("name"), "agent": e.in.String("agent")})
			}
			c, err := e.adminClient()
			if err != nil {
				return err
			}
			out, err := c.LockCoordinator(e.in.Ctx, e.in.String("name"), e.in.String("agent"))
			if err != nil {
				return unsupported(err)
			}
			return e.p.Print(out, func(w io.Writer) {
				if out.Ended {
					fmt.Fprintf(w, "%s's limits in %s are back\n", out.Agent, out.Project)
				} else {
					fmt.Fprintf(w, "%s had no unlock in force in %s\n", out.Agent, out.Project)
				}
			})
		}),
	}
	unlocks := &Command{
		Name: "unlocks", Summary: "A project's coordinator unlocks, newest first (read-only)",
		Examples: []string{"myco project coordinator unlocks --name myco", "myco project coordinator unlocks --name myco --agent coord --since 7d"},
		Flags: []Flag{nameFlag, {Name: "agent", Kind: String, Help: "Only this coordinator"},
			{Name: "since", Kind: String, Help: "Only those in force in this window (e.g. 7d, 24h)"}, adminFile},
		Run: handler(func(e *env) error {
			if err := e.in.Require("name"); err != nil {
				return err
			}
			c, err := e.projectClient()
			if err != nil {
				return err
			}
			out, err := c.CoordinatorUnlocks(e.in.Ctx, e.in.String("name"), e.in.String("agent"), e.in.String("since"))
			if err != nil {
				return unsupported(err)
			}
			return e.p.Print(out, func(w io.Writer) {
				if len(out.Unlocks) == 0 {
					fmt.Fprintln(w, "No unlocks: the coordinators' limits hold.")
					return
				}
				for _, u := range out.Unlocks {
					state := "ended"
					if u.Active {
						state = "in force"
					}
					fmt.Fprintf(w, "%s  %-20s %s → %s  by %s  %s", u.ID, u.Agent, u.CreatedAt.Local().Format("Jan 2 15:04"), u.Until.Local().Format("Jan 2 15:04"), u.By, state)
					if u.Reason != "" {
						fmt.Fprintf(w, "  (%s)", u.Reason)
					}
					fmt.Fprintln(w)
				}
			})
		}),
	}
	return (&Command{Name: "coordinator", Summary: "Coordinators' tool limits: unlock for a while, lock, list unlocks"}).Add(unlock, lock, unlocks)
}
