package cli

import (
	"context"
	"encoding/json"
	"errors"
	"io"
	"strings"

	. "github.com/myco-ai/myco/internal/cli/cmdkit"
	"github.com/myco-ai/myco/internal/runcontext"
)

// Do not advertise the ancestry bridge to older runners: they would launch
// with placeholders before knowing whether wrappers or sandboxes can use it.
func runnerContextCommands() *Command {
	return (&Command{Name: "context", Summary: "Inspect reusable runner context support"}).Add(&Command{
		Name: "capabilities", Summary: "Print this CLI's supported task-context protocol (no Hub required)",
		Run: func(in *Invocation) error {
			return json.NewEncoder(in.Stdout).Encode(map[string]int{"run_context_protocol": 0})
		},
	})
}
func contextError() *Error {
	return errorf("run_context_invalid", ExitPermission, "use the active runner turn, or pass an explicit original task ID for background work; do not edit the context file", "runner task context is missing, inactive, invalid or superseded")
}
func bindCLIContext(ctx context.Context, getenv func(string) string, stderr io.Writer) (context.Context, func(string) string, bool) {
	s, get, err := runcontext.Resolve(getenv)
	if err != nil {
		(&Printer{Format: FormatJSON, Err: stderr}).PrintError(contextError())
		return ctx, getenv, false
	}
	if s != nil {
		ctx = runcontext.WithSnapshot(ctx, s)
	}
	return ctx, get, true
}

type explicitTaskContextKey struct{}

func explicitTaskContext(ctx context.Context) bool {
	v, _ := ctx.Value(explicitTaskContextKey{}).(bool)
	return v
}

func resolveContextFlags(ctx context.Context, cmd *Command, values map[string][]string, getenv func(string) string) error {
	for _, f := range cmd.AllFlags() {
		if explicitTaskContext(ctx) && runcontext.Reserved(f.Env) && len(values[f.Name]) == 0 {
			values[f.Name] = []string{""}
		}
		for i, v := range values[f.Name] {
			if v != runcontext.Sentinel {
				continue
			}
			s := runcontext.FromContext(ctx)
			if s == nil {
				return contextError()
			}
			resolved, ok := s.Value(f.Env)
			if !ok {
				return errorf("invalid_argument", ExitUsage, "omit the task flag and use myco defaults instead of shell task variables", "a task context placeholder is not valid for --%s", f.Name)
			}
			values[f.Name][i] = resolved
		}
	}
	return nil
}
func checkBoundTask(e *env, id string) error {
	if s := runcontext.FromContext(e.in.Ctx); s != nil && s.Type == "task" && strings.TrimSpace(id) != s.Message {
		return errorf("run_context_mismatch", ExitPermission, "omit the task/message flag to bind to this turn", "the requested task is not this runner turn's task")
	}
	return nil
}

// Setup runs inside receipt capture, and nested invocations keep their original
// snapshot rather than silently adopting a newer task.
func prepareCLIContext(ctx context.Context, cmd *Command, values map[string][]string, getenv func(string) string, stderr io.Writer) (context.Context, func(string) string, bool) {
	if s := runcontext.FromContext(ctx); s != nil {
		if s.Check() != nil {
			(&Printer{Format: FormatJSON, Err: stderr}).PrintError(contextError())
			return ctx, getenv, false
		}
		return ctx, getenv, true
	}
	snapshot, get, err := runcontext.Resolve(getenv)
	if err != nil {
		// Explicit task selection is allowed, but never mix it with defaults from
		// a generation this launching process does not belong to.
		if explicitContextTask(cmd, values) {
			return context.WithValue(ctx, explicitTaskContextKey{}, true), func(k string) string {
				if k == "MYCO_MESSAGE_ID" {
					return runcontext.Sentinel
				} // runner identity, never a routing default
				if runcontext.Reserved(k) {
					return ""
				}
				return getenv(k)
			}, true
		}
		e := contextError()
		var origin *runcontext.OriginError
		if errors.As(err, &origin) {
			e = errorf("run_context_origin", ExitPermission, "pass --id <original-task-id> (or this command's --task/--message/--parent) explicitly; current-turn defaults are unavailable to this background process", "the launching process predates the active turn or its ancestry cannot be verified")
		}
		(&Printer{Format: FormatJSON, Err: stderr}).PrintError(e)
		return ctx, getenv, false
	}
	if snapshot != nil {
		ctx = runcontext.WithSnapshot(ctx, snapshot)
	}
	return ctx, get, true
}
func explicitContextTask(cmd *Command, values map[string][]string) bool {
	if cmd == nil {
		return false
	}
	for _, flag := range cmd.AllFlags() {
		if flag.Env != "MYCO_MESSAGE_ID" {
			continue
		}
		for _, v := range values[flag.Name] {
			if strings.TrimSpace(v) != "" && v != runcontext.Sentinel {
				return true
			}
		}
	}
	return false
}
