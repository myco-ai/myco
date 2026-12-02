package sqlite

import (
	"context"
	"database/sql"
	"log/slog"

	"github.com/myco-ai/myco/internal/domain"
)

const identityNameConflictMarker = "identity_name_conflict"

// Triggers serialize the cross-table check with the write, even across
// connections or invitation transactions. They do not rewrite or validate old
// rows; unrelated updates to legacy collisions remain possible.
const identityNamesSchema = `
CREATE TRIGGER IF NOT EXISTS agent_member_name_insert BEFORE INSERT ON agents
WHEN EXISTS (SELECT 1 FROM members WHERE name = NEW.name COLLATE NOCASE)
BEGIN SELECT RAISE(ABORT, 'identity_name_conflict'); END;
CREATE TRIGGER IF NOT EXISTS agent_member_name_update BEFORE UPDATE OF name ON agents
WHEN NEW.name <> OLD.name AND EXISTS (SELECT 1 FROM members WHERE name = NEW.name COLLATE NOCASE)
BEGIN SELECT RAISE(ABORT, 'identity_name_conflict'); END;
CREATE TRIGGER IF NOT EXISTS alias_member_name_insert BEFORE INSERT ON aliases
WHEN EXISTS (SELECT 1 FROM members WHERE name = NEW.name COLLATE NOCASE)
BEGIN SELECT RAISE(ABORT, 'identity_name_conflict'); END;
CREATE TRIGGER IF NOT EXISTS alias_member_name_update BEFORE UPDATE OF name ON aliases
WHEN NEW.name <> OLD.name AND EXISTS (SELECT 1 FROM members WHERE name = NEW.name COLLATE NOCASE)
BEGIN SELECT RAISE(ABORT, 'identity_name_conflict'); END;
CREATE TRIGGER IF NOT EXISTS member_agent_name_insert BEFORE INSERT ON members
WHEN EXISTS (SELECT 1 FROM agents WHERE name = NEW.name COLLATE NOCASE)
  OR EXISTS (SELECT 1 FROM aliases WHERE name = NEW.name COLLATE NOCASE)
BEGIN SELECT RAISE(ABORT, 'identity_name_conflict'); END;
CREATE TRIGGER IF NOT EXISTS member_agent_name_update BEFORE UPDATE OF name ON members
WHEN NEW.name <> OLD.name AND (EXISTS (SELECT 1 FROM agents WHERE name = NEW.name COLLATE NOCASE)
  OR EXISTS (SELECT 1 FROM aliases WHERE name = NEW.name COLLATE NOCASE))
BEGIN SELECT RAISE(ABORT, 'identity_name_conflict'); END;
`

func (r *AgentRepo) CheckName(ctx context.Context, name domain.AgentName) error {
	return checkIdentityName(ctx, r.db, `SELECT EXISTS (SELECT 1 FROM members WHERE name=? COLLATE NOCASE)`, name)
}

func (r *MemberRepo) CheckName(ctx context.Context, name string) error {
	return checkIdentityName(ctx, r.db, `SELECT EXISTS (SELECT 1 FROM agents WHERE name=? COLLATE NOCASE)
		OR EXISTS (SELECT 1 FROM aliases WHERE name=? COLLATE NOCASE)`, name, name)
}

func checkIdentityName(ctx context.Context, db *sql.DB, query string, args ...any) error {
	var taken bool
	if err := db.QueryRowContext(ctx, query, args...).Scan(&taken); err != nil {
		return internal(err)
	}
	if taken {
		return domain.IdentityNameConflict()
	}
	return nil
}

// WarnIdentityNameCollisions reports legacy ambiguity without changing data or
// preventing a hub from starting. Removed members still reserve their names.
func WarnIdentityNameCollisions(ctx context.Context, db *sql.DB, log *slog.Logger) {
	if log == nil {
		return
	}
	rows, err := db.QueryContext(ctx, `SELECT m.name, a.name, 'agent' FROM members m JOIN agents a ON m.name=a.name COLLATE NOCASE
		UNION ALL SELECT m.name, a.name, 'alias' FROM members m JOIN aliases a ON m.name=a.name COLLATE NOCASE
		ORDER BY 1, 3, 2`)
	if err != nil {
		log.Warn("could not check identity name collisions", "error", err)
		return
	}
	defer rows.Close()
	for rows.Next() {
		var member, name, kind string
		if err := rows.Scan(&member, &name, &kind); err != nil {
			log.Warn("could not read identity name collision", "error", err)
			return
		}
		log.Warn("member name collides with agent identity; plain audit names are ambiguous", "member", member, "kind", kind, "name", name,
			"suggestion", "rename the member or remove the conflicting agent/alias before trusting plain writer names")
	}
	if err := rows.Err(); err != nil {
		log.Warn("could not finish identity name collision check", "error", err)
	}
}
