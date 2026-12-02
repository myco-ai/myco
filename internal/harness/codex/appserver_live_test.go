//go:build codex_live

package codex

import (
	"context"
	"encoding/json"
	"os"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/myco-ai/myco/internal/harness"
)

// Explicitly opt-in: this makes three real model requests using local Codex
// credentials. Normal unit tests never execute it. Logs contain timings only.
func TestCodexLiveLatency(t *testing.T) {
	if os.Getenv("MYCO_CODEX_LIVE") != "1" {
		t.Skip("set MYCO_CODEX_LIVE=1 for real model requests")
	}
	// The benchmark must not inherit a runner task's identity or authorization.
	for _, kv := range os.Environ() {
		key, _, _ := strings.Cut(kv, "=")
		if strings.HasPrefix(key, "MYCO_") {
			t.Setenv(key, "")
		}
	}
	h, err := New(harness.Options{Model: os.Getenv("CODEX_LIVE_MODEL"), Access: harness.AccessReadonly})
	if err != nil {
		t.Fatal(err)
	}
	c := h.(*codex)
	defer c.Close()
	dir := t.TempDir()
	prompt := "Calculate 17 times 23, check the arithmetic briefly, and answer in one short sentence. Do not use tools."
	if p := os.Getenv("CODEX_LIVE_PROMPT"); p != "" {
		prompt = p
	}
	session := ""
	modes := []string{"exec", "app-server", "app-server-reuse"}
	if selected := os.Getenv("CODEX_LIVE_MODES"); selected != "" {
		modes = strings.Split(selected, ",")
	}
	for _, mode := range modes {
		start := time.Now()
		var mu sync.Mutex
		stages := map[string]int64{}
		mark := func(stage string) {
			mu.Lock()
			defer mu.Unlock()
			if _, ok := stages[stage]; !ok {
				stages[stage] = time.Since(start).Milliseconds()
			}
		}
		req := harness.Request{Workdir: dir, Prompt: prompt, Effort: "high", OnTiming: mark, OnEvent: func(ev harness.Event) {
			if ev.Text != "" && (ev.Kind == "text" || ev.Kind == "thinking" || ev.Kind == "delta") {
				mark("first_visible")
			}
			if ev.Text != "" && (ev.Kind == "thinking" || ev.Kind == "delta" && ev.Stream == "thinking") {
				mark("first_thinking")
			}
			if ev.Text != "" && (ev.Kind == "text" || ev.Kind == "delta" && ev.Stream == "text") {
				mark("first_text")
			}
		}}
		if mode == "app-server-reuse" {
			req.SessionID = session
		}
		ctx, cancel := context.WithTimeout(context.Background(), 3*time.Minute)
		var result harness.Result
		if mode == "exec" {
			result, err = c.runExec(ctx, req)
		} else {
			result, err = c.Run(ctx, req)
		}
		cancel()
		mark("harness_returned")
		b, _ := json.Marshal(map[string]any{"mode": mode, "stages_ms": stages, "success": err == nil})
		t.Log(string(b))
		if err != nil {
			t.Fatal(err)
		}
		if mode == "app-server" {
			session = result.SessionID
		}
	}
}
