package sqlite

import (
	"context"
	"database/sql"
	"encoding/json"
	"errors"
	"github.com/myco-ai/myco/internal/domain"
	"time"
)

const mcpSchema = `CREATE TABLE IF NOT EXISTS mcp_definitions (scope TEXT PRIMARY KEY, definitions TEXT NOT NULL);
 CREATE TABLE IF NOT EXISTS mcp_status (agent TEXT NOT NULL REFERENCES agents(name) ON DELETE CASCADE, name TEXT NOT NULL, status TEXT NOT NULL, reason TEXT NOT NULL DEFAULT '', at INTEGER NOT NULL, PRIMARY KEY(agent,name));`

type MCPRepo struct{ db *sql.DB }

func NewMCPRepo(db *sql.DB) *MCPRepo { return &MCPRepo{db} }
func (r *MCPRepo) Get(ctx context.Context, scope string) (map[string]domain.MCPDefinition, error) {
	out := map[string]domain.MCPDefinition{}
	var raw string
	err := r.db.QueryRowContext(ctx, "SELECT definitions FROM mcp_definitions WHERE scope=?", scope).Scan(&raw)
	if errors.Is(err, sql.ErrNoRows) {
		return out, nil
	}
	if err != nil {
		return nil, err
	}
	err = json.Unmarshal([]byte(raw), &out)
	return out, err
}
func (r *MCPRepo) Put(ctx context.Context, scope string, v map[string]domain.MCPDefinition) error {
	raw, err := json.Marshal(v)
	if err != nil {
		return err
	}
	_, err = r.db.ExecContext(ctx, `INSERT INTO mcp_definitions(scope,definitions) VALUES (?,?) ON CONFLICT(scope) DO UPDATE SET definitions=excluded.definitions`, scope, string(raw))
	return err
}

func (r *MCPRepo) Report(ctx context.Context, agent string, states []domain.MCPConnectionStatus) error {
	tx, e := r.db.BeginTx(ctx, nil)
	if e != nil {
		return e
	}
	defer tx.Rollback()
	for _, st := range states {
		if _, e = tx.ExecContext(ctx, `INSERT INTO mcp_status(agent,name,status,reason,at) VALUES (?,?,?,?,?) ON CONFLICT(agent,name) DO UPDATE SET status=excluded.status,reason=excluded.reason,at=excluded.at`, agent, st.Name, st.Status, st.Reason, time.Now().UnixMilli()); e != nil {
			return e
		}
	}
	return tx.Commit()
}
func (r *MCPRepo) Status(ctx context.Context, machine string) ([]domain.MCPConnectionStatus, error) {
	rows, e := r.db.QueryContext(ctx, `SELECT s.name,s.status,s.reason FROM mcp_status s JOIN agents a ON a.name=s.agent JOIN machines m ON m.id=a.machine_id AND m.owner=a.owner WHERE a.machine_id=? AND s.at>? ORDER BY s.at DESC,s.agent,s.name`, machine, time.Now().Add(-5*time.Minute).UnixMilli())
	if e != nil {
		return nil, e
	}
	defer rows.Close()
	out := []domain.MCPConnectionStatus{}
	seen := map[string]bool{}
	for rows.Next() {
		var st domain.MCPConnectionStatus
		if e = rows.Scan(&st.Name, &st.Status, &st.Reason); e != nil {
			return nil, e
		}
		if !seen[st.Name] {
			seen[st.Name] = true
			out = append(out, st)
		}
	}
	return out, rows.Err()
}
