package codex

import (
	"context"
	"encoding/json"
	"fmt"

	"github.com/myco-ai/myco/internal/harness"
)

func nativeApprovalMethod(method string) bool {
	return method == "item/commandExecution/requestApproval" || method == "item/fileChange/requestApproval" || method == "item/permissions/requestApproval"
}

// Native grants are single-use accept responses only. Session/rule amendments
// and blanket permissions grants are deliberately unsupported.
func (s *appServer) answerNative(ctx context.Context, req harness.Request, msg rpcMessage, thread, turn, preview string) {
	var p struct {
		ThreadID           string            `json:"threadId"`
		TurnID             string            `json:"turnId"`
		ItemID             string            `json:"itemId"`
		Command            string            `json:"command"`
		Cwd                string            `json:"cwd"`
		Reason             string            `json:"reason"`
		GrantRoot          string            `json:"grantRoot"`
		AvailableDecisions []json.RawMessage `json:"availableDecisions"`
		Network            json.RawMessage   `json:"networkApprovalContext"`
	}
	valid := json.Unmarshal(msg.Params, &p) == nil && p.ThreadID == thread && p.TurnID == turn && p.ItemID != ""
	in := harness.NativeApproval{ID: string(msg.ID), Tool: msg.Method, RequiredAccess: harness.AccessFull}
	switch msg.Method {
	case "item/commandExecution/requestApproval":
		in.Operation = p.Command
		if in.Operation == "" {
			in.Operation = preview
		}
		if len(p.Network) > 0 && string(p.Network) != "null" {
			in.Operation = "Network access request: " + string(p.Network)
		}
		in.Delta = fmt.Sprintf("current sandbox -> this command outside the sandbox (filesystem writes outside the workspace and network access may be possible); cwd: %s", p.Cwd)
	case "item/fileChange/requestApproval":
		in.Operation = preview
		if p.GrantRoot != "" {
			in.Operation = "Apply pending file changes; requested root: " + p.GrantRoot + "; " + preview
		}
		in.Delta = "current writable workspace -> apply the displayed file changes outside the current write boundary (this request only)"
	default:
		in.RequiredAccess = ""
		in.Operation = "A native permissions grant was requested"
		in.Delta = "unsupported turn/session-wide grant; denied instead of extending permissions"
	}
	if p.Reason != "" {
		in.Delta += "; reason: " + p.Reason
	}
	if !valid {
		in.RequiredAccess = ""
		in.Operation = "Unbound or incomplete native approval request"
		in.Delta = "request does not match the active thread and turn"
	}
	if len(p.Network) > 0 && string(p.Network) != "null" {
		in.RequiredAccess = ""
		in.Delta = "managed network approvals can unblock a group of queued requests; a single-operation grant is unsupported"
	}
	if len(p.AvailableDecisions) > 0 {
		once := false
		for _, d := range p.AvailableDecisions {
			if string(d) == `"accept"` {
				once = true
			}
		}
		if !once {
			in.RequiredAccess = ""
			in.Delta = "the native server did not offer a one-time accept decision"
		}
	}
	allowed := false
	if req.OnNativeApproval != nil {
		allowed = req.OnNativeApproval(ctx, in)
	}
	if ctx.Err() != nil {
		return
	}
	if len(p.AvailableDecisions) > 0 {
		once := false
		for _, d := range p.AvailableDecisions {
			if string(d) == `"accept"` {
				once = true
			}
		}
		allowed = allowed && once
	}
	decision := "decline"
	if allowed && valid && in.RequiredAccess != "" {
		decision = "accept"
	}
	var result any = map[string]any{"decision": decision}
	if msg.Method == "item/permissions/requestApproval" {
		result = map[string]any{"permissions": map[string]any{}, "scope": "turn"}
	}
	_ = s.write(map[string]any{"id": msg.ID, "result": result})
}
