package sqlite

import (
	"context"
	"database/sql"
	"github.com/myco-ai/myco/internal/domain"
)

type TaskWaitingRepo struct{ db *sql.DB }

func NewTaskWaitingRepo(db *sql.DB) *TaskWaitingRepo { return &TaskWaitingRepo{db: db} }

// One snapshot: no per-task message/approval lookups and no raw approval bodies.
func (r *TaskWaitingRepo) ListWaiting(ctx context.Context, f domain.TaskWaitingFilter) ([]domain.TaskWaitingRecord, error) {
	const taskAgent = `m.id,m.thread_id,m.project,m.from_agent,m.to_agent,
 COALESCE(a.owner,''),COALESCE(a.display_name,''),COALESCE(a.machine_id,''),
 COALESCE(a.harness,''),COALESCE(a.session_id,''),COALESCE(a.environment,''),COALESCE(a.workdir,'')`
	const live = `m.type='task' AND m.status IN ('queued','delivered','acked','held')`
	q := `SELECT * FROM (
 SELECT 'question' AS kind,q.id AS wait_id,q.body AS summary,q.created_at AS since,'' AS approval_id,'' AS secret_id,` + taskAgent + `
 FROM messages m JOIN messages q ON q.id=m.asking AND q.type='progress' AND q.ask=1 AND q.reply_to=m.id AND q.from_agent=m.to_agent AND q.to_agent=m.from_agent
 LEFT JOIN agents a ON a.name=m.to_agent
 WHERE ` + live + ` AND m.project=? AND ((?!='' AND m.task_sender_member=?) OR (?='' AND m.from_agent=?))
 AND (?='' OR m.from_agent=? OR m.to_agent=?)
 UNION ALL
 SELECT CASE WHEN ap.kind IN ('secret_request','project_secret_request') THEN 'secret' ELSE 'approval' END,ap.id,ap.what,ap.created_at,ap.id,
 CASE WHEN ap.kind IN ('secret_request','project_secret_request') AND json_valid(ap.payload) THEN COALESCE(json_extract(ap.payload,'$.secret_id'),'') ELSE '' END,` + taskAgent + `
 FROM approvals ap JOIN messages m ON m.id=ap.task_id AND ap.agent=m.to_agent
 LEFT JOIN agents a ON a.name=m.to_agent
 WHERE ` + live + ` AND m.project=? AND ?!='' AND ap.owner=? AND ap.status='pending' AND ap.created_at>=?
 AND (?='' OR ap.agent=?)
 AND (ap.kind!='secret_request' OR EXISTS(SELECT 1 FROM secrets sec WHERE sec.id=CASE WHEN json_valid(ap.payload) THEN json_extract(ap.payload,'$.secret_id') ELSE '' END AND sec.approval_id=ap.id AND sec.agent=ap.agent AND sec.owner=ap.owner AND sec.state IN ('pending','active')))
 AND (ap.kind!='project_secret_request' OR EXISTS(SELECT 1 FROM project_secrets ps WHERE ps.id=CASE WHEN json_valid(ap.payload) THEN json_extract(ap.payload,'$.secret_id') ELSE '' END AND ps.approval_id=ap.id AND ps.state IN ('pending','active')))
 ) ORDER BY since,kind,wait_id LIMIT ?`
	args := []any{f.Project, f.MemberID, f.MemberID, f.MemberID, f.Address, f.AgentScope, f.AgentScope, f.AgentScope,
		f.Project, f.MemberID, f.MemberID, ms(f.Now.Add(-domain.ApprovalTTL)), f.AgentScope, f.AgentScope, f.Limit}
	rows, err := r.db.QueryContext(ctx, q, args...)
	if err != nil {
		return nil, internal(err)
	}
	defer rows.Close()
	out := []domain.TaskWaitingRecord{}
	for rows.Next() {
		var v domain.TaskWaitingRecord
		var since int64
		if err := rows.Scan(&v.Kind, &v.ID, &v.Summary, &since, &v.ApprovalID, &v.SecretID, &v.TaskID, &v.ThreadID, &v.Project, &v.From, &v.To,
			&v.AgentOwner, &v.DisplayName, &v.MachineID, &v.Binding.Harness, &v.Binding.SessionID, &v.Binding.Environment, &v.Binding.Workdir); err != nil {
			return nil, internal(err)
		}
		v.Since = fromMS(since)
		out = append(out, v)
	}
	return out, internal(rows.Err())
}
