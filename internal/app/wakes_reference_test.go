package app_test

import (
	"strings"
	"testing"
	"time"

	"github.com/myco-ai/myco/internal/app"
	"github.com/myco-ai/myco/internal/domain"
)

func TestWakeReferencesPersistAndRefreshContent(t *testing.T) {
	r := newProjectWakeRig(t)
	rt := r.worker.Runtime
	rt.Features = "wake_reference_v1"
	r.must(r.agents.SetRuntime(r.ctx, r.worker.Name, rt))
	added, err := r.wakes.Create(r.ctx, app.Actor{Agent: r.worker}, "", app.WakeInput{Name: "review", Note: "original private instructions", Cron: "0 * * * *", Busy: "queue"}, false)
	r.must(err)
	id := added.Automation.Automation.ID
	fire := func(full bool, ordinal string) *domain.Message {
		t.Helper()
		result, err := r.wakes.Change(r.ctx, app.Actor{Agent: r.worker}, id, "run", false)
		r.must(err)
		if result.Run == nil || result.Run.Outcome != domain.RunSent {
			t.Fatalf("not sent: %+v", result)
		}
		m, err := r.messages.Get(r.ctx, result.Run.MessageID)
		r.must(err)
		if strings.Contains(m.Body, "private instructions") != full {
			t.Fatalf("full=%v: %s", full, m.Body)
		}
		for _, want := range []string{"Wake ID: " + id, "Trigger number: " + ordinal, "Triggered at: " + r.clock.t.Format(time.RFC3339), "Report: when done, reply with what you did"} {
			if !strings.Contains(m.Body, want) {
				t.Fatalf("missing %q in %s", want, m.Body)
			}
		}
		if !full && !strings.Contains(m.Body, "myco wake get --id "+id) {
			t.Fatal("missing recovery command")
		}
		return m
	}
	fire(true, "1")
	// Each fire reloads SQLite state; neither in-memory object nor run retention
	// decides whether the body has already been dispatched.
	fire(false, "2")
	saved, err := r.repo.Get(r.ctx, id)
	r.must(err)
	saved.Body = "changed private instructions"
	r.must(r.repo.Save(r.ctx, saved))
	fire(true, "3")
	fire(false, "4")
	saved, err = r.repo.Get(r.ctx, id)
	r.must(err)
	saved.Name = "renamed"
	r.must(r.repo.Save(r.ctx, saved))
	fire(false, "5")
	// A runner downgrade must always receive complete instructions.
	rt.Features = ""
	r.must(r.agents.SetRuntime(r.ctx, r.worker.Name, rt))
	fire(true, "6")
	rt.Features = "wake_reference_v1"
	r.must(r.agents.SetRuntime(r.ctx, r.worker.Name, rt))
	fire(true, "7")
	fire(false, "8")
	note, err := r.wakes.Note(r.ctx, app.Actor{Agent: r.worker}, id)
	r.must(err)
	if note.Body != "changed private instructions" {
		t.Fatal("lookup returned the reminder instead of the note")
	}
	for _, actor := range []app.Actor{{Agent: r.coord}, {Agent: r.second}, {Agent: r.outside}, {Admin: true}} {
		if _, err = r.wakes.Note(r.ctx, actor, id); !domain.IsCode(err, domain.CodeNotFound) {
			t.Fatalf("foreign lookup: %v", err)
		}
	}
	// The owning name alone is insufficient after identity replacement.
	replaced := *r.worker
	replaced.ID = "new-identity"
	if _, err = r.wakes.Note(r.ctx, app.Actor{Agent: &replaced}, id); !domain.IsCode(err, domain.CodeNotFound) {
		t.Fatalf("replacement lookup: %v", err)
	}
}

func TestWakeReferenceSteerAndSkippedFire(t *testing.T) {
	r := newProjectWakeRig(t)
	rt := r.worker.Runtime
	rt.Features = "wake_reference_v1"
	r.must(r.agents.SetRuntime(r.ctx, r.worker.Name, rt))
	added, err := r.wakes.Create(r.ctx, app.Actor{Agent: r.worker}, "", app.WakeInput{Name: "review", Note: "review full instructions", Cron: "0 * * * *", Busy: "steer"}, false)
	r.must(err)
	id := added.Automation.Automation.ID
	first, err := r.wakes.Change(r.ctx, app.Actor{Agent: r.worker}, id, "run", false)
	r.must(err)
	r.clock.t = r.clock.t.Add(time.Second)
	second, err := r.wakes.Change(r.ctx, app.Actor{Agent: r.worker}, id, "run", false)
	r.must(err)
	m, err := r.messages.Get(r.ctx, second.Run.MessageID)
	r.must(err)
	if m.Type != domain.TypeSteer || m.ReplyTo != first.Run.MessageID || strings.Contains(m.Body, "review full instructions") || !strings.Contains(m.Body, "Content unchanged: true") {
		t.Fatalf("steer: %+v", m)
	}
	r.must(r.settings.Set(r.ctx, "wake-policy:"+r.worker.ID, "off"))
	skipped, err := r.wakes.Change(r.ctx, app.Actor{Agent: r.worker}, id, "run", false)
	if err == nil && skipped.Run != nil && skipped.Run.Outcome == domain.RunSent {
		t.Fatal("off policy sent")
	}
	saved, err := r.repo.Get(r.ctx, id)
	r.must(err)
	if saved.Inputs["wake_delivery_count"] != "2" {
		t.Fatal("policy rejection consumed ordinal")
	}
}
