package sqlite_test

import (
	"context"
	"reflect"
	"testing"

	"github.com/myco-ai/myco/internal/domain"
	"github.com/myco-ai/myco/internal/infra/sqlite"
)

func TestWorkflowFailureCauseRoundTripAndLegacyJSON(t *testing.T) {
	db := openMem(t)
	repo := sqlite.NewWorkflowRepo(db)
	ctx := context.Background()
	b := domain.WorkflowStepAttempt{ID: "rs_b", Step: "b", Attempt: 2}
	h := domain.WorkflowStepAttempt{ID: "rs_h", Step: "h", Attempt: 2}
	state := domain.RunState{StatusTracked: true, Blocked: map[string]string{"h": "reported failure"},
		BlockCauses: map[string][]domain.WorkflowBlockCause{"h": {{Reason: "reported failure", Path: []domain.WorkflowStepAttempt{h, b}}}},
		StepParents: map[string][]domain.WorkflowStepAttempt{"rs_h": {b}},
		JoinParents: map[string]map[string]domain.WorkflowStepAttempt{"join": {"b": b}}}
	run := &domain.WorkflowRun{ID: "run_cause", WorkflowID: "workflow", Name: "cause", Version: 1, Status: domain.FlowFailed, State: state}
	if err := repo.CreateRun(ctx, run); err != nil {
		t.Fatal(err)
	}
	got, err := repo.GetRun(ctx, run.ID)
	if err != nil || !reflect.DeepEqual(got.State, state) {
		t.Fatalf("cause lost in sqlite JSON: %+v %v", got, err)
	}
	d, err := domain.ParseWorkflowDef([]byte(`{"name":"cause","steps":[{"id":"a","agent":"a","prompt":"a"},{"id":"b","agent":"b","prompt":"b"},{"id":"h","agent":"h","prompt":"h"}],"edges":[{"from":"a","to":"b"},{"from":"a","to":"h","onError":true},{"from":"b","to":"h","onError":true}]}`))
	if err != nil {
		t.Fatal(err)
	}
	got.State.PrepareRetry(d, "b")
	if len(got.State.Blocked) != 0 {
		t.Fatalf("persisted cause could not be repaired: %+v", got.State)
	}
	legacy := `{"status_tracked":true,"blocked":{"h":"old failure"}}`
	if _, err := db.Exec(`UPDATE workflow_runs SET state=? WHERE id=?`, legacy, run.ID); err != nil {
		t.Fatal(err)
	}
	got, err = repo.GetRun(ctx, run.ID)
	if err != nil {
		t.Fatal(err)
	}
	got.State.PrepareRetry(d, "b")
	if got.State.Blocked["h"] != "old failure" || got.State.BlockCauses != nil {
		t.Fatalf("old JSON cause inferred: %+v", got.State)
	}
}
