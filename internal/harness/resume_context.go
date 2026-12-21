package harness

import (
	"bytes"
	"encoding/json"
	"io"
	"os"
	"time"
)

// ResumeContext contains numbers from one native model call, never transcript
// text or accumulated session/turn usage. Zero InputTokens means unknown.
type ResumeContext struct {
	InputTokens  int64
	CachedTokens int64
	LastActivity time.Time
	Source       string
}

// ResumeContextReader is optional: unsupported CLIs must not guess from the
// transcript's byte size or the runner's accumulated usage.
type ResumeContextReader interface {
	ResumeContext(sessionID string) ResumeContext
}

// ReadResumeContext reads only a bounded tail and returns numeric metadata.
// Cache expiry is not observable here; callers can estimate a cache-miss case.
func ReadResumeContext(path, format string) ResumeContext {
	const tailBytes = 4 << 20
	f, err := os.Open(path)
	if err != nil {
		return ResumeContext{}
	}
	defer f.Close()
	st, err := f.Stat()
	if err != nil || !st.Mode().IsRegular() {
		return ResumeContext{}
	}
	start := max(int64(0), st.Size()-tailBytes)
	b, err := io.ReadAll(io.NewSectionReader(f, start, min(st.Size(), tailBytes)))
	if err != nil {
		return ResumeContext{}
	}
	if start > 0 { // The first line may start in the middle of a large message.
		_, b, _ = bytes.Cut(b, []byte{'\n'})
	}
	out := ResumeContext{LastActivity: st.ModTime()}
	seen := map[string]bool{}
	lastMessage := ""
	for _, line := range bytes.Split(b, []byte{'\n'}) {
		if len(bytes.TrimSpace(line)) == 0 {
			continue
		}
		var e struct {
			Type    string `json:"type"`
			Subtype string `json:"subtype"`
			Message struct {
				ID    string `json:"id"`
				Model string `json:"model"`
				Usage *struct {
					Input int64 `json:"input_tokens"`
					Read  int64 `json:"cache_read_input_tokens"`
					Write int64 `json:"cache_creation_input_tokens"`
				} `json:"usage"`
			} `json:"message"`
			Payload struct {
				Type string `json:"type"`
				Info *struct {
					Last *struct {
						Input int64 `json:"input_tokens"`
						Read  int64 `json:"cached_input_tokens"`
					} `json:"last_token_usage"`
				} `json:"info"`
			} `json:"payload"`
		}
		invalidate := func() { out.InputTokens, out.CachedTokens, out.Source = 0, 0, "" }
		if json.Unmarshal(line, &e) != nil {
			invalidate() // A partial tail must not revive an older estimate.
			continue
		}
		if e.Type == "compacted" || e.Type == "system" && e.Subtype == "compact_boundary" {
			invalidate()
			clear(seen)
			lastMessage = ""
			continue
		}
		switch format {
		case "claude":
			if e.Type != "assistant" || e.Message.ID == "" || e.Message.Model == "<synthetic>" || e.Message.Usage == nil {
				continue
			}
			id := e.Message.ID
			if seen[id] && id != lastMessage {
				continue // A late duplicate of an older API call is not newer context.
			}
			seen[id], lastMessage = true, id
			u := e.Message.Usage
			// Assignment (including repeated message IDs), never summation:
			// several content blocks can repeat the same API message's usage.
			if validContextTokens(u.Input, u.Read, u.Write) {
				out.InputTokens, out.CachedTokens = u.Input+u.Read+u.Write, u.Read
				out.Source = "claude_assistant_usage"
			} else {
				invalidate()
			}
		case "codex":
			if e.Type != "event_msg" || e.Payload.Type != "token_count" {
				continue
			}
			invalidate()
			if e.Payload.Info != nil && e.Payload.Info.Last != nil {
				u := e.Payload.Info.Last
				if validContextTokens(u.Input, u.Read) && u.Read <= u.Input {
					out.InputTokens, out.CachedTokens = u.Input, u.Read
					out.Source = "codex_last_token_usage"
				}
			}
		}
	}
	return out
}

func validContextTokens(values ...int64) bool {
	for _, v := range values {
		if v < 0 || v > 1_000_000_000 { // Invalid metadata, also bounds addition.
			return false
		}
	}
	return true
}
