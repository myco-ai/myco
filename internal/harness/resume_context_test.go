package harness

import (
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"
)

func TestReadResumeContextUsesSingleCallNotTotals(t *testing.T) {
	cases := []struct {
		name, format, body string
		input, cached      int64
		source             string
	}{
		{"claude repeated blocks and last call", "claude", `{"type":"assistant","message":{"id":"a","usage":{"input_tokens":10,"cache_read_input_tokens":200000,"cache_creation_input_tokens":20}}}
{"type":"assistant","message":{"id":"a","usage":{"input_tokens":10,"cache_read_input_tokens":200000,"cache_creation_input_tokens":20}}}
{"type":"assistant","message":{"id":"b","usage":{"input_tokens":5,"cache_read_input_tokens":100,"cache_creation_input_tokens":3}}}
{"type":"assistant","message":{"id":"a","usage":{"input_tokens":10,"cache_read_input_tokens":200000,"cache_creation_input_tokens":20}}}
{"type":"result","usage":{"input_tokens":999999}}
`, 108, 100, "claude_assistant_usage"},
		{"codex last count", "codex", `{"type":"event_msg","payload":{"type":"token_count","info":{"total_token_usage":{"input_tokens":9999999},"last_token_usage":{"input_tokens":123456,"cached_input_tokens":120000}}}}`, 123456, 120000, "codex_last_token_usage"},
		{"codex total only unknown", "codex", `{"type":"event_msg","payload":{"type":"token_count","info":{"total_token_usage":{"input_tokens":9999999}}}}`, 0, 0, ""},
		{"claude negative", "claude", `{"type":"assistant","message":{"id":"a","usage":{"input_tokens":-1,"cache_read_input_tokens":200000}}}`, 0, 0, ""},
		{"claude huge", "claude", `{"type":"assistant","message":{"id":"a","usage":{"input_tokens":9223372036854775807}}}`, 0, 0, ""},
		{"codex bad cache", "codex", `{"type":"event_msg","payload":{"type":"token_count","info":{"last_token_usage":{"input_tokens":100,"cached_input_tokens":200}}}}`, 0, 0, ""},
	}
	for _, tt := range cases {
		t.Run(tt.name, func(t *testing.T) {
			path := filepath.Join(t.TempDir(), "transcript.jsonl")
			if err := os.WriteFile(path, []byte(tt.body), 0600); err != nil {
				t.Fatal(err)
			}
			at := time.Now().Add(-2 * time.Hour).Truncate(time.Second)
			if err := os.Chtimes(path, at, at); err != nil {
				t.Fatal(err)
			}
			got := ReadResumeContext(path, tt.format)
			if got.InputTokens != tt.input || got.CachedTokens != tt.cached || got.Source != tt.source || !got.LastActivity.Equal(at) {
				t.Fatalf("snapshot: %+v", got)
			}
		})
	}
}

func TestReadResumeContextInvalidationAndBound(t *testing.T) {
	claude := `{"type":"assistant","message":{"id":"a","usage":{"input_tokens":200000}}}` + "\n"
	codex := `{"type":"event_msg","payload":{"type":"token_count","info":{"last_token_usage":{"input_tokens":200000}}}}` + "\n"
	cases := []struct{ format, body string }{
		{"claude", claude + `{"type":"system","subtype":"compact_boundary"}`},
		{"codex", codex + `{"type":"compacted","payload":{}}`},
		{"codex", codex + `{"type":"event_msg","payload":{"type":"token_count","info":null}}`},
		{"claude", claude + `{"type":"assistant","message":`},
		{"claude", claude + strings.Repeat(" ", 5<<20)},
	}
	for _, tt := range cases {
		path := filepath.Join(t.TempDir(), "session")
		if err := os.WriteFile(path, []byte(tt.body), 0600); err != nil {
			t.Fatal(err)
		}
		if got := ReadResumeContext(path, tt.format); got.InputTokens != 0 {
			t.Fatalf("stale count after reset/partial/large tail: %+v", got)
		}
	}
	// A tail beginning inside a very large tool result still finds the later call.
	path := filepath.Join(t.TempDir(), "large")
	if err := os.WriteFile(path, []byte(strings.Repeat("x", 5<<20)+"\n"+codex), 0600); err != nil {
		t.Fatal(err)
	}
	if got := ReadResumeContext(path, "codex"); got.InputTokens != 200000 {
		t.Fatalf("tail: %+v", got)
	}
	if got := ReadResumeContext(path+"-missing", "codex"); got.InputTokens != 0 || !got.LastActivity.IsZero() {
		t.Fatal(got)
	}
}
