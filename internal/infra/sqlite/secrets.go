package sqlite

import (
	"context"
	"database/sql"
	"encoding/json"
	"errors"

	"github.com/myco-ai/myco/internal/domain"
)

// secretsSchema: secrets' metadata, the sealed values waiting for an
// agent's computer (deleted once it has them) and agents' secret receiving
// keys. No table holds a secret's value in the clear.
const secretsSchema = `CREATE TABLE IF NOT EXISTS secrets (
  id           TEXT PRIMARY KEY,
  agent        TEXT NOT NULL REFERENCES agents(name) ON DELETE CASCADE,
  owner        TEXT NOT NULL,
  name         TEXT NOT NULL,
  reason       TEXT NOT NULL DEFAULT '',
  commands     TEXT NOT NULL DEFAULT '[]',
  once         TEXT NOT NULL DEFAULT '[]',
  state        TEXT NOT NULL,
  version      INTEGER NOT NULL DEFAULT 0,
  approval_id  TEXT NOT NULL DEFAULT '',
  local        INTEGER NOT NULL DEFAULT 0,
  created_at   INTEGER NOT NULL,
  updated_at   INTEGER NOT NULL,
  expires_at   INTEGER NOT NULL DEFAULT 0,
  last_used_at INTEGER NOT NULL DEFAULT 0,
  last_used    TEXT NOT NULL DEFAULT '',
  UNIQUE(agent, name)
);
CREATE INDEX IF NOT EXISTS idx_secrets_owner ON secrets(owner);
CREATE TABLE IF NOT EXISTS secret_deliveries (
  secret_id  TEXT NOT NULL REFERENCES secrets(id) ON DELETE CASCADE,
  agent      TEXT NOT NULL,
  version    INTEGER NOT NULL,
  sealed     TEXT NOT NULL,
  sign_key   TEXT NOT NULL,
  created_at INTEGER NOT NULL,
  PRIMARY KEY(secret_id, version)
);
CREATE INDEX IF NOT EXISTS idx_secret_deliveries_agent ON secret_deliveries(agent);
CREATE TABLE IF NOT EXISTS secret_keys (
  agent      TEXT PRIMARY KEY REFERENCES agents(name) ON DELETE CASCADE,
  enc_key    TEXT NOT NULL,
  sign_key   TEXT NOT NULL,
  updated_at INTEGER NOT NULL
);`

// SecretRepo is the SQLite secret repository.
type SecretRepo struct{ db *sql.DB }

// NewSecretRepo returns a SQLite-backed secret repository.
func NewSecretRepo(db *sql.DB) *SecretRepo { return &SecretRepo{db: db} }

var _ domain.SecretRepository = (*SecretRepo)(nil)

const secretCols = `id, agent, owner, name, reason, commands, once, state, version, approval_id, local, created_at, updated_at, expires_at, last_used_at, last_used`

func jsonList(v []string) string {
	if v == nil {
		v = []string{}
	}
	b, _ := json.Marshal(v)
	return string(b)
}

func (r *SecretRepo) Create(ctx context.Context, s *domain.Secret) error {
	_, err := r.db.ExecContext(ctx, `INSERT INTO secrets (`+secretCols+`) VALUES (?,?,?,?,?,?,?,?,?,?,?,?,?,?,?,?)`,
		s.ID, string(s.Agent), s.Owner, s.Name, s.Reason, jsonList(s.Commands), jsonList(s.Once), s.State, s.Version, s.ApprovalID,
		boolInt(s.Local), ms(s.CreatedAt), ms(s.UpdatedAt), ms(s.ExpiresAt), ms(s.LastUsedAt), s.LastUsed)
	if isUniqueViolation(err) {
		return domain.Errf(domain.CodeConflict, "secret %s already exists", s.Name)
	}
	return internal(err)
}

func (r *SecretRepo) Save(ctx context.Context, s *domain.Secret) error {
	_, err := r.db.ExecContext(ctx, `UPDATE secrets SET owner=?, reason=?, commands=?, once=?, state=?, version=?, approval_id=?, local=?,
		updated_at=?, expires_at=?, last_used_at=?, last_used=? WHERE id=?`,
		s.Owner, s.Reason, jsonList(s.Commands), jsonList(s.Once), s.State, s.Version, s.ApprovalID, boolInt(s.Local),
		ms(s.UpdatedAt), ms(s.ExpiresAt), ms(s.LastUsedAt), s.LastUsed, s.ID)
	return internal(err)
}

func scanSecret(sc scanner) (*domain.Secret, error) {
	var (
		s                                   domain.Secret
		agent, commands, once               string
		local                               int
		created, updated, expires, lastUsed int64
	)
	if err := sc.Scan(&s.ID, &agent, &s.Owner, &s.Name, &s.Reason, &commands, &once, &s.State, &s.Version, &s.ApprovalID, &local,
		&created, &updated, &expires, &lastUsed, &s.LastUsed); err != nil {
		return nil, err
	}
	s.Agent = domain.AgentName(agent)
	_ = json.Unmarshal([]byte(commands), &s.Commands)
	_ = json.Unmarshal([]byte(once), &s.Once)
	s.Local = local != 0
	s.CreatedAt, s.UpdatedAt, s.ExpiresAt, s.LastUsedAt = fromMS(created), fromMS(updated), fromMS(expires), fromMS(lastUsed)
	return &s, nil
}

func (r *SecretRepo) one(ctx context.Context, what, q string, args ...any) (*domain.Secret, error) {
	s, err := scanSecret(r.db.QueryRowContext(ctx, q, args...))
	if errors.Is(err, sql.ErrNoRows) {
		return nil, domain.Errf(domain.CodeNotFound, "secret %s not found", what)
	}
	return s, internal(err)
}

func (r *SecretRepo) Get(ctx context.Context, id string) (*domain.Secret, error) {
	return r.one(ctx, id, `SELECT `+secretCols+` FROM secrets WHERE id=?`, id)
}

func (r *SecretRepo) ByName(ctx context.Context, agent domain.AgentName, name string) (*domain.Secret, error) {
	return r.one(ctx, name, `SELECT `+secretCols+` FROM secrets WHERE agent=? AND name=?`, string(agent), name)
}

func (r *SecretRepo) list(ctx context.Context, q string, args ...any) ([]*domain.Secret, error) {
	rows, err := r.db.QueryContext(ctx, q, args...)
	if err != nil {
		return nil, internal(err)
	}
	defer rows.Close()
	out := []*domain.Secret{}
	for rows.Next() {
		s, err := scanSecret(rows)
		if err != nil {
			return nil, internal(err)
		}
		out = append(out, s)
	}
	return out, internal(rows.Err())
}

func (r *SecretRepo) ListByAgent(ctx context.Context, agent domain.AgentName) ([]*domain.Secret, error) {
	return r.list(ctx, `SELECT `+secretCols+` FROM secrets WHERE agent=? ORDER BY name`, string(agent))
}

func (r *SecretRepo) ListByOwner(ctx context.Context, owner string) ([]*domain.Secret, error) {
	return r.list(ctx, `SELECT `+secretCols+` FROM secrets WHERE owner=? ORDER BY agent, name`, owner)
}

func (r *SecretRepo) PutDelivery(ctx context.Context, d *domain.SecretDelivery) error {
	_, err := r.db.ExecContext(ctx, `INSERT INTO secret_deliveries (secret_id, agent, version, sealed, sign_key, created_at) VALUES (?,?,?,?,?,?)
		ON CONFLICT(secret_id, version) DO UPDATE SET sealed=excluded.sealed, sign_key=excluded.sign_key, created_at=excluded.created_at`,
		d.SecretID, string(d.Agent), d.Version, d.Sealed, d.SignKey, ms(d.CreatedAt))
	return internal(err)
}

func (r *SecretRepo) Deliveries(ctx context.Context, agent domain.AgentName) ([]*domain.SecretDelivery, error) {
	rows, err := r.db.QueryContext(ctx, `SELECT secret_id, agent, version, sealed, sign_key, created_at FROM secret_deliveries WHERE agent=? ORDER BY created_at`, string(agent))
	if err != nil {
		return nil, internal(err)
	}
	defer rows.Close()
	out := []*domain.SecretDelivery{}
	for rows.Next() {
		var (
			d       domain.SecretDelivery
			a       string
			created int64
		)
		if err := rows.Scan(&d.SecretID, &a, &d.Version, &d.Sealed, &d.SignKey, &created); err != nil {
			return nil, internal(err)
		}
		d.Agent, d.CreatedAt = domain.AgentName(a), fromMS(created)
		out = append(out, &d)
	}
	return out, internal(rows.Err())
}

func (r *SecretRepo) DeleteDeliveries(ctx context.Context, secretID string, version int) error {
	if version <= 0 {
		_, err := r.db.ExecContext(ctx, `DELETE FROM secret_deliveries WHERE secret_id=?`, secretID)
		return internal(err)
	}
	_, err := r.db.ExecContext(ctx, `DELETE FROM secret_deliveries WHERE secret_id=? AND version<=?`, secretID, version)
	return internal(err)
}

func (r *SecretRepo) PutKey(ctx context.Context, k *domain.SecretKey) error {
	_, err := r.db.ExecContext(ctx, `INSERT INTO secret_keys (agent, enc_key, sign_key, updated_at) VALUES (?,?,?,?)
		ON CONFLICT(agent) DO UPDATE SET enc_key=excluded.enc_key, sign_key=excluded.sign_key, updated_at=excluded.updated_at`,
		string(k.Agent), k.Enc, k.Sign, ms(k.UpdatedAt))
	return internal(err)
}

func (r *SecretRepo) Key(ctx context.Context, agent domain.AgentName) (*domain.SecretKey, error) {
	var (
		k       domain.SecretKey
		updated int64
	)
	err := r.db.QueryRowContext(ctx, `SELECT enc_key, sign_key, updated_at FROM secret_keys WHERE agent=?`, string(agent)).Scan(&k.Enc, &k.Sign, &updated)
	if errors.Is(err, sql.ErrNoRows) {
		return nil, domain.Errf(domain.CodeNotFound, "%s has no secret receiving key yet", agent).
			WithSuggestion("the agent publishes it the first time it runs myco secret request")
	}
	if err != nil {
		return nil, internal(err)
	}
	k.Agent, k.UpdatedAt = agent, fromMS(updated)
	return &k, nil
}

func boolInt(b bool) int {
	if b {
		return 1
	}
	return 0
}
