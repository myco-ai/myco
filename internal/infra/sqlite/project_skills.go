package sqlite

import (
	"context"
	"database/sql"
	"encoding/json"
	"errors"
	"github.com/myco-ai/myco/internal/domain"
)

const projectSkillsSchema = `CREATE TABLE IF NOT EXISTS project_skills (project TEXT PRIMARY KEY REFERENCES projects(id) ON DELETE CASCADE, generation INTEGER NOT NULL, document TEXT NOT NULL);`

type ProjectSkillRepo struct{ db *sql.DB }

func NewProjectSkillRepo(db *sql.DB) *ProjectSkillRepo { return &ProjectSkillRepo{db: db} }
func (r *ProjectSkillRepo) Get(ctx context.Context, project string) (*domain.ProjectSkillStore, error) {
	out := &domain.ProjectSkillStore{Skills: []domain.ProjectSkill{}, Maintainers: []string{}}
	var raw string
	err := r.db.QueryRowContext(ctx, `SELECT generation,document FROM project_skills WHERE project=?`, project).Scan(&out.Generation, &raw)
	if errors.Is(err, sql.ErrNoRows) {
		return out, nil
	}
	if err != nil {
		return nil, internal(err)
	}
	if err = json.Unmarshal([]byte(raw), out); err != nil {
		return nil, internal(err)
	}
	return out, nil
}
func (r *ProjectSkillRepo) Save(ctx context.Context, project string, v *domain.ProjectSkillStore, expected int64) error {
	b, err := json.Marshal(v)
	if err != nil {
		return internal(err)
	}
	var res sql.Result
	if expected == 0 {
		res, err = r.db.ExecContext(ctx, `INSERT INTO project_skills(project,generation,document) VALUES (?,1,?) ON CONFLICT(project) DO NOTHING`, project, string(b))
	} else {
		res, err = r.db.ExecContext(ctx, `UPDATE project_skills SET generation=generation+1,document=? WHERE project=? AND generation=?`, string(b), project, expected)
	}
	if err != nil {
		return internal(err)
	}
	n, err := res.RowsAffected()
	if err != nil {
		return internal(err)
	}
	if n != 1 {
		return domain.Errf(domain.CodeConflict, "project skills changed; reload before retrying")
	}
	v.Generation = expected + 1
	return nil
}
