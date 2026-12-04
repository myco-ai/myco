package claude

import (
	"context"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/myco-ai/myco/internal/harness"
)

func TestLiveAutonomousTurnCannotAnswerNextMessage(t *testing.T) {
	for _, mode := range []string{"autonomous", "autonomous-unannounced"} {
		t.Run(mode, func(t *testing.T) {
			c, req, log := environmentFixture(t, mode)
			req.SessionID = "existing"
			if err := c.Prepare(context.Background(), req); err != nil {
				t.Fatal(err)
			}
			previous := preparedProcess(t, c, req)
			first := fixtureRun(t, c, req)
			if first.Output != "task-one" {
				t.Fatal(first)
			}
			if _, err := os.Stat(filepath.Join(req.Workdir, "auto-started")); err != nil {
				t.Fatal("fixture did not start its autonomous turn", err)
			}
			req.SessionID = first.SessionID
			req.Env = append(req.Env, "MYCO_MESSAGE_ID=task-two")
			var events []harness.Event
			req.OnEvent = func(e harness.Event) { events = append(events, e) }
			if err := c.Prepare(context.Background(), req); err != nil {
				t.Fatal(err)
			}
			second := fixtureRun(t, c, req)
			if second.Output != "task-two" {
				t.Fatalf("autonomous A answered B: %q", second.Output)
			}
			select {
			case <-previous.exited:
			default:
				t.Fatal("old CLI overlapped the next message")
			}
			for _, e := range events {
				if strings.Contains(e.Text, "AUTO-REPLY") || e.InputTokens == 99 || e.OutputTokens == 99 || e.Kind == "usage" && e.CostUSD != 0.25 {
					t.Fatal("autonomous output or cost reached B", e)
				}
			}
			req.Env = append(req.Env, "MYCO_MESSAGE_ID=task-three")
			third := fixtureRun(t, c, req)
			if third.Output != "task-three" || strings.Count(logText(t, log), "start\n") != 3 {
				t.Fatal("answer drift persisted", third, logText(t, log))
			}
		})
	}
}

func TestLiveSuccessAckCannotQualifyEnvironmentReuse(t *testing.T) {
	c, req, log := environmentFixture(t, "ack-only")
	first := fixtureRun(t, c, req)
	req.SessionID = first.SessionID
	req.Env = append(req.Env, "MYCO_MESSAGE_ID=task-two")
	second := fixtureRun(t, c, req)
	if second.Output != "task-two" || strings.Count(logText(t, log), "start\n") != 2 {
		t.Fatalf("success ack left old task environment: %q", second.Output)
	}
}

func TestLiveForeignResultUUIDIsNotAcceptedOrReplayed(t *testing.T) {
	c, req, log := environmentFixture(t, "wrong-result")
	usage := 0
	req.OnEvent = func(e harness.Event) {
		if e.Kind == "usage" {
			usage++
		}
	}
	_, err := c.Run(context.Background(), req)
	if err == nil || !strings.Contains(err.Error(), "did not match") {
		t.Fatal("foreign result was accepted", err)
	}
	raw := logText(t, log)
	if strings.Count(raw, "user:") != 1 || strings.Count(raw, "start\n") != 1 || usage != 0 {
		t.Fatal("foreign turn was replayed or charged", raw, usage)
	}
}

func TestLiveIdlePreparationPoolIsBoundedAndKeepsActiveLease(t *testing.T) {
	c, req, _ := liveFixture(t)
	req.SessionID = "one"
	if err := c.Prepare(context.Background(), req); err != nil {
		t.Fatal(err)
	}
	first := preparedProcess(t, c, req)
	req.SessionID = "two"
	if err := c.Prepare(context.Background(), req); err != nil {
		t.Fatal(err)
	}
	second := preparedProcess(t, c, req)
	select {
	case <-first.exited:
	case <-time.After(2 * time.Second):
		t.Fatal("old idle preparation not evicted")
	}
	cfg, err := c.liveConfig(context.Background(), req)
	if err != nil {
		t.Fatal(err)
	}
	active, release, err := c.acquireLive(context.Background(), req, cfg)
	if err != nil {
		t.Fatal(err)
	}
	defer release()
	if active != second {
		t.Fatal("same-task handoff lost")
	}
	req.SessionID = "three"
	if err := c.Prepare(context.Background(), req); err != nil {
		t.Fatal(err)
	}
	third := preparedProcess(t, c, req)
	select {
	case <-active.done:
		t.Fatal("idle cap killed an active lease")
	default:
	}
	req.SessionID = "four"
	if err := c.Prepare(context.Background(), req); err != nil {
		t.Fatal(err)
	}
	select {
	case <-third.exited:
	case <-time.After(2 * time.Second):
		t.Fatal("idle pool grew unbounded")
	}
	select {
	case <-active.done:
		t.Fatal("idle eviction cancelled another invocation")
	default:
	}
}
