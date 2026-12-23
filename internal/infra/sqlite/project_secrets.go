package sqlite

import (
	"context"
	"database/sql"
	"encoding/json"
	"errors"
	"slices"
	"time"

	"github.com/myco-ai/myco/internal/domain"
)

// projectSecretsSchema: a project secret's record with its value sealed for
// its owner's devices, and each agent's part of it. A project's deletion
// revokes its secrets rather than deleting them (no foreign key): the
// agents' computers still have to be told to delete their copies.
const projectSecretsSchema = `CREATE TABLE IF NOT EXISTS project_secrets (
  id           TEXT PRIMARY KEY,
  project      TEXT NOT NULL,
  owner        TEXT NOT NULL,
  name         TEXT NOT NULL,
  reason       TEXT NOT NULL DEFAULT '',
  commands     TEXT NOT NULL DEFAULT '[]',
  state        TEXT NOT NULL,
  version      INTEGER NOT NULL DEFAULT 0,
  approval_id  TEXT NOT NULL DEFAULT '',
  requested_by TEXT NOT NULL DEFAULT '',
  sealed       TEXT NOT NULL DEFAULT '',
  sign_key     TEXT NOT NULL DEFAULT '',
  created_at   INTEGER NOT NULL,
  updated_at   INTEGER NOT NULL,
  expires_at   INTEGER NOT NULL DEFAULT 0,
  UNIQUE(project, name)
);
CREATE INDEX IF NOT EXISTS idx_project_secrets_owner ON project_secrets(owner);
CREATE TABLE IF NOT EXISTS project_secret_agents (
  secret_id    TEXT NOT NULL REFERENCES project_secrets(id) ON DELETE CASCADE,
  agent        TEXT NOT NULL REFERENCES agents(name) ON DELETE CASCADE,
  enc_key      TEXT NOT NULL DEFAULT '',
  version      INTEGER NOT NULL DEFAULT 0,
  sealed       TEXT NOT NULL DEFAULT '',
  sign_key     TEXT NOT NULL DEFAULT '',
  received     INTEGER NOT NULL DEFAULT 0,
  once         TEXT NOT NULL DEFAULT '[]',
  last_used_at INTEGER NOT NULL DEFAULT 0,
  last_used    TEXT NOT NULL DEFAULT '',
  PRIMARY KEY(secret_id, agent)
);
CREATE INDEX IF NOT EXISTS idx_project_secret_agents_agent ON project_secret_agents(agent);`

// Statements that take a project's secrets away from its agents (their
// computers delete their copies on next contact): all of them when the
// project is deleted (argument: project id), one agent's when it leaves
// (agent, project id).
var projectSecretsGone = []string{
	`UPDATE project_secret_agents SET enc_key='', sealed='', once='[]' WHERE secret_id IN (SELECT id FROM project_secrets WHERE project=?)`,
	`UPDATE project_secrets SET state='revoked', sealed='', sign_key='' WHERE project=?`,
}

const projectSecretsLeave = `UPDATE project_secret_agents SET enc_key='', sealed='', once='[]' WHERE agent=? AND secret_id IN (SELECT id FROM project_secrets WHERE project=?)`

// ProjectSecretRepo is the SQLite project secret repository.
type ProjectSecretRepo struct{ db *sql.DB }

// NewProjectSecretRepo returns a SQLite-backed project secret repository.
func NewProjectSecretRepo(db *sql.DB) *ProjectSecretRepo { return &ProjectSecretRepo{db: db} }

var _ domain.ProjectSecretRepository = (*ProjectSecretRepo)(nil)

const projectSecretCols = `id, project, owner, name, reason, commands, state, version, approval_id, requested_by, sealed, sign_key, created_at, updated_at, expires_at`

func (r *ProjectSecretRepo) Create(ctx context.Context, s *domain.ProjectSecret) error {
	return createProjectSecret(ctx, r.db, s)
}

func createProjectSecret(ctx context.Context, x execer, s *domain.ProjectSecret) error {
	_, err := x.ExecContext(ctx, `INSERT INTO project_secrets (`+projectSecretCols+`) VALUES (?,?,?,?,?,?,?,?,?,?,?,?,?,?,?)`,
		s.ID, s.Project, s.Owner, s.Name, s.Reason, jsonList(s.Commands), s.State, s.Version, s.ApprovalID, string(s.RequestedBy),
		s.Sealed, s.SignKey, ms(s.CreatedAt), ms(s.UpdatedAt), ms(s.ExpiresAt))
	if isUniqueViolation(err) {
		return domain.Errf(domain.CodeConflict, "the project already has a secret %s", s.Name).WithSuggestion("reload and change that one")
	}
	return internal(err)
}

func (r *ProjectSecretRepo) Save(ctx context.Context, s *domain.ProjectSecret) error {
	_, err := r.db.ExecContext(ctx, `UPDATE project_secrets SET reason=?, commands=?, state=?, approval_id=?, requested_by=?, updated_at=?, expires_at=? WHERE id=?`,
		s.Reason, jsonList(s.Commands), s.State, s.ApprovalID, string(s.RequestedBy), ms(s.UpdatedAt), ms(s.ExpiresAt), s.ID)
	return internal(err)
}

func scanProjectSecret(sc scanner) (*domain.ProjectSecret, error) {
	var (
		s                         domain.ProjectSecret
		commands, by              string
		created, updated, expires int64
	)
	if err := sc.Scan(&s.ID, &s.Project, &s.Owner, &s.Name, &s.Reason, &commands, &s.State, &s.Version, &s.ApprovalID, &by,
		&s.Sealed, &s.SignKey, &created, &updated, &expires); err != nil {
		return nil, err
	}
	_ = json.Unmarshal([]byte(commands), &s.Commands)
	s.RequestedBy = domain.AgentName(by)
	s.CreatedAt, s.UpdatedAt, s.ExpiresAt = fromMS(created), fromMS(updated), fromMS(expires)
	return &s, nil
}

func (r *ProjectSecretRepo) one(ctx context.Context, what, q string, args ...any) (*domain.ProjectSecret, error) {
	s, err := scanProjectSecret(r.db.QueryRowContext(ctx, q, args...))
	if errors.Is(err, sql.ErrNoRows) {
		return nil, domain.Errf(domain.CodeNotFound, "secret %s not found", what)
	}
	return s, internal(err)
}

func (r *ProjectSecretRepo) Get(ctx context.Context, id string) (*domain.ProjectSecret, error) {
	return r.one(ctx, id, `SELECT `+projectSecretCols+` FROM project_secrets WHERE id=?`, id)
}

func (r *ProjectSecretRepo) ByName(ctx context.Context, project, name string) (*domain.ProjectSecret, error) {
	return r.one(ctx, name, `SELECT `+projectSecretCols+` FROM project_secrets WHERE project=? AND name=?`, project, name)
}

func (r *ProjectSecretRepo) list(ctx context.Context, q string, args ...any) ([]*domain.ProjectSecret, error) {
	rows, err := r.db.QueryContext(ctx, q, args...)
	if err != nil {
		return nil, internal(err)
	}
	defer rows.Close()
	out := []*domain.ProjectSecret{}
	for rows.Next() {
		s, err := scanProjectSecret(rows)
		if err != nil {
			return nil, internal(err)
		}
		out = append(out, s)
	}
	return out, internal(rows.Err())
}

func (r *ProjectSecretRepo) ListByProject(ctx context.Context, project string) ([]*domain.ProjectSecret, error) {
	return r.list(ctx, `SELECT `+projectSecretCols+` FROM project_secrets WHERE project=? ORDER BY name`, project)
}

func (r *ProjectSecretRepo) ListByOwner(ctx context.Context, owner string) ([]*domain.ProjectSecret, error) {
	return r.list(ctx, `SELECT `+projectSecretCols+` FROM project_secrets WHERE owner=? AND state='active' AND sealed!='' ORDER BY project, name`, owner)
}

func (r *ProjectSecretRepo) tx(ctx context.Context, fn func(*sql.Tx) error) error {
	tx, err := r.db.BeginTx(ctx, nil)
	if err != nil {
		return internal(err)
	}
	defer func() { _ = tx.Rollback() }()
	if err := fn(tx); err != nil {
		return err
	}
	return internal(tx.Commit())
}

func putProjectSecretCopies(ctx context.Context, tx *sql.Tx, id string, version int, copies []*domain.ProjectSecretGrant) error {
	for _, g := range copies {
		if _, err := tx.ExecContext(ctx, `INSERT INTO project_secret_agents (secret_id, agent, enc_key, version, sealed, sign_key) VALUES (?,?,?,?,?,?)
			ON CONFLICT(secret_id, agent) DO UPDATE SET enc_key=excluded.enc_key, version=excluded.version, sealed=excluded.sealed, sign_key=excluded.sign_key,
			received=CASE WHEN enc_key=excluded.enc_key THEN received ELSE 0 END`,
			id, string(g.Agent), g.Key, version, g.Sealed, g.SignKey); err != nil {
			return internal(err)
		}
	}
	return nil
}

func (r *ProjectSecretRepo) PutValue(ctx context.Context, s *domain.ProjectSecret, old int, copies []*domain.ProjectSecretGrant) error {
	return r.tx(ctx, func(tx *sql.Tx) error {
		res, err := tx.ExecContext(ctx, `UPDATE project_secrets SET owner=?, reason=?, commands=?, state=?, version=?, approval_id=?, sealed=?, sign_key=?, updated_at=?, expires_at=?
			WHERE id=? AND version=?`,
			s.Owner, s.Reason, jsonList(s.Commands), s.State, s.Version, s.ApprovalID, s.Sealed, s.SignKey, ms(s.UpdatedAt), ms(s.ExpiresAt), s.ID, old)
		if err != nil {
			return internal(err)
		}
		if n, _ := res.RowsAffected(); n == 0 {
			var have int
			if tx.QueryRowContext(ctx, `SELECT version FROM project_secrets WHERE id=?`, s.ID).Scan(&have) == nil {
				return domain.Errf(domain.CodeConflict, "%s was changed meanwhile; reload and enter it again", s.Name)
			}
			if err := createProjectSecret(ctx, tx, s); err != nil {
				return err
			}
		}
		if _, err := tx.ExecContext(ctx, `UPDATE project_secret_agents SET sealed='', once='[]' WHERE secret_id=?`, s.ID); err != nil {
			return internal(err)
		}
		return putProjectSecretCopies(ctx, tx, s.ID, s.Version, copies)
	})
}

func (r *ProjectSecretRepo) PutCopies(ctx context.Context, id string, version int, sealed, signKey string, copies []*domain.ProjectSecretGrant) error {
	return r.tx(ctx, func(tx *sql.Tx) error {
		// (an update either way: it takes the write lock before the check)
		res, err := tx.ExecContext(ctx, `UPDATE project_secrets SET sealed=CASE WHEN ?='' THEN sealed ELSE ? END, sign_key=CASE WHEN ?='' THEN sign_key ELSE ? END
			WHERE id=? AND version=? AND state='active'`, sealed, sealed, sealed, signKey, id, version)
		if err != nil {
			return internal(err)
		}
		if n, _ := res.RowsAffected(); n == 0 {
			return domain.Errf(domain.CodeConflict, "the secret was changed or revoked meanwhile")
		}
		return putProjectSecretCopies(ctx, tx, id, version, copies)
	})
}

func (r *ProjectSecretRepo) Revoke(ctx context.Context, s *domain.ProjectSecret) error {
	return r.tx(ctx, func(tx *sql.Tx) error {
		if _, err := tx.ExecContext(ctx, `UPDATE project_secrets SET state=?, approval_id='', sealed='', sign_key='', updated_at=? WHERE id=?`,
			domain.SecretRevoked, ms(s.UpdatedAt), s.ID); err != nil {
			return internal(err)
		}
		_, err := tx.ExecContext(ctx, `UPDATE project_secret_agents SET enc_key='', sealed='', once='[]' WHERE secret_id=?`, s.ID)
		return internal(err)
	})
}

const projectSecretGrantCols = `secret_id, agent, enc_key, version, sealed, sign_key, received, once, last_used_at, last_used`

func (r *ProjectSecretRepo) grants(ctx context.Context, q string, args ...any) ([]*domain.ProjectSecretGrant, error) {
	rows, err := r.db.QueryContext(ctx, q, args...)
	if err != nil {
		return nil, internal(err)
	}
	defer rows.Close()
	out := []*domain.ProjectSecretGrant{}
	for rows.Next() {
		var (
			g           domain.ProjectSecretGrant
			agent, once string
			used        int64
		)
		if err := rows.Scan(&g.SecretID, &agent, &g.Key, &g.Version, &g.Sealed, &g.SignKey, &g.Received, &once, &used, &g.LastUsed); err != nil {
			return nil, internal(err)
		}
		g.Agent, g.LastUsedAt = domain.AgentName(agent), fromMS(used)
		_ = json.Unmarshal([]byte(once), &g.Once)
		out = append(out, &g)
	}
	return out, internal(rows.Err())
}

func (r *ProjectSecretRepo) Grants(ctx context.Context, id string) ([]*domain.ProjectSecretGrant, error) {
	return r.grants(ctx, `SELECT `+projectSecretGrantCols+` FROM project_secret_agents WHERE secret_id=? ORDER BY agent`, id)
}

func (r *ProjectSecretRepo) GrantsOf(ctx context.Context, agent domain.AgentName) ([]*domain.ProjectSecretGrant, error) {
	return r.grants(ctx, `SELECT `+projectSecretGrantCols+` FROM project_secret_agents WHERE agent=? ORDER BY secret_id`, string(agent))
}

func (r *ProjectSecretRepo) Received(ctx context.Context, id string, agent domain.AgentName, version int) error {
	_, err := r.db.ExecContext(ctx, `UPDATE project_secret_agents SET received=?, sealed=CASE WHEN version<=? THEN '' ELSE sealed END WHERE secret_id=? AND agent=?`,
		version, version, id, string(agent))
	return internal(err)
}

func (r *ProjectSecretRepo) editOnce(ctx context.Context, id string, agent domain.AgentName, fn func([]string) []string) error {
	return r.tx(ctx, func(tx *sql.Tx) error {
		// (taking the write lock first, so two of these do not lose one)
		if _, err := tx.ExecContext(ctx, `UPDATE project_secret_agents SET once=once WHERE secret_id=? AND agent=?`, id, string(agent)); err != nil {
			return internal(err)
		}
		var raw string
		if err := tx.QueryRowContext(ctx, `SELECT once FROM project_secret_agents WHERE secret_id=? AND agent=?`, id, string(agent)).Scan(&raw); err != nil {
			if errors.Is(err, sql.ErrNoRows) {
				return domain.Errf(domain.CodeNotFound, "%s does not have this secret", agent)
			}
			return internal(err)
		}
		var list []string
		_ = json.Unmarshal([]byte(raw), &list)
		_, err := tx.ExecContext(ctx, `UPDATE project_secret_agents SET once=? WHERE secret_id=? AND agent=?`, jsonList(fn(list)), id, string(agent))
		return internal(err)
	})
}

func (r *ProjectSecretRepo) AllowOnce(ctx context.Context, id string, agent domain.AgentName, cmd string) error {
	return r.editOnce(ctx, id, agent, func(l []string) []string {
		if slices.Contains(l, cmd) {
			return l
		}
		return append(l, cmd)
	})
}

func (r *ProjectSecretRepo) Used(ctx context.Context, id string, agent domain.AgentName, cmd string, once bool, at time.Time) error {
	if once {
		if err := r.editOnce(ctx, id, agent, func(l []string) []string {
			return slices.DeleteFunc(l, func(v string) bool { return v == cmd })
		}); err != nil {
			return err
		}
	}
	_, err := r.db.ExecContext(ctx, `UPDATE project_secret_agents SET last_used_at=?, last_used=? WHERE secret_id=? AND agent=?`, ms(at), cmd, id, string(agent))
	return internal(err)
}
