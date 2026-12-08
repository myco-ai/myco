package sqlite

import (
	"context"
	"database/sql"
	"encoding/json"
	"errors"
	"strings"
	"time"

	"github.com/myco-ai/myco/internal/domain"
)

// AutomationRepo implements domain.AutomationRepository.
type AutomationRepo struct{ db *sql.DB }

// NewAutomationRepo returns a SQLite-backed automation repository.
func NewAutomationRepo(db *sql.DB) *AutomationRepo { return &AutomationRepo{db: db} }

var _ domain.AutomationRepository = (*AutomationRepo)(nil)

const autCols = `id, name, owner, owner_id, from_agent, to_agent, project, body, cron, tz, webhook_hash, skip_if_busy, enabled, created_at, updated_at, next_run_at, last_task, workflow, inputs, starts_at, ends_at, once_only, disabled_reason, created_by, approved_by, project_scoped, kind, cond_cmd, cond_match, cond_every_sec, cond_mode, cooldown_sec, last_fired_at, skipped_count, last_skip_reason`

func (r *AutomationRepo) Create(ctx context.Context, a *domain.Automation) error {
	_, err := r.db.ExecContext(ctx, `INSERT INTO automations (`+autCols+`) VALUES (?,?,?,?,?,?,?,?,?,?,?,?,?,?,?,?,?,?,?,?,?,?,?,?,?,?,?,?,?,?,?,?,?,?,?)`,
		a.ID, a.Name, a.Owner, a.OwnerID, a.From, a.To, a.Project, a.Body, a.Cron, a.TZ, a.WebhookHash, a.SkipIfBusy, a.Enabled,
		ms(a.CreatedAt), ms(a.UpdatedAt), ms(a.NextRunAt), a.LastTask, a.Workflow, inputsJSON(a.Inputs), ms(a.StartsAt), ms(a.EndsAt), a.Once, a.DisabledReason, a.CreatedBy, a.ApprovedBy, a.ProjectScoped, a.Kind, a.CondCmd, a.CondMatch, a.CondEverySec, a.CondMode, a.CooldownSec, ms(a.LastFiredAt), a.SkippedCount, a.LastSkipReason)
	if isUniqueViolation(err) {
		return domain.Errf(domain.CodeConflict, "automation %s exists", a.ID)
	}
	return internal(err)
}

func (r *AutomationRepo) Save(ctx context.Context, a *domain.Automation) error {
	res, err := r.db.ExecContext(ctx, `UPDATE automations SET name=?, to_agent=?, project=?, body=?, cron=?, tz=?, webhook_hash=?,
		skip_if_busy=?, enabled=?, updated_at=?, next_run_at=?, last_task=?, workflow=?, inputs=?, starts_at=?, ends_at=?, once_only=?, disabled_reason=?, created_by=?, approved_by=?, project_scoped=?, kind=?, cond_cmd=?, cond_match=?, cond_every_sec=?, cond_mode=?, cooldown_sec=?, last_fired_at=?, skipped_count=?, last_skip_reason=? WHERE id=?`,
		a.Name, a.To, a.Project, a.Body, a.Cron, a.TZ, a.WebhookHash, a.SkipIfBusy, a.Enabled, ms(a.UpdatedAt), ms(a.NextRunAt), a.LastTask,
		a.Workflow, inputsJSON(a.Inputs), ms(a.StartsAt), ms(a.EndsAt), a.Once, a.DisabledReason, a.CreatedBy, a.ApprovedBy, a.ProjectScoped, a.Kind, a.CondCmd, a.CondMatch, a.CondEverySec, a.CondMode, a.CooldownSec, ms(a.LastFiredAt), a.SkippedCount, a.LastSkipReason, a.ID)
	if err != nil {
		return internal(err)
	}
	if n, _ := res.RowsAffected(); n == 0 {
		return domain.Errf(domain.CodeNotFound, "automation %s not found", a.ID)
	}
	return nil
}

func scanAutomation(s scanner) (*domain.Automation, error) {
	var (
		a                      domain.Automation
		created, updated, next int64
		starts, ends, fired    int64
		inputs                 string
	)
	err := s.Scan(&a.ID, &a.Name, &a.Owner, &a.OwnerID, &a.From, &a.To, &a.Project, &a.Body, &a.Cron, &a.TZ, &a.WebhookHash,
		&a.SkipIfBusy, &a.Enabled, &created, &updated, &next, &a.LastTask, &a.Workflow, &inputs, &starts, &ends, &a.Once, &a.DisabledReason, &a.CreatedBy, &a.ApprovedBy, &a.ProjectScoped, &a.Kind, &a.CondCmd, &a.CondMatch, &a.CondEverySec, &a.CondMode, &a.CooldownSec, &fired, &a.SkippedCount, &a.LastSkipReason)
	if err != nil {
		return nil, err
	}
	if inputs != "" {
		_ = json.Unmarshal([]byte(inputs), &a.Inputs)
	}
	a.CreatedAt, a.UpdatedAt, a.NextRunAt = fromMS(created), fromMS(updated), fromMS(next)
	a.StartsAt, a.EndsAt, a.LastFiredAt = fromMS(starts), fromMS(ends), fromMS(fired)
	return &a, nil
}

func (r *AutomationRepo) Get(ctx context.Context, id string) (*domain.Automation, error) {
	a, err := scanAutomation(r.db.QueryRowContext(ctx, `SELECT `+autCols+` FROM automations WHERE id=?`, id))
	if errors.Is(err, sql.ErrNoRows) {
		return nil, domain.Errf(domain.CodeNotFound, "automation %s not found", id)
	}
	if err != nil {
		return nil, internal(err)
	}
	return a, nil
}

func (r *AutomationRepo) list(ctx context.Context, q string, args ...any) ([]*domain.Automation, error) {
	rows, err := r.db.QueryContext(ctx, q, args...)
	if err != nil {
		return nil, internal(err)
	}
	defer rows.Close()
	var out []*domain.Automation
	for rows.Next() {
		a, err := scanAutomation(rows)
		if err != nil {
			return nil, internal(err)
		}
		out = append(out, a)
	}
	return out, internal(rows.Err())
}

func (r *AutomationRepo) List(ctx context.Context) ([]*domain.Automation, error) {
	return r.list(ctx, `SELECT `+autCols+` FROM automations ORDER BY created_at, id`)
}

func (r *AutomationRepo) Due(ctx context.Context, now time.Time) ([]*domain.Automation, error) {
	return r.list(ctx, `SELECT `+autCols+` FROM automations WHERE enabled = 1 AND ((next_run_at > 0 AND next_run_at <= ?) OR (ends_at > 0 AND ends_at <= ?)) ORDER BY next_run_at`, ms(now), ms(now))
}

// WakesTo and SkipIfBusy read idx_automations_to: one chat's automations,
// not every automation of the hub (the App's chat asks on every poll).
func (r *AutomationRepo) WakesTo(ctx context.Context, agent domain.AgentName) ([]*domain.Automation, error) {
	return r.list(ctx, `SELECT `+autCols+` FROM automations WHERE to_agent = ? AND kind = 'wake' ORDER BY created_at, id`, agent)
}

func (r *AutomationRepo) SkipIfBusy(ctx context.Context, from, to domain.AgentName) ([]*domain.Automation, error) {
	return r.list(ctx, `SELECT `+autCols+` FROM automations WHERE to_agent = ? AND from_agent = ? AND kind != 'wake' AND skip_if_busy = 1 AND enabled = 1 ORDER BY created_at, id`, to, from)
}

func (r *AutomationRepo) Count(ctx context.Context) (int, error) {
	var n int
	err := r.db.QueryRowContext(ctx, `SELECT COUNT(*) FROM automations WHERE kind != 'wake'`).Scan(&n)
	return n, internal(err)
}

func (r *AutomationRepo) Delete(ctx context.Context, id string) error {
	tx, err := r.db.BeginTx(ctx, nil)
	if err != nil {
		return internal(err)
	}
	defer tx.Rollback() //nolint:errcheck
	res, err := tx.ExecContext(ctx, `DELETE FROM automations WHERE id=?`, id)
	if err != nil {
		return internal(err)
	}
	if n, _ := res.RowsAffected(); n == 0 {
		return domain.Errf(domain.CodeNotFound, "automation %s not found", id)
	}
	if _, err := tx.ExecContext(ctx, `DELETE FROM automation_runs WHERE automation_id=?`, id); err != nil {
		return internal(err)
	}
	return internal(tx.Commit())
}

// AddRun records a run and keeps the newest keep runs of its automation.
func (r *AutomationRepo) AddRun(ctx context.Context, run *domain.AutomationRun, keep int) error {
	tx, err := r.db.BeginTx(ctx, nil)
	if err != nil {
		return internal(err)
	}
	defer tx.Rollback() //nolint:errcheck
	req := ""
	if run.Request != nil {
		b, err := json.Marshal(run.Request)
		if err != nil {
			return internal(err)
		}
		req = string(b)
	}
	if _, err := tx.ExecContext(ctx, `INSERT INTO automation_runs (id, automation_id, at, run_trigger, outcome, message_id, error, request, workflow_run) VALUES (?,?,?,?,?,?,?,?,?)`,
		run.ID, run.AutomationID, ms(run.At), run.Trigger, run.Outcome, run.MessageID, run.Error, req, run.WorkflowRun); err != nil {
		return internal(err)
	}
	if keep > 0 {
		if _, err := tx.ExecContext(ctx, `DELETE FROM automation_runs WHERE automation_id=? AND id NOT IN
			(SELECT id FROM automation_runs WHERE automation_id=? ORDER BY at DESC, rowid DESC LIMIT ?)`, run.AutomationID, run.AutomationID, keep); err != nil {
			return internal(err)
		}
	}
	return internal(tx.Commit())
}

func (r *AutomationRepo) Runs(ctx context.Context, automationID string, limit int) ([]*domain.AutomationRun, error) {
	rows, err := r.db.QueryContext(ctx, `SELECT `+runColumns+` FROM automation_runs
		WHERE automation_id=? ORDER BY at DESC, rowid DESC LIMIT ?`, automationID, limit)
	if err != nil {
		return nil, internal(err)
	}
	defer rows.Close()
	var out []*domain.AutomationRun
	for rows.Next() {
		run, err := scanRun(rows)
		if err != nil {
			return nil, err
		}
		out = append(out, run)
	}
	return out, internal(rows.Err())
}

// RunsOf is Runs for several automations in one statement: each one's
// newest limit, read from idx_automation_runs.
func (r *AutomationRepo) RunsOf(ctx context.Context, ids []string, limit int) (map[string][]*domain.AutomationRun, error) {
	out := map[string][]*domain.AutomationRun{}
	// (SQLite allows at most 500 terms in a compound SELECT)
	for start := 0; start < len(ids); start += 100 {
		part := ids[start:min(start+100, len(ids))]
		sides := make([]string, len(part))
		var args []any
		for i, id := range part {
			sides[i] = `SELECT rowid FROM (SELECT rowid FROM automation_runs WHERE automation_id=? ORDER BY at DESC, rowid DESC LIMIT ?)`
			args = append(args, id, limit)
		}
		rows, err := r.db.QueryContext(ctx, `SELECT `+runColumns+` FROM automation_runs WHERE rowid IN (`+strings.Join(sides, ` UNION ALL `)+`)
			ORDER BY automation_id, at DESC, rowid DESC`, args...)
		if err != nil {
			return nil, internal(err)
		}
		for rows.Next() {
			run, err := scanRun(rows)
			if err != nil {
				rows.Close()
				return nil, err
			}
			out[run.AutomationID] = append(out[run.AutomationID], run)
		}
		err = rows.Err()
		rows.Close()
		if err != nil {
			return nil, internal(err)
		}
	}
	return out, nil
}

func (r *AutomationRepo) Run(ctx context.Context, automationID, id string) (*domain.AutomationRun, error) {
	run, err := scanRun(r.db.QueryRowContext(ctx, `SELECT `+runColumns+` FROM automation_runs WHERE automation_id=? AND id=?`, automationID, id))
	if errors.Is(err, sql.ErrNoRows) {
		return nil, domain.Errf(domain.CodeNotFound, "run %s not found", id)
	}
	return run, err
}

const runColumns = `id, automation_id, at, run_trigger, outcome, message_id, error, request, workflow_run`

func scanRun(row interface{ Scan(...any) error }) (*domain.AutomationRun, error) {
	var (
		run domain.AutomationRun
		at  int64
		req string
	)
	if err := row.Scan(&run.ID, &run.AutomationID, &at, &run.Trigger, &run.Outcome, &run.MessageID, &run.Error, &req, &run.WorkflowRun); err != nil {
		if errors.Is(err, sql.ErrNoRows) {
			return nil, err
		}
		return nil, internal(err)
	}
	run.At = fromMS(at)
	if req != "" {
		var wr domain.WebhookRequest
		if json.Unmarshal([]byte(req), &wr) == nil {
			run.Request = &wr
		}
	}
	return &run, nil
}

func (r *AutomationRepo) RunsSince(ctx context.Context, automationID, trigger string, since time.Time) (int, error) {
	var n int
	err := r.db.QueryRowContext(ctx, `SELECT COUNT(*) FROM automation_runs WHERE automation_id=? AND run_trigger=? AND at >= ?`,
		automationID, trigger, ms(since)).Scan(&n)
	return n, internal(err)
}

func inputsJSON(m map[string]string) string {
	if len(m) == 0 {
		return ""
	}
	b, _ := json.Marshal(m)
	return string(b)
}
