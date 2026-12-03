package sqlite_test

import (
	"context"
	"path/filepath"
	"testing"

	"github.com/myco-ai/myco/internal/domain"
	"github.com/myco-ai/myco/internal/infra/sqlite"
)

func TestWorkflowCancellationReasonMigration(t *testing.T) {
	path := filepath.Join(t.TempDir(), "hub.db")
	db, err := sqlite.Open(path)
	if err != nil {
		t.Fatal(err)
	}
	// Model the old database schema without rewriting old attempt data.
	_, err = db.Exec(`INSERT INTO run_steps (id,run_id,step_id,kind,attempt,status,target,message_id,input,output,summary,error,retries,bounced,started_at,ended_at,due_at)
 VALUES ('rs_legacy','run_old','notes','agent',1,'cancelled','','','','','','运行结束了',0,0,0,0,0)`)
	if err == nil {
		_, err = db.Exec(`ALTER TABLE run_steps DROP COLUMN cancel_reason`)
	}
	if closeErr := db.Close(); err == nil {
		err = closeErr
	}
	if err != nil {
		t.Fatal(err)
	}
	for range 2 {
		db, err = sqlite.Open(path)
		if err != nil {
			t.Fatal(err)
		}
		repo := sqlite.NewWorkflowRepo(db)
		steps, err := repo.Steps(context.Background(), "run_old")
		if err != nil || len(steps) != 1 || steps[0].CancelReason != "" {
			db.Close()
			t.Fatalf("legacy reason inferred: %+v %v", steps, err)
		}
		step := &domain.RunStep{ID: "rs_new", RunID: "run_new", StepID: "notes", Status: domain.StepCancelled, CancelReason: domain.StepCancelRunEnded}
		if err := repo.SaveStep(context.Background(), step); err != nil {
			db.Close()
			t.Fatal(err)
		}
		got, err := repo.Steps(context.Background(), "run_new")
		if err != nil || len(got) != 1 || got[0].CancelReason != domain.StepCancelRunEnded {
			db.Close()
			t.Fatalf("reason not persisted: %+v %v", got, err)
		}
		if err := db.Close(); err != nil {
			t.Fatal(err)
		}
	}
}
