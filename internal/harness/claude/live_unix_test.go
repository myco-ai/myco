//go:build unix

package claude

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"syscall"
	"testing"
	"time"

	"github.com/myco-ai/myco/internal/harness"
)

// The detached helper deliberately keeps the CLI's stdout and stderr open.
// It owns a stop file so cleanup never has to signal a guessed/reused PID.
func TestLiveEscapedPipeHelper(t *testing.T) {
	mode := os.Getenv("TEST_PIPE_HELPER_MODE")
	if mode == "" {
		return
	}
	root := os.Getenv("TEST_PIPE_ROOT")
	if mode == "launch" {
		child := exec.Command(os.Args[0], "-test.run=^TestLiveEscapedPipeHelper$")
		child.Env = append(os.Environ(), "TEST_PIPE_HELPER_MODE=hold")
		child.Stdout = os.Stdout
		child.Stderr = os.Stderr
		child.SysProcAttr = &syscall.SysProcAttr{Setsid: true}
		if err := child.Start(); err != nil {
			os.Exit(2)
		}
		_ = child.Process.Release()
		deadline := time.NewTimer(3 * time.Second)
		defer deadline.Stop()
		tick := time.NewTicker(time.Millisecond)
		defer tick.Stop()
		for {
			select {
			case <-deadline.C:
				os.Exit(3)
			case <-tick.C:
				if _, e := os.Stat(filepath.Join(root, "ready")); e == nil {
					os.Exit(0)
				}
			}
		}
	}
	if mode != "hold" {
		os.Exit(4)
	}
	if os.WriteFile(filepath.Join(root, "ready"), []byte("ready"), 0600) != nil {
		os.Exit(5)
	}
	deadline := time.NewTimer(40 * time.Second)
	defer deadline.Stop()
	tick := time.NewTicker(5 * time.Millisecond)
	defer tick.Stop()
	for {
		select {
		case <-deadline.C:
			os.Exit(0)
		case <-tick.C:
			if _, e := os.Stat(filepath.Join(root, "stop")); e == nil {
				_ = os.WriteFile(filepath.Join(root, "stopped"), []byte("stopped"), 0600)
				os.Exit(0)
			}
		}
	}
}

func TestLiveEscapedPipesDoNotWedgeLaterTasks(t *testing.T) {
	c, req, log := liveFixture(t)
	helper, err := os.Executable()
	if err != nil {
		t.Fatal(err)
	}
	root := t.TempDir()
	// Stop the known fixture before its directories and harness are cleaned.
	t.Cleanup(func() {
		if err := os.WriteFile(filepath.Join(root, "stop"), []byte("stop"), 0600); err != nil {
			t.Error(err)
			return
		}
		deadline := time.NewTimer(3 * time.Second)
		defer deadline.Stop()
		tick := time.NewTicker(time.Millisecond)
		defer tick.Stop()
		for {
			select {
			case <-deadline.C:
				t.Error("escaped helper did not stop")
				return
			case <-tick.C:
				if _, e := os.Stat(filepath.Join(root, "stopped")); e == nil {
					return
				}
			}
		}
	})
	base := append(append([]string{}, req.Env...), "TEST_HELPER_BIN="+helper, "TEST_PIPE_HELPER_MODE=launch", "TEST_PIPE_ROOT="+root)
	samples := []map[string]any{}
	for turn := 1; turn <= 3; turn++ {
		req.Env = append(append([]string{}, base...), fmt.Sprintf("MYCO_MESSAGE_ID=task-%d", turn))
		if turn == 1 {
			req.Env = append(req.Env, "TEST_MODE=escaped")
		}
		start := time.Now()
		stages := map[string]int64{}
		req.OnTiming = func(stage string) {
			if _, ok := stages[stage]; !ok {
				stages[stage] = time.Since(start).Milliseconds()
			}
		}
		ctx, cancel := context.WithTimeout(context.Background(), 12*time.Second)
		result, runErr := c.Run(ctx, req)
		cancel()
		if result.SessionID != "" {
			req.SessionID = result.SessionID
		}
		sample := map[string]any{"turn": turn, "elapsed_ms": time.Since(start).Milliseconds(), "busy": errors.Is(runErr, harness.ErrSessionBusy), "succeeded": runErr == nil, "stages_ms": stages, "source": "direct harness; fake CLI"}
		samples = append(samples, sample)
		b, _ := json.Marshal(sample)
		t.Log(string(b))
		if runErr != nil {
			t.Errorf("turn %d did not recover: %v", turn, runErr)
		}
	}
	if path := os.Getenv("CLAUDE_PIPE_MEASURE_FILE"); path != "" {
		b, _ := json.MarshalIndent(samples, "", "  ")
		if e := os.WriteFile(path, b, 0600); e != nil {
			t.Fatal(e)
		}
	}
	if n := strings.Count(logText(t, log), "user:"); n != 3 {
		t.Errorf("delivered %d/3 turns", n)
	}
}
