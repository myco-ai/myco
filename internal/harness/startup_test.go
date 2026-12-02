package harness

import (
	"reflect"
	"strings"
	"testing"
)

func TestStartupPhasesContainNoRequestContent(t *testing.T) {
	var events []Event
	var stages []string
	req := Request{Prompt: "private-prompt", Env: []string{"SECRET=private-token"}, Model: "private-choice", OnEvent: func(e Event) { events = append(events, e) }, OnTiming: func(s string) { stages = append(stages, s) }}
	for _, phase := range []string{"processing", "connecting", "initializing", "opening_session", "resuming_session", "connecting_tools", "waiting_for_response", "private-token"} {
		Startup(req, phase)
	}
	if len(events) != 7 || len(stages) != 7 {
		t.Fatal("missing phases or unsupported label was emitted")
	}
	for i, e := range events {
		if e.Kind != "status" || e.Text == "" || e.Status == "" || stages[i] != "startup_"+e.Status || strings.Contains(e.Text, "private-") {
			t.Fatalf("unsafe startup event %d", i)
		}
	}
	Startup(Request{}, "processing") // telemetry is optional
	if !reflect.DeepEqual(stages[:2], []string{"startup_processing", "startup_connecting"}) {
		t.Fatal(stages)
	}
}
