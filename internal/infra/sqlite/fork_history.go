package sqlite

import (
	"context"
	"database/sql"
	"errors"
	"strings"

	"github.com/myco-ai/myco/internal/domain"
)

type ForkHistoryRepo struct{ db *sql.DB }

func NewForkHistoryRepo(db *sql.DB) *ForkHistoryRepo { return &ForkHistoryRepo{db: db} }

var _ domain.ForkHistoryRepository = (*ForkHistoryRepo)(nil)

func (r *ForkHistoryRepo) Create(ctx context.Context, f domain.ForkHistory) error {
	res, err := r.db.ExecContext(ctx, `INSERT INTO agent_fork_history(target_id,machine_id,source_id,source_name,source_display_name,copied_at) SELECT id,?,?,?,?,? FROM agents WHERE id=?`, f.MachineID, f.SourceID, f.SourceName, f.SourceDisplayName, ms(f.CopiedAt), f.TargetID)
	if err != nil {
		return internal(err)
	}
	n, err := res.RowsAffected()
	if err != nil {
		return internal(err)
	}
	if n != 1 {
		return domain.Errf(domain.CodeInvalidState, "copy identity disappeared before provenance was recorded")
	}
	return nil
}
func (r *ForkHistoryRepo) Get(ctx context.Context, id string) (*domain.ForkHistory, error) {
	f := &domain.ForkHistory{TargetID: id}
	var at int64
	err := r.db.QueryRowContext(ctx, `SELECT machine_id,source_id,source_name,source_display_name,copied_at FROM agent_fork_history WHERE target_id=?`, id).Scan(&f.MachineID, &f.SourceID, &f.SourceName, &f.SourceDisplayName, &at)
	if errors.Is(err, sql.ErrNoRows) {
		return nil, nil
	}
	if err != nil {
		return nil, internal(err)
	}
	f.CopiedAt = fromMS(at)
	return f, nil
}
func (r *ForkHistoryRepo) Messages(ctx context.Context, source, viewer domain.AgentName, after, cutoff, before int64, beforeID string, hidden []string, limit int) ([]*domain.Message, error) {
	q := `WHERE ((from_agent=? AND to_agent=?) OR (from_agent=? AND to_agent=?)) AND created_at > ? AND created_at < ?`
	args := []any{source, viewer, viewer, source, after, cutoff}
	if beforeID != "" {
		q += ` AND (created_at < ? OR (created_at = ? AND id < ?))`
		args = append(args, before, before, beforeID)
	}
	if len(hidden) > 0 {
		q += ` AND id NOT IN (` + strings.TrimSuffix(strings.Repeat("?,", len(hidden)), ",") + `)`
		for _, id := range hidden {
			args = append(args, id)
		}
	}
	q += ` ORDER BY created_at DESC,id DESC LIMIT ?`
	args = append(args, limit)
	return NewMessageRepo(r.db).many(ctx, r.db, q, args...)
}
