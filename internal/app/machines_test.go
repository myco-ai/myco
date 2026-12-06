package app_test

import (
	"context"
	"strings"
	"sync"
	"sync/atomic"
	"testing"
	"time"

	"github.com/myco-ai/myco/internal/app"
	"github.com/myco-ai/myco/internal/domain"
	"github.com/myco-ai/myco/internal/infra/security"
	"github.com/myco-ai/myco/internal/infra/sqlite"
)

// Two computers in a workspace never share a name: renaming one to
// another's name (letter case aside) is refused; its own name is fine.
func TestMachineRenameKeepsNamesUnique(t *testing.T) {
	ctx := context.Background()
	db, err := sqlite.Open(":memory:")
	if err != nil {
		t.Fatal(err)
	}
	repo := sqlite.NewMachineRepo(db)
	now := time.Unix(1_000_000, 0)
	for _, m := range []*domain.Machine{
		{ID: "mch_a", FingerprintHash: "aaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaa", Name: "laptop", CreatedAt: now, LastSeenAt: now},
		{ID: "mch_b", FingerprintHash: "bbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbb", Name: "laptop-2", CreatedAt: now, LastSeenAt: now},
	} {
		if err := repo.Create(ctx, m); err != nil {
			t.Fatal(err)
		}
	}
	s := app.NewMachineService(repo, sqlite.NewAgentRepo(db), nil, security.IDs{}, &fakeClock{t: now}, time.Minute)
	if _, err := s.Rename(ctx, "mch_b", "Laptop"); !domain.IsCode(err, domain.CodeConflict) {
		t.Fatalf("renaming to another computer's name: %v", err)
	}
	if _, err := s.Rename(ctx, "mch_b", "WSL"); err != nil {
		t.Fatal(err)
	}
	if _, err := s.Rename(ctx, "mch_a", "LAPTOP"); err != nil {
		t.Fatalf("its own name in other letter case: %v", err)
	}
}

type heldMachineReportRepo struct {
	domain.MachineRepository
	entered, release chan struct{}
	held             atomic.Bool
}

func (r *heldMachineReportRepo) Save(ctx context.Context, m *domain.Machine) error {
	if m.MycoVersion == "v2" && r.held.CompareAndSwap(false, true) {
		close(r.entered)
		select {
		case <-r.release:
		case <-ctx.Done():
			return ctx.Err()
		}
	}
	return r.MachineRepository.Save(ctx, m)
}

// A runner report must not save a stale owner/name over a console change;
// conversely that change must retain the report's new runtime metadata.
func TestMachineReportKeepsConcurrentOwnerAndNameChanges(t *testing.T) {
	for _, operation := range []string{"owner", "name"} {
		t.Run(operation, func(t *testing.T) {
			ctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
			defer cancel()
			db, err := sqlite.Open(":memory:")
			if err != nil {
				t.Fatal(err)
			}
			defer db.Close()
			repo := &heldMachineReportRepo{MachineRepository: sqlite.NewMachineRepo(db), entered: make(chan struct{}), release: make(chan struct{})}
			var releaseOnce sync.Once
			release := func() { releaseOnce.Do(func() { close(repo.release) }) }
			defer release()
			now := time.Unix(1_000_000, 0)
			m := &domain.Machine{ID: "mch_a", FingerprintHash: strings.Repeat("a", 64), Name: "laptop", Owner: "old", MycoVersion: "v1", CreatedAt: now, LastSeenAt: now}
			if err := repo.Create(ctx, m); err != nil {
				t.Fatal(err)
			}
			s := app.NewMachineService(repo, sqlite.NewAgentRepo(db), nil, security.IDs{}, &fakeClock{t: now}, time.Minute)
			reported := make(chan error, 1)
			go func() {
				_, err := s.Report(ctx, &domain.Agent{Name: "lead", MachineID: m.ID, Owner: "old"}, domain.MachineReport{Fingerprint: m.FingerprintHash, MycoVersion: "v2"})
				reported <- err
			}()
			select {
			case <-repo.entered:
			case <-ctx.Done():
				t.Fatal("report did not reach its save")
			}
			changed := make(chan error, 1)
			go func() {
				var err error
				if operation == "owner" {
					_, err = s.SetOwner(ctx, m.ID, "new")
				} else {
					_, err = s.Rename(ctx, m.ID, "renamed")
				}
				changed <- err
			}()
			// Without serialization the console save completes in the gap,
			// then the held report overwrites it. A serialized change waits
			// for the report and reads its new record instead.
			var changeErr error
			completed := false
			select {
			case changeErr = <-changed:
				completed = true
			case <-time.After(100 * time.Millisecond):
			}
			release()
			if !completed {
				changeErr = <-changed
			}
			if err := <-reported; err != nil || changeErr != nil {
				t.Fatalf("report: %v, console: %v", err, changeErr)
			}
			got, err := repo.Get(ctx, m.ID)
			if err != nil {
				t.Fatal(err)
			}
			if got.MycoVersion != "v2" || (operation == "owner" && got.Owner != "new") || (operation == "name" && got.Name != "renamed") {
				t.Fatalf("lost console change or runtime report: %+v", got)
			}
		})
	}
}
