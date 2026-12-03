package claude

import (
	"bufio"
	"context"
	"encoding/json"
	"fmt"
	"io"
	"os"
	"os/exec"
	"path/filepath"
	"runtime"
	"strings"
	"testing"
	"time"

	"github.com/myco-ai/myco/internal/harness"
)

// A separate fixture process, with its own environment and cumulative ledger.
func TestLiveEnvironmentCLI(t *testing.T) {
	if os.Getenv("TEST_LIVE_ENV_CLI") != "1" {
		return
	}
	if os.Getenv("TEST_LIVE_ENV_CHILD") == "1" {
		// Wait until turn B is applied: this child must retain A's inherited value.
		switched := false
		for i := 0; i < 3000; i++ {
			if _, err := os.Stat(os.Getenv("TEST_LIVE_SWITCH")); err == nil {
				switched = true
				break
			}
			time.Sleep(time.Millisecond)
		}
		if !switched {
			os.Exit(9)
		}
		_ = os.WriteFile(os.Getenv("TEST_LIVE_CHILD_OUT"), []byte(os.Getenv("MYCO_MESSAGE_ID")), 0600)
		os.Exit(0)
	}
	log, err := os.OpenFile(os.Getenv("TEST_LOG"), os.O_CREATE|os.O_APPEND|os.O_WRONLY, 0600)
	if err != nil {
		os.Exit(3)
	}
	defer log.Close()
	fmt.Fprintln(log, "start")
	sid := "session-one"
	for i, a := range os.Args {
		if a == "--resume" && i+1 < len(os.Args) {
			sid = os.Args[i+1]
		}
	}
	send := func(v any) { b, _ := json.Marshal(v); fmt.Println(string(b)) }
	checkpoint := filepath.Join(os.Getenv("CLAUDE_CONFIG_DIR"), "projects", "project", sid+".jsonl")
	historyCost := 0.0
	if raw, err := os.ReadFile(checkpoint); err == nil {
		scan := bufio.NewScanner(strings.NewReader(string(raw)))
		for scan.Scan() {
			var state struct {
				Session string  `json:"sessionId"`
				Total   float64 `json:"totalCostUSD"`
			}
			if json.Unmarshal(scan.Bytes(), &state) == nil && state.Session == sid {
				historyCost = state.Total
			}
		}
	}
	mode := os.Getenv("TEST_ENV_MODE")
	initialTask := os.Getenv("MYCO_MESSAGE_ID")
	autonomous := false
	turns := 0
	applies := 0
	scan := bufio.NewScanner(os.Stdin)
	for scan.Scan() {
		var v struct {
			Type    string `json:"type"`
			ID      string `json:"request_id"`
			UUID    string `json:"uuid"`
			Request struct {
				Subtype  string `json:"subtype"`
				Settings struct {
					Env map[string]string `json:"env"`
				} `json:"settings"`
			} `json:"request"`
		}
		if json.Unmarshal(scan.Bytes(), &v) != nil {
			os.Exit(4)
		}
		if v.Type == "control_request" {
			fmt.Fprintln(log, "control:"+v.Request.Subtype)
			body := map[string]any{}
			if v.Request.Subtype == "apply_flag_settings" {
				applies++
				if (mode == "reject" || mode == "timeout") && applies > 1 {
					if mode == "timeout" {
						continue
					}
					send(map[string]any{"type": "control_response", "response": map[string]any{"subtype": "error", "request_id": v.ID}})
					continue
				}
				if mode == "unsupported" {
					send(map[string]any{"type": "control_response", "response": map[string]any{"subtype": "error", "request_id": v.ID}})
					continue
				}
				if os.Getenv("TEST_EXPECT_PROVIDER") != "" && v.Request.Settings.Env["ANTHROPIC_AUTH_TOKEN"] != os.Getenv("TEST_EXPECT_PROVIDER") {
					os.Exit(8)
				}
				for k, val := range v.Request.Settings.Env {
					if mode == "ack-only" {
						continue
					}
					if !strings.HasPrefix(k, "MYCO_") && !providerKey(k) {
						os.Exit(6)
					}
					_ = os.Setenv(k, val)
				}
				if applies > 1 {
					_ = os.WriteFile(os.Getenv("TEST_LIVE_SWITCH"), []byte("switch"), 0600)
				}
			}
			if v.Request.Subtype == "mcp_status" {
				if mode == "mcp" {
					body["mcpServers"] = []any{map[string]string{"name": "private-server"}}
				} else if mode != "malformed-mcp" {
					body["mcpServers"] = []any{}
				}
			}
			send(map[string]any{"type": "control_response", "response": map[string]any{"subtype": "success", "request_id": v.ID, "response": body}})
			continue
		}
		if v.Type != "user" {
			continue
		}
		turns++
		if autonomous {
			send(map[string]any{"type": "result", "session_id": sid, "user_message_uuid": "autonomous-not-user", "result": "AUTO-REPLY-TO-NOTIFICATION", "total_cost_usd": 1.0, "usage": map[string]int{"input_tokens": 99, "output_tokens": 99}})
			autonomous = false
		}
		fmt.Fprintf(log, "user:%s:%s:%s:%s\n", os.Getenv("MYCO_MESSAGE_ID"), os.Getenv("MYCO_THREAD_ID"), os.Getenv("MYCO_RUN_CONTEXT"), os.Getenv("MYCO_RUN_CONTEXT_BINDING"))
		if mode == "background" && turns == 1 {
			child := exec.Command(os.Args[0], "-test.run=^TestLiveEnvironmentCLI$")
			child.Env = append(os.Environ(), "TEST_LIVE_ENV_CHILD=1")
			if child.Start() != nil {
				os.Exit(7)
			}
			go child.Wait()
		}
		if mode == "cancel" && turns == 1 {
			marker := os.Getenv("TEST_LIVE_SWITCH")
			if _, err := os.Stat(marker); os.IsNotExist(err) {
				_ = os.WriteFile(marker, []byte("waited"), 0600)
				continue
			}
		}
		send(map[string]any{"type": "system", "subtype": "init", "session_id": sid})
		send(map[string]any{"type": "assistant", "session_id": sid, "message": map[string]any{"content": []any{map[string]string{"type": "text", "text": os.Getenv("MYCO_MESSAGE_ID")}}}})
		var job *exec.Cmd
		var finishJob io.WriteCloser
		if strings.HasPrefix(mode, "autonomous") && initialTask == "task-one" && turns == 1 {
			job = exec.Command("/bin/sh", "-c", "read -r finished")
			var err error
			finishJob, err = job.StdinPipe()
			if err != nil || job.Start() != nil {
				os.Exit(10)
			}
			if mode != "autonomous-unannounced" {
				send(map[string]any{"type": "system", "subtype": "task_started", "task_id": "background-A", "task_type": "local_bash"})
				send(map[string]any{"type": "background_tasks_changed", "tasks": []any{map[string]string{"id": "background-A", "status": "running"}}})
			}
		}
		resultUUID := v.UUID
		if mode == "wrong-result" {
			resultUUID = "some-other-user-message"
		}
		send(map[string]any{"type": "result", "subtype": "success", "user_message_uuid": resultUUID, "session_id": sid, "result": os.Getenv("MYCO_MESSAGE_ID"), "total_cost_usd": historyCost + float64(turns)*0.25, "usage": map[string]int{"input_tokens": 5, "output_tokens": 3}})
		if job != nil {
			// Release the job only after A's result has been written. Its completion
			// starts a CLI-owned turn without receiving another user message.
			_, _ = finishJob.Write([]byte("finished\n"))
			_ = finishJob.Close()
			if job.Wait() != nil {
				os.Exit(10)
			}
			send(map[string]any{"type": "system", "subtype": "task_notification", "task_id": "background-A", "status": "completed"})
			send(map[string]any{"type": "system", "subtype": "init", "session_id": sid})
			send(map[string]any{"type": "stream_event", "event": map[string]string{"type": "message_start"}})
			_ = os.WriteFile(filepath.Join(os.Getenv("HOME"), "auto-started"), []byte("ready"), 0600)
			autonomous = true
		}
		// Model-shaped idle output must not become the next task's response.
		send(map[string]any{"type": "assistant", "message": map[string]any{"content": []any{map[string]string{"type": "text", "text": "idle hook"}}}})
	}
	_ = os.MkdirAll(filepath.Dir(checkpoint), 0700)
	state, _ := json.Marshal(map[string]any{"type": "cost-state", "sessionId": sid, "totalCostUSD": historyCost + float64(turns)*0.25})
	_ = os.WriteFile(checkpoint, append(state, '\n'), 0600)
	os.Exit(0)
}

func environmentFixture(t *testing.T, mode string) (*claude, harness.Request, string) {
	t.Helper()
	if runtime.GOOS == "windows" {
		t.Skip("POSIX wrapper fixture")
	}
	c, req, log := liveFixture(t)
	bin, err := os.Executable()
	if err != nil {
		t.Fatal(err)
	}
	wrapper := filepath.Join(req.Workdir, "env-cli")
	if err = os.WriteFile(wrapper, []byte("#!/bin/sh\nexec \"$TEST_LIVE_BIN\" -test.run=^TestLiveEnvironmentCLI$ -- \"$@\"\n"), 0700); err != nil {
		t.Fatal(err)
	}
	c.opts.Binary = wrapper
	req.Env = append(req.Env, "GORACE=atexit_sleep_ms=0", "TEST_LIVE_BIN="+bin, "TEST_LIVE_ENV_CLI=1", "TEST_ENV_MODE="+mode, "MYCO_THREAD_ID=thread-one", "MYCO_AGENT=agent-one", "MYCO_FROM=sender-a", "MYCO_MESSAGE_TYPE=task", "MYCO_PROJECT=project-one", "MYCO_RUN_CONTEXT=stale-file", "MYCO_RUN_CONTEXT_BINDING=stale-binding", "TEST_LIVE_SWITCH="+filepath.Join(req.Workdir, "switch"), "TEST_LIVE_CHILD_OUT="+filepath.Join(req.Workdir, "child"))
	return c, req, log
}

func TestLiveNextMessageStartsColdWithFreshEnvironment(t *testing.T) {
	for _, observeFirst := range []bool{true, false} {
		t.Run(fmt.Sprint(observeFirst), func(t *testing.T) {
			c, req, log := environmentFixture(t, "")
			stages := map[string]int{}
			req.OnTiming = func(s string) { stages[s]++ }
			var usage []harness.Event
			observe := func(e harness.Event) {
				if e.Kind == "usage" {
					usage = append(usage, e)
				}
			}
			if observeFirst {
				req.OnEvent = observe
			}
			if err := c.Prepare(context.Background(), req); err != nil {
				t.Fatal(err)
			}
			firstProcess := preparedProcess(t, c, req)
			first := fixtureRun(t, c, req)
			req.SessionID = first.SessionID
			select {
			case <-firstProcess.exited:
			default:
				t.Fatal("completed task retained its CLI")
			}
			req.Env = append(req.Env, "MYCO_MESSAGE_ID=task-two", "MYCO_FROM=sender-b", "MYCO_MESSAGE_TYPE=note")
			req.OnEvent = observe
			if err := c.Prepare(context.Background(), req); err != nil {
				t.Fatal(err)
			}
			second := fixtureRun(t, c, req)
			if second.Output != "task-two" {
				t.Fatal(second)
			}
			if stages["process_started"] != 2 || stages["first_cli_event"] != 2 || stages["claude_process_reused"] != 2 {
				t.Fatal(stages)
			}
			want := 1
			if observeFirst {
				want = 2
			}
			if len(usage) != want {
				t.Fatal(usage)
			}
			for _, u := range usage {
				if u.CostUSD != 0.25 || u.InputTokens != 5 || u.OutputTokens != 3 {
					t.Fatal(u)
				}
			}
			raw := logText(t, log)
			if strings.Count(raw, "start\n") != 2 || !strings.Contains(raw, "user:task-two:thread-one::") || strings.Contains(raw, "apply_flag_settings") {
				t.Fatal(raw)
			}
		})
	}
}

func TestLiveDoesNotRelyOnEnvironmentControlAcks(t *testing.T) {
	for _, mode := range []string{"reject", "timeout", "unsupported", "mcp", "malformed-mcp"} {
		t.Run(mode, func(t *testing.T) {
			c, req, log := environmentFixture(t, mode)
			first := fixtureRun(t, c, req)
			req.SessionID = first.SessionID
			req.Env = append(req.Env, "MYCO_MESSAGE_ID=task-two")
			second := fixtureRun(t, c, req)
			if second.Output != "task-two" {
				t.Fatal(second)
			}
			raw := logText(t, log)
			if strings.Count(raw, "start\n") != 2 || strings.Count(raw, "user:task-one:") != 1 || strings.Count(raw, "user:task-two:") != 1 {
				t.Fatal("cold fallback replayed or retained", raw)
			}
		})
	}
}

func TestLiveThreadAndStaticConfigurationChangesStayCold(t *testing.T) {
	for _, key := range []string{"MYCO_THREAD_ID", "MYCO_AGENT", "MYCO_TOKEN", "MYCO_PROJECT", "OTHER_ENV"} {
		t.Run(key, func(t *testing.T) {
			c, req, log := environmentFixture(t, "")
			first := fixtureRun(t, c, req)
			req.SessionID = first.SessionID
			req.Env = append(req.Env, "MYCO_MESSAGE_ID=task-two", key+"=changed")
			fixtureRun(t, c, req)
			if strings.Count(logText(t, log), "start\n") != 2 {
				t.Fatal("cross-boundary reuse", key)
			}
		})
	}
}

func TestLiveResumedCostCheckpoint(t *testing.T) {
	c, req, _ := environmentFixture(t, "")
	req.SessionID = "saved"
	dir := filepath.Join(req.Workdir, "projects", "project")
	if err := os.MkdirAll(dir, 0700); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(dir, "saved.jsonl"), []byte("{\"type\":\"cost-state\",\"sessionId\":\"different\",\"totalCostUSD\":12}\n{\"type\":\"cost-state\",\"sessionId\":\"saved\",\"totalCostUSD\":0.10}\n"), 0600); err != nil {
		t.Fatal(err)
	}
	var usage []harness.Event
	req.OnEvent = func(e harness.Event) {
		if e.Kind == "usage" {
			usage = append(usage, e)
		}
	}
	fixtureRun(t, c, req)
	req.Env = append(req.Env, "MYCO_MESSAGE_ID=task-two")
	fixtureRun(t, c, req)
	if len(usage) != 2 || usage[0].CostUSD < 0.249999 || usage[0].CostUSD > 0.250001 || usage[1].CostUSD < 0.249999 || usage[1].CostUSD > 0.250001 {
		t.Fatal(usage)
	}
}

func TestLiveUnknownOrResetCostDoesNotChargeHistory(t *testing.T) {
	p := &liveProcess{}
	for _, input := range []string{`{"total_cost_usd":10,"usage":{"input_tokens":5}}`, `{"total_cost_usd":10.25}`, `{"total_cost_usd":0}`, `{"total_cost_usd":0.25}`, `{}`, `{"total_cost_usd":null}`, `{"total_cost_usd":12}`} {
		var v map[string]json.RawMessage
		if err := json.Unmarshal(p.accountResult([]byte(input)), &v); err != nil {
			t.Fatal(err)
		}
		var cost float64
		_ = json.Unmarshal(v["total_cost_usd"], &cost)
		if cost != 0 && cost != 0.25 {
			t.Fatal("history or reset double charged", cost)
		}
	}
}

func TestLiveCancelledReusableTurnStartsNextMessageCold(t *testing.T) {
	c, req, log := environmentFixture(t, "cancel")
	req.SessionID = "existing"
	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()
	done := make(chan error, 1)
	go func() { _, err := c.Run(ctx, req); done <- err }()
	deadline := time.After(3 * time.Second)
	for {
		raw, _ := os.ReadFile(log)
		if strings.Contains(string(raw), "user:task-one:") {
			break
		}
		select {
		case <-deadline:
			t.Fatal("no user delivery")
		case <-time.After(time.Millisecond):
		}
	}
	cancel()
	select {
	case err := <-done:
		if err == nil {
			t.Fatal("cancel succeeded")
		}
	case <-time.After(8 * time.Second):
		t.Fatal("cancel did not reap")
	}
	req.Env = append(req.Env, "MYCO_MESSAGE_ID=task-two")
	second := fixtureRun(t, c, req)
	if second.Output != "task-two" || strings.Count(logText(t, log), "start\n") != 2 {
		t.Fatal(second, logText(t, log))
	}
}

func TestLiveChangedCLIOrConfigurationReapsPreparation(t *testing.T) {
	for _, change := range []string{"binary", "binary-replacement", "model", "effort", "access", "provider", "settings", "credentials"} {
		t.Run(change, func(t *testing.T) {
			c, req, log := environmentFixture(t, "")
			req.SessionID = "existing"
			if err := c.Prepare(context.Background(), req); err != nil {
				t.Fatal(err)
			}
			old := preparedProcess(t, c, req)
			switch change {
			case "binary":
				data, err := os.ReadFile(c.opts.Binary)
				if err != nil {
					t.Fatal(err)
				}
				if err = os.WriteFile(c.opts.Binary, append(data, []byte("# new installed CLI\n")...), 0700); err != nil {
					t.Fatal(err)
				}
			case "binary-replacement":
				st, err := os.Stat(c.opts.Binary)
				if err != nil {
					t.Fatal(err)
				}
				data, err := os.ReadFile(c.opts.Binary)
				if err != nil {
					t.Fatal(err)
				}
				replacement := c.opts.Binary + ".new"
				if err = os.WriteFile(replacement, data, 0700); err != nil {
					t.Fatal(err)
				}
				if err = os.Chtimes(replacement, st.ModTime(), st.ModTime()); err != nil {
					t.Fatal(err)
				}
				if err = os.Rename(replacement, c.opts.Binary); err != nil {
					t.Fatal(err)
				}
			case "model":
				req.Model = "selection"
			case "effort":
				req.Effort = "high"
			case "access":
				req.Access = harness.AccessReadonly
			case "provider":
				req.Provider = &harness.ProviderSettings{Env: map[string]string{"ANTHROPIC_AUTH_TOKEN": "fixture-only"}}
			case "settings":
				if err := os.WriteFile(filepath.Join(req.Workdir, "settings.json"), []byte(`{"env":{"CONFIG":"new"}}`), 0600); err != nil {
					t.Fatal(err)
				}
			case "credentials":
				if err := os.WriteFile(filepath.Join(req.Workdir, ".credentials.json"), []byte(`{"fixture":"changed"}`), 0600); err != nil {
					t.Fatal(err)
				}
			}
			fixtureRun(t, c, req)
			select {
			case <-old.exited:
			default:
				t.Fatal("old process not reaped")
			}
			if strings.Count(logText(t, log), "start\n") != 2 {
				t.Fatal(change, logText(t, log))
			}
		})
	}
}

func TestLiveCompletedIdleProcessExpires(t *testing.T) {
	c, req, _ := environmentFixture(t, "")
	req.SessionID = "existing"
	if err := c.Prepare(context.Background(), req); err != nil {
		t.Fatal(err)
	}
	p := preparedProcess(t, c, req)
	c.idleTimeout = 20 * time.Millisecond
	fixtureRun(t, c, req)
	select {
	case <-p.exited:
	case <-time.After(2 * time.Second):
		t.Fatal("completed process retained past idle expiry")
	}
}

func TestLiveColdMessagesPreservePinnedProvider(t *testing.T) {
	c, req, log := environmentFixture(t, "")
	req.Provider = &harness.ProviderSettings{Env: map[string]string{"ANTHROPIC_AUTH_TOKEN": "pinned-fixture"}}
	req.Env = append(req.Env, "TEST_EXPECT_PROVIDER=pinned-fixture")
	first := fixtureRun(t, c, req)
	req.SessionID = first.SessionID
	req.Env = append(req.Env, "MYCO_MESSAGE_ID=task-two")
	second := fixtureRun(t, c, req)
	if second.Output != "task-two" || strings.Count(logText(t, log), "start\n") != 2 {
		t.Fatal("provider settings dropped on cold launch", second, logText(t, log))
	}
}

func TestColdSettingsPinRealTaskEnvironment(t *testing.T) {
	c, req, _ := environmentFixture(t, "")
	req.Provider = &harness.ProviderSettings{Env: map[string]string{"ANTHROPIC_AUTH_TOKEN": "fixture-key", "MYCO_MESSAGE_ID": "wrong-provider-id"}}
	proc, clean, err := c.process(req, false)
	if err != nil {
		t.Fatal(err)
	}
	defer clean()
	var path string
	for i, arg := range proc.Args {
		if arg == "--settings" && i+1 < len(proc.Args) {
			path = proc.Args[i+1]
		}
	}
	raw, err := os.ReadFile(path)
	if err != nil {
		t.Fatal(err)
	}
	var settings struct {
		Env map[string]string `json:"env"`
	}
	if err = json.Unmarshal(raw, &settings); err != nil {
		t.Fatal(err)
	}
	if settings.Env["MYCO_MESSAGE_ID"] != "task-one" || settings.Env["MYCO_THREAD_ID"] != "thread-one" || settings.Env["MYCO_RUN_CONTEXT"] != "" || settings.Env["MYCO_RUN_CONTEXT_BINDING"] != "" || settings.Env["ANTHROPIC_AUTH_TOKEN"] != "fixture-key" {
		t.Fatal("cold settings lost routing or provider")
	}
}

func TestLiveUnqualifiedPreparationDoesNotCrossMessages(t *testing.T) {
	c, req, log := environmentFixture(t, "")
	if err := c.Prepare(context.Background(), req); err != nil {
		t.Fatal(err)
	}
	old := preparedProcess(t, c, req)
	// Even an unused preparation belongs to one immutable task environment.
	req.Env = append(req.Env, "MYCO_MESSAGE_ID=task-two")
	second := fixtureRun(t, c, req)
	if second.Output != "task-two" || strings.Count(logText(t, log), "start\n") != 2 {
		t.Fatal("unqualified preparation crossed a message boundary")
	}
	select {
	case <-old.exited:
	case <-time.After(2 * time.Second):
		t.Fatal("unqualified preparation was not reaped")
	}
}
