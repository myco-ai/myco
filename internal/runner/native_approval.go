package runner

import (
	"context"
	"fmt"
	"regexp"
	"strings"
	"sync"
	"sync/atomic"
	"time"

	"github.com/myco-ai/myco/internal/api"
	"github.com/myco-ai/myco/internal/harness"
	"github.com/myco-ai/myco/internal/mcp"
)

type nativeApprovalHub interface {
	Progress(context.Context, string, string, bool) (*api.Message, error)
	AskRunning(context.Context, string, string) (*api.Message, error)
	CancelAsk(context.Context, string, string, string) error
}
type nativeApprovalWait struct {
	answers  chan api.Message
	question string
}

var nativeAuthorizationPattern = regexp.MustCompile(`(?i)(authorization["']?\s*[:=]\s*["']?)(?:Bearer|Basic)\s+[^"'\s,;]+`)
var nativeFlagSecretPattern = regexp.MustCompile(`(?i)(--(?:token|api-key|password|secret)(?:=|\s+))(?:"[^"]*"|'[^']*'|[^\s,;]+)`)
var nativeSecretPattern = regexp.MustCompile(`(?i)((?:authorization|api[_-]?key|token|password|secret)["']?\s*[:=]\s*)(?:"[^"]*"|'[^']*'|[^\s,;]+)`)

func nativeApprovalText(req *harness.Request, text string) string {
	values := mcp.SecretValues(req.MCP)
	if req.Provider != nil {
		for _, v := range req.Provider.Env {
			if v != "" {
				values = append(values, v)
			}
		}
	}
	for _, kv := range req.Env {
		k, v, ok := strings.Cut(kv, "=")
		k = strings.ToUpper(k)
		if ok && v != "" && (strings.Contains(k, "TOKEN") || strings.Contains(k, "SECRET") || strings.Contains(k, "PASSWORD") || strings.Contains(k, "API_KEY")) {
			values = append(values, v)
		}
	}
	text = mcp.Redact(text, values)
	text = nativeAuthorizationPattern.ReplaceAllString(text, "${1}[redacted]")
	text = nativeFlagSecretPattern.ReplaceAllString(text, "${1}[redacted]")
	text = nativeSecretPattern.ReplaceAllString(text, "${1}[redacted]")
	if len(text) > 2400 {
		return text[:2400] + "…"
	}
	return text
}

func (r *Runner) nativeApprovalHandler(task api.Message, req *harness.Request, last *atomic.Int64) harness.NativeApprovalHandler {
	var serial sync.Mutex
	return func(ctx context.Context, in harness.NativeApproval) bool {
		serial.Lock()
		defer serial.Unlock()
		h, ok := r.hub.(nativeApprovalHub)
		text := nativeApprovalText(req, fmt.Sprintf("%s: %s\nPermission change: %s", in.Tool, in.Operation, in.Delta))
		truncated := strings.HasSuffix(text, "…")
		text = "> " + strings.ReplaceAll(text, "\n", "\n> ")
		progress := func(reason string) {
			body := "Native approval denied.\n" + text + "\nReason: " + reason + "\nThe task continues. The owner can set runner.native_approval: ask (or --native-approval ask), send the task personally from the App, and use the computer permissions settings (spawn.max_access) to configure an adequate local limit. A new attempt requires a new approval."
			if ok {
				c, stop := context.WithTimeout(context.WithoutCancel(ctx), 5*time.Second)
				defer stop()
				_, _ = h.Progress(c, task.ID, body, false)
			}
			if req.OnEvent != nil {
				req.OnEvent(harness.Event{Kind: "tool_result", Tool: "native_approval", ID: in.ID, Output: body, Failed: true})
			}
		}
		deny := func(reason string) bool { progress(reason); return false }
		if !ok {
			return deny("the Hub client does not support live approval questions")
		}
		if ctx.Err() != nil {
			return false
		}
		if in.RejectReason != "" {
			return deny(nativeApprovalText(req, in.RejectReason))
		}
		if _, err := harness.ParseAccess(string(in.RequiredAccess)); err != nil {
			return deny("the requested access level is not supported")
		}
		if truncated || len(in.Operation)+len(in.Delta)+len(in.Tool) > 2200 {
			return deny("the operation or permission change is too long to review completely")
		}
		if in.ID == "" || in.Tool == "" || in.Operation == "" || in.Delta == "" || in.RequiredAccess == "" {
			return deny("the native request did not provide a bounded, complete operation and permission change")
		}
		if req.NativeApprovalPolicy != harness.NativeApprovalAsk {
			return deny("runner.native_approval is deny")
		}
		read, ok := r.hub.(meReader)
		if !ok {
			return deny("the agent owner cannot be verified")
		}
		c, stop := context.WithTimeout(ctx, 5*time.Second)
		me, err := read.Me(c)
		stop()
		if err != nil || me == nil || me.OwnerID == "" || me.Owner == "" {
			return deny("the agent owner cannot be verified")
		}
		owner, ownerID := me.Owner, me.OwnerID
		if !harness.OwnerSentTask(ownerID, owner, task.Type, task.From) {
			return deny("only a task sent personally by this agent's owner may approve native permissions; peer tasks cannot authorize escalation")
		}
		if in.RequiredAccess.Rank() > r.accessLimit().Rank() {
			return deny("the request exceeds this machine's configured access limit")
		}
		wait := &nativeApprovalWait{answers: make(chan api.Message, 64)}
		r.mu.Lock()
		active := r.tasks[task.ID]
		if active != nil {
			active.approval = wait
		}
		r.mu.Unlock()
		if active == nil {
			return deny("the task is no longer running")
		}
		defer func() {
			r.mu.Lock()
			if t := r.tasks[task.ID]; t != nil && t.approval == wait {
				t.approval = nil
			}
			r.mu.Unlock()
		}()
		currentAccess := string(req.AccessOr(r.opts.Access))
		if currentAccess == "" {
			currentAccess = "native CLI default (no extra access assumed)"
		}
		question := "Approve this native operation once?\n" + text + fmt.Sprintf("\nCurrent access: %s. Requested access: %s. No persistent rule is added; every retry asks again.\n1. Approve once\n2. Deny", currentAccess, in.RequiredAccess)
		c, stop = context.WithTimeout(ctx, 10*time.Second)
		q, err := h.AskRunning(c, task.ID, question)
		stop()
		if err != nil || q == nil || q.ID == "" {
			return deny("the Hub could not create a live question; upgrade the Hub if it does not support ask_running")
		}
		r.mu.Lock()
		if t := r.tasks[task.ID]; t != nil && t.approval == wait {
			wait.question = q.ID
			if t.nativeQuestions == nil {
				t.nativeQuestions = map[string]bool{}
			}
			t.nativeQuestions[q.ID] = true
		}
		r.mu.Unlock()
		defer func() {
			c, stop := context.WithTimeout(context.WithoutCancel(ctx), 5*time.Second)
			defer stop()
			_ = h.CancelAsk(c, task.ID, q.ID, "Native approval question ended; any late answer cannot authorize an operation.")
		}()
		waitCtx, cancel := context.WithTimeout(ctx, 5*time.Minute)
		defer cancel()
		tick := time.NewTicker(time.Second)
		defer tick.Stop()
		for {
			select {
			case <-waitCtx.Done():
				return deny("the question timed out, was cancelled, or the task stopped")
			case <-tick.C:
				last.Store(time.Now().UnixNano())
			case answer := <-wait.answers:
				if answer.Answers != q.ID {
					r.routeSteer(ctx, r.log, answer)
					continue
				}
				if answer.ReplyTo != task.ID || answer.From != task.From {
					continue
				}
				choice := strings.ToLower(strings.TrimSpace(answer.Body))
				if choice != "1" && choice != "approve once" {
					return deny("the owner did not choose Approve once")
				}
				c, stop := context.WithTimeout(ctx, 5*time.Second)
				current, err := read.Me(c)
				stop()
				if err != nil || current == nil || current.OwnerID != ownerID || current.Owner != owner || in.RequiredAccess.Rank() > r.accessLimit().Rank() {
					return deny("the owner or local permission limit changed while waiting")
				}
				c, stop = context.WithTimeout(ctx, 5*time.Second)
				live, err := r.hub.GetMessage(c, task.ID)
				stop()
				if err != nil || live == nil || live.Status != "acked" || live.Asking != "" {
					return deny("the task or active question changed while waiting")
				}
				if ctx.Err() != nil {
					return false
				}
				if req.OnEvent != nil {
					req.OnEvent(harness.Event{Kind: "tool_result", Tool: "native_approval", ID: in.ID, Output: "Owner approved this native operation once. No persistent permission was granted."})
				}
				return true
			}
		}
	}
}
