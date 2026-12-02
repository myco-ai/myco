//go:build acp_live

package acp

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

// Opt-in only: two actual requests using the CLI's existing login. No login
// flow is started and no response text, account data or credentials are logged.
func TestACPLiveReuse(t *testing.T) {
	if os.Getenv("MYCO_ACP_LIVE") != "1" {
		t.Skip("set MYCO_ACP_LIVE=1 for real requests")
	}
	binary := os.Getenv("ACP_LIVE_BINARY")
	if binary == "" {
		binary = "agy"
	}
	args := []string{"acp"}
	if raw := os.Getenv("ACP_LIVE_ARGS"); raw != "" {
		if err := json.Unmarshal([]byte(raw), &args); err != nil {
			t.Fatal(err)
		}
	}
	for _, kv := range os.Environ() {
		k, _, _ := strings.Cut(kv, "=")
		if strings.HasPrefix(k, "MYCO_") {
			t.Setenv(k, "")
		}
	}
	h, err := Preset("live", Spec{Binary: binary, Args: args})(harness.Options{Access: harness.AccessReadonly})
	if err != nil {
		t.Fatal(err)
	}
	a := h.(*agent)
	defer a.Close()
	dir := t.TempDir()
	sid := ""
	for i := 0; i < 2; i++ {
		start := time.Now()
		var mu sync.Mutex
		stages := map[string]int64{}
		mark := func(s string) {
			mu.Lock()
			defer mu.Unlock()
			if _, ok := stages[s]; !ok {
				stages[s] = time.Since(start).Milliseconds()
			}
		}
		req := harness.Request{Workdir: dir, SessionID: sid, Prompt: "Reply with one word: ready. Do not use tools.", OnTiming: mark, OnEvent: func(e harness.Event) {
			if e.Text != "" && (e.Kind == "text" || e.Kind == "thinking" || e.Kind == "delta") {
				mark("first_visible")
			}
		}}
		ctx, cancel := context.WithTimeout(t.Context(), 2*time.Minute)
		err = a.Prepare(ctx, req)
		mark("prepared")
		var res harness.Result
		if err == nil {
			res, err = a.Run(ctx, req)
		}
		cancel()
		mark("returned")
		mu.Lock()
		b, _ := json.Marshal(map[string]any{"turn": i + 1, "stages_ms": stages, "success": err == nil})
		mu.Unlock()
		t.Log(string(b))
		if err != nil {
			t.Fatal(err)
		}
		if i == 1 && res.SessionID != sid {
			t.Fatal("continuation changed session")
		}
		sid = res.SessionID
	}
}
