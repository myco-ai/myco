package sqlite

import (
	"context"
	"database/sql"
	"encoding/json"
	"errors"
	"time"

	"github.com/myco-ai/myco/internal/domain"
)

const trackSchema = `CREATE TABLE IF NOT EXISTS tracks (
    id         TEXT PRIMARY KEY,
    agent      TEXT NOT NULL,
    project    TEXT NOT NULL,
    state      TEXT NOT NULL,
    updated_at INTEGER NOT NULL,
    data       TEXT NOT NULL
);
CREATE INDEX IF NOT EXISTS idx_tracks_agent ON tracks(agent, state, updated_at);
CREATE INDEX IF NOT EXISTS idx_tracks_state ON tracks(state, updated_at);`

// trackKeep is how long an ended track is kept.
const trackKeep = 90 * 24 * time.Hour

// TrackRepo keeps what agents are pushing forward.
type TrackRepo struct{ db *sql.DB }

func NewTrackRepo(db *sql.DB) *TrackRepo { return &TrackRepo{db} }

func scanTrack(row interface{ Scan(...any) error }) (*domain.Track, error) {
	var raw string
	if err := row.Scan(&raw); errors.Is(err, sql.ErrNoRows) {
		return nil, domain.Errf(domain.CodeNotFound, "no such track").WithSuggestion("list them with: myco track list")
	} else if err != nil {
		return nil, internal(err)
	}
	var t domain.Track
	return &t, internal(json.Unmarshal([]byte(raw), &t))
}

func (r *TrackRepo) Create(ctx context.Context, t *domain.Track) error {
	tx, err := r.db.BeginTx(ctx, nil)
	if err != nil {
		return internal(err)
	}
	defer tx.Rollback()
	var going int
	if err := tx.QueryRowContext(ctx, `SELECT COUNT(*) FROM tracks WHERE agent=? AND state=?`, t.Agent, domain.TrackActive).Scan(&going); err != nil {
		return internal(err)
	}
	if going >= domain.MaxActiveTracks {
		return domain.Errf(domain.CodeConflict, "%s already pushes %d things forward (the most there may be)", t.Agent, going).
			WithSuggestion("end what is over first: myco track list, then myco track close --id <id>")
	}
	if _, err := tx.ExecContext(ctx, `DELETE FROM tracks WHERE state!=? AND updated_at<?`, domain.TrackActive, ms(t.CreatedAt.Add(-trackKeep))); err != nil {
		return internal(err)
	}
	raw, _ := json.Marshal(t)
	if _, err := tx.ExecContext(ctx, `INSERT INTO tracks(id,agent,project,state,updated_at,data) VALUES(?,?,?,?,?,?)`,
		t.ID, t.Agent, t.Project, t.State, ms(t.UpdatedAt), string(raw)); err != nil {
		return internal(err)
	}
	return internal(tx.Commit())
}

func (r *TrackRepo) Get(ctx context.Context, id string) (*domain.Track, error) {
	return scanTrack(r.db.QueryRowContext(ctx, `SELECT data FROM tracks WHERE id=?`, id))
}

func (r *TrackRepo) List(ctx context.Context, f domain.TrackFilter) ([]*domain.Track, error) {
	q, args := `SELECT data FROM tracks WHERE 1=1`, []any{}
	if f.Agent != "" {
		q, args = q+` AND agent=?`, append(args, f.Agent)
	}
	if f.Project != "" {
		q, args = q+` AND project=?`, append(args, f.Project)
	}
	switch {
	case f.All:
	case !f.EndedAfter.IsZero():
		q, args = q+` AND (state=? OR updated_at>=?)`, append(args, domain.TrackActive, ms(f.EndedAfter))
	default:
		q, args = q+` AND state=?`, append(args, domain.TrackActive)
	}
	rows, err := r.db.QueryContext(ctx, q+` ORDER BY updated_at DESC, id LIMIT 500`, args...)
	if err != nil {
		return nil, internal(err)
	}
	defer rows.Close()
	out := []*domain.Track{}
	for rows.Next() {
		t, err := scanTrack(rows)
		if err != nil {
			return nil, err
		}
		out = append(out, t)
	}
	return out, internal(rows.Err())
}

func (r *TrackRepo) Mutate(ctx context.Context, id string, fn func(*domain.Track) error) (*domain.Track, error) {
	tx, err := r.db.BeginTx(ctx, nil)
	if err != nil {
		return nil, internal(err)
	}
	defer tx.Rollback()
	t, err := scanTrack(tx.QueryRowContext(ctx, `SELECT data FROM tracks WHERE id=?`, id))
	if err != nil {
		return nil, err
	}
	if err := fn(t); err != nil {
		return nil, err
	}
	raw, _ := json.Marshal(t)
	if _, err := tx.ExecContext(ctx, `UPDATE tracks SET project=?,state=?,updated_at=?,data=? WHERE id=?`,
		t.Project, t.State, ms(t.UpdatedAt), string(raw), id); err != nil {
		return nil, internal(err)
	}
	return t, internal(tx.Commit())
}
