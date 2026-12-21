package runner

import (
	"context"
	"encoding/json"
	"errors"
	"strings"
	"testing"
	"time"

	"github.com/myco-ai/myco/internal/api"
	"github.com/myco-ai/myco/internal/harness"
)

type resumeHarness struct {
	fakeHarness
	snapshot harness.ResumeContext
	reads    int
}

func (h *resumeHarness) ResumeContext(string) harness.ResumeContext { h.reads++; return h.snapshot }

type resumeHub struct {
	*fakeHub
	progress []string
	err      error
}

func (h *resumeHub) Progress(_ context.Context, _ string, body string, _ bool) (*api.Message, error) {
	h.progress = append(h.progress, body)
	return &api.Message{}, h.err
}

func TestEstimateResumeThresholdsAndUnknown(t *testing.T) {
	now := time.Now()
	h := &resumeHarness{snapshot: harness.ResumeContext{InputTokens: 150000, CachedTokens: 145000, LastActivity: now.Add(-2 * time.Hour), Source: "fixture_single_call"}}
	e := EstimateResume(h, "session", ResumeWarning{}, now)
	if !e.Known || !e.Warn || e.EstimatedUncachedInputTokens != 150000 || e.Quota != "unknown" || e.Cache != "miss_assumed" {
		t.Fatal(e)
	}
	zero := int64(0)
	high := int64(200000)
	cases := []struct {
		name, session string
		cfg           ResumeWarning
		last          time.Time
		warn, known   bool
	}{
		{"disabled", "s", ResumeWarning{Tokens: &zero}, now.Add(-2 * time.Hour), false, true},
		{"higher threshold", "s", ResumeWarning{Tokens: &high}, now.Add(-2 * time.Hour), false, true},
		{"recent", "s", ResumeWarning{}, now.Add(-time.Minute), false, true},
		{"custom idle", "s", ResumeWarning{Idle: 3 * time.Hour}, now.Add(-2 * time.Hour), false, true},
		{"exact idle", "s", ResumeWarning{}, now.Add(-time.Hour), true, true},
		{"future mtime", "s", ResumeWarning{}, now.Add(time.Hour), false, false},
		{"unknown activity", "s", ResumeWarning{}, time.Time{}, false, false},
		{"new session", "", ResumeWarning{}, now.Add(-2 * time.Hour), false, false},
		{"unstarted session", harness.NewSessionMarker(), ResumeWarning{}, now.Add(-2 * time.Hour), false, false},
	}
	for _, tt := range cases {
		t.Run(tt.name, func(t *testing.T) {
			h.snapshot.LastActivity = tt.last
			e := EstimateResume(h, tt.session, tt.cfg, now)
			if e.Warn != tt.warn || e.Known != tt.known {
				t.Fatal(e)
			}
		})
	}
	if e := EstimateResume(fakeHarness{}, "s", ResumeWarning{}, now); e.Known || e.Warn {
		t.Fatal(e)
	}
}

func TestResumeWarningEncryptedTaskDoesNotOfferUnsupportedHandover(t *testing.T) {
	now := time.Now()
	hub := &resumeHub{fakeHub: newFakeHub()}
	h := &resumeHarness{snapshot: harness.ResumeContext{InputTokens: 200000, LastActivity: now.Add(-2 * time.Hour)}}
	r := New(hub, h, NewMemorySessions(), nil, Options{Now: func() time.Time { return now }}, quiet())
	r.warnResume(context.Background(), api.Message{ID: "task", Type: "task", E2E: true}, "session")
	if len(hub.progress) != 1 || strings.Contains(hub.progress[0], "handover --help") || !strings.Contains(hub.progress[0], "Handover is not available") {
		t.Fatal(hub.progress)
	}
}

func TestResumeWarningBeforeHarnessIsAdvisoryAndNumeric(t *testing.T) {
	for _, progressErr := range []error{nil, errors.New("hub unavailable")} {
		t.Run("progress", func(t *testing.T) {
			now := time.Now()
			task := api.Message{ID: "task", ThreadID: "thread", Type: "task", From: "peer"}
			hub := &resumeHub{fakeHub: newFakeHub(task), err: progressErr}
			ss := NewMemorySessions()
			_ = ss.Put("agent", "old-session")
			calls := 0
			h := &resumeHarness{snapshot: harness.ResumeContext{InputTokens: 150000, CachedTokens: 145000, LastActivity: now.Add(-2 * time.Hour), Source: "fixture_single_call"}}
			h.fn = func(req harness.Request) (harness.Result, error) {
				calls++
				if len(hub.progress) != 1 || req.SessionID != "old-session" || req.Fork {
					t.Fatalf("warning missing or session changed: %+v", req)
				}
				return harness.Result{SessionID: "old-session", Output: "continued"}, nil
			}
			r := New(hub, h, ss, nil, Options{Now: func() time.Time { return now }}, quiet())
			r.Handle(context.Background(), task)
			if calls != 1 || hub.replies[task.ID] != "continued" {
				t.Fatalf("warning blocked task: calls=%d replies=%v", calls, hub.replies)
			}
			body := hub.progress[0]
			_, data, ok := strings.Cut(body, "```json\n")
			if !ok {
				t.Fatal(body)
			}
			data, _, _ = strings.Cut(data, "\n```")
			var est ResumeEstimate
			if err := json.Unmarshal([]byte(data), &est); err != nil || !est.Warn || est.EstimatedUncachedInputTokens != 150000 {
				t.Fatalf("estimate %s %v", data, err)
			}
			if !strings.Contains(body, "handover summary") || !strings.Contains(body, "quota impact are unknown") {
				t.Fatal(body)
			}
		})
	}
}

func TestResumeWarningSkipsDisabledFreshAndNonTasks(t *testing.T) {
	now := time.Now()
	zero := int64(0)
	for _, tt := range []struct {
		typ, session string
		tokens       *int64
		last         time.Time
	}{
		{"task", "s", &zero, now.Add(-2 * time.Hour)},
		{"task", "", nil, now.Add(-2 * time.Hour)},
		{"note", "s", nil, now.Add(-2 * time.Hour)},
		{"task", "s", nil, now.Add(-time.Minute)},
	} {
		hub := &resumeHub{fakeHub: newFakeHub()}
		h := &resumeHarness{snapshot: harness.ResumeContext{InputTokens: 200000, LastActivity: tt.last}}
		r := New(hub, h, NewMemorySessions(), nil, Options{Now: func() time.Time { return now }, ResumeWarning: ResumeWarning{Tokens: tt.tokens}}, quiet())
		r.warnResume(context.Background(), api.Message{ID: "t", Type: tt.typ}, tt.session)
		if len(hub.progress) != 0 {
			t.Fatal(hub.progress)
		}
		if tt.tokens != nil && h.reads != 0 {
			t.Fatal("disabled profile read transcript")
		}
	}
}
