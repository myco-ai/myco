package cli

import (
	"encoding/json"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/myco-ai/myco/internal/config"
	"github.com/myco-ai/myco/internal/runner"
)

func TestRunnerEstimateLocalFixtureAndFlags(t *testing.T) {
	home := t.TempDir()
	t.Setenv("HOME", home)
	t.Setenv("CODEX_HOME", filepath.Join(home, "codex"))
	t.Setenv("CLAUDE_CONFIG_DIR", filepath.Join(home, "claude"))
	dir := filepath.Join(home, "codex", "sessions", "2026", "12", "21")
	if err := os.MkdirAll(dir, 0700); err != nil {
		t.Fatal(err)
	}
	path := filepath.Join(dir, "rollout-fixture-session.jsonl")
	body := `{"type":"event_msg","payload":{"type":"token_count","info":{"total_token_usage":{"input_tokens":9999999},"last_token_usage":{"input_tokens":150000,"cached_input_tokens":145000}}}}` + "\n"
	if err := os.WriteFile(path, []byte(body), 0600); err != nil {
		t.Fatal(err)
	}
	old := time.Now().Add(-2 * time.Hour)
	if err := os.Chtimes(path, old, old); err != nil {
		t.Fatal(err)
	}
	cfgPath := filepath.Join(home, "profile.yaml")
	if err := config.Save(cfgPath, &config.Config{Harness: "codex", SessionID: "session", Runner: config.Runner{ResumeWarningIdle: "90m"}}); err != nil {
		t.Fatal(err)
	}
	cli := &harnessT{t, map[string]string{"MYCO_CONFIG": cfgPath, "HOME": home}}
	code, out, stderr := cli.run("runner", "estimate")
	if code != 0 {
		t.Fatalf("estimate: %d %s", code, stderr)
	}
	var e runner.ResumeEstimate
	if err := json.Unmarshal([]byte(out), &e); err != nil || !e.Known || !e.Warn || e.ContextInputTokens != 150000 || e.WarningIdleSeconds != 5400 {
		t.Fatalf("output %s: %v", out, err)
	}
	if strings.Contains(out, home) || strings.Contains(out, "9999999") {
		t.Fatal("leaked path or accumulated usage", out)
	}
	code, out, stderr = cli.run("runner", "estimate", "--resume-warning-tokens", "0", "--format", "json")
	if code != 0 {
		t.Fatal(stderr)
	}
	if err := json.Unmarshal([]byte(out), &e); err != nil || e.Warn || e.WarningTokens != 0 {
		t.Fatal(out, err)
	}
	code, out, stderr = cli.run("runner", "estimate", "--resume-warning-idle", "3h", "--format", "text")
	if code != 0 || !strings.Contains(out, "150000") || !strings.Contains(out, "quota impact are unknown") {
		t.Fatal(code, out, stderr)
	}
	code, out, stderr = cli.run("runner", "estimate", "--session", "missing")
	if code != 0 {
		t.Fatal(stderr)
	}
	var unknown runner.ResumeEstimate
	if err := json.Unmarshal([]byte(out), &unknown); err != nil || unknown.Known || unknown.Warn {
		t.Fatal(out, err)
	}
	claudeDir := filepath.Join(home, "claude", "projects", "fixture")
	if err := os.MkdirAll(claudeDir, 0700); err != nil {
		t.Fatal(err)
	}
	claudePath := filepath.Join(claudeDir, "claude-demo.jsonl")
	if err := os.WriteFile(claudePath, []byte(`{"type":"assistant","message":{"id":"call","usage":{"input_tokens":10,"cache_read_input_tokens":140000,"cache_creation_input_tokens":20000}}}`+"\n"), 0600); err != nil {
		t.Fatal(err)
	}
	if err := os.Chtimes(claudePath, old, old); err != nil {
		t.Fatal(err)
	}
	code, out, stderr = cli.run("runner", "estimate", "--harness", "claude", "--session", "claude-demo")
	if code != 0 {
		t.Fatal(stderr)
	}
	var claudeEstimate runner.ResumeEstimate
	if err := json.Unmarshal([]byte(out), &claudeEstimate); err != nil || !claudeEstimate.Warn || claudeEstimate.ContextInputTokens != 160010 || claudeEstimate.Source != "claude_assistant_usage" {
		t.Fatal(out, err)
	}
	for _, args := range [][]string{{"--resume-warning-idle", "0s"}, {"--resume-warning-tokens", "-1"}} {
		code, _, stderr = cli.run(append([]string{"runner", "estimate"}, args...)...)
		if code != ExitUsage || !strings.Contains(stderr, "invalid_config") {
			t.Fatal(code, stderr)
		}
	}
}

func TestResumeWarningConfigPrecedenceAndRoundTrip(t *testing.T) {
	zero, custom := int64(0), int64(120000)
	cfg := &config.Config{Runner: config.Runner{ResumeWarningTokens: &zero, ResumeWarningIdle: "2h"}}
	path := filepath.Join(t.TempDir(), "profile.yaml")
	if err := config.Save(path, cfg); err != nil {
		t.Fatal(err)
	}
	read, err := config.Load(path)
	if err != nil {
		t.Fatal(err)
	}
	got, err := resumeWarningConfig(read.Runner, nil, "")
	if err != nil || got.Tokens == nil || *got.Tokens != 0 || got.Idle != 2*time.Hour {
		t.Fatal(got, err)
	}
	got, err = resumeWarningConfig(read.Runner, &custom, "3h")
	if err != nil || *got.Tokens != 120000 || got.Idle != 3*time.Hour {
		t.Fatal(got, err)
	}
	if _, err := resumeWarningConfig(config.Runner{ResumeWarningIdle: "not a duration"}, nil, ""); err == nil {
		t.Fatal("invalid profile accepted")
	}
}
