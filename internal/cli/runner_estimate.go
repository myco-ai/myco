package cli

import (
	"fmt"
	"io"
	"time"

	. "github.com/myco-ai/myco/internal/cli/cmdkit"
	"github.com/myco-ai/myco/internal/config"
	"github.com/myco-ai/myco/internal/harness"
	"github.com/myco-ai/myco/internal/harness/builtin"
	"github.com/myco-ai/myco/internal/runner"
)

func resumeWarningFlags() []Flag {
	return []Flag{
		{Name: "resume-warning-tokens", Kind: Int, Help: "Warn before resuming an idle context this large (default 100000 input tokens; 0 disables; single-agent override)"},
		{Name: "resume-warning-idle", Kind: Duration, Help: "Idle duration for the cache-miss estimate (default 1h; assumption, not a measured cache TTL; single-agent override)"},
	}
}

func resumeWarningOverrides(in *Invocation) (*int64, string) {
	var tokens *int64
	if in.IsSet("resume-warning-tokens") {
		v := int64(in.Int("resume-warning-tokens"))
		tokens = &v
	}
	idle := ""
	if in.IsSet("resume-warning-idle") {
		idle = in.String("resume-warning-idle")
	}
	return tokens, idle
}

func resumeWarningConfig(rc config.Runner, tokens *int64, idle string) (runner.ResumeWarning, error) {
	if tokens == nil {
		tokens = rc.ResumeWarningTokens
	}
	if tokens != nil && (*tokens < 0 || *tokens > 1_000_000_000) {
		return runner.ResumeWarning{}, errorf("invalid_config", ExitUsage, "set resume_warning_tokens to a number from 0 to 1000000000 (0 disables warnings)", "invalid resume warning threshold")
	}
	if idle == "" {
		idle = rc.ResumeWarningIdle
	}
	d := runner.DefaultResumeWarningIdle
	if idle != "" {
		var err error
		d, err = time.ParseDuration(idle)
		if err != nil || d < time.Second {
			return runner.ResumeWarning{}, errorf("invalid_config", ExitUsage, "set resume_warning_idle to a duration of at least 1s, such as 1h", "invalid resume warning idle duration")
		}
	}
	return runner.ResumeWarning{Tokens: tokens, Idle: d}, nil
}

func runnerEstimateCommand() *Command {
	return &Command{
		Name: "estimate", Summary: "Estimate an idle session's context reread without running an AI CLI or contacting its provider",
		Long: `Reads at most the last 4 MiB of the native transcript for the configured session.
Uses the last single-call input count, including cached input, never a session/turn total.
The idle threshold models a cache miss; it does not prove cache expiry. Subscription quota
percentages and new prompt/tool tokens cannot be inferred. Missing, compacted, unsupported
or unreadable history returns known=false. No task is held and no new session is started.`,
		Examples: []string{"myco runner estimate", "myco runner estimate --harness codex --session <id> --resume-warning-tokens 80000 --resume-warning-idle 2h"},
		Flags: append([]Flag{
			{Name: "harness", Kind: Enum, Values: []string{"claude", "codex"}, Help: "Native transcript format (default: current agent's harness)"},
			{Name: "session", Kind: String, Help: "Session to inspect (default: current agent's saved session_id)"},
		}, resumeWarningFlags()...),
		Run: handler(func(e *env) error {
			tokens, idle := resumeWarningOverrides(e.in)
			cfg, err := resumeWarningConfig(e.cfg.Runner, tokens, idle)
			if err != nil {
				return err
			}
			name := e.in.String("harness")
			if name == "" {
				name = e.cfg.Runner.Harness
				if name == "" {
					name = runnerHarnessFor(e.cfg.Harness)
				}
			}
			// Instantiation only; no version/help probe, run or provider lookup.
			var h harness.Harness
			if name == "claude" || name == "codex" {
				h, _ = builtin.Registry().New(name, harness.Options{})
			}
			session := e.in.String("session")
			if session == "" {
				session = e.cfg.SessionID
			}
			est := runner.EstimateResume(h, session, cfg, time.Now())
			return e.p.Print(est, func(w io.Writer) { fmt.Fprintln(w, est.Text()) })
		}),
	}
}
