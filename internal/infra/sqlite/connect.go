package sqlite

import (
	"context"
	"database/sql"
	"encoding/json"
	"errors"
	"time"

	"github.com/myco-ai/myco/internal/domain"
)

// Additive migration: immutable bindings survive disabling/reclamation. Keeping
// tombstones prevents a different host from taking over an old public URL.
const connectSchema = `CREATE TABLE IF NOT EXISTS connect_hosts (
 id TEXT PRIMARY KEY, owner TEXT NOT NULL, public_key TEXT NOT NULL UNIQUE,
 hostname TEXT NOT NULL UNIQUE, state TEXT NOT NULL, data TEXT NOT NULL
);
CREATE INDEX IF NOT EXISTS idx_connect_owner ON connect_hosts(owner,state);
CREATE TABLE IF NOT EXISTS connect_nonces(host TEXT NOT NULL,nonce TEXT NOT NULL,expires INTEGER NOT NULL,PRIMARY KEY(host,nonce));
CREATE INDEX IF NOT EXISTS idx_connect_nonces_expiry ON connect_nonces(expires);
CREATE TABLE IF NOT EXISTS connect_limits(key TEXT PRIMARY KEY,window INTEGER NOT NULL,n INTEGER NOT NULL);`

type ConnectRepo struct{ db *sql.DB }

func NewConnectRepo(db *sql.DB) *ConnectRepo   { return &ConnectRepo{db} }
func connectJSON(h *domain.ConnectHost) string { b, _ := json.Marshal(h); return string(b) }
func connectLoad(ctx context.Context, q interface {
	QueryRowContext(context.Context, string, ...any) *sql.Row
}, id string) (*domain.ConnectHost, error) {
	var raw string
	err := q.QueryRowContext(ctx, `SELECT data FROM connect_hosts WHERE id=?`, id).Scan(&raw)
	if errors.Is(err, sql.ErrNoRows) {
		return nil, domain.Errf(domain.CodeNotFound, "Connect host not found")
	}
	if err != nil {
		return nil, internal(err)
	}
	var h domain.ConnectHost
	err = json.Unmarshal([]byte(raw), &h)
	return &h, internal(err)
}
func (r *ConnectRepo) Get(ctx context.Context, id string) (*domain.ConnectHost, error) {
	return connectLoad(ctx, r.db, id)
}
func (r *ConnectRepo) Reserve(ctx context.Context, h *domain.ConnectHost, limit int) (*domain.ConnectHost, error) {
	tx, err := r.db.BeginTx(ctx, nil)
	if err != nil {
		return nil, internal(err)
	}
	defer tx.Rollback()
	old, err := connectLoad(ctx, tx, h.ID)
	if err == nil {
		if old.Owner != h.Owner || old.PublicKey != h.PublicKey {
			return nil, domain.Errf(domain.CodePermissionDenied, "this host key is bound to a different account")
		}
		if old.State != "inactive" {
			if old.Port != h.Port {
				return nil, domain.Errf(domain.CodeConflict, "disable the host before changing its Hub port")
			}
			return old, internal(tx.Commit())
		}
	} else if !domain.IsCode(err, domain.CodeNotFound) {
		return nil, err
	}
	var n int
	if err = tx.QueryRowContext(ctx, `SELECT COUNT(*) FROM connect_hosts WHERE owner=? AND state!='inactive'`, h.Owner).Scan(&n); err != nil {
		return nil, internal(err)
	}
	if n >= limit {
		return nil, domain.Errf(domain.CodeRateLimited, "this account already has %d Connect hosts", limit).WithSuggestion("disable a host before adding another")
	}
	if old != nil {
		h.Hostname = old.Hostname
		h.CreatedAt = old.CreatedAt
		h.Published = old.Published
	}
	_, err = tx.ExecContext(ctx, `INSERT INTO connect_hosts(id,owner,public_key,hostname,state,data) VALUES(?,?,?,?,?,?) ON CONFLICT(id) DO UPDATE SET state=excluded.state,data=excluded.data`, h.ID, h.Owner, h.PublicKey, h.Hostname, h.State, connectJSON(h))
	if isUniqueViolation(err) {
		return nil, domain.Errf(domain.CodeConflict, "Connect hostname is reserved")
	}
	if err != nil {
		return nil, internal(err)
	}
	return h, internal(tx.Commit())
}
func (r *ConnectRepo) Save(ctx context.Context, h *domain.ConnectHost) error {
	_, err := r.db.ExecContext(ctx, `UPDATE connect_hosts SET hostname=?,state=?,data=? WHERE id=? AND owner=? AND public_key=?`, h.Hostname, h.State, connectJSON(h), h.ID, h.Owner, h.PublicKey)
	return internal(err)
}
func (r *ConnectRepo) List(ctx context.Context, owner string) ([]*domain.ConnectHost, error) {
	q := `SELECT data FROM connect_hosts`
	args := []any{}
	if owner != "" {
		q += ` WHERE owner=?`
		args = append(args, owner)
	}
	q += ` ORDER BY id`
	rows, err := r.db.QueryContext(ctx, q, args...)
	if err != nil {
		return nil, internal(err)
	}
	defer rows.Close()
	out := []*domain.ConnectHost{}
	for rows.Next() {
		var raw string
		if err = rows.Scan(&raw); err != nil {
			return nil, internal(err)
		}
		var h domain.ConnectHost
		if err = json.Unmarshal([]byte(raw), &h); err != nil {
			return nil, internal(err)
		}
		out = append(out, &h)
	}
	return out, internal(rows.Err())
}
func (r *ConnectRepo) UseNonce(ctx context.Context, host, nonce string, now time.Time) error {
	tx, err := r.db.BeginTx(ctx, nil)
	if err != nil {
		return internal(err)
	}
	defer tx.Rollback()
	if _, err = tx.ExecContext(ctx, `DELETE FROM connect_nonces WHERE expires<?`, ms(now)); err != nil {
		return internal(err)
	}
	_, err = tx.ExecContext(ctx, `INSERT INTO connect_nonces(host,nonce,expires) VALUES(?,?,?)`, host, nonce, ms(now.Add(5*time.Minute)))
	if isUniqueViolation(err) {
		return domain.Errf(domain.CodeUnauthenticated, "Connect host proof was already used")
	}
	if err != nil {
		return internal(err)
	}
	return internal(tx.Commit())
}

// One bounded row per rate key. Untrusted IP text is normalized by the HTTP
// adapter, and old windows are removed to avoid an unbounded limiter table.
func (r *ConnectRepo) Limit(ctx context.Context, key string, limit int, now time.Time) error {
	tx, err := r.db.BeginTx(ctx, nil)
	if err != nil {
		return internal(err)
	}
	defer tx.Rollback()
	window := now.Unix() / 3600
	if _, err = tx.ExecContext(ctx, `DELETE FROM connect_limits WHERE window<?`, window-1); err != nil {
		return internal(err)
	}
	_, err = tx.ExecContext(ctx, `INSERT INTO connect_limits(key,window,n) VALUES(?,?,1) ON CONFLICT(key) DO UPDATE SET n=CASE WHEN window=excluded.window THEN n+1 ELSE 1 END,window=excluded.window`, key, window)
	if err != nil {
		return internal(err)
	}
	var n int
	if err = tx.QueryRowContext(ctx, `SELECT n FROM connect_limits WHERE key=?`, key).Scan(&n); err != nil {
		return internal(err)
	}
	// Commit rejected attempts too; retrying must not reset the rate counter.
	if err = tx.Commit(); err != nil {
		return internal(err)
	}
	if n > limit {
		return domain.Errf(domain.CodeRateLimited, "Connect creation rate limit reached").WithSuggestion("retry in the next hour")
	}
	return nil
}
