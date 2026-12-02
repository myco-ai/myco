package im

import (
	"bufio"
	"bytes"
	"context"
	"encoding/json"
	"fmt"
	"io"
	"net/http"
	"strings"
	"sync"
	"time"
)

// StreamingModel is optional so older adapters and scripted models remain usable.
type StreamingModel interface {
	Stream(context.Context, []deskMsg, []deskTool, func(string)) (deskMsg, error)
}

func (l LLM) Stream(ctx context.Context, msgs []deskMsg, tools []deskTool, onText func(string)) (deskMsg, error) {
	base := strings.TrimSuffix(strings.TrimRight(l.BaseURL, "/"), "/chat/completions")
	if base == "" {
		base = "https://api.openai.com/v1"
	}
	params := map[string]any{"model": l.Model, "messages": msgs, "stream": true}
	if !strings.HasPrefix(l.Model, "kimi-k3") {
		params["temperature"] = 0.5
	}
	if len(tools) > 0 {
		params["tools"] = tools
	}
	data, _ := json.Marshal(params)
	req, err := http.NewRequestWithContext(ctx, http.MethodPost, base+"/chat/completions", bytes.NewReader(data))
	if err != nil {
		return deskMsg{}, fmt.Errorf("model: invalid endpoint")
	}
	req.Header.Set("Authorization", "Bearer "+l.Key)
	req.Header.Set("Content-Type", "application/json")
	req.Header.Set("User-Agent", "myco-im")
	if l.Session != "" {
		req.Header.Set("x-opencode-session", l.Session)
	}
	hc := l.HTTP
	if hc == nil {
		hc = &http.Client{Timeout: 60 * time.Second, CheckRedirect: func(*http.Request, []*http.Request) error { return http.ErrUseLastResponse }}
	}
	resp, err := hc.Do(req)
	if err != nil {
		return deskMsg{}, fmt.Errorf("model: connection failed")
	}
	defer resp.Body.Close()
	if resp.StatusCode/100 != 2 {
		return deskMsg{}, fmt.Errorf("model HTTP %d", resp.StatusCode)
	}
	if strings.Contains(strings.ToLower(resp.Header.Get("Content-Type")), "application/json") {
		var result struct {
			Choices []struct {
				Message      deskMsg `json:"message"`
				FinishReason string  `json:"finish_reason"`
			} `json:"choices"`
		}
		if json.NewDecoder(io.LimitReader(resp.Body, 4<<20)).Decode(&result) != nil || len(result.Choices) == 0 {
			return deskMsg{}, fmt.Errorf("model: invalid reply")
		}
		if reason := result.Choices[0].FinishReason; reason != "" && reason != "stop" && reason != "tool_calls" {
			return deskMsg{}, fmt.Errorf("model: incomplete response")
		}
		out := result.Choices[0].Message
		for _, tc := range out.ToolCalls {
			var args map[string]string
			if tc.ID == "" || (tc.Function.Arguments != "" && json.Unmarshal([]byte(tc.Function.Arguments), &args) != nil) {
				return deskMsg{}, fmt.Errorf("model: invalid tool arguments")
			}
		}
		if onText != nil {
			onText(out.Content)
		}
		return out, nil
	}
	out := deskMsg{Role: "assistant"}
	var content, reasoning strings.Builder
	calls := map[int]*deskToolCall{}
	var order []int
	sc := bufio.NewScanner(io.LimitReader(resp.Body, 16<<20))
	sc.Buffer(make([]byte, 64<<10), 1<<20)
	done := false
	for sc.Scan() {
		line := strings.TrimSpace(sc.Text())
		if !strings.HasPrefix(line, "data:") {
			continue
		}
		line = strings.TrimSpace(strings.TrimPrefix(line, "data:"))
		if line == "[DONE]" {
			done = true
			break
		}
		var chunk struct {
			Error   json.RawMessage `json:"error"`
			Choices []struct {
				FinishReason *string `json:"finish_reason"`
				Delta        struct {
					Content   string `json:"content"`
					Reasoning string `json:"reasoning_content"`
					Calls     []struct {
						Index    int    `json:"index"`
						ID       string `json:"id"`
						Function struct {
							Name      string `json:"name"`
							Arguments string `json:"arguments"`
						} `json:"function"`
					} `json:"tool_calls"`
				} `json:"delta"`
			} `json:"choices"`
		}
		if json.Unmarshal([]byte(line), &chunk) != nil {
			return out, fmt.Errorf("model: invalid stream")
		}
		if len(chunk.Error) > 0 && string(chunk.Error) != "null" {
			return out, fmt.Errorf("model: stream failed")
		}
		for _, c := range chunk.Choices {
			if c.FinishReason != nil {
				switch *c.FinishReason {
				case "stop", "tool_calls":
					done = true
				case "":
				default:
					return out, fmt.Errorf("model: incomplete response")
				}
			}
			reasoning.WriteString(c.Delta.Reasoning)
			content.WriteString(c.Delta.Content)
			if onText != nil && c.Delta.Content != "" {
				onText(c.Delta.Content)
			}
			for _, tc := range c.Delta.Calls {
				v := calls[tc.Index]
				if v == nil {
					v = &deskToolCall{Type: "function"}
					calls[tc.Index] = v
					order = append(order, tc.Index)
				}
				if tc.ID != "" {
					v.ID = tc.ID
				}
				v.Function.Name += tc.Function.Name
				v.Function.Arguments += tc.Function.Arguments
			}
		}
	}
	if ctx.Err() != nil {
		return out, ctx.Err()
	}
	if sc.Err() != nil || !done {
		return out, fmt.Errorf("model: incomplete stream")
	}
	out.Content = content.String()
	out.ReasoningContent = reasoning.String()
	for _, i := range order {
		if calls[i].ID == "" {
			return out, fmt.Errorf("model: missing tool call id")
		}
		var args map[string]string
		if calls[i].Function.Arguments != "" {
			if json.Unmarshal([]byte(calls[i].Function.Arguments), &args) != nil {
				return out, fmt.Errorf("model: invalid tool arguments")
			}
		}
		out.ToolCalls = append(out.ToolCalls, *calls[i])
	}
	return out, nil
}

// liveDesk edits a single platform status message; it never floods a chat with chunks.
type liveDesk struct {
	mu       sync.Mutex
	ctx      context.Context
	ad       Adapter
	ref      Ref
	id, text string
	last     time.Time
	closed   bool
	failed   bool
	timer    *time.Timer
}

func newLiveDesk(ctx context.Context, ad Adapter, ref Ref, ack string) *liveDesk {
	d := &liveDesk{ctx: ctx, ad: ad, ref: ref}
	d.timer = time.AfterFunc(700*time.Millisecond, func() {
		d.mu.Lock()
		defer d.mu.Unlock()
		if !d.closed && d.id == "" {
			d.write(ack)
		}
	})
	return d
}
func (d *liveDesk) write(text string) {
	if d.failed || d.ctx.Err() != nil {
		return
	}
	text = clip(text, 6000)
	ctx, cancel := context.WithTimeout(d.ctx, 3*time.Second)
	defer cancel()
	if d.id == "" {
		id, err := d.ad.Status(ctx, d.ref, text)
		if err == nil {
			d.id = id
		} else {
			d.failed = true
		}
	} else {
		if err := d.ad.Update(ctx, d.ref, d.id, text); err != nil {
			d.failed = true
		}
	}
	d.last = time.Now()
}
func (d *liveDesk) delta(s string) {
	d.mu.Lock()
	defer d.mu.Unlock()
	if d.closed {
		return
	}
	d.text += s
	if d.id == "" || time.Since(d.last) >= 750*time.Millisecond {
		d.write(clip(d.text, 6000))
	}
}
func (d *liveDesk) finish(text string) {
	d.timer.Stop()
	d.mu.Lock()
	defer d.mu.Unlock()
	if d.closed {
		return
	}
	d.closed = true
	if text != "" {
		d.write(text)
	}
}
