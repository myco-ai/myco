package claude

import (
	"context"
	"encoding/json"
	"fmt"
	"github.com/myco-ai/myco/internal/harness"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strings"
	"sync/atomic"
	"testing"
	"time"
)

func TestAsideNativeCLIWithLocalProvider(t *testing.T) {
	if os.Getenv("ASIDE_REAL_CLI") != "1" {
		t.Skip()
	}
	var saw atomic.Bool
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if strings.Contains(r.URL.Path, "count_tokens") {
			w.Header().Set("Content-Type", "application/json")
			fmt.Fprint(w, `{"input_tokens":10}`)
			return
		}
		var req struct {
			Model    string            `json:"model"`
			Tools    []json.RawMessage `json:"tools"`
			Messages json.RawMessage   `json:"messages"`
		}
		_ = json.NewDecoder(r.Body).Decode(&req)
		if !strings.Contains(string(req.Messages), "MUSHROOM") {
			t.Error("source history not resumed")
		}
		if len(req.Tools) > 0 {
			t.Error("private CLI exposed tools")
		}
		saw.Store(true)
		w.Header().Set("Content-Type", "text/event-stream")
		events := []map[string]any{
			{"type": "message_start", "message": map[string]any{"id": "msg_fixture", "type": "message", "role": "assistant", "model": req.Model, "content": []any{}, "usage": map[string]int{"input_tokens": 10, "output_tokens": 0}}},
			{"type": "content_block_start", "index": 0, "content_block": map[string]any{"type": "text", "text": ""}},
			{"type": "content_block_delta", "index": 0, "delta": map[string]any{"type": "text_delta", "text": "MUSHROOM"}},
			{"type": "content_block_stop", "index": 0},
			{"type": "message_delta", "delta": map[string]any{"stop_reason": "end_turn", "stop_sequence": nil}, "usage": map[string]int{"output_tokens": 2}},
			{"type": "message_stop"},
		}
		for _, ev := range events {
			b, _ := json.Marshal(ev)
			fmt.Fprintf(w, "event: %s\ndata: %s\n\n", ev["type"], b)
		}
	}))
	defer srv.Close()
	for _, kv := range os.Environ() {
		k, _, _ := strings.Cut(kv, "=")
		if strings.HasPrefix(k, "MYCO_") || strings.HasPrefix(k, "CLAUDE") || strings.HasPrefix(k, "ANTHROPIC_") {
			t.Setenv(k, "")
		}
	}
	dir := t.TempDir()
	home := filepath.Join(dir, "config")
	id := "019b0e10-1111-7111-8111-111111111111"
	source := filepath.Join(home, "projects", "fixture", id+".jsonl")
	_ = os.MkdirAll(filepath.Dir(source), 0700)
	row := map[string]any{"parentUuid": nil, "isSidechain": false, "userType": "external", "cwd": dir, "sessionId": id, "version": "2.1.314", "gitBranch": "", "type": "user", "message": map[string]any{"role": "user", "content": "Our earlier agreed word is MUSHROOM."}, "uuid": "019b0e10-1111-7111-8111-111111111112", "timestamp": time.Now().UTC().Format(time.RFC3339Nano)}
	raw, _ := json.Marshal(row)
	_ = os.WriteFile(source, append(raw, '\n'), 0600)
	h, _ := New(harness.Options{Binary: "claude"})
	c := h.(*claude)
	defer c.Close()
	ctx, cancel := context.WithTimeout(context.Background(), 25*time.Second)
	defer cancel()
	res, e := c.RunAside(ctx, harness.Request{SessionID: id, Workdir: dir, Prompt: "Reply only our earlier agreed word.", Env: []string{"CLAUDE_CONFIG_DIR=" + home, "HTTP_PROXY=", "HTTPS_PROXY=", "ALL_PROXY=", "NO_PROXY=localhost,127.0.0.1"}, Provider: &harness.ProviderSettings{Env: map[string]string{"ANTHROPIC_BASE_URL": srv.URL, "ANTHROPIC_API_KEY": "synthetic-local-test-key"}}})
	if e != nil {
		t.Fatal(e)
	}
	if !saw.Load() || !strings.Contains(res.Output, "MUSHROOM") {
		t.Fatal("private native fork failed")
	}
	t.Log("actual CLI accepted isolated settings, resumed snapshot, emitted no model tools; local fake provider only")
}
