package claude

import (
	"encoding/json"
	"testing"

	"github.com/myco-ai/myco/internal/harness"
)

func TestLineEvents(t *testing.T) {
	lines := []string{
		`{"type":"system","subtype":"init","session_id":"s"}`,
		`{"type":"assistant","message":{"content":[{"type":"thinking","thinking":"check the tests first"},{"type":"text","text":"Running the tests."},{"type":"tool_use","id":"t1","name":"Bash","input":{"command":"make test","description":"run"}}]}}`,
		`{"type":"user","message":{"content":[{"type":"tool_result","tool_use_id":"t1","content":[{"type":"text","text":"FAIL x_test.go"}],"is_error":true}]}}`,
		`{"type":"assistant","message":{"content":[{"type":"tool_use","id":"t2","name":"Read","input":{"file_path":"/repo/x.go"}}]}}`,
		`{"type":"user","message":{"content":[{"type":"tool_result","tool_use_id":"t2","content":"package x"}]}}`,
		`{"type":"result","subtype":"success","result":"done","duration_ms":4200,"total_cost_usd":0.03,"usage":{"input_tokens":10,"cache_read_input_tokens":90,"output_tokens":40}}`,
		`not json`,
	}
	var got []harness.Event
	for _, l := range lines {
		got = append(got, lineEvents([]byte(l))...)
	}
	want := []harness.Event{
		{Kind: "thinking", Text: "check the tests first"},
		{Kind: "text", Text: "Running the tests."},
		{Kind: "tool", Tool: "Bash", ID: "t1", Input: "make test"},
		{Kind: "tool_result", ID: "t1", Output: "FAIL x_test.go", Failed: true},
		{Kind: "tool", Tool: "Read", ID: "t2", Input: "/repo/x.go"},
		{Kind: "tool_result", ID: "t2", Output: "package x"},
		{Kind: "usage", InputTokens: 100, CacheReadTokens: 90, OutputTokens: 40, CostUSD: 0.03, DurationMS: 4200},
	}
	if len(got) != len(want) {
		t.Fatalf("got %d events: %+v", len(got), got)
	}
	for i := range want {
		if got[i] != want[i] {
			t.Errorf("event %d: got %+v, want %+v", i, got[i], want[i])
		}
	}
}

// TodoWrite's plan reaches the trace as a checklist, each item with its
// status, so the app can show it being ticked off.
func TestTodoWriteIsAChecklist(t *testing.T) {
	in := json.RawMessage(`{"todos":[
		{"content":"读代码","status":"completed","activeForm":"读代码中"},
		{"content":"改接口","status":"in_progress","activeForm":"改接口中"},
		{"content":"跑测试","status":"pending","activeForm":"跑测试中"}]}`)
	got := toolInput("TodoWrite", in)
	want := "[x] 读代码\n[~] 改接口\n[ ] 跑测试"
	if got != want {
		t.Fatalf("TodoWrite input = %q, want %q", got, want)
	}
}

func TestLiveParserDeltas(t *testing.T) {
	lines := []string{
		`{"type":"stream_event","event":{"type":"message_start","message":{"id":"m1"}}}`,
		`{"type":"stream_event","event":{"type":"content_block_start","index":0,"content_block":{"type":"thinking"}}}`,
		`{"type":"stream_event","event":{"type":"content_block_delta","index":0,"delta":{"type":"thinking_delta","thinking":"look "}}}`,
		`{"type":"stream_event","event":{"type":"content_block_delta","index":0,"delta":{"type":"signature_delta","signature":"x"}}}`,
		`{"type":"stream_event","event":{"type":"content_block_delta","index":1,"delta":{"type":"text_delta","text":"Hi"}}}`,
		`{"type":"assistant","message":{"id":"m1","content":[{"type":"text","text":"Hi there"}]}}`,
	}
	var p liveParser
	var got []harness.Event
	for _, l := range lines {
		got = append(got, p.events([]byte(l))...)
	}
	want := []harness.Event{
		{Kind: "delta", Stream: "thinking", ID: "m1/0", Text: "look "},
		{Kind: "delta", Stream: "text", ID: "m1/1", Text: "Hi"},
		{Kind: "text", Text: "Hi there"},
	}
	if len(got) != len(want) {
		t.Fatalf("got %+v", got)
	}
	for i := range want {
		if got[i] != want[i] {
			t.Errorf("event %d: got %+v, want %+v", i, got[i], want[i])
		}
	}
}

// In a session file, the assistant message that ends a turn is followed by
// a turn_end step; one that calls a tool is not.
func TestTranscriptTurnEnd(t *testing.T) {
	end := TranscriptEvents([]byte(`{"type":"assistant","message":{"id":"m1","stop_reason":"end_turn","content":[{"type":"text","text":"Waiting for the review."}]}}`))
	if len(end) != 2 || end[0].Kind != "text" || end[1].Kind != "turn_end" {
		t.Fatalf("end of turn: %+v", end)
	}
	mid := TranscriptEvents([]byte(`{"type":"assistant","message":{"id":"m2","stop_reason":"tool_use","content":[{"type":"tool_use","id":"t1","name":"Bash","input":{"command":"ls"}}]}}`))
	if len(mid) != 1 || mid[0].Kind != "tool" {
		t.Fatalf("a tool call is not the end: %+v", mid)
	}
	// stream-json (a runner) has its own end: the result line.
	if evs := lineEvents([]byte(`{"type":"assistant","message":{"stop_reason":"end_turn","content":[{"type":"text","text":"x"}]}}`)); len(evs) != 1 {
		t.Fatalf("lineEvents adds no turn_end: %+v", evs)
	}
}

func TestQuietTurnIsNotSaid(t *testing.T) {
	// Claude Code writes this itself when the model ends a turn with nothing
	// to say: the turn ends, but nobody said "No response requested.".
	quiet := TranscriptEvents([]byte(`{"type":"assistant","message":{"id":"msg_quiet_a4c0","model":"<synthetic>","role":"assistant","stop_reason":"end_turn","content":[{"type":"text","text":"No response requested."}]}}`))
	if len(quiet) != 1 || quiet[0].Kind != "turn_end" {
		t.Fatalf("quiet turn: %+v", quiet)
	}
	// Other synthetic lines (an API error the CLI reports) still show.
	if evs := lineEvents([]byte(`{"type":"assistant","message":{"id":"m3","model":"<synthetic>","content":[{"type":"text","text":"API Error: overloaded"}]}}`)); len(evs) != 1 {
		t.Fatalf("an API error is still shown: %+v", evs)
	}
	// The same words from the model itself are words it said.
	if evs := lineEvents([]byte(`{"type":"assistant","message":{"id":"m4","model":"claude-x","content":[{"type":"text","text":"No response requested."}]}}`)); len(evs) != 1 {
		t.Fatalf("a model's own words are kept: %+v", evs)
	}
}

func TestUsageCacheSplitKeepsTraceTotal(t *testing.T) {
	p := &liveParser{}
	p.events([]byte(`{"type":"assistant","message":{"id":"m","model":"claude-test","content":[]}}`))
	events := p.events([]byte(`{"type":"result","usage":{"input_tokens":10,"cache_read_input_tokens":30,"cache_creation_input_tokens":7,"output_tokens":9}}`))
	if len(events) != 1 || events[0].InputTokens != 47 || events[0].CacheReadTokens != 30 || events[0].CacheWriteTokens != 7 || events[0].OutputTokens != 9 || events[0].Model != "claude-test" {
		t.Fatalf("trace/cache semantics %+v", events)
	}
}

// A background helper's start and end become task steps; a progress line
// with nothing new, and system lines that are not about a task, do not.
func TestTaskEvents(t *testing.T) {
	lines := []string{
		`{"type":"system","subtype":"task_started","task_id":"a1","description":"canvas-service changes","task_type":"local_agent","is_backgrounded":true}`,
		`{"type":"system","subtype":"task_progress","task_id":"a1","description":"canvas-service changes","last_tool_name":"Bash"}`,
		`{"type":"system","subtype":"task_progress","task_id":"a1","description":"canvas-service changes","summary":"Running the tests"}`,
		`{"type":"system","subtype":"task_updated","task_id":"a1","patch":{"end_time":1}}`,
		`{"type":"system","subtype":"task_notification","task_id":"a1","status":"completed","summary":"Done, 12 tests pass"}`,
		`{"type":"system","subtype":"task_updated","task_id":"b2","patch":{"status":"killed","description":"dev server"}}`,
		`{"type":"system","subtype":"init","session_id":"s"}`,
	}
	var got []harness.Event
	for _, l := range lines {
		got = append(got, lineEvents([]byte(l))...)
	}
	want := []harness.Event{
		{Kind: "task", ID: "a1", Tool: "local_agent", Input: "canvas-service changes", Status: "running"},
		{Kind: "task", ID: "a1", Input: "canvas-service changes", Status: "running", Output: "Running the tests"},
		{Kind: "task", ID: "a1", Status: "completed", Output: "Done, 12 tests pass"},
		{Kind: "task", ID: "b2", Input: "dev server", Status: "stopped"},
	}
	if len(got) != len(want) {
		t.Fatalf("got %d events: %+v", len(got), got)
	}
	for i := range want {
		if got[i] != want[i] {
			t.Errorf("event %d: got %+v, want %+v", i, got[i], want[i])
		}
	}
}
