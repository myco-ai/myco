package acp

import (
	"context"
	"errors"
	"strings"
	"testing"

	"github.com/myco-ai/myco/internal/harness"
)

func TestForkUsesDistinctSessionAndResumesCopy(t *testing.T) {
	f := newFake(t, "fork", harness.Options{Access: harness.AccessFull}, Spec{})
	dir := t.TempDir()
	res, err := f.run(context.Background(), harness.Request{Fork: true, SessionID: "S-source", Workdir: dir, Prompt: "copy task"})
	if err != nil || res.SessionID != "S-copy" {
		t.Fatalf("fork: %+v %v", res, err)
	}
	seen := f.seen(t)
	for _, want := range []string{`"sessionId":"S-source"`, `"cwd":`, `"mcpServers":`, "call session/fork", "prompt-session S-copy"} {
		if !strings.Contains(seen, want) {
			t.Fatalf("missing %q: %s", want, seen)
		}
	}
	for _, no := range []string{"call session/new", "call session/load", "call session/resume", "prompt-session S-source"} {
		if strings.Contains(seen, no) {
			t.Fatalf("source changed or fork lost: %s", seen)
		}
	}
	supported := false
	for _, event := range f.events {
		if event.Kind == "fork_support" && event.Status == "supported" {
			supported = true
		}
	}
	if !supported {
		t.Fatal("fork capability not reported")
	}
	res, err = f.run(context.Background(), harness.Request{SessionID: res.SessionID, Workdir: dir, Prompt: "continue copy"})
	if err != nil || res.SessionID != "S-copy" {
		t.Fatalf("resume copy: %+v %v", res, err)
	}
	if strings.Contains(f.seen(t), "prompt-session S-source") {
		t.Fatal("continued source instead of copy")
	}
}

func TestForkRefusalNeverPromptsOrFallsBack(t *testing.T) {
	for _, scenario := range []string{"ok", "fork-same", "fork-empty", "fork-error"} {
		t.Run(scenario, func(t *testing.T) {
			f := newFake(t, scenario, harness.Options{}, Spec{})
			res, err := f.run(context.Background(), harness.Request{Fork: true, SessionID: "S-source", Workdir: t.TempDir(), Prompt: "must not run"})
			if err == nil || res.SessionID != "" {
				t.Fatalf("unsafe fork: %+v %v", res, err)
			}
			if scenario == "ok" && !errors.Is(err, harness.ErrForkUnsupported) {
				t.Fatalf("unsupported: %v", err)
			}
			seen := f.seen(t)
			for _, no := range []string{"call session/prompt", "call session/new", "call session/load", "call session/resume"} {
				if strings.Contains(seen, no) {
					t.Fatalf("fallback after refusal: %s", seen)
				}
			}
		})
	}
}

func TestForkPreflightOnlyInitializes(t *testing.T) {
	for _, scenario := range []string{"ok", "fork"} {
		t.Run(scenario, func(t *testing.T) {
			f := newFake(t, scenario, harness.Options{}, Spec{})
			err := f.h.(harness.ForkChecker).CheckFork(context.Background(), harness.Request{Workdir: t.TempDir()})
			if (err == nil) != (scenario == "fork") {
				t.Fatalf("preflight: %v", err)
			}
			seen := f.seen(t)
			if !strings.Contains(seen, "call initialize") || strings.Contains(seen, "call session/") {
				t.Fatalf("preflight started work: %s", seen)
			}
		})
	}
}
