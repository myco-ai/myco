package cli

import (
	"bytes"
	"encoding/json"
	"strings"
	"testing"

	"github.com/myco-ai/myco/internal/api"
	"github.com/myco-ai/myco/internal/client"
)

// A task the Hub held back prints its candidates and the commands to run
// next, is not retryable and exits 13.
func TestDispatchHeldError(t *testing.T) {
	d := &api.DispatchCheck{Check: api.DispatchOverloaded, Target: "busy", Project: "myco", Reasons: []string{"queue=2"},
		Candidates: []api.DispatchCandidate{{Name: "idle", Quota: "available", Model: "opus"}},
		NextSteps:  []api.NextStep{{Kind: "send", Command: "myco message send --to idle --project myco --body-file <task>"}, {Kind: "force", Command: "myco message send --to busy --project myco --force --reason '<why>' --body-file <task>"}}}
	e := toError(&client.Error{Status: 409, Code: api.DispatchOverloaded, Message: "busy already has 2 tasks", Suggestion: "send it to idle instead", Dispatch: d}, "message send")
	if e.Exit != ExitDispatchHeld || e.Retryable || e.Dispatch == nil {
		t.Fatalf("%+v", e)
	}
	var out bytes.Buffer
	(&Printer{Format: FormatJSON, Err: &out}).PrintError(e)
	var got map[string]any
	if err := json.Unmarshal(out.Bytes(), &got); err != nil {
		t.Fatal(err)
	}
	if got["suggestion"] != "send it to idle instead" || got["retryable"] != false || !strings.Contains(out.String(), `"candidates":[{"name":"idle"`) || !strings.Contains(out.String(), "--force --reason") {
		t.Fatalf("json: %s", out.String())
	}
	out.Reset()
	(&Printer{Format: FormatText, Err: &out}).PrintError(e)
	if !strings.Contains(out.String(), "candidate idle: queued 0, active 0, quota available, model opus") || !strings.Contains(out.String(), "next (force):") {
		t.Fatalf("text: %s", out.String())
	}
}
