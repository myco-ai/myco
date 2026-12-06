package app_test

import (
	"context"
	"reflect"
	"testing"
	"time"

	"github.com/myco-ai/myco/internal/app"
	"github.com/myco-ai/myco/internal/domain"
	"github.com/myco-ai/myco/internal/infra/security"
	"github.com/myco-ai/myco/internal/infra/sqlite"
)

type recipientOnlyMessages struct{ *sqlite.MessageRepo }

func (r recipientOnlyMessages) OpenCounts(context.Context) (map[domain.AgentName]map[domain.Status]int, error) {
	panic("single-agent read scanned all counters")
}
func (r recipientOnlyMessages) AckedActivity(context.Context) (map[domain.AgentName][]domain.Activity, error) {
	panic("single-agent read scanned all activity")
}

type legacyStateMessages struct{ domain.MessageRepository }

func TestOverviewStateUsesRecipientReadAndRetainsLegacyFallback(t *testing.T) {
	db, err := sqlite.Open(":memory:")
	if err != nil {
		t.Fatal(err)
	}
	defer db.Close()
	ar, mr := sqlite.NewAgentRepo(db), sqlite.NewMessageRepo(db)
	clock := &fakeClock{t: time.Now()}
	reg := app.NewAgentService(ar, security.Tokens{}, security.IDs{}, clock, time.Minute, nil)
	_, err = reg.Register(t.Context(), app.RegisterInput{Name: "worker"})
	if err != nil {
		t.Fatal(err)
	}
	global := app.NewOverviewService(ar, mr, clock, time.Minute)
	all, err := global.States(t.Context())
	if err != nil {
		t.Fatal(err)
	}
	fast := app.NewOverviewService(ar, recipientOnlyMessages{mr}, clock, time.Minute)
	got, err := fast.State(t.Context(), "worker")
	if err != nil {
		t.Fatal(err)
	}
	if !reflect.DeepEqual(got, all["worker"]) {
		t.Fatal("recipient state changed the public result")
	}
	legacy := app.NewOverviewService(ar, legacyStateMessages{mr}, clock, time.Minute)
	got, err = legacy.State(t.Context(), "worker")
	if err != nil || !reflect.DeepEqual(got, all["worker"]) {
		t.Fatalf("legacy fallback changed: %v", err)
	}
}
