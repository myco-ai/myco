//go:build unix

package runner

import (
	"bufio"
	"encoding/json"
	"fmt"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/myco-ai/myco/internal/api"
	"github.com/myco-ai/myco/internal/harness"
	"github.com/myco-ai/myco/internal/harness/acp"
	"github.com/myco-ai/myco/internal/harness/claude"
	"github.com/myco-ai/myco/internal/harness/codex"
	"github.com/myco-ai/myco/internal/runcontext"
)

// The native test executable doubles as three protocol fixtures. Production
// harnesses and the real runner handle both messages; no model/account is used.
func TestMain(m *testing.M) {
	cli := os.Getenv("MYCO_TEST_CONTEXT_AGENT")
	args := strings.Join(os.Args[1:], " ")
	if cli != "" && !strings.Contains(args, "-test.") {
		if strings.Contains(args, "app-server") || strings.Contains(args, "--acp-context-fixture") || strings.Contains(args, "stream-json") {
			contextAgentFixture(cli)
			os.Exit(0)
		}
		os.Exit(2) // never recurse into the suite on an unexpected child argv
	}
	os.Exit(m.Run())
}
func contextAgentFixture(cli string) {
	f, _ := os.OpenFile(os.Getenv("MYCO_TEST_CONTEXT_LOG"), os.O_CREATE|os.O_APPEND|os.O_WRONLY, 0600)
	defer f.Close()
	fmt.Fprintln(f, "process")
	out := json.NewEncoder(os.Stdout)
	send := func(v any) { _ = out.Encode(v) }
	response := func(id any, result any) { send(map[string]any{"jsonrpc": "2.0", "id": id, "result": result}) }
	notify := func(method string, p any) { send(map[string]any{"method": method, "params": p}) }
	scan := bufio.NewScanner(os.Stdin)
	scan.Buffer(make([]byte, 4096), 8<<20)
	n := 0
	for scan.Scan() {
		var in map[string]any
		if json.Unmarshal(scan.Bytes(), &in) != nil {
			continue
		}
		method, _ := in["method"].(string)
		if cli == "claude" {
			if in["type"] == "control_request" {
				send(map[string]any{"type": "control_response", "response": map[string]any{"subtype": "success", "request_id": in["request_id"], "response": map[string]any{}}})
				continue
			}
			if in["type"] != "user" {
				continue
			}
		} else {
			switch method {
			case "initialize":
				response(in["id"], map[string]any{"protocolVersion": 1, "agentCapabilities": map[string]any{"loadSession": true, "sessionCapabilities": map[string]any{"resume": map[string]any{}}}})
				continue
			case "initialized":
				continue
			case "config/read":
				response(in["id"], map[string]any{"config": map[string]any{}})
				continue
			case "thread/start", "thread/resume":
				response(in["id"], map[string]any{"thread": map[string]any{"id": "native-session"}, "model": "fixture-model"})
				continue
			case "session/new", "session/resume", "session/load":
				response(in["id"], map[string]any{"sessionId": "native-session"})
				continue
			case "session/prompt", "turn/start":
			default:
				continue
			}
		}
		s, get, err := runcontext.Resolve(os.Getenv)
		if err != nil || s != nil {
			fmt.Fprintln(f, "invalid-context")
			os.Exit(3)
		}
		if get("MYCO_MESSAGE_ID") == runcontext.Sentinel || get("MYCO_RUN_CONTEXT") != "" {
			fmt.Fprintln(f, "indirect-context-in-cold-process")
			os.Exit(4)
		}
		fmt.Fprintln(f, get("MYCO_MESSAGE_ID"))
		n++
		switch cli {
		case "claude":
			send(map[string]any{"type": "system", "subtype": "init", "session_id": "native-session"})
			send(map[string]any{"type": "assistant", "message": map[string]any{"content": []map[string]string{{"type": "text", "text": get("MYCO_MESSAGE_ID")}}}})
			send(map[string]any{"type": "result", "subtype": "success", "session_id": "native-session", "result": get("MYCO_MESSAGE_ID"), "usage": map[string]int{"input_tokens": 1, "output_tokens": 1}})
		case "codex":
			tid := fmt.Sprintf("turn-%d", n)
			response(in["id"], map[string]any{"turn": map[string]any{"id": tid}})
			notify("item/agentMessage/delta", map[string]any{"threadId": "native-session", "turnId": tid, "itemId": "message", "delta": get("MYCO_MESSAGE_ID")})
			notify("item/completed", map[string]any{"threadId": "native-session", "turnId": tid, "item": map[string]any{"id": "message", "type": "agentMessage", "text": get("MYCO_MESSAGE_ID")}})
			notify("turn/completed", map[string]any{"threadId": "native-session", "turn": map[string]any{"id": tid, "status": "completed"}})
		case "acp":
			notify("session/update", map[string]any{"sessionId": "native-session", "update": map[string]any{"sessionUpdate": "agent_message_chunk", "content": map[string]string{"type": "text", "text": get("MYCO_MESSAGE_ID")}}})
			response(in["id"], map[string]string{"stopReason": "end_turn"})
		}
	}
}
func TestNativeHarnessesKeepTasksInSeparateProcesses(t *testing.T) {
	for _, cli := range []string{"codex", "acp", "claude"} {
		for _, access := range []harness.Access{harness.AccessReadonly, harness.AccessWorkspace, harness.AccessFull} {
			t.Run(cli+"/"+string(access), func(t *testing.T) {
				dir := t.TempDir()
				bin := filepath.Join(dir, "myco")
				if err := os.WriteFile(bin, []byte("#!/bin/sh\nprintf '%s\\n' '{\"run_context_protocol\":2}'\n"), 0700); err != nil {
					t.Fatal(err)
				}
				exe, _ := os.Executable()
				options := harness.Options{Binary: exe, Access: access}
				var h harness.Harness
				var err error
				switch cli {
				case "codex":
					h, err = codex.New(options)
				case "claude":
					h, err = claude.New(options)
				case "acp":
					options.Args = []string{"--acp-context-fixture"}
					h, err = acp.New(options)
				}
				if err != nil {
					t.Fatal(err)
				}
				defer h.(interface{ Close() }).Close()
				a := api.Message{ID: "msg_first", ThreadID: "msg_thread", Type: "task", From: "sender"}
				b := a
				b.ID = "msg_second"
				hub := newFakeHub(a, b)
				log := filepath.Join(dir, "processes.txt")
				r := New(hub, h, NewMemorySessions(), nil, Options{Self: "fixture", StatePath: filepath.Join(dir, "state.json"), Workdir: dir, Env: []string{"HOME=" + dir, "CODEX_HOME=" + dir, "CLAUDE_CONFIG_DIR=" + dir, "MYCO_BIN=" + bin, "MYCO_TEST_CONTEXT_AGENT=" + cli, "MYCO_TEST_CONTEXT_LOG=" + log}}, quiet())
				r.Handle(t.Context(), a)
				r.Handle(t.Context(), b)
				data, _ := os.ReadFile(log)
				wantProcesses := 2
				messages := strings.ReplaceAll(string(data), "process\n", "")
				if strings.Count(string(data), "process\n") != wantProcesses || messages != "msg_first\nmsg_second\n" {
					t.Fatalf("wrong native process/context lifecycle: %s", data)
				}
				hub.mu.Lock()
				defer hub.mu.Unlock()
				if hub.replies[a.ID] != "msg_first" || hub.replies[b.ID] != "msg_second" {
					t.Fatalf("native output was bound to the wrong task: %+v", hub.replies)
				}
			})
		}
	}
}
