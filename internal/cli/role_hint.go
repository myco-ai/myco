package cli

import (
	"context"
	"sort"
	"strings"
	"time"

	"github.com/myco-ai/myco/internal/api"
	"github.com/myco-ai/myco/internal/client"
	"github.com/myco-ai/myco/skill"
)

// coordinatorRoleHint is role_hint: said only to a project's coordinator,
// when a task of that project reaches it through inbox pull, inbox wait or
// message ack. A runner puts the same words in its prompt; a session that
// reads its inbox itself (a cloud session) sees only the skill and what the
// CLI prints, and coordinators there tended to do the work themselves.
// Best effort: nothing on errors, older hubs or slow answers.
func coordinatorRoleHint(ctx context.Context, c *client.Client, msgs []api.Message) string {
	projects := map[string]bool{}
	for _, m := range msgs {
		if m.Type == "task" && m.Project != "" {
			projects[m.Project] = true
		}
	}
	if len(projects) == 0 || c == nil {
		return ""
	}
	ctx, cancel := context.WithTimeout(ctx, 3*time.Second)
	defer cancel()
	me, err := c.Me(ctx)
	if err != nil || me == nil || me.Name == "" {
		return ""
	}
	names := make([]string, 0, len(projects))
	for p := range projects {
		names = append(names, p)
	}
	sort.Strings(names)
	var hints []string
	for _, name := range names {
		p, err := c.GetProject(ctx, name, false)
		if err != nil || p == nil {
			continue
		}
		for _, m := range p.Members {
			if m.Name == me.Name && m.Role == "coordinator" {
				hints = append(hints, skill.CoordinatorRole(name))
				break
			}
		}
	}
	return strings.Join(hints, "\n")
}

// maxInboxCards bounds how many state cards one inbox wait carries.
const maxInboxCards = 2

// coordinatorCardText is coordinator_card: the Hub's state card of the
// project the arrived messages belong to (all their projects when they do
// not share one), for an agent that coordinates it, put in front of what
// inbox wait prints (docs/coordinator-card.md). Best effort: nothing for
// other agents, on errors, older hubs or slow answers.
func coordinatorCardText(ctx context.Context, c *client.Client, msgs []api.Message) string {
	if c == nil || len(msgs) == 0 {
		return ""
	}
	project := msgs[0].Project
	for _, m := range msgs[1:] {
		if m.Project != project {
			project = ""
		}
	}
	ctx, cancel := context.WithTimeout(ctx, 3*time.Second)
	defer cancel()
	out, err := c.CoordinatorCards(ctx, project)
	if err != nil || out == nil {
		return ""
	}
	var b strings.Builder
	for i, card := range out.Cards {
		if i == maxInboxCards {
			b.WriteString("(more state cards: myco coordinator card)\n")
			break
		}
		b.WriteString(card.Text)
	}
	return b.String()
}
