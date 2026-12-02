package cli

import (
	"context"
	"encoding/json"
	"io"
	"strings"

	. "github.com/myco-ai/myco/internal/cli/cmdkit"
	"github.com/myco-ai/myco/internal/runcontext"
)

func runnerContextCommands() *Command {
	return (&Command{Name: "context", Summary: "Inspect reusable runner context support"}).Add(&Command{
		Name: "capabilities", Summary: "Print this CLI's supported task-context protocol (no Hub required)",
		Run: func(in *Invocation) error {
			return json.NewEncoder(in.Stdout).Encode(map[string]int{"run_context_protocol": runcontext.Protocol})
		},
	})
}
func contextError() *Error {
	return errorf("run_context_invalid", ExitPermission, "use the active runner turn; do not cache task IDs or edit the context file", "runner task context is missing, inactive, invalid or superseded")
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
func resolveContextFlags(ctx context.Context, cmd *Command, values map[string][]string, getenv func(string) string) error {
	for _, f := range cmd.AllFlags() {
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
func prepareCLIContext(ctx context.Context, args []string, getenv func(string) string, stderr io.Writer) (context.Context, func(string) string, bool) {
	static := len(args) == 1 && args[0] == "--version"
	for _, arg := range args {
		if arg == "--help" || arg == "-h" {
			static = true
		}
	}
	if len(args) > 0 && args[0] == "help" {
		static = true
	}
	if static {
		return ctx, getenv, true
	}
	if s := runcontext.FromContext(ctx); s != nil {
		if s.Check() != nil {
			(&Printer{Format: FormatJSON, Err: stderr}).PrintError(contextError())
			return ctx, getenv, false
		}
		return ctx, getenv, true
	}
	return bindCLIContext(ctx, getenv, stderr)
}
