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

// An administrator handing a computer to someone on the hub does not make
// it theirs to open up: the new owner holds it unconfirmed until the
// computer's own machine node confirms it, naming the owner it saw.
func TestMachineTransferNeedsTheComputersConfirmation(t *testing.T) {
	ctx := context.Background()
	db, err := sqlite.Open(":memory:")
	if err != nil {
		t.Fatal(err)
	}
	defer db.Close()
	repo := sqlite.NewMachineRepo(db)
	now := time.Unix(1_000_000, 0)
	s := app.NewMachineService(repo, sqlite.NewAgentRepo(db), nil, security.IDs{}, &fakeClock{t: now}, time.Minute)
	node := &domain.Agent{Name: "box-machine", Owner: "alice", Binding: domain.Binding{Harness: domain.HarnessMachine}}
	// As a first report records it: owned by whoever the link it joined
	// with names.
	m := &domain.Machine{ID: "mch_a", FingerprintHash: strings.Repeat("a", 64), Name: "box", Owner: "alice", CreatedAt: now, LastSeenAt: now}
	if err := repo.Create(ctx, m); err != nil {
		t.Fatal(err)
	}
	if m, err = repo.Get(ctx, m.ID); err != nil || !m.OwnedBy("alice") {
		t.Fatalf("the owner it joined with is confirmed: %v %+v", err, m)
	}
	node.MachineID = m.ID
	if m, err = s.SetOwner(ctx, m.ID, "alice"); err != nil || !m.OwnedBy("alice") {
		t.Fatalf("giving it to its confirmed owner again: %v %+v", err, m)
	}
	if m, err = s.SetOwner(ctx, m.ID, "mallory"); err != nil || m.Owner != "mallory" || m.OwnedBy("mallory") || m.OwnedBy("alice") {
		t.Fatalf("transfer: %v %+v", err, m)
	}
	if got, _ := repo.Get(ctx, m.ID); !got.OwnerUnconfirmed {
		t.Fatalf("unconfirmed not stored: %+v", got)
	}
	// A runner report keeps the transfer unconfirmed.
	if m, err = s.Report(ctx, node, domain.MachineReport{Fingerprint: strings.Repeat("a", 64), MycoVersion: "v2"}); err != nil || !m.OwnerUnconfirmed {
		t.Fatalf("report confirmed it: %v %+v", err, m)
	}
	for _, who := range []*domain.Agent{
		nil,
		{Name: "box-rev", MachineID: m.ID, Owner: "mallory", Binding: domain.Binding{Harness: "claude"}},
		{Name: "other-machine", Binding: domain.Binding{Harness: domain.HarnessMachine}},
	} {
		if _, err := s.ConfirmOwner(ctx, who, "mallory"); err == nil {
			t.Fatalf("%+v confirmed the owner", who)
		}
	}
	if _, err := s.ConfirmOwner(ctx, node, "alice"); !domain.IsCode(err, domain.CodeConflict) {
		t.Fatalf("confirming an owner the hub no longer names: %v", err)
	}
	if m, err = s.ConfirmOwner(ctx, node, "mallory"); err != nil || !m.OwnedBy("mallory") {
		t.Fatalf("confirm: %v %+v", err, m)
	}
	if got, _ := repo.Get(ctx, m.ID); got.OwnerUnconfirmed {
		t.Fatalf("confirmation not stored: %+v", got)
	}
}
