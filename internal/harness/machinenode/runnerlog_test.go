package machinenode

import (
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/myco-ai/myco/internal/api"
	"github.com/myco-ai/myco/internal/harness"
)

func TestReadLogTailKeepsTheLastLinesMasked(t *testing.T) {
	path := filepath.Join(t.TempDir(), "runner.log")
	var b strings.Builder
	for i := 0; i < api.MaxLogLines+50; i++ {
		b.WriteString("line\n")
	}
	b.WriteString("connect https://alice:hunter2@hub.example.com token=abcdefgh12345678\n")
	b.WriteString("last\n")
	if err := os.WriteFile(path, []byte(b.String()), 0o600); err != nil {
		t.Fatal(err)
	}
	out, err := readLogTail(path, api.MaxLogLines)
	if err != nil {
		t.Fatal(err)
	}
	if len(out.Lines) != api.MaxLogLines || !out.Truncated {
		t.Fatalf("want %d lines, truncated; got %d, %v", api.MaxLogLines, len(out.Lines), out.Truncated)
	}
	if out.Lines[len(out.Lines)-1] != "last" {
		t.Fatalf("the newest line must come last: %q", out.Lines[len(out.Lines)-1])
	}
	secret := out.Lines[len(out.Lines)-2]
	if strings.Contains(secret, "hunter2") || strings.Contains(secret, "abcdefgh12345678") {
		t.Fatalf("secrets must be masked: %q", secret)
	}
}

func TestReadLogTailOfAHugeLogReadsOnlyItsEnd(t *testing.T) {
	path := filepath.Join(t.TempDir(), "runner.log")
	long := strings.Repeat("x", 2000)
	var b strings.Builder
	for b.Len() < 3*logTailBytes {
		b.WriteString(long + "\n")
	}
	b.WriteString("end\n")
	if err := os.WriteFile(path, []byte(b.String()), 0o600); err != nil {
		t.Fatal(err)
	}
	out, err := readLogTail(path, api.MaxLogLines)
	if err != nil {
		t.Fatal(err)
	}
	if !out.Truncated || out.Lines[len(out.Lines)-1] != "end" {
		t.Fatalf("want the end, truncated; got %d lines, %v", len(out.Lines), out.Truncated)
	}
	for _, l := range out.Lines {
		if len(l) > maxLogLine+len("…") {
			t.Fatalf("a long line must be cut: %d bytes", len(l))
		}
	}
}

func TestRunnerLogIsForTheOwnerOnly(t *testing.T) {
	n := &Node{Deps: Deps{RunnerLog: func() string { return filepath.Join(t.TempDir(), "runner.log") }}}
	res := n.runnerLog(t.Context(), harness.Request{From: "someone"})
	if !res.Denied || res.Log != nil {
		t.Fatal("a sender other than the hub's administrator must be refused")
	}
}
