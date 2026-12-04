package domain_test

import (
	"encoding/json"
	"reflect"
	"testing"

	"github.com/myco-ai/myco/internal/domain"
)

func TestWorkflowRetryScopeAndIndependentJoinState(t *testing.T) {
	d, err := domain.ParseWorkflowDef([]byte(`{"name":"retry","steps":[
 {"id":"split","agent":"a","prompt":"split","dispatch":"all"},
 {"id":"left","agent":"a","prompt":"left"},{"id":"right","agent":"a","prompt":"right"},
 {"id":"join","agent":"a","prompt":"join","join":"all"},{"id":"fallback","agent":"a","prompt":"fallback"}],
 "edges":[{"from":"split","to":"left"},{"from":"split","to":"right"},
 {"from":"left","to":"join"},{"from":"right","to":"join"},
 {"from":"right","to":"fallback","onError":true},{"from":"fallback","to":"right","maxIterations":1,"else":"$end"}]}`))
	if err != nil {
		t.Fatal(err)
	}
	scope := d.RetryScope("right")
	if !reflect.DeepEqual(scope, map[string]bool{"right": true, "fallback": true}) {
		t.Fatal(scope)
	}
	s := domain.RunState{StatusTracked: true, Blocked: map[string]string{"left": "left failed", "right": "right failed", "join": "join incomplete"},
		Joins: map[string][]string{"join": {"left", "right"}}, JoinIn: map[string]map[string]any{"join": {"left": "keep", "right": "stale"}}}
	s.PrepareRetry(d, "right")
	if !reflect.DeepEqual(s.Blocked, map[string]string{"left": "left failed", "join": "join incomplete"}) || !reflect.DeepEqual(s.Joins["join"], []string{"left"}) || s.JoinIn["join"]["left"] != "keep" || len(s.JoinIn["join"]) != 1 {
		t.Fatalf("independent facts changed: %+v", s)
	}
	s.PrepareRetry(d, "split")
	if len(s.Blocked) != 0 || len(s.Joins) != 0 || len(s.JoinIn) != 0 {
		t.Fatalf("ancestor retry retained replaced facts: %+v", s)
	}
	b, err := json.Marshal(s)
	if err != nil {
		t.Fatal(err)
	}
	var saved domain.RunState
	if err = json.Unmarshal(b, &saved); err != nil || !saved.StatusTracked {
		t.Fatalf("empty ledger lost its version: %s %v", b, err)
	}
	var old domain.RunState
	if err = json.Unmarshal([]byte(`{"joins":{"join":["left"]}}`), &old); err != nil || old.StatusTracked || old.Joins["join"][0] != "left" {
		t.Fatalf("old state incompatible: %+v %v", old, err)
	}
}

func TestWorkflowRetryCausalFactsKeepUnknownAndIndependentOrigins(t *testing.T) {
	d, err := domain.ParseWorkflowDef([]byte(`{"name":"causes","steps":[{"id":"a","agent":"a","prompt":"a"},{"id":"b","agent":"b","prompt":"b"},{"id":"h","agent":"h","prompt":"h"}],"edges":[{"from":"a","to":"b"},{"from":"a","to":"h","onError":true},{"from":"b","to":"h","onError":true}]}`))
	if err != nil {
		t.Fatal(err)
	}
	a := domain.WorkflowStepAttempt{ID: "rs_a", Step: "a", Attempt: 1}
	b := domain.WorkflowStepAttempt{ID: "rs_b", Step: "b", Attempt: 2}
	h := domain.WorkflowStepAttempt{ID: "rs_h", Step: "h", Attempt: 2}
	s := domain.RunState{Blocked: map[string]string{"h": "unknown old cause"}}
	s.RecordBlock("h", "a failed", []domain.WorkflowStepAttempt{h, a})
	s.RecordBlock("h", "b failed", []domain.WorkflowStepAttempt{h, b})
	s.PrepareRetry(d, "b")
	if len(s.BlockCauses["h"]) != 2 || s.Blocked["h"] != "a failed" {
		t.Fatalf("unknown/independent causes lost: %+v", s)
	}
	s.PrepareRetry(d, "a")
	if len(s.Blocked) != 0 {
		t.Fatalf("owned handler not reset: %+v", s)
	}
}

func TestWorkflowRetryKeepsSharedCancellationUntilItActuallyRuns(t *testing.T) {
	d, err := domain.ParseWorkflowDef([]byte(`{"name":"cancel-shared","steps":[{"id":"split","agent":"a","prompt":"split","dispatch":"all"},{"id":"left","agent":"a","prompt":"left"},{"id":"right","agent":"a","prompt":"right"},{"id":"shared","agent":"a","prompt":"shared"}],"edges":[{"from":"split","to":"left"},{"from":"split","to":"right"},{"from":"left","to":"shared"},{"from":"right","to":"shared"}]}`))
	if err != nil {
		t.Fatal(err)
	}
	s := domain.RunState{}
	ref := domain.WorkflowStepAttempt{ID: "rs_shared", Step: "shared", Attempt: 1}
	s.RecordBlock("shared", "incomplete", []domain.WorkflowStepAttempt{ref})
	s.PrepareRetry(d, "right")
	if s.Blocked["shared"] == "" {
		t.Fatal("shared cancelled sibling cleared before it ran")
	}
	s.ClearActivationBlocks(d, "shared", []domain.WorkflowStepAttempt{{ID: "rs_right", Step: "right", Attempt: 2}})
	if len(s.Blocked) != 0 {
		t.Fatalf("actually restarted shared node stayed blocked: %+v", s)
	}
}
