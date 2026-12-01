package codex

import (
	"encoding/json"
	"fmt"
	"strings"
	"time"

	"github.com/myco-ai/myco/internal/harness"
)

type serverItem struct {
	ID, Type, Text, Phase, Command, AggregatedOutput, Status, Server, Tool, Namespace, Query string
	ExitCode                                                                                 *int
	Arguments                                                                                json.RawMessage
	Output                                                                                   json.RawMessage
	Result                                                                                   json.RawMessage
	Error                                                                                    json.RawMessage
	Success                                                                                  *bool
	Summary                                                                                  []string
	Changes                                                                                  []struct {
		Path string
		Kind json.RawMessage
		Diff string
	}
	ContentItems []struct{ Text string }
}
type serverStream struct {
	start                 time.Time
	turnID, model, output string
	before                tokenTotal
	known, usageSeen      bool
	total                 tokenTotal
	started               map[string]bool
}

func newServerStream(start time.Time, before tokenTotal, known bool, model string) *serverStream {
	return &serverStream{start: start, before: before, known: known, model: model, started: map[string]bool{}}
}
func (s *serverStream) events(method string, raw json.RawMessage) ([]harness.Event, bool, string) {
	var p struct {
		ThreadID     string     `json:"threadId"`
		TurnID       string     `json:"turnId"`
		ItemID       string     `json:"itemId"`
		Delta        string     `json:"delta"`
		SummaryIndex int        `json:"summaryIndex"`
		Item         serverItem `json:"item"`
		Turn         struct {
			ID, Status string
			Error      *struct{ Message string }
			Items      []serverItem
		} `json:"turn"`
		TokenUsage struct {
			Total struct {
				Input  int64 `json:"inputTokens"`
				Cached int64 `json:"cachedInputTokens"`
				Output int64 `json:"outputTokens"`
			} `json:"total"`
		} `json:"tokenUsage"`
		RateLimits struct {
			Primary, Secondary *struct {
				Used    *float64 `json:"usedPercent"`
				Minutes int64    `json:"windowDurationMins"`
				Resets  int64    `json:"resetsAt"`
			}
		} `json:"rateLimits"`
		Error     struct{ Message string } `json:"error"`
		WillRetry bool                     `json:"willRetry"`
	}
	if json.Unmarshal(raw, &p) != nil {
		return nil, false, ""
	}
	if p.TurnID != "" && s.turnID != "" && p.TurnID != s.turnID {
		return nil, false, ""
	}
	id := s.turnID + "/" + p.ItemID
	switch method {
	case "item/agentMessage/delta":
		if p.Delta != "" {
			return []harness.Event{{Kind: "delta", Stream: "text", ID: id, Text: p.Delta}}, false, ""
		}
	case "item/reasoning/summaryTextDelta":
		if p.Delta != "" {
			return []harness.Event{{Kind: "delta", Stream: "thinking", ID: fmt.Sprintf("%s/summary/%d", id, p.SummaryIndex), Text: p.Delta}}, false, ""
		}
	case "item/started", "item/completed":
		return s.item(p.Item, method == "item/completed"), false, ""
	case "thread/tokenUsage/updated":
		s.total = tokenTotal{Input: p.TokenUsage.Total.Input, Cached: p.TokenUsage.Total.Cached, Output: p.TokenUsage.Total.Output}
		s.usageSeen = true
	case "account/rateLimits/updated":
		limits := &rateLimits{}
		if w := p.RateLimits.Primary; w != nil {
			limits.Primary = &rateWindow{UsedPercent: w.Used, WindowMinutes: w.Minutes, ResetsAt: w.Resets}
		}
		if w := p.RateLimits.Secondary; w != nil {
			limits.Secondary = &rateWindow{UsedPercent: w.Used, WindowMinutes: w.Minutes, ResetsAt: w.Resets}
		}
		if q := limits.quota(time.Now()); q != nil {
			return []harness.Event{{Kind: "quota", Quota: q}}, false, ""
		}
	case "error":
		if p.Error.Message != "" {
			return []harness.Event{{Kind: "error", Text: unwrapAPIError(p.Error.Message)}}, false, ""
		}
	case "turn/completed":
		if s.turnID != "" && p.Turn.ID != s.turnID {
			return nil, false, ""
		}
		var out []harness.Event
		// Some versions return items only with turn/completed. Do not duplicate
		// blocks already finalized via item/completed.
		for _, it := range p.Turn.Items {
			if !s.started["done/"+it.ID] {
				out = append(out, s.item(it, true)...)
			}
		}
		usage := harness.Event{Kind: "usage", Model: s.model, DurationMS: time.Since(s.start).Milliseconds()}
		if s.usageSeen && s.known {
			i, o, c := s.total.Input-s.before.Input, s.total.Output-s.before.Output, s.total.Cached-s.before.Cached
			if i >= 0 && o >= 0 {
				usage.InputTokens = i
				usage.OutputTokens = o
				if c >= 0 && c <= i {
					usage.CacheReadTokens = c
				}
			}
		}
		out = append(out, usage)
		switch p.Turn.Status {
		case "completed":
			return out, true, ""
		case "interrupted":
			return out, true, "turn interrupted"
		default:
			if p.Turn.Error != nil && p.Turn.Error.Message != "" {
				return out, true, p.Turn.Error.Message
			}
			return out, true, "turn failed"
		}
	}
	return nil, false, ""
}
func (s *serverStream) item(it serverItem, done bool) []harness.Event {
	id := s.turnID + "/" + it.ID
	if done {
		if s.started["done/"+it.ID] {
			return nil
		}
		s.started["done/"+it.ID] = true
	}
	switch it.Type {
	case "agentMessage":
		if done && strings.TrimSpace(it.Text) != "" {
			if it.Phase != "commentary" {
				s.output = it.Text
			}
			return []harness.Event{{Kind: "text", ID: id, Text: it.Text}}
		}
	case "reasoning":
		if done {
			var out []harness.Event
			for i, text := range it.Summary {
				if strings.TrimSpace(text) != "" {
					out = append(out, harness.Event{Kind: "thinking", ID: fmt.Sprintf("%s/summary/%d", id, i), Text: text})
				}
			}
			return out
		}
	case "commandExecution":
		return s.call(harness.Event{Kind: "tool", Tool: "Bash", ID: id, Input: unwrapShell(it.Command)}, done, harness.Event{Kind: "tool_result", ID: id, Output: it.AggregatedOutput, Failed: it.Status == "failed" || it.Status == "declined" || it.ExitCode != nil && *it.ExitCode != 0})
	case "fileChange":
		var paths, lines []string
		for _, c := range it.Changes {
			paths = append(paths, c.Path)
			var kind string
			if json.Unmarshal(c.Kind, &kind) != nil {
				var k struct{ Type string }
				_ = json.Unmarshal(c.Kind, &k)
				kind = k.Type
			}
			lines = append(lines, kind+" "+c.Path)
		}
		return s.call(harness.Event{Kind: "tool", Tool: "Edit", ID: id, Input: strings.Join(paths, ", ")}, done, harness.Event{Kind: "tool_result", ID: id, Output: strings.Join(lines, "\n"), Failed: it.Status == "failed" || it.Status == "declined"})
	case "mcpToolCall", "dynamicToolCall":
		name := it.Tool
		if it.Server != "" {
			name = it.Server + "." + name
		} else if it.Namespace != "" {
			name = it.Namespace + "." + name
		}
		output := contentText(it.Output)
		if output == "" {
			for _, c := range it.ContentItems {
				output += c.Text
			}
		}
		if output == "" && len(it.Result) > 0 {
			var r struct{ Content []struct{ Text string } }
			if json.Unmarshal(it.Result, &r) == nil {
				for _, c := range r.Content {
					output += c.Text
				}
			}
		}
		return s.call(harness.Event{Kind: "tool", Tool: name, ID: id, Input: string(it.Arguments)}, done, harness.Event{Kind: "tool_result", ID: id, Output: output, Failed: it.Status == "failed" || it.Success != nil && !*it.Success || len(it.Error) > 0 && string(it.Error) != "null"})
	case "webSearch":
		return s.call(harness.Event{Kind: "tool", Tool: "WebSearch", ID: id, Input: it.Query}, done, harness.Event{Kind: "tool_result", ID: id})
	case "plan":
		if done && it.Text != "" {
			return s.call(harness.Event{Kind: "tool", Tool: "TodoWrite", ID: id, Input: it.Text}, true, harness.Event{Kind: "tool_result", ID: id})
		}
	}
	return nil
}
func (s *serverStream) call(call harness.Event, done bool, result harness.Event) []harness.Event {
	var out []harness.Event
	if !s.started[call.ID] {
		s.started[call.ID] = true
		out = append(out, call)
	}
	if done {
		out = append(out, result)
	}
	return out
}
