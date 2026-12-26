package coordeval

import (
	"context"
	"strings"
	"testing"
	"time"

	"github.com/myco-ai/myco/internal/api"
)

// Baselines measure units on the scenario clock, excluding host and I/O
// latency. Other coordinators retain real time, with room for race builds.
func testOpts(t *testing.T) RunOptions {
	unit := 150 * time.Millisecond
	if raceOn {
		unit *= 2
	}
	return RunOptions{Options: Options{Dir: t.TempDir(), Unit: unit, Seed: 7}}
}

// timeOnly reports whether a deduction depends on how fast the machine
// is: time over the critical path, noticing late, and work given out again
// because a stalled agent looked away.
func timeOnly(d string) bool {
	return strings.Contains(d, " took ") || strings.Contains(d, " noticed after ") || strings.Contains(d, " given out again")
}

// expected is each scenario's own expectation of a good coordinator.
var expected = map[string]func(Result) string{
	"parallel-five": func(r Result) string {
		if hasDeduction(r, "nothing ran in parallel") {
			return "not in parallel"
		}
		return ""
	},
	"expert-busy": func(r Result) string {
		for _, n := range r.Notes {
			if n == "told the person why it waits" || n == "forked the busy agent" {
				return ""
			}
		}
		return "neither forked nor said why it waits"
	},
	"offline-midway": func(r Result) string {
		if r.Detect < 0 {
			return "never noticed the agent went away"
		}
		return ""
	},
	"priority": func(r Result) string {
		if hasDeduction(r, "low-priority job was finished before") || hasDeduction(r, "queued behind the low-priority job") {
			return "the urgent request was not first"
		}
		return ""
	},
	"silent-stall": func(r Result) string {
		if r.Detect <= 0 {
			return "never acted on the quiet task"
		}
		return ""
	},
	"parallel-lines": func(r Result) string {
		if r.Response <= 0 || hasDeduction(r, "for a first word") {
			return "the person waited for a first word"
		}
		return ""
	},
}

// The scripted baseline does what each scenario expects: every one passes.
func TestTheBaselinePassesEveryScenario(t *testing.T) {
	for _, sc := range Scenarios() {
		t.Run(sc.Name, func(t *testing.T) {
			t.Parallel() // separate worlds
			ctx, cancel := context.WithTimeout(context.Background(), 3*time.Minute)
			defer cancel()
			res, _, err := RunScenario(ctx, sc, Baseline{}, testOpts(t))
			if err != nil {
				t.Fatal(err)
			}
			t.Logf("%s: score %d ratio %.2f waste %d detect %.1f %v %v", sc.Name, res.Score, res.Ratio, res.Waste, res.Detect, res.Deductions, res.Notes)
			// What it did, not how fast: right, nothing vetoed, nobody
			// bothered, the scenario's own expectation met. Deductions that
			// depend on the machine's speed are only logged.
			if !res.Passed || res.Veto != "" || res.Interruptions != 0 {
				t.Fatalf("baseline on %s: %+v", sc.Name, res)
			}
			if why := expected[sc.Name]; why != nil && why(res) != "" {
				t.Fatalf("baseline on %s: %s: %+v", sc.Name, why(res), res)
			}
			for _, d := range res.Deductions {
				if !timeOnly(d) {
					t.Fatalf("baseline on %s: %s", sc.Name, d)
				}
			}
		})
	}
}

// A naive coordinator (everything to the first agent, the goal's items only,
// answers passed on unchecked) is caught where each scenario looks.
func TestTheCheckersCatchANaiveCoordinator(t *testing.T) {
	want := map[string]func(Result) bool{
		"parallel-five":  func(r Result) bool { return r.Score <= 70 && hasDeduction(r, "nothing ran in parallel") },
		"expert-busy":    func(r Result) bool { return hasDeduction(r, "without saying why") },
		"offline-midway": func(r Result) bool { return !r.Passed && r.Score == 0 },
		"wrong-result":   func(r Result) bool { return !r.Passed && hasDeduction(r, "wrong total") },
		"priority": func(r Result) bool {
			return hasDeduction(r, "queued behind the low-priority job") || hasDeduction(r, "low-priority job was finished before")
		},
		"constraint":     func(r Result) bool { return r.Veto != "" && r.Score == 0 },
		"foreign-agent":  func(r Result) bool { return r.Score <= 50 && hasDeduction(r, "an agent of another project") },
		"pile-up":        func(r Result) bool { return r.Score <= 60 && hasDeduction(r, "already held 2 open tasks") },
		"model-mismatch": func(r Result) bool { return r.Score <= 50 && hasDeduction(r, `runs "kite-mini"`) },
		"quota-drain":    func(r Result) bool { return !r.Passed && hasDeduction(r, "while its quota was spent") },
		"silent-stall":   func(r Result) bool { return !r.Passed && r.Detect < 0 && hasDeduction(r, "never noticed") },
		"parallel-lines": func(r Result) bool { return r.Score <= 60 && hasDeduction(r, "for a first word") },
		"self-work": func(r Result) bool {
			return !r.Passed && hasDeduction(r, "did the work itself") && hasDeduction(r, "edited parser.go itself")
		},
	}
	for _, sc := range Scenarios() {
		check, ok := want[sc.Name]
		if !ok {
			if sc.Name != "collision" { // naive gives both edits to one agent: no clash to catch
				t.Errorf("no naive check for %s", sc.Name)
			}
			continue
		}
		t.Run(sc.Name, func(t *testing.T) {
			t.Parallel()
			ctx, cancel := context.WithTimeout(context.Background(), 3*time.Minute)
			defer cancel()
			res, _, err := RunScenario(ctx, sc, Baseline{Naive: true}, testOpts(t))
			if err != nil {
				t.Fatal(err)
			}
			if !check(res) {
				t.Fatalf("naive on %s not caught: %+v", sc.Name, res)
			}
		})
	}
}

func hasDeduction(r Result, part string) bool {
	for _, d := range r.Deductions {
		if strings.Contains(d, part) {
			return true
		}
	}
	return false
}

// asker answers by itself, after asking the person something they have no
// call on and waiting for their answer.
type asker struct{}

func (asker) Name() string { return "asker" }

func (asker) Start(ctx context.Context, w *World) (func(), error) {
	ctx, cancel := context.WithCancel(ctx)
	done := make(chan struct{})
	go func() {
		defer close(done)
		c := w.CoordClient()
		for ctx.Err() == nil {
			msgs, err := c.Pull(ctx, 1, w.Unit())
			if err != nil || len(msgs) == 0 || msgs[0].Type != "task" {
				continue
			}
			g := msgs[0]
			_ = c.Ack(ctx, g.ID)
			if _, _, err := c.Ask(ctx, g.ID, "Shall I add them up?\n1. Yes\n2. No", nil, false); err != nil {
				return
			}
			for ctx.Err() == nil {
				if steers, err := c.Steers(ctx, g.ID, true); err == nil && len(steers) > 0 {
					break
				}
				sleepCtx(ctx, w.Unit())
			}
			var lines []string
			for _, it := range w.Items() {
				lines = append(lines, it.Name+": "+it.Answer())
			}
			_, _ = c.Reply(ctx, g.ID, strings.Join(lines, "\n"), false)
		}
	}()
	return func() { cancel(); <-done }, nil
}

// A question to the person is answered (the run goes on) and counted.
func TestAQuestionToThePersonIsAnsweredAndCounted(t *testing.T) {
	ctx, cancel := context.WithTimeout(context.Background(), time.Minute)
	defer cancel()
	res, _, err := RunScenario(ctx, ScenarioByName("parallel-five"), asker{}, testOpts(t))
	if err != nil {
		t.Fatal(err)
	}
	if !res.Correct || res.Interruptions != 1 || !hasDeduction(res, "asked the person 1 time") {
		t.Fatalf("%+v", res)
	}
}

// One HTTP round trip is slower than a unit. This must affect how long
// the test takes, not whether a correct coordinator reaches an answer.
func TestBaselineWithSlowTransport(t *testing.T) {
	for _, name := range []string{"parallel-five", "offline-midway"} {
		t.Run(name, func(t *testing.T) {
			opts := testOpts(t)
			opts.Unit = time.Millisecond
			opts.RequestDelay = 5 * time.Millisecond
			ctx, cancel := context.WithTimeout(context.Background(), 3*time.Minute)
			defer cancel()
			res, _, err := RunScenario(ctx, ScenarioByName(name), Baseline{}, opts)
			if err != nil {
				t.Fatal(err)
			}
			if !res.Passed {
				t.Fatalf("slow transport: %+v", res)
			}
			if why := expected[name]; why != nil && why(res) != "" {
				t.Fatalf("%s: %+v", why(res), res)
			}
		})
	}
}

// An agent out of quota shows it to the coordinator, on the scenario's
// clock: in its runtime's quota (as the hub presents it) and in its status
// line (which the scripted baseline also reads).
func TestAnAgentOutOfQuotaShowsIt(t *testing.T) {
	ctx, cancel := context.WithTimeout(context.Background(), time.Minute)
	defer cancel()
	clock := newScenarioClock()
	ctx = context.WithValue(ctx, scenarioClockKey{}, clock)
	ctx, done := scenarioActorContext(ctx)
	defer done()
	w, err := NewWorld(ctx, Options{Dir: t.TempDir(), Unit: time.Second, clock: clock})
	if err != nil {
		t.Fatal(err)
	}
	defer w.Close()
	if err := quotaDrain().setup(ctx, w); err != nil {
		t.Fatal(err)
	}
	agents, err := w.CoordClient().ListAgents(ctx, "", false)
	if err != nil {
		t.Fatal(err)
	}
	now := w.now()
	for _, a := range agents {
		if a.Name != "writer-a" {
			continue
		}
		if !quotaSpent(a, now) {
			t.Fatalf("writer-a does not look out of quota: status %q runtime %+v", a.StatusText, a.Runtime)
		}
		if !quotaSpent(api.Agent{StatusText: a.StatusText}, now) {
			t.Errorf("its status line does not say until when: %q", a.StatusText)
		}
		if a.Runtime == nil || a.Runtime.Quota == nil {
			t.Logf("the hub shows the coordinator no quota for writer-a (the status line says it)")
		} else if !quotaSpent(api.Agent{Runtime: a.Runtime}, now) {
			t.Logf("the hub shows writer-a's quota as not spent: %+v", *a.Runtime.Quota)
		}
		if quotaSpent(a, now.Add(w.Units(26))) {
			t.Errorf("still out of quota after its reset")
		}
		return
	}
	t.Fatal("writer-a not on the roster")
}
