package claude

import (
	"context"
	"encoding/json"
	"path/filepath"
	"strings"

	"github.com/myco-ai/myco/internal/harness"
)

type nativeControl struct {
	Type    string `json:"type"`
	ID      string `json:"request_id"`
	Request struct {
		Subtype string                     `json:"subtype"`
		Tool    string                     `json:"tool_name"`
		Input   map[string]json.RawMessage `json:"input"`
		ToolID  string                     `json:"tool_use_id"`
	} `json:"request"`
}

func nativeInputString(input map[string]json.RawMessage, key string) string {
	var s string
	_ = json.Unmarshal(input[key], &s)
	return s
}
func nativeWriteAccess(workdir, path string) harness.Access {
	// Resolve symlinked existing parents too; a missing destination is not proof
	// that its parent stays within the current writable workspace.
	resolve := func(path string) string {
		path, err := filepath.Abs(path)
		if err != nil {
			return ""
		}
		var suffix []string
		for {
			if real, err := filepath.EvalSymlinks(path); err == nil {
				for i := len(suffix) - 1; i >= 0; i-- {
					real = filepath.Join(real, suffix[i])
				}
				return real
			}
			parent := filepath.Dir(path)
			if parent == path {
				return ""
			}
			suffix = append(suffix, filepath.Base(path))
			path = parent
		}
	}
	if !filepath.IsAbs(path) {
		path = filepath.Join(workdir, path)
	}
	root, target := resolve(workdir), resolve(path)
	if root != "" && target != "" {
		rel, err := filepath.Rel(root, target)
		if err == nil && rel != ".." && !strings.HasPrefix(rel, ".."+string(filepath.Separator)) {
			return harness.AccessWorkspace
		}
	}
	return harness.AccessFull
}
func (p *liveProcess) answerNative(ctx context.Context, req harness.Request, control nativeControl) {
	in := harness.NativeApproval{ID: control.ID, Tool: control.Request.Tool}
	path := nativeInputString(control.Request.Input, "file_path")
	var initialWriteBoundary harness.Access
	switch control.Request.Tool {
	case "Bash":
		in.Operation = nativeInputString(control.Request.Input, "command")
		in.RequiredAccess = harness.AccessFull
		in.Delta = "native shell approval: execute this command; writes outside the workspace, network access, or an unsandboxed retry may be possible"
	case "Write", "Edit", "NotebookEdit":
		if path == "" {
			path = nativeInputString(control.Request.Input, "notebook_path")
		}
		in.Operation = control.Request.Tool + " " + path
		if path != "" {
			initialWriteBoundary = nativeWriteAccess(req.Workdir, path)
			in.RequiredAccess = harness.AccessFull
		}
		in.Delta = "native file approval can override the CLI write boundary: allow this write once with full local write capability; initial target boundary: " + string(initialWriteBoundary)
	case "Read":
		in.Operation = "Read " + path
		in.Delta = "native file approval: read this path once"
		if path != "" {
			in.RequiredAccess = harness.AccessReadonly
		}
	default:
		in.Operation = "Unsupported native tool approval: " + control.Request.Tool
		in.Delta = "cannot safely describe a bounded permission change; denied"
	}
	valid := control.ID != "" && control.Request.Subtype == "can_use_tool" && control.Request.Input != nil && control.Request.ToolID != ""
	if !valid {
		in.RequiredAccess = ""
		in.Operation = "Incomplete native approval request"
		in.Delta = "missing request/tool identity or complete arguments"
	}
	allowed := false
	if req.OnNativeApproval != nil {
		allowed = req.OnNativeApproval(ctx, in)
	}
	if ctx.Err() != nil {
		return
	}
	if control.Request.Subtype != "can_use_tool" {
		_, _ = p.send(ctx, map[string]any{"type": "control_response", "response": map[string]any{"subtype": "error", "request_id": control.ID, "error": "unsupported native control request"}})
		return
	}
	result := map[string]any{"behavior": "deny", "message": "myco declined this native approval. Continue with an allowed alternative; each retry needs a new owner approval.", "interrupt": false}
	if allowed && valid && (control.Request.Tool == "Write" || control.Request.Tool == "Edit" || control.Request.Tool == "NotebookEdit") && nativeWriteAccess(req.Workdir, path).Rank() > initialWriteBoundary.Rank() {
		allowed = false
		in.RejectReason = "The write target moved outside the approved write boundary while waiting. This operation was denied; retry with a new native request and approval."
		in.Delta = "approved workspace write -> outside-workspace write; the extra scope was not approved"
		if req.OnNativeApproval != nil {
			_ = req.OnNativeApproval(ctx, in)
		}
	}
	if allowed && valid && in.RequiredAccess != "" {
		result = map[string]any{"behavior": "allow", "updatedInput": control.Request.Input}
	}
	_, _ = p.send(ctx, map[string]any{"type": "control_response", "response": map[string]any{"subtype": "success", "request_id": control.ID, "response": result}})
}
