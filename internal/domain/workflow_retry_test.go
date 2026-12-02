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
