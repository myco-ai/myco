package integration_test

import (
	"bytes"
	"context"
	"encoding/json"
	"io"
	"net/http"
	"net/http/httptest"
	"path/filepath"
	"strings"
	"sync/atomic"
	"testing"
	"time"

	"github.com/myco-ai/myco/internal/api"
	"github.com/myco-ai/myco/internal/app"
	"github.com/myco-ai/myco/internal/cli"
	"github.com/myco-ai/myco/internal/client"
	"github.com/myco-ai/myco/internal/config"
)

type askingBridgeFixture struct {
	ctx           context.Context
	hub           *hub
	owner, worker *client.Client
	env           *cliEnv
	task          api.Message
}

func newAskingBridgeFixture(t *testing.T, peer bool) *askingBridgeFixture {
	t.Helper()
	c := ctx(t)
	home := isolatedHome(t)
	h := startHub(t, filepath.Join(home, "hub.db"), app.DefaultMessagePolicy())
	console, err := h.admin().CreateConsoleToken(c, "owner-app")
	if err != nil {
		t.Fatal(err)
	}
	owner := h.client(console.Token)
	token := h.register(api.RegisterRequest{Name: "worker", Binding: api.Binding{Harness: "claude-cloud", SessionID: "bridge-session"}})
	if _, err := h.admin().SetAgentOwner(c, "worker", "owner"); err != nil {
		t.Fatal(err)
	}
	worker := h.client(token)
	var sent *api.SendResponse
	if peer {
		p := h.client(h.register(api.RegisterRequest{Name: "peer"}))
		if _, err := h.admin().SetAgentOwner(c, "peer", "owner"); err != nil {
			t.Fatal(err)
		}
		sent, err = p.Send(c, api.SendRequest{To: "worker", Body: "peer task"}, false)
	} else {
		sent, err = owner.ConsoleSend(c, api.SendRequest{To: "worker", Body: "owner task"})
	}
	if err != nil {
		t.Fatal(err)
	}
	if _, err := worker.Pull(c, 10, 0); err != nil {
		t.Fatal(err)
	}
	if err := worker.Ack(c, sent.Message.ID); err != nil {
		t.Fatal(err)
	}
	path := filepath.Join(home, ".myco", "worker.yaml")
	if err := config.Save(path, &config.Config{Hub: h.url, Agent: "worker", Token: token, Harness: "claude-cloud", SessionID: "bridge-session"}); err != nil {
		t.Fatal(err)
	}
	e := newCLI(t, h, path)
	e.env["HOME"] = home
	e.env["CLAUDE_CODE_REMOTE_SESSION_ID"] = "bridge-session"
	e.env["MYCO_MESSAGE_ID"] = sent.Message.ID
	return &askingBridgeFixture{ctx: c, hub: h, owner: owner, worker: worker, env: e, task: sent.Message}
}

func (x *askingBridgeFixture) hook(t *testing.T, tool string, input any, wait string) map[string]any {
	t.Helper()
	b, _ := json.Marshal(map[string]any{"hook_event_name": "PreToolUse", "tool_name": tool, "session_id": "local-hook-uuid", "tool_use_id": "tool-1", "tool_input": input})
	var out, stderr bytes.Buffer
	code := cli.Run(x.ctx, []string{"agent", "runtime", "asking-hook", "--wait", wait}, bytes.NewReader(b), &out, &stderr, func(k string) string { return x.env.env[k] }, false)
	if code != 0 {
		t.Errorf("hook exit %d: %s", code, stderr.String())
		return nil
	}
	var result struct {
		Output map[string]any `json:"hookSpecificOutput"`
	}
	if err := json.Unmarshal(out.Bytes(), &result); err != nil {
		t.Errorf("hook JSON: %v %s", err, out.String())
		return nil
	}
	return result.Output
}

func bridgeInput() map[string]any {
	return map[string]any{"questions": []any{map[string]any{"question": "Which framework?", "header": "Framework", "options": []any{map[string]any{"label": "React", "description": "Component library"}, map[string]any{"label": "Vue", "description": "Progressive framework"}}, "multiSelect": false}}, "metadata": map[string]any{"source": "fixture"}}
}

func (x *askingBridgeFixture) awaitQuestion(t *testing.T, previous string) *api.Message {
	t.Helper()
	deadline := time.Now().Add(5 * time.Second)
	for time.Now().Before(deadline) {
		task, err := x.worker.GetMessage(x.ctx, x.task.ID)
		if err != nil {
			t.Fatal(err)
		}
		if task.Asking != "" && task.Asking != previous {
			q, err := x.worker.GetMessage(x.ctx, task.Asking)
			if err != nil {
				t.Fatal(err)
			}
			return q
		}
		time.Sleep(10 * time.Millisecond)
	}
	t.Fatal("no myco question appeared")
	return nil
}

func TestAskingBridgeOwnerAnswerAndRestart(t *testing.T) {
	x := newAskingBridgeFixture(t, false)
	// Cloud inbox sessions have no runner task variables: a unique active
	// task for their verified binding is sufficient, never a latest-task guess.
	delete(x.env.env, "MYCO_MESSAGE_ID")
	result := make(chan map[string]any, 1)
	go func() { result <- x.hook(t, "AskUserQuestion", bridgeInput(), "5s") }()
	q := x.awaitQuestion(t, "")
	if q.ReplyTo != x.task.ID || !q.Ask || q.To != x.task.From || !strings.Contains(q.Body, "1. React — Component library") {
		t.Fatalf("question %+v", q)
	}
	if _, err := x.owner.ConsoleSteer(x.ctx, x.task.ID, "「Which framework?」React — Component library"); err != nil {
		t.Fatal(err)
	}
	out := <-result
	if out["permissionDecision"] != "allow" {
		t.Fatalf("answer: %+v", out)
	}
	input := out["updatedInput"].(map[string]any)
	if input["answers"].(map[string]any)["Which framework?"] != "React" || input["metadata"].(map[string]any)["source"] != "fixture" {
		t.Fatalf("input %+v", input)
	}
	// A repeated tool call cannot replay a consumed answer or post another
	// question. Other steers remain in history for the model to inspect.
	out = x.hook(t, "AskUserQuestion", bridgeInput(), "1s")
	if out["permissionDecision"] != "deny" {
		t.Fatalf("resume %+v", out)
	}
	thread, err := x.worker.Thread(x.ctx, x.task.ThreadID)
	if err != nil {
		t.Fatal(err)
	}
	count := 0
	for _, m := range thread {
		if m.Ask {
			count++
		}
	}
	if count != 1 {
		t.Fatalf("sent %d questions", count)
	}
}

func TestAskingBridgeTimeoutCancelsSingleUseQuestion(t *testing.T) {
	x := newAskingBridgeFixture(t, false)
	result := make(chan map[string]any, 1)
	go func() { result <- x.hook(t, "AskUserQuestion", bridgeInput(), "1s") }()
	q := x.awaitQuestion(t, "")
	out := <-result
	if out["permissionDecision"] != "deny" || !strings.Contains(out["permissionDecisionReason"].(string), "end your turn") {
		t.Fatalf("timeout %+v", out)
	}
	late, err := x.owner.ConsoleSteer(x.ctx, x.task.ID, "Use the existing renderer")
	if err != nil || late.Answers != "" {
		t.Fatal(err)
	}
	out = x.hook(t, "AskUserQuestion", bridgeInput(), "1s")
	if out["permissionDecision"] != "deny" {
		t.Fatalf("late answer %+v", out)
	}
	task, err := x.worker.GetMessage(x.ctx, x.task.ID)
	if err != nil || task.Asking == q.ID {
		t.Fatalf("question not answered %+v %v", task, err)
	}
}

func TestAskingBridgePeerCannotApprove(t *testing.T) {
	x := newAskingBridgeFixture(t, true)
	if x.task.FromOwner != "owner" {
		t.Fatal("fixture must include same-owner peer provenance")
	}
	out := x.hook(t, "AskUserQuestion", bridgeInput(), "1s")
	if out["permissionDecision"] != "deny" || !strings.Contains(out["permissionDecisionReason"].(string), "peer cannot approve") {
		t.Fatal(out)
	}
	task, err := x.worker.GetMessage(x.ctx, x.task.ID)
	if err != nil || task.Asking != "" {
		t.Fatalf("peer was asked for approval %+v %v", task, err)
	}
}

func TestAskingBridgeAmbiguousTaskDoesNotGuess(t *testing.T) {
	x := newAskingBridgeFixture(t, false)
	second, err := x.owner.ConsoleSend(x.ctx, api.SendRequest{To: "worker", Body: "another task"})
	if err != nil {
		t.Fatal(err)
	}
	if _, err := x.worker.Pull(x.ctx, 10, 0); err != nil {
		t.Fatal(err)
	}
	if err := x.worker.Ack(x.ctx, second.Message.ID); err != nil {
		t.Fatal(err)
	}
	delete(x.env.env, "MYCO_MESSAGE_ID")
	out := x.hook(t, "AskUserQuestion", bridgeInput(), "1s")
	if out["permissionDecision"] != "deny" || !strings.Contains(out["permissionDecisionReason"].(string), "exactly one") {
		t.Fatal(out)
	}
}

func TestAskingBridgePlanRequiresExactApproval(t *testing.T) {
	for _, answer := range []string{"Approve this plan", "Revise this plan", "Maybe later"} {
		t.Run(answer, func(t *testing.T) {
			x := newAskingBridgeFixture(t, false)
			result := make(chan map[string]any, 1)
			go func() {
				result <- x.hook(t, "ExitPlanMode", map[string]any{"plan": "1. Review the tests\n2. Run them", "planFilePath": "/fixture/plan.md", "allowedPrompts": []any{}}, "5s")
			}()
			x.awaitQuestion(t, "")
			if _, err := x.owner.ConsoleSteer(x.ctx, x.task.ID, answer); err != nil {
				t.Fatal(err)
			}
			out := <-result
			if answer == "Approve this plan" {
				if out["permissionDecision"] != "allow" || len(out["updatedInput"].(map[string]any)) != 1 {
					t.Fatal(out)
				}
			} else if out["permissionDecision"] != "deny" {
				t.Fatal(out)
			}
		})
	}
}

func TestAskingBridgeStopsWhenOriginalTaskStops(t *testing.T) {
	x := newAskingBridgeFixture(t, false)
	result := make(chan map[string]any, 1)
	go func() { result <- x.hook(t, "AskUserQuestion", bridgeInput(), "5s") }()
	x.awaitQuestion(t, "")
	if _, err := x.owner.ConsoleStop(x.ctx, x.task.ID); err != nil {
		t.Fatal(err)
	}
	out := <-result
	if out["permissionDecision"] != "deny" {
		t.Fatal(out)
	}
}

func TestAskingBridgeSequentialQuestionsPreserveFreeText(t *testing.T) {
	x := newAskingBridgeFixture(t, false)
	input := bridgeInput()
	questions := input["questions"].([]any)
	questions = append(questions, map[string]any{"question": "Which targets?", "multiSelect": true, "options": []any{map[string]any{"label": "Mac"}, map[string]any{"label": "Linux"}}})
	input["questions"] = questions
	result := make(chan map[string]any, 1)
	go func() { result <- x.hook(t, "AskUserQuestion", input, "5s") }()
	first := x.awaitQuestion(t, "")
	if _, err := x.owner.ConsoleSteer(x.ctx, x.task.ID, "Vue"); err != nil {
		t.Fatal(err)
	}
	second := x.awaitQuestion(t, first.ID)
	if !strings.Contains(second.Body, "labels separated by commas") {
		t.Fatal(second.Body)
	}
	if _, err := x.owner.ConsoleSteer(x.ctx, x.task.ID, "Mac, Linux"); err != nil {
		t.Fatal(err)
	}
	out := <-result
	if out["permissionDecision"] != "allow" {
		t.Fatal(out)
	}
	answers := out["updatedInput"].(map[string]any)["answers"].(map[string]any)
	if answers["Which framework?"] != "Vue" || answers["Which targets?"] != "Mac, Linux" {
		t.Fatal(answers)
	}
}

func TestAskingBridgeUncertainSendIsNotReplayed(t *testing.T) {
	x := newAskingBridgeFixture(t, false)
	var posts atomic.Int32
	proxy := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.Method == "POST" && r.URL.Path == "/v1/messages/"+x.task.ID+"/progress" {
			body, err := io.ReadAll(r.Body)
			if err != nil {
				t.Error(err)
				w.WriteHeader(http.StatusBadRequest)
				return
			}
			r.Body = io.NopCloser(bytes.NewReader(body))
			var in api.ReplyRequest
			if json.Unmarshal(body, &in) == nil && in.AskRunning {
				posts.Add(1)
				rec := httptest.NewRecorder()
				x.hub.h.Handler.ServeHTTP(rec, r)
				// Only lose the native question's response. Denial reports
				// share this endpoint but are not duplicate questions.
				w.WriteHeader(http.StatusBadGateway)
				return
			}
		}
		x.hub.h.Handler.ServeHTTP(w, r)
	}))
	defer proxy.Close()
	cfg, err := config.Load(x.env.env["MYCO_CONFIG"])
	if err != nil {
		t.Fatal(err)
	}
	cfg.Hub = proxy.URL
	if err := config.Save(x.env.env["MYCO_CONFIG"], cfg); err != nil {
		t.Fatal(err)
	}
	x.env.env["MYCO_HUB"] = proxy.URL
	for i := 0; i < 2; i++ {
		out := x.hook(t, "AskUserQuestion", bridgeInput(), "1s")
		if out["permissionDecision"] != "deny" {
			t.Fatal(out)
		}
	}
	if posts.Load() != 1 {
		t.Fatalf("uncertain question sent %d times", posts.Load())
	}
	x.awaitQuestion(t, "")
	thread, err := x.worker.Thread(x.ctx, x.task.ThreadID)
	if err != nil {
		t.Fatal(err)
	}
	questions := 0
	for _, m := range thread {
		if m.Ask && m.ReplyTo == x.task.ID {
			questions++
		}
	}
	if questions != 1 {
		t.Fatalf("Hub created %d native questions after uncertain response", questions)
	}
}

func TestAskingBridgeDryRunDoesNotAsk(t *testing.T) {
	x := newAskingBridgeFixture(t, false)
	code, _, stderr := x.env.run(x.ctx, "agent", "runtime", "asking-hook", "--dry-run")
	if code != 10 {
		t.Fatalf("dry run: %d %s", code, stderr)
	}
	task, err := x.worker.GetMessage(x.ctx, x.task.ID)
	if err != nil || task.Asking != "" {
		t.Fatalf("dry run changed task %+v %v", task, err)
	}
}

func TestAskingBridgeMissingInputDeniesTaskDialog(t *testing.T) {
	for _, tool := range []string{"AskUserQuestion", "ExitPlanMode"} {
		t.Run(tool, func(t *testing.T) {
			x := newAskingBridgeFixture(t, false)
			// A malformed or older hook payload must not reopen the
			// session-only dialog while an owner task is active.
			payload, _ := json.Marshal(map[string]any{
				"hook_event_name": "PreToolUse", "tool_name": tool,
				"session_id": "local-hook-uuid", "tool_use_id": "missing-input",
			})
			var out, stderr bytes.Buffer
			code := cli.Run(x.ctx, []string{"agent", "runtime", "asking-hook"}, bytes.NewReader(payload), &out, &stderr, func(k string) string { return x.env.env[k] }, false)
			var result struct {
				Output struct {
					Decision string `json:"permissionDecision"`
					Reason   string `json:"permissionDecisionReason"`
				} `json:"hookSpecificOutput"`
			}
			if err := json.Unmarshal(out.Bytes(), &result); err != nil || code != 0 || result.Output.Decision != "deny" || !strings.Contains(result.Output.Reason, "Cannot read the native question") {
				t.Fatalf("missing input must deny: exit=%d output=%s stderr=%s decode=%v", code, out.String(), stderr.String(), err)
			}
			task, err := x.worker.GetMessage(x.ctx, x.task.ID)
			if err != nil || task.Asking != "" || task.Status != "acked" {
				t.Fatalf("missing input changed the task: %+v %v", task, err)
			}
		})
	}
}
