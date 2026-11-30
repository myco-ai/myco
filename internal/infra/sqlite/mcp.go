package sqlite

import (
	"context"
	"database/sql"
	"encoding/json"
	"errors"
	"github.com/myco-ai/myco/internal/domain"
)

const mcpSchema = `CREATE TABLE IF NOT EXISTS mcp_definitions (scope TEXT PRIMARY KEY, definitions TEXT NOT NULL);`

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
