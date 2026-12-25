package runner

import (
	"context"
	"fmt"
	"log/slog"
	"time"

	"github.com/myco-ai/myco/internal/api"
	"github.com/myco-ai/myco/internal/harness"
)

// envCoordinatorGuard names the project a turn coordinates, for the
// guard hook (the same name as the cli's EnvCoordinatorGuard).
const envCoordinatorGuard = "MYCO_COORDINATOR_GUARD"

// CoordinatorGuardReader tells whether a project's owner lifted this
// agent's coordinator limits (hubs from v0.25.26; older ones answer not
// found, and the limits hold).
type CoordinatorGuardReader interface {
	CoordinatorGuard(ctx context.Context) (*api.CoordinatorGuard, error)
}

// coordinates reports whether self coordinates project p.
func coordinates(p *api.Project, self string) bool {
	if p == nil || p.Archived {
		return false
	}
	for _, m := range p.Members {
		if m.Name == self && m.Role == "coordinator" {
			return true
		}
	}
	return false
}

// applyCoordinatorGuard limits the turn of a project's coordinator: it
// hands code changes to members. The project comes from the turn's own
// read (or the hub), never from a cache, so a role change takes effect on
// the next turn.
func (r *Runner) applyCoordinatorGuard(ctx context.Context, log *slog.Logger, req *harness.Request, m api.Message) {
	req.RoleGuard = nil
	if m.Project == "" {
		return
	}
	pr, ok := r.hub.(ProjectReader)
	if !ok {
		return
	}
	var p *api.Project
	var err error
	if prep := preparedRead(ctx); prep != nil && prep.project != nil {
		p, err = prep.project.get(ctx)
	} else {
		cctx, cancel := context.WithTimeout(ctx, 10*time.Second)
		p, err = pr.GetProject(cctx, m.Project, false)
		cancel()
	}
	if err != nil {
		log.Info("project not readable; coordinator limits not applied", "project", m.Project, "err", err)
		return
	}
	if !coordinates(p, r.opts.Self) {
		return
	}
	g := &harness.RoleGuard{Project: m.Project, Hook: r.opts.CoordinatorGuardHook}
	if h, ok := r.hub.(CoordinatorGuardReader); ok {
		cctx, cancel := context.WithTimeout(ctx, 5*time.Second)
		if out, err := h.CoordinatorGuard(cctx); err == nil && out.Unlocked(m.Project, time.Now()) {
			g.Unlocked = true
		}
		cancel()
	}
	req.RoleGuard = g
	req.Env = append(req.Env, envCoordinatorGuard+"="+m.Project)
}

// coordinatorGuardNote tells a coordinator's Codex why it cannot write:
// its sandbox refuses without saying so. Claude Code hears it from the hook.
func coordinatorGuardNote(req *harness.Request, harnessName string) string {
	g := req.RoleGuard
	if g == nil || g.Unlocked || harnessName != "codex" {
		return ""
	}
	return fmt.Sprintf("\n--- coordinator limits ---\nYou coordinate project %s: this session is read-only (myco still works). Coordinators do not change code themselves: "+
		"hand changes to a member (`myco agent pick --project %s --strict`, then `myco message send --to <member> --project %s --type task`). "+
		"If you really must, ask the project's owner for `myco project coordinator unlock --name %s --agent <you> --for 30m`.\n", g.Project, g.Project, g.Project, g.Project)
}
