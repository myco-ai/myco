package app

import (
	"testing"
	"time"

	"github.com/myco-ai/myco/internal/domain"
)

func TestStateOfOnlyAckedIsWorking(t *testing.T) {
	now := time.Now()
	s := &OverviewService{onlineWindow: time.Minute}
	a := &domain.Agent{LastSeenAt: now}
	tests := []struct {
		name                   string
		counts                 map[domain.Status]int
		state                  AgentState
		queued, progress, held int
	}{
		{"queued", map[domain.Status]int{domain.StatusQueued: 1}, StatePending, 1, 0, 0},
		{"pulled but not acked", map[domain.Status]int{domain.StatusDelivered: 1}, StatePending, 1, 0, 0},
		{"acked", map[domain.Status]int{domain.StatusAcked: 1}, StateWorking, 0, 1, 0},
		{"held", map[domain.Status]int{domain.StatusHeld: 1}, StatePending, 0, 0, 1},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			var activity []domain.Activity
			if tt.counts[domain.StatusAcked] > 0 {
				activity = []domain.Activity{{ID: "task", At: now}}
			}
			got := s.stateOf(a, tt.counts, activity, now)
			if got.State != tt.state || got.Queued != tt.queued || got.InProgress != tt.progress || got.Held != tt.held {
				t.Fatalf("state=%s queued=%d in_progress=%d held=%d", got.State, got.Queued, got.InProgress, got.Held)
			}
		})
	}
}

// An acked task makes its agent "working" only while it shows life: the
// agent is online and the task was touched within 30 minutes (a session)
// or 5 (a runner, which reads its task every few seconds). Otherwise it
// is stale: still open, counted apart, and the agent is idle or offline.
func TestStateOfStaleTasks(t *testing.T) {
	now := time.Now()
	clock := fixedClock{now}
	p := NewPresence(clock, 30*time.Minute)
	s := &OverviewService{onlineWindow: time.Minute, presence: p}
	seen := now.Add(-10 * time.Second)
	online := &domain.Agent{Name: "sess", LastSeenAt: seen}
	away := &domain.Agent{Name: "gone", LastSeenAt: now.Add(-time.Hour)}
	runner := &domain.Agent{Name: "run", LastSeenAt: seen}
	p.RunnerPulled(runner.Name)
	acked := map[domain.Status]int{domain.StatusAcked: 2}
	acts := func(ages ...time.Duration) []domain.Activity {
		var out []domain.Activity
		for i, d := range ages {
			out = append(out, domain.Activity{ID: string(rune('a' + i)), At: now.Add(-d)})
		}
		return out
	}
	for _, tc := range []struct {
		name        string
		a           *domain.Agent
		acts        []domain.Activity
		state       AgentState
		live, stale int
	}{
		{"session, both lively", online, acts(time.Minute, 20*time.Minute), StateWorking, 2, 0},
		{"session, one left open", online, acts(time.Minute, 2*time.Hour), StateWorking, 1, 1},
		{"session, all left open", online, acts(31*time.Minute, 7*time.Hour), StateIdle, 0, 2},
		{"away", away, acts(time.Minute, time.Minute), StateOffline, 0, 2},
		{"runner, quiet for 6 minutes", runner, acts(30*time.Second, 6*time.Minute), StateWorking, 1, 1},
	} {
		t.Run(tc.name, func(t *testing.T) {
			got := s.stateOf(tc.a, acked, tc.acts, now)
			if got.State != tc.state || got.InProgress != tc.live || got.Stale != tc.stale || len(got.StaleIDs) != tc.stale {
				t.Fatalf("state=%s in_progress=%d stale=%d %v", got.State, got.InProgress, got.Stale, got.StaleIDs)
			}
		})
	}
}

func TestTaskStateOnlyAckedIsWorking(t *testing.T) {
	for _, tc := range []struct {
		status domain.Status
		want   string
	}{
		{domain.StatusQueued, "queued"},
		{domain.StatusDelivered, "queued"},
		{domain.StatusAcked, "working"},
		{domain.StatusHeld, "held"},
	} {
		if got := taskState(nil, nil, &domain.Message{Status: tc.status}); got != tc.want {
			t.Errorf("%s: got %s, want %s", tc.status, got, tc.want)
		}
	}
}

type fixedClock struct{ t time.Time }

func (c fixedClock) Now() time.Time { return c.t }

// Being reachable, including a long inbox wait, is not evidence of work.
// Fresh task reads from a real runner and progress after the wait began are.
func TestStateOfInboxWaitDoesNotKeepUnfinishedTasksWorking(t *testing.T) {
	now := time.Date(2030, 1, 2, 12, 0, 0, 0, time.UTC)
	clock := &fixedClock{t: now.Add(-2 * time.Minute)}
	p := NewPresence(clock, 30*time.Minute)
	done := p.Listen("worker")
	defer done()
	clock.t = now
	s := &OverviewService{onlineWindow: time.Minute, presence: p}
	a := &domain.Agent{Name: "worker", LastSeenAt: now}
	for _, tc := range []struct {
		name        string
		ages        []time.Duration
		state       AgentState
		live, stale int
	}{
		{"recent progress followed by waiting", []time.Duration{3 * time.Minute}, StateIdle, 0, 1},
		{"inbox heartbeat cannot revive old ack", []time.Duration{2 * time.Hour}, StateIdle, 0, 1},
		{"progress while listening remains working", []time.Duration{time.Minute}, StateWorking, 1, 0},
		{"one real task does not revive its old siblings", []time.Duration{3 * time.Minute, time.Minute}, StateWorking, 1, 1},
	} {
		t.Run(tc.name, func(t *testing.T) {
			var acts []domain.Activity
			for i, age := range tc.ages {
				acts = append(acts, domain.Activity{ID: string(rune('a' + i)), At: now.Add(-age)})
			}
			got := s.stateOf(a, map[domain.Status]int{domain.StatusAcked: len(acts)}, acts, now)
			if got.State != tc.state || got.InProgress != tc.live || got.Stale != tc.stale {
				t.Fatalf("state=%s live=%d stale=%d, want %s/%d/%d", got.State, got.InProgress, got.Stale, tc.state, tc.live, tc.stale)
			}
		})
	}
	// A runner may spend a long time thinking with no new model text. Its
	// task-status reads keep that specific task active, without a new pull.
	runner := &domain.Agent{Name: "runner", LastSeenAt: now}
	p.RunnerPulled(runner.Name)
	for _, age := range []time.Duration{30 * time.Second, 6 * time.Minute} {
		got := s.stateOf(runner, map[domain.Status]int{domain.StatusAcked: 1}, []domain.Activity{{ID: "running", At: now.Add(-age)}}, now)
		want := StateWorking
		if age >= StaleRunner {
			want = StateIdle
		}
		if got.State != want {
			t.Fatalf("runner activity age %v: %s, want %s", age, got.State, want)
		}
	}
}

func TestStateOfAckedCountsAndHeartbeatAreNotActivity(t *testing.T) {
	now := time.Date(2030, 1, 2, 12, 0, 0, 0, time.UTC)
	s := &OverviewService{onlineWindow: time.Minute}
	got := s.stateOf(&domain.Agent{Name: "worker", LastSeenAt: now}, map[domain.Status]int{domain.StatusAcked: 2}, nil, now)
	if got.State != StateIdle || got.InProgress != 0 || got.Stale != 2 {
		t.Fatalf("acked counts with no task activity: %+v", got)
	}
}

func TestOverlappingInboxWaitsDoNotEraseRealTaskActivity(t *testing.T) {
	start := time.Date(2030, 1, 2, 12, 0, 0, 0, time.UTC)
	clock := &fixedClock{t: start}
	p := NewPresence(clock, 30*time.Minute)
	first := p.Listen("worker")
	defer first()
	clock.t = start.Add(time.Minute)
	second := p.Listen("worker")
	defer second()
	check := func() {
		t.Helper()
		open, at, known := p.Wait("worker")
		if !known || !open || !at.Equal(start) {
			t.Fatalf("overlapping wait moved boundary: open=%v at=%v want=%v", open, at, start)
		}
		s := &OverviewService{onlineWindow: time.Minute, presence: p}
		got := s.stateOf(&domain.Agent{Name: "worker", LastSeenAt: clock.t}, map[domain.Status]int{domain.StatusAcked: 1}, []domain.Activity{{ID: "task", At: start.Add(30 * time.Second)}}, clock.t)
		if got.State != StateWorking {
			t.Fatalf("a background wait erased real task activity: %s", got.State)
		}
	}
	check()
	clock.t = start.Add(2 * time.Minute)
	second()
	check()
	clock.t = start.Add(3 * time.Minute)
	first()
	if open, at, known := p.Wait("worker"); !known || open || !at.Equal(clock.t) {
		t.Fatalf("closed boundary: open=%v at=%v", open, at)
	}
	clock.t = start.Add(4 * time.Minute)
	third := p.Listen("worker")
	defer third()
	if open, at, _ := p.Wait("worker"); !open || !at.Equal(clock.t) {
		t.Fatalf("a new wait must get a new boundary: %v %v", open, at)
	}
}
