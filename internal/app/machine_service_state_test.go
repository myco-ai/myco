package app_test

import (
	"context"
	"strings"
	"testing"
	"time"

	"github.com/myco-ai/myco/internal/app"
	"github.com/myco-ai/myco/internal/domain"
	"github.com/myco-ai/myco/internal/infra/security"
	"github.com/myco-ai/myco/internal/infra/sqlite"
)

// The join reports how the runner runs in the background; a runner's own
// report (no service field) keeps it, a later join replaces it.
func TestMachineReportKeepsServiceState(t *testing.T) {
	ctx := context.Background()
	db, err := sqlite.Open(":memory:")
	if err != nil {
		t.Fatal(err)
	}
	defer db.Close()
	repo := sqlite.NewMachineRepo(db)
	now := time.Unix(1_000_000, 0)
	m := &domain.Machine{ID: "mch_a", FingerprintHash: strings.Repeat("a", 64), Name: "box", CreatedAt: now, LastSeenAt: now}
	if err := repo.Create(ctx, m); err != nil {
		t.Fatal(err)
	}
	s := app.NewMachineService(repo, sqlite.NewAgentRepo(db), nil, security.IDs{}, &fakeClock{t: now}, time.Minute)
	a := &domain.Agent{Name: "box-machine", MachineID: m.ID}
	report := func(svc *domain.MachineService) *domain.Machine {
		t.Helper()
		if _, err := s.Report(ctx, a, domain.MachineReport{Fingerprint: m.FingerprintHash, Service: svc}); err != nil {
			t.Fatal(err)
		}
		got, err := repo.Get(ctx, m.ID)
		if err != nil {
			t.Fatal(err)
		}
		return got
	}
	if got := report(&domain.MachineService{Manager: "none", Error: "systemctl --user: Failed to get D-Bus connection"}); got.ServiceManager != "none" || !strings.Contains(got.ServiceError, "D-Bus") {
		t.Fatalf("join: %+v", got)
	}
	if got := report(nil); got.ServiceManager != "none" || got.ServiceError == "" {
		t.Fatalf("a runner's report must keep it: %+v", got)
	}
	if got := report(&domain.MachineService{Manager: "systemd-system"}); got.ServiceManager != "systemd-system" || got.ServiceError != "" {
		t.Fatalf("re-join: %+v", got)
	}
	if _, err := s.Report(ctx, a, domain.MachineReport{Fingerprint: m.FingerprintHash, Service: &domain.MachineService{Error: strings.Repeat("x", 2000)}}); !domain.IsCode(err, domain.CodeInvalidArgument) {
		t.Fatalf("oversized: %v", err)
	}
}
