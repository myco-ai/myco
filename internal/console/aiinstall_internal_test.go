package console

import (
	"context"
	"errors"
	"strings"
	"testing"
	"time"
)

func TestInstallAIRunsOurCommandAndReportsProgress(t *testing.T) {
	release := make(chan struct{})
	var ran string
	old := aiInstallRun
	t.Cleanup(func() { aiInstallRun = old })
	aiInstallRun = func(ctx context.Context, l *Local, command string, out *jobWriter) error {
		ran = command
		_, _ = out.Write([]byte("\x1b[32mdownloading\x1b[0m 10%\r50%\r100%\ninstalled claude 2.1.3\n"))
		<-release
		return nil
	}
	l := &Local{Home: t.TempDir(), Dirs: []string{}}
	st, err := l.InstallAI("claude")
	if err != nil || st.State != "running" || st.Command == "" || st.StartedAt == nil {
		t.Fatalf("start: %+v %v", st, err)
	}
	// Asked again while it runs: the same install, not a second one.
	if again, err := l.InstallAI("claude"); err != nil || again.State != "running" || !again.StartedAt.Equal(*st.StartedAt) {
		t.Fatalf("again: %+v %v", again, err)
	}
	close(release)
	deadline := time.Now().Add(5 * time.Second)
	for l.AIInstallStatus("claude").State == "running" && time.Now().Before(deadline) {
		time.Sleep(10 * time.Millisecond)
	}
	done := l.AIInstallStatus("claude")
	if done.State != "done" || done.Output != "100%\ninstalled claude 2.1.3" || done.FinishedAt == nil {
		t.Fatalf("done: %+v", done)
	}
	if !strings.Contains(ran, "claude") {
		t.Fatalf("ran %q", ran)
	}
	if st := l.AIInstallStatus("codex"); st.State != "none" {
		t.Fatalf("never started: %+v", st)
	}
}

func TestInstallAIFailsAndRefuses(t *testing.T) {
	old := aiInstallRun
	t.Cleanup(func() { aiInstallRun = old })
	aiInstallRun = func(ctx context.Context, l *Local, command string, out *jobWriter) error {
		_, _ = out.Write([]byte("curl: (6) Could not resolve host\n"))
		return errors.New("exit status 6")
	}
	l := &Local{Home: t.TempDir(), Dirs: []string{}}
	if _, err := l.InstallAI("nosuch"); err == nil || !strings.Contains(err.Error(), "does not know") {
		t.Fatalf("unknown: %v", err)
	}
	if _, err := l.InstallAI("cursor"); err != nil {
		t.Fatal(err)
	}
	deadline := time.Now().Add(5 * time.Second)
	for l.AIInstallStatus("cursor").State == "running" && time.Now().Before(deadline) {
		time.Sleep(10 * time.Millisecond)
	}
	if st := l.AIInstallStatus("cursor"); st.State != "failed" || st.Error != "exit status 6" || !strings.Contains(st.Output, "Could not resolve host") {
		t.Fatalf("failed: %+v", st)
	}
}

func TestTailTextKeepsTheEnd(t *testing.T) {
	long := strings.Repeat("line of output\n", 1000)
	got := tailText([]byte(long + "last"))
	if len(got) > aiInstallShow || !strings.HasSuffix(got, "line of output\nlast") || strings.HasPrefix(got, "ine") {
		t.Fatalf("tail %d %q…", len(got), got[:20])
	}
}
