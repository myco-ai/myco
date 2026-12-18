package cli

import (
	"testing"

	"github.com/myco-ai/myco/internal/api"
)

func TestCheckSpawnChoice(t *testing.T) {
	info := &api.MachineInfo{AIs: []api.MachineAI{
		{CLI: "codex", State: "ready", Models: []api.RuntimeModel{{ID: "gpt-6", Efforts: []string{"low", "high"}}}},
		{CLI: "claude", State: "ready", Models: []api.RuntimeModel{{ID: "opus"}, {ID: "sonnet"}}},
		{CLI: "gemini", State: "ready"},
		{CLI: "pi", State: "missing"},
	}}
	for _, tc := range []struct {
		cli, model, effort string
		ok                 bool
	}{
		{"codex", "gpt-6", "high", true},
		{"codex", "gpt-6", "xhigh", false}, // the model does not take it
		{"codex", "o9", "", false},
		{"claude", "opus", "", true},
		{"claude", "claude-opus-4-1", "", true},
		{"claude", "opus[1m]", "", true},
		{"claude", "default", "", true},
		{"claude", "gpt-6", "", false},
		{"gemini", "anything", "", true}, // no list: any name
		{"pi", "x", "", true},            // not installed: the machine says so itself
	} {
		err := checkSpawnChoice(info, "box", tc.cli, tc.model, tc.effort)
		if (err == nil) != tc.ok {
			t.Errorf("%s %s %s: %v", tc.cli, tc.model, tc.effort, err)
		}
	}
	if checkSpawnEffort("claude", "max") != nil || checkSpawnEffort("claude", "minimal") == nil || checkSpawnEffort("pi", "high") == nil || checkSpawnEffort("pi", "") != nil {
		t.Fatal("checkSpawnEffort")
	}
}
