package sqlite_test

import (
	"context"
	"path/filepath"
	"strings"
	"testing"

	"github.com/myco-ai/myco/internal/domain"
	"github.com/myco-ai/myco/internal/infra/sqlite"
)

func TestWorkflowRecoveryMigrationAndPendingIndex(t *testing.T) {
	path := filepath.Join(t.TempDir(), "hub.db")
	db, err := sqlite.Open(path)
	if err != nil {
		t.Fatal(err)
	}
	// Simulate the schema before dispatch checkpoints were introduced.
	if _, err := db.Exec(`DROP INDEX idx_workflow_runs_dispatch`); err != nil {
		t.Fatal(err)
	}
	if _, err := db.Exec(`ALTER TABLE workflow_runs DROP COLUMN dispatch_pending`); err != nil {
		t.Fatal(err)
	}
	db.Close()
	db, err = sqlite.Open(path)
	if err != nil {
		t.Fatal(err)
	}
	defer db.Close()
	repo := sqlite.NewWorkflowRepo(db)
	for _, run := range []*domain.WorkflowRun{
		{ID: "active", Status: domain.FlowRunning},
		{ID: "complete", Status: domain.FlowSucceeded},
		{ID: "pending-stop", Status: domain.FlowCancelled, State: domain.RunState{Pending: []domain.WorkflowDispatch{{Key: "intent", StepRunID: "step", TaskID: "task"}}}},
	} {
		if err := repo.CreateRun(context.Background(), run); err != nil {
			t.Fatal(err)
		}
	}
	runs, err := repo.ListRuns(context.Background(), domain.RunFilter{Recoverable: true})
	if err != nil || len(runs) != 2 {
		t.Fatalf("recoverable runs: %+v %v", runs, err)
	}
	for _, run := range runs {
		if run.ID == "pending-stop" {
			run.State.Pending = nil
			if err := repo.SaveProgress(context.Background(), run, nil); err != nil {
				t.Fatal(err)
			}
		}
	}
	runs, err = repo.ListRuns(context.Background(), domain.RunFilter{Recoverable: true})
	if err != nil || len(runs) != 1 || runs[0].ID != "active" {
		t.Fatalf("drained stop still scheduled: %+v %v", runs, err)
	}
	rows, err := db.Query(`EXPLAIN QUERY PLAN SELECT id FROM workflow_runs WHERE id IN
 (SELECT id FROM workflow_runs WHERE status IN ('running', 'waiting')
 UNION SELECT id FROM workflow_runs WHERE dispatch_pending=1)`)
	if err != nil {
		t.Fatal(err)
	}
	defer rows.Close()
	var plan string
	for rows.Next() {
		var id, parent, unused int
		var detail string
		if err := rows.Scan(&id, &parent, &unused, &detail); err != nil {
			t.Fatal(err)
		}
		plan += detail + "\n"
	}
	if err := rows.Err(); err != nil {
		t.Fatal(err)
	}
	if !strings.Contains(plan, "idx_workflow_runs_active") || !strings.Contains(plan, "idx_workflow_runs_dispatch") || strings.Contains(plan, "SCAN workflow_runs") {
		t.Fatalf("recovery would scan workflow history: %s", plan)
	}
}
