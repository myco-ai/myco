package cli

import (
	"context"
	"encoding/json"
	"io"
	"os"
	"path/filepath"
	"strings"
	"time"

	"github.com/myco-ai/myco/internal/api"
	"github.com/myco-ai/myco/internal/client"
	"github.com/myco-ai/myco/internal/config"
)

// A claude.ai cloud session (cli claude-cloud) has no runner to read its
// account's limits, and Claude Code's status line does not run there: the
// numbers are only in the session's event stream (rate_limit_event), which
// only the session itself can read (claude-code-remote list_events). Left
// to the agent, it was reported for days at a time, or never.
//
// So at the end of a turn (Claude Code's Stop hook, installed by myco join
// next to the asking hooks) myco looks, at most every few minutes:
//   - quota the computer already has (the status line's, a reached limit in
//     the transcript) is reported, as numbers, times and statuses only;
//   - for a claude-cloud agent whose quota the hub has not had for
//     stopQuotaStale, the hook asks Claude, once, to pipe that turn's
//     rate_limit_event to `myco agent runtime quota` before it stops. At
//     most once per stopQuotaAskEvery, never on a Stop it caused itself
//     (stop_hook_active), and never for an agent whose runner reports.

const (
	// stopQuotaCheckEvery bounds the hub calls of ending turns.
	stopQuotaCheckEvery = 5 * time.Minute
	// stopQuotaStale is how old the hub's quota may be before the session
	// is asked to report: well inside the hour after which pickers treat it
	// as unknown.
	stopQuotaStale = 30 * time.Minute
	// stopQuotaAskEvery bounds how often a session is asked.
	stopQuotaAskEvery = 40 * time.Minute
)

// stopQuotaState is the hook's memory for one session.
type stopQuotaState struct {
	CheckedAt time.Time `json:"checked_at"`
	AskedAt   time.Time `json:"asked_at,omitzero"`
}

func stopQuotaPath(dir, session string) string {
	return filepath.Join(dir, "state", "quota-stop", askingMarkerUnsafe.ReplaceAllString(session, "_")+".json")
}

func readStopQuotaState(path string) stopQuotaState {
	var st stopQuotaState
	if b, err := os.ReadFile(path); err == nil && len(b) < 4096 {
		_ = json.Unmarshal(b, &st)
	}
	return st
}

func writeStopQuotaState(path string, st stopQuotaState) {
	if b, err := json.Marshal(st); err == nil {
		_ = writePrivateFile(path, append(b, '\n'))
	}
}

// stopQuota runs on Claude Code's Stop hook. It writes a block decision to
// out only when it asks the session to report; otherwise nothing.
func (e *env) stopQuota(p askingHookPayload, session string, out io.Writer, now time.Time) {
	if session == "" || e.in.Getenv("MYCO_MESSAGE_ID") != "" {
		return // a runner's turn: the runner reports
	}
	path := stopQuotaPath(config.Dir(e.defaultPath), session)
	st := readStopQuotaState(path)
	if !st.CheckedAt.IsZero() && now.Sub(st.CheckedAt) < stopQuotaCheckEvery && now.After(st.CheckedAt) {
		return
	}
	live := e.sessionHookProfiles(session)
	if len(live) == 0 {
		return
	}
	st.CheckedAt = now
	ctx, cancel := context.WithTimeout(e.in.Ctx, 4*time.Second)
	defer cancel()
	ask := ""
	for _, pr := range live {
		c, err := client.New(pr.Config.Hub, pr.Config.Token)
		if err != nil {
			continue
		}
		reportSessionQuota(ctx, c, e.in.Getenv, now)
		reportStatusLineQuota(ctx, c, config.Dir(e.defaultPath), pr.Config.Agent, now)
		if ask != "" {
			continue
		}
		me, err := c.Me(ctx)
		if err != nil || me.Binding.Harness != "claude-cloud" {
			continue
		}
		var q *api.Quota
		if me.Runtime != nil {
			q = me.Runtime.Quota
		}
		if stopQuotaFresh(q, now) {
			continue
		}
		ask = stopQuotaCommand(pr.Path)
	}
	if ask != "" && !p.StopHookActive && (st.AskedAt.IsZero() || now.Sub(st.AskedAt) >= stopQuotaAskEvery || st.AskedAt.After(now)) {
		st.AskedAt = now
		writeStopQuotaState(path, st)
		reason := "myco: the hub has not had this session's usage limits for over 30 minutes, so coordinators cannot tell whether it can take work. " +
			"Before you stop: call claude-code-remote get_session with no id, then list_events with that session_id, kinds [\"rate_limit_event\"] and limit 100, " +
			"and pipe the unchanged result JSON to: " + ask + " (only usage numbers, times and statuses are sent; no account or tokens). " +
			"Do only that, then stop as you were going to; no reply about it is needed."
		b, _ := json.Marshal(map[string]string{"decision": "block", "reason": reason})
		_, _ = out.Write(append(b, '\n'))
		return
	}
	writeStopQuotaState(path, st)
}

// stopQuotaFresh: the hub's quota is recent enough, or a runner reports it.
func stopQuotaFresh(q *api.Quota, now time.Time) bool {
	if q == nil {
		return false
	}
	if q.ProfileRef != "" {
		return true
	}
	// When the numbers were observed: a late report of an old event is
	// not a fresh reading.
	return !q.At.IsZero() && now.Sub(q.At) <= stopQuotaStale
}

// stopQuotaCommand is the command to pipe to, with this identity's profile.
func stopQuotaCommand(path string) string {
	cmd := "myco agent runtime quota --file -"
	if path == "" {
		return cmd
	}
	return cmd + " --config '" + strings.ReplaceAll(path, "'", "'\\''") + "'"
}
