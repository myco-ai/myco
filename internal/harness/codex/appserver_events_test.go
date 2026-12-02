package codex

import (
	"encoding/json"
	"strings"
	"testing"
	"time"
)

func TestServerItemsAndQuota(t *testing.T) {
	s := newServerStream(time.Now(), tokenTotal{}, true, "fixture")
	s.turnID = "t"
	cases := []struct {
		raw, tool, input, output string
		failed                   bool
	}{
		{`{"id":"file","type":"fileChange","changes":[{"path":"a.go","kind":{"type":"update"},"diff":"+x"}],"status":"completed"}`, "Edit", "a.go", "update a.go", false},
		{`{"id":"mcp","type":"mcpToolCall","server":"test","tool":"get","arguments":{"x":1},"result":{"content":[{"text":"ok"}]},"status":"completed"}`, "test.get", `{"x":1}`, "ok", false},
		{`{"id":"dyn","type":"dynamicToolCall","tool":"go","arguments":{},"contentItems":[{"text":"bad"}],"success":false}`, "go", "{}", "bad", true},
	}
	for _, tc := range cases {
		var it serverItem
		if err := json.Unmarshal([]byte(tc.raw), &it); err != nil {
			t.Fatal(err)
		}
		events := s.item(it, true)
		if len(events) != 2 || events[0].Tool != tc.tool || events[0].Input != tc.input || events[1].Output != tc.output || events[1].Failed != tc.failed {
			t.Fatalf("events: %#v", events)
		}
		if again := s.item(it, true); len(again) != 0 {
			t.Fatalf("duplicate finalized item: %#v", again)
		}
	}
	events, _, _ := s.events("account/rateLimits/updated", json.RawMessage(`{"rateLimits":{"primary":{"usedPercent":20,"windowDurationMins":300,"resetsAt":2000000000}}}`))
	if len(events) != 1 || events[0].Quota == nil {
		t.Fatalf("quota: %#v", events)
	}
	events, _, _ = s.events("item/reasoning/textDelta", json.RawMessage(`{"threadId":"x","turnId":"t","itemId":"r","delta":"private"}`))
	if len(events) != 0 {
		t.Fatal("raw reasoning exposed")
	}
	events, _, _ = s.events("item/agentMessage/delta", json.RawMessage(`{"turnId":"old","itemId":"m","delta":"stale"}`))
	if len(events) != 0 {
		t.Fatal("old turn exposed")
	}
	_, done, failure := s.events("turn/completed", json.RawMessage(`{"turn":{"id":"t","status":"failed","error":{"message":"refused"}}}`))
	if !done || !strings.Contains(failure, "refused") {
		t.Fatalf("failure %v %q", done, failure)
	}
}
