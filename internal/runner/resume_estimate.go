package runner

import (
	"context"
	"encoding/json"
	"fmt"
	"time"

	"github.com/myco-ai/myco/internal/api"
	"github.com/myco-ai/myco/internal/harness"
)

const (
	DefaultResumeWarningTokens int64 = 100_000
	DefaultResumeWarningIdle         = time.Hour
)

// ResumeWarning is local per-agent configuration. It never holds a task,
// launches a model, switches sessions or changes account permissions.
type ResumeWarning struct {
	Tokens *int64
	Idle   time.Duration
}

// ResumeEstimate is versioned numeric data also included in progress text.
// No subscription percentage is inferred from token counts.
type ResumeEstimate struct {
	Schema                       string `json:"schema"`
	Known                        bool   `json:"known"`
	Source                       string `json:"source,omitempty"`
	ContextInputTokens           int64  `json:"context_input_tokens,omitempty"`
	PreviousCachedInputTokens    int64  `json:"previous_cached_input_tokens,omitempty"`
	EstimatedUncachedInputTokens int64  `json:"estimated_uncached_input_tokens,omitempty"`
	IdleSeconds                  int64  `json:"idle_seconds"`
	WarningTokens                int64  `json:"warning_tokens"`
	WarningIdleSeconds           int64  `json:"warning_idle_seconds"`
	Warn                         bool   `json:"warn"`
	Cache                        string `json:"cache"`
	Quota                        string `json:"quota"`
}

func EstimateResume(h harness.Harness, session string, cfg ResumeWarning, now time.Time) ResumeEstimate {
	tokens, idle := DefaultResumeWarningTokens, cfg.Idle
	if cfg.Tokens != nil {
		tokens = *cfg.Tokens
	}
	if idle <= 0 {
		idle = DefaultResumeWarningIdle
	}
	e := ResumeEstimate{Schema: "myco.resume_estimate.v1", WarningTokens: tokens,
		WarningIdleSeconds: int64(idle / time.Second), Cache: "unknown", Quota: "unknown"}
	if session == "" || harness.IsNewSession(session) {
		return e
	}
	if src, ok := harness.ForkSource(session); ok {
		session = src
	}
	p, ok := h.(harness.ResumeContextReader)
	if !ok {
		return e
	}
	s := p.ResumeContext(session)
	if s.InputTokens <= 0 || s.LastActivity.IsZero() || s.LastActivity.After(now) {
		return e
	}
	e.Known, e.Source = true, s.Source
	e.IdleSeconds = int64(now.Sub(s.LastActivity) / time.Second)
	e.ContextInputTokens, e.PreviousCachedInputTokens = s.InputTokens, s.CachedTokens
	if now.Sub(s.LastActivity) >= idle {
		e.Cache = "miss_assumed"
		e.EstimatedUncachedInputTokens = s.InputTokens
		e.Warn = tokens > 0 && s.InputTokens >= tokens
	}
	return e
}

func (e ResumeEstimate) Text() string {
	if !e.Known {
		return "Resume cost is unknown: no recent single-call context metadata is available. Subscription quota impact is unknown."
	}
	if e.Cache != "miss_assumed" {
		return fmt.Sprintf("Last observed context: %d input tokens; idle %s. Cache state and subscription quota impact are unknown.", e.ContextInputTokens, (time.Duration(e.IdleSeconds) * time.Second).Round(time.Second))
	}
	return fmt.Sprintf("Resuming this idle conversation may reread about %d input tokens if its cache has expired (previously %d cached; idle %s). This estimates the previously observed context only; new prompt/tool tokens and subscription quota impact are unknown. Advisory only: the runner continues without waiting.", e.EstimatedUncachedInputTokens, e.PreviousCachedInputTokens, (time.Duration(e.IdleSeconds) * time.Second).Round(time.Second))
}

const resumeHandoverAdvice = "For a fresh session with a handover summary, the owner can use `myco agent handover --help`. Choose the intended machine, directory, CLI, model and access explicitly. This replaces the old session and requeues unfinished tasks; the summary contains open tasks and recent messages, not full native history. No session is changed automatically."

type resumeProgressHub interface {
	Progress(context.Context, string, string, bool) (*api.Message, error)
}

func (r *Runner) warnResume(ctx context.Context, m api.Message, session string) {
	if m.Type != "task" || session == "" || ctx.Err() != nil {
		return
	}
	// Explicitly disabled profiles avoid even reading native history.
	if r.opts.ResumeWarning.Tokens != nil && *r.opts.ResumeWarning.Tokens <= 0 {
		return
	}
	p, ok := r.hub.(resumeProgressHub)
	if !ok {
		return
	}
	e := EstimateResume(r.harness, session, r.opts.ResumeWarning, r.opts.Now())
	if !e.Warn {
		return
	}
	data, _ := json.Marshal(e)
	advice := resumeHandoverAdvice
	if m.E2E {
		advice = "Handover is not available in end-to-end encrypted workspaces. No session is changed automatically."
	}
	call, cancel := context.WithTimeout(ctx, 3*time.Second)
	defer cancel()
	// Existing progress works with old Hubs and seals E2E task bodies. Numeric
	// JSON is in the progress itself rather than an unencrypted roster field.
	if _, err := p.Progress(call, m.ID, e.Text()+"\n\n"+advice+"\n\n```json\n"+string(data)+"\n```", false); err != nil {
		r.log.Debug("resume estimate progress unavailable")
	}
}
