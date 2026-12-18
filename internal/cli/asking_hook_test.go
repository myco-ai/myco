package cli

import (
	"encoding/json"
	"os"
	"path/filepath"
	"strings"
	"testing"
)

func TestAskingHooksKeepOtherHooks(t *testing.T) {
	dir := t.TempDir()
	claude := filepath.Join(dir, "claude")
	if err := os.MkdirAll(claude, 0o700); err != nil {
		t.Fatal(err)
	}
	path := filepath.Join(claude, "settings.json")
	orig := `{"model":"opus","hooks":{"Stop":[{"hooks":[{"type":"command","command":"~/mine.sh"}]}],"PreToolUse":[{"matcher":"Bash","hooks":[{"type":"command","command":"guard"}]}]}}`
	if err := os.WriteFile(path, []byte(orig), 0o600); err != nil {
		t.Fatal(err)
	}
	getenv := func(k string) string {
		if k == "CLAUDE_CONFIG_DIR" {
			return claude
		}
		return ""
	}
	read := func() map[string]any {
		t.Helper()
		b, err := os.ReadFile(path)
		if err != nil {
			t.Fatal(err)
		}
		var doc map[string]any
		if err := json.Unmarshal(b, &doc); err != nil {
			t.Fatal(err)
		}
		return doc
	}
	res, err := askingHooksApply(dir, getenv, false, false, false)
	if err != nil || !res.Changed {
		t.Fatalf("install: %v %+v", err, res)
	}
	doc := read()
	b, _ := json.Marshal(doc)
	if doc["model"] != "opus" || !strings.Contains(string(b), "~/mine.sh") || !strings.Contains(string(b), `"guard"`) || strings.Count(string(b), askingHookArgs) != 4 {
		t.Fatalf("after install: %s", b)
	}
	if res, _ := askingHooksApply(dir, getenv, false, false, false); res.Changed {
		t.Fatal("installing again changed the file")
	}
	if _, err := askingHooksApply(dir, getenv, true, true, false); err != nil {
		t.Fatal(err)
	}
	b, _ = json.Marshal(read())
	if strings.Contains(string(b), askingHookArgs) || !strings.Contains(string(b), "~/mine.sh") || !strings.Contains(string(b), `"guard"`) || strings.Contains(string(b), "UserPromptSubmit") {
		t.Fatalf("after uninstall: %s", b)
	}
	// Not again on its own (myco join, inbox wait), only when asked.
	if res, _ := askingHooksApply(dir, getenv, false, false, false); res.Changed {
		t.Fatal("added again after --uninstall")
	}
	if res, _ := askingHooksApply(dir, getenv, false, true, false); !res.Changed {
		t.Fatal("--install did not add them back")
	}
}

func TestAskingHookAction(t *testing.T) {
	for _, tc := range []struct {
		p    askingHookPayload
		tool string
		ok   bool
	}{
		{askingHookPayload{Event: "PreToolUse", Tool: "AskUserQuestion"}, "AskUserQuestion", true},
		{askingHookPayload{Event: "PreToolUse", Tool: "ExitPlanMode"}, "ExitPlanMode", true},
		{askingHookPayload{Event: "PreToolUse", Tool: "Bash"}, "", false},
		{askingHookPayload{Event: "PostToolUse", Tool: "ExitPlanMode"}, "", true},
		{askingHookPayload{Event: "PostToolUse", Tool: "Read"}, "", false},
		{askingHookPayload{Event: "Stop"}, "", true},
		{askingHookPayload{Event: "UserPromptSubmit"}, "", true},
		{askingHookPayload{Event: "SessionStart"}, "", false},
	} {
		tool, ok := askingHookAction(tc.p)
		if tool != tc.tool || ok != tc.ok {
			t.Errorf("%+v: %q %v", tc.p, tool, ok)
		}
	}
}
