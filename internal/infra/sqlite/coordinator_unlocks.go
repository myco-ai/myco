package sqlite

import (
	"context"
	"database/sql"
	"time"

	"github.com/myco-ai/myco/internal/domain"
)

// coordinatorUnlockSchema keeps the times a project's owner lifted a
// coordinator's tool limits (v0.25.26).
const coordinatorUnlockSchema = `CREATE TABLE IF NOT EXISTS coordinator_unlocks (
 id TEXT PRIMARY KEY, project TEXT NOT NULL, agent TEXT NOT NULL, by_name TEXT NOT NULL,
 reason TEXT NOT NULL DEFAULT '', created_at INTEGER NOT NULL, expires_at INTEGER NOT NULL,
 ended_at INTEGER NOT NULL DEFAULT 0
);
CREATE INDEX IF NOT EXISTS idx_coordinator_unlocks ON coordinator_unlocks(agent, project, expires_at);`

// coordinatorUnlockKeep is how long a lapsed unlock is kept (statistics
// look back at most 366 days).
const coordinatorUnlockKeep = 400 * 24 * time.Hour

// CoordinatorUnlockRepo implements domain.CoordinatorUnlockRepository.
type CoordinatorUnlockRepo struct{ db *sql.DB }

func NewCoordinatorUnlockRepo(db *sql.DB) *CoordinatorUnlockRepo { return &CoordinatorUnlockRepo{db} }

func (r *CoordinatorUnlockRepo) Create(ctx context.Context, u *domain.CoordinatorUnlock) error {
	if _, err := r.db.ExecContext(ctx, `DELETE FROM coordinator_unlocks WHERE expires_at<?`, ms(u.CreatedAt.Add(-coordinatorUnlockKeep))); err != nil {
		return internal(err)
	}
	_, err := r.db.ExecContext(ctx, `INSERT INTO coordinator_unlocks(id,project,agent,by_name,reason,created_at,expires_at,ended_at) VALUES(?,?,?,?,?,?,?,?)`,
		u.ID, u.Project, string(u.Agent), u.By, u.Reason, ms(u.CreatedAt), ms(u.ExpiresAt), ms(u.EndedAt))
	return internal(err)
}

func (r *CoordinatorUnlockRepo) End(ctx context.Context, project string, agent domain.AgentName, t time.Time) (int, error) {
	res, err := r.db.ExecContext(ctx, `UPDATE coordinator_unlocks SET ended_at=? WHERE project=? AND agent=? AND ended_at=0 AND expires_at>? AND created_at<=?`,
		ms(t), project, string(agent), ms(t), ms(t))
	if err != nil {
		return 0, internal(err)
	}
	n, err := res.RowsAffected()
	return int(n), internal(err)
}

func (r *CoordinatorUnlockRepo) List(ctx context.Context, f domain.CoordinatorUnlockFilter) ([]*domain.CoordinatorUnlock, error) {
	q, args := `SELECT id,project,agent,by_name,reason,created_at,expires_at,ended_at FROM coordinator_unlocks WHERE 1=1`, []any{}
	if f.Project != "" {
		q, args = q+` AND project=?`, append(args, f.Project)
	}
	if f.Agent != "" {
		q, args = q+` AND agent=?`, append(args, string(f.Agent))
	}
	if !f.Since.IsZero() {
		q, args = q+` AND expires_at>=? AND (ended_at=0 OR ended_at>=?)`, append(args, ms(f.Since), ms(f.Since))
	}
	rows, err := r.db.QueryContext(ctx, q+` ORDER BY created_at DESC LIMIT 500`, args...)
	if err != nil {
		return nil, internal(err)
	}
	defer rows.Close()
	var out []*domain.CoordinatorUnlock
	for rows.Next() {
		var u domain.CoordinatorUnlock
		var agent string
		var created, expires, ended int64
		if err := rows.Scan(&u.ID, &u.Project, &agent, &u.By, &u.Reason, &created, &expires, &ended); err != nil {
			return nil, internal(err)
		}
		u.Agent = domain.AgentName(agent)
		u.CreatedAt, u.ExpiresAt, u.EndedAt = fromMS(created), fromMS(expires), fromMS(ended)
		out = append(out, &u)
	}
	return out, internal(rows.Err())
}
