package template

import (
	"context"
	"errors"
	"strings"
	"testing"

	"github.com/myco-ai/myco/internal/harness"
)

func TestNativeForkNeverUsesResumeOrSourceAsResult(t *testing.T) {
	for _, sid := range []string{"copy-id", "source-id", ""} {
		t.Run("result-"+sid, func(t *testing.T) {
			bin, args := fakeCLI(t, `{"type":"session","id":"`+sid+`"}`)
			spec := piSpec
			spec.Binary = bin
			spec.ForkArgs = []string{"-p", "--mode", "json", "--fork", "{session}", "{prompt}"}
			h, err := Build("pi", spec, harness.Options{})
			if err != nil {
				t.Fatal(err)
			}
			if _, ok := h.(harness.Forker); !ok {
				t.Fatal("missing capability")
			}
			res, err := h.Run(context.Background(), harness.Request{Fork: true, SessionID: "source-id", Prompt: "task"})
			if (err == nil) != (sid == "copy-id") {
				t.Fatalf("result: %+v %v", res, err)
			}
			if err != nil && res.SessionID != "" {
				t.Fatalf("unsafe error binding: %+v", res)
			}
			got := strings.Join(readArgs(t, args), " ")
			if !strings.Contains(got, "--fork source-id") || strings.Contains(got, "--session") {
				t.Fatalf("unsafe argv: %s", got)
			}
		})
	}
}
func TestTemplateWithoutForkArgsRefuses(t *testing.T) {
	bin, _ := fakeCLI(t, "")
	spec := piSpec
	spec.Binary = bin
	h, _ := Build("custom", spec, harness.Options{})
	if _, ok := h.(harness.Forker); ok {
		t.Fatal("resume is not a fork")
	}
	_, err := h.Run(context.Background(), harness.Request{Fork: true, SessionID: "source"})
	if !errors.Is(err, harness.ErrForkUnsupported) {
		t.Fatalf("got %v", err)
	}
}
func TestPiForkPreflightChecksInstalledFlag(t *testing.T) {
	for _, help := range []string{"--session ID", "--session ID --fork ID"} {
		t.Run(help, func(t *testing.T) {
			bin, _ := fakeCLI(t, help)
			spec := piSpec
			spec.Binary = bin
			spec.ForkArgs = []string{"--fork", "{session}"}
			h, _ := Build("pi", spec, harness.Options{})
			err := h.(harness.ForkChecker).CheckFork(context.Background(), harness.Request{})
			if (err == nil) != strings.Contains(help, "--fork") {
				t.Fatalf("preflight: %v", err)
			}
		})
	}
}
