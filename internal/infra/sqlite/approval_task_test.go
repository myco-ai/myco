package sqlite

import (
	"context"
	"github.com/myco-ai/myco/internal/domain"
	"path/filepath"
	"testing"
	"time"
)

func TestApprovalTaskMigrationPreservesLegacyRequest(t *testing.T) {
	ctx := context.Background()
	path := filepath.Join(t.TempDir(), "legacy.db")
	db, err := Open(path)
	if err != nil {
		t.Fatal(err)
	}
	ap := &domain.Approval{ID: "apr_old", Owner: "owner", Agent: "worker", What: "Approve the action", Status: domain.ApprovalPending, CreatedAt: time.Now()}
	if err = NewApprovalRepo(db).Create(ctx, ap); err != nil {
		t.Fatal(err)
	}
	// Remove only this release's additive column to recreate the prior schema.
	for _, q := range []string{`DROP INDEX idx_approvals_waiting_task`, `ALTER TABLE approvals DROP COLUMN task_id`} {
		if _, err = db.Exec(q); err != nil {
			t.Fatal(err)
		}
	}
	if err = db.Close(); err != nil {
		t.Fatal(err)
	}
	db, err = Open(path)
	if err != nil {
		t.Fatal(err)
	}
	defer db.Close()
	got, err := NewApprovalRepo(db).Get(ctx, ap.ID)
	if err != nil || got.TaskID != "" || got.What != ap.What || got.Status != ap.Status {
		t.Fatalf("legacy approval: %+v %v", got, err)
	}
	ap.ID = "apr_new"
	ap.TaskID = "msg_task"
	if err = NewApprovalRepo(db).Create(ctx, ap); err != nil {
		t.Fatal(err)
	}
	got, err = NewApprovalRepo(db).Get(ctx, ap.ID)
	if err != nil || got.TaskID != ap.TaskID {
		t.Fatalf("new approval link: %+v %v", got, err)
	}
}
