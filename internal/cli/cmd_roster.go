package cli

import (
	"fmt"
	"io"
	"slices"
	"strings"
	"time"

	"github.com/myco-ai/myco/internal/api"
	. "github.com/myco-ai/myco/internal/cli/cmdkit"
)

const rosterLong = `One block per member: what it does (its note in the project, description and skills), where and
with what it runs (machine, CLI, model, effort), the access it runs with and the most its machine allows,
its quota, and its load (tasks at work, queued, on hold, open without life). Members on one subscription
account (several Codex sessions on one ChatGPT account) share a quota pool: the pool is listed once at the
end, and its remaining quota counts for all of them.

Quota you may not see (another member's paid account) shows as hidden; quota nobody has read for an hour
shows as unknown for that long, never as full; used-up quota says when it comes back. A CLI that goes
through a third party is marked (⚠ claude → api.deepseek.com) with the models there: its "opus" is not
Anthropic's. Hand work out in this order: quota, then access and machine,
then model, then what each member does, then who is free.`

func rosterCommand(project bool) *Command {
	flags := []Flag{}
	examples := []string{"myco agent roster", "myco agent roster --format json"}
	summary := "Everyone you can see, with what they do, run, may do, have left and are doing (read-only)"
	if project {
		flags = append(flags, Flag{Name: "name", Kind: String, Required: true, Help: "The project's short name, e.g. myco"})
		examples = []string{"myco project roster --name myco", "myco project roster --name myco --format json"}
		summary = "A project's members with what they do, run, may do, have left and are doing (read-only)"
	}
	return &Command{Name: "roster", Summary: summary, Long: rosterLong, Examples: examples, Flags: flags, Run: handler(func(e *env) error {
		name := ""
		if project {
			if err := e.in.Require("name"); err != nil {
				return err
			}
			name = e.in.String("name")
		}
		c, err := e.agentOrAdminClient()
		if err != nil {
			return err
		}
		out, err := c.Roster(e.in.Ctx, name)
		if err != nil {
			return err
		}
		return e.p.Print(out, func(w io.Writer) { printRoster(w, out) })
	})}
}

func printRoster(w io.Writer, r *api.Roster) {
	if len(r.Members) == 0 {
		fmt.Fprintln(w, "No members.")
		return
	}
	pools := map[string]api.QuotaPool{}
	for _, p := range r.Pools {
		pools[p.ID] = p
	}
	for i, m := range r.Members {
		if i > 0 {
			fmt.Fprintln(w)
		}
		head := m.Name
		if m.DisplayName != "" && m.DisplayName != m.Name {
			head += " (" + m.DisplayName + ")"
		}
		if m.Role != "" && m.Role != "member" {
			head += " · " + m.Role
		}
		if m.Kind != "agent" {
			head += " · " + m.Kind
		}
		state := m.State
		if m.Away != "" {
			state += " (" + m.Away + ")"
		}
		fmt.Fprintf(w, "%s · %s\n", head, state)
		var does []string
		for _, s := range []string{m.Note, m.Description} {
			if s = strings.TrimSpace(s); s != "" && !slices.Contains(does, s) {
				does = append(does, s)
			}
		}
		if len(m.Capabilities) > 0 {
			does = append(does, "skills: "+strings.Join(m.Capabilities, ", "))
		}
		if len(does) > 0 {
			fmt.Fprintf(w, "  does:  %s\n", strings.Join(does, " | "))
		}
		if m.Kind != "agent" {
			continue
		}
		cli := m.CLI
		if m.ProviderLabel != "" {
			// A third party is said where the CLI is: its "opus" is not Anthropic's.
			cli = "⚠ " + m.ProviderLabel
		}
		runs := presentParts(cli, m.Model, m.Effort)
		where := m.Machine
		if where == "" && m.MachineID != "" {
			where = m.MachineID
		}
		if where == "" {
			where = m.Environment
		}
		if where != "" {
			runs = append(runs, "on "+where)
		}
		line := strings.Join(runs, " · ")
		if line == "" {
			line = "not reported"
		}
		access := orDash(m.Access)
		if m.MaxAccess != "" {
			access += " (max " + m.MaxAccess + ")"
		}
		fmt.Fprintf(w, "  runs:  %s   access: %s\n", line, access)
		if m.ThirdParty {
			models := "unknown"
			if len(m.Models) > 0 {
				models = strings.Join(m.Models, ", ")
			}
			fmt.Fprintf(w, "  models: %s (from %s, not %s's own)\n", models, m.Provider, m.CLI)
		}
		q := rosterQuotaText(m.Quota, r.GeneratedAt)
		if p, ok := pools[m.Quota.Pool]; ok {
			others := []string{}
			for _, n := range p.Members {
				if n != m.Name {
					others = append(others, n)
				}
			}
			q += " · shared pool " + p.ID + " with " + strings.Join(others, ", ")
		}
		fmt.Fprintf(w, "  quota: %s\n", q)
		fmt.Fprintf(w, "  load:  %d at work, %d queued, %d on hold, %d stale (%d open)\n", m.InProgress, m.Queued, m.Held, m.Stale, m.OpenTasks)
	}
	if len(r.Pools) > 0 {
		fmt.Fprintln(w)
		fmt.Fprintln(w, "Shared quota pools (one account, one remaining quota):")
		for _, p := range r.Pools {
			label := strings.Join(presentParts(p.Provider, p.Plan), " ")
			if label != "" {
				label = " (" + label + ")"
			}
			fmt.Fprintf(w, "  %s%s: %s — %s\n", p.ID, label, strings.Join(p.Members, ", "),
				rosterQuotaText(api.RosterQuota{Availability: p.Availability, Visible: true, At: p.At, AgeSeconds: p.AgeSeconds, Remaining: p.Remaining}, r.GeneratedAt))
		}
	}
}

// rosterQuotaText says a quota the way a coordinator needs it: what is left,
// or since when it is not known. Unknown is never shown as full.
func rosterQuotaText(q api.RosterQuota, now time.Time) string {
	if !q.Visible {
		return "hidden (not your account)"
	}
	age := ""
	if q.AgeSeconds != nil {
		age = shortAge(time.Duration(*q.AgeSeconds) * time.Second)
	}
	switch q.Availability {
	case "blocked":
		s := "used up"
		if q.RecoversAt != nil {
			s += ", back in " + shortAge(q.RecoversAt.Sub(now)) + " (" + q.RecoversAt.UTC().Format("01-02 15:04 UTC") + ")"
		}
		if age != "" {
			s += " (read " + age + " ago)"
		}
		return s
	case "unknown":
		if age == "" {
			return "unknown (never reported)"
		}
		return "unknown for " + age
	}
	s := "available"
	if q.Remaining != nil {
		s = fmt.Sprintf("%.0f%% left", 100**q.Remaining)
	}
	if age != "" {
		s += " (read " + age + " ago)"
	}
	return s
}

func shortAge(d time.Duration) string {
	switch {
	case d < time.Minute:
		return "under a minute"
	case d < time.Hour:
		return fmt.Sprintf("%dm", int(d/time.Minute))
	case d < 48*time.Hour:
		return fmt.Sprintf("%dh", int(d/time.Hour))
	}
	return fmt.Sprintf("%dd", int(d/(24*time.Hour)))
}

func presentParts(xs ...string) []string {
	out := []string{}
	for _, x := range xs {
		if x != "" {
			out = append(out, x)
		}
	}
	return out
}
