package app_test

import (
	"context"
	"fmt"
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
// computer's own machine node confirms it, naming the owner it saw. Giving
// it back to the owner the computer agreed to restores them.
func TestMachineTransferNeedsTheComputersConfirmation(t *testing.T) {
	ctx := context.Background()
	s, repo, agents := newMachineRig(t)
	node := agents.add(t, &domain.Agent{Name: "box-machine", Owner: "alice", Binding: domain.Binding{Harness: domain.HarnessMachine}})
	m, err := s.Report(ctx, node, domain.MachineReport{Fingerprint: strings.Repeat("a", 64), Name: "box"})
	if err != nil || !m.OwnedBy("alice") || m.NodeID != node.ID {
		t.Fatalf("the machine node's report: %v %+v", err, m)
	}
	if m, err = s.SetOwner(ctx, m.ID, "mallory"); err != nil || m.Owner != "mallory" || m.OwnedBy("mallory") || m.OwnedBy("alice") || !m.OwnerUnconfirmed() {
		t.Fatalf("transfer: %v %+v", err, m)
	}
	if got, _ := repo.Get(ctx, m.ID); !got.OwnerUnconfirmed() || got.ConfirmedOwner != "alice" {
		t.Fatalf("not stored: %+v", got)
	}
	// Back to alice: hers again, no confirmation needed (an administrator
	// cannot lock the real owner out by moving it away and back).
	if m, err = s.SetOwner(ctx, m.ID, "alice"); err != nil || !m.OwnedBy("alice") {
		t.Fatalf("back to the confirmed owner: %v %+v", err, m)
	}
	if m, err = s.SetOwner(ctx, m.ID, "mallory"); err != nil {
		t.Fatal(err)
	}
	// A runner report keeps the transfer unconfirmed.
	if m, err = s.Report(ctx, node, domain.MachineReport{Fingerprint: strings.Repeat("a", 64), MycoVersion: "v2"}); err != nil || !m.OwnerUnconfirmed() {
		t.Fatalf("report confirmed it: %v %+v", err, m)
	}
	for _, who := range []*domain.Agent{
		nil,
		{Name: "box-rev", MachineID: m.ID, Owner: "mallory", Binding: domain.Binding{Harness: "claude"}},
		{Name: "other-machine", Binding: domain.Binding{Harness: domain.HarnessMachine}},
		// A machine node claiming to be on it, but not the one that speaks for it.
		{Name: "mallory-machine", MachineID: m.ID, Owner: "mallory", Binding: domain.Binding{Harness: domain.HarnessMachine}},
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
	if got, _ := repo.Get(ctx, m.ID); got.OwnerUnconfirmed() {
		t.Fatalf("confirmation not stored: %+v", got)
	}
}

// Another machine node cannot report someone else's computer (by its
// fingerprint) to become its machine node and confirm itself as owner.
func TestMachineNodeCannotTakeAnotherComputer(t *testing.T) {
	ctx := context.Background()
	s, _, agents := newMachineRig(t)
	alice := agents.add(t, &domain.Agent{Name: "a-machine", Owner: "alice", Binding: domain.Binding{Harness: domain.HarnessMachine}})
	mallory := agents.add(t, &domain.Agent{Name: "m-machine", Owner: "mallory", Binding: domain.Binding{Harness: domain.HarnessMachine}})
	box, err := s.Report(ctx, alice, domain.MachineReport{Fingerprint: strings.Repeat("a", 64), Name: "box"})
	if err != nil {
		t.Fatal(err)
	}
	// A fresh machine node reporting alice's fingerprint.
	if _, err := s.Report(ctx, mallory, domain.MachineReport{Fingerprint: strings.Repeat("a", 64)}); !domain.IsCode(err, domain.CodePermissionDenied) {
		t.Fatalf("second machine node took the computer: %v", err)
	}
	// A machine node already on its own computer moving to alice's.
	own, err := s.Report(ctx, mallory, domain.MachineReport{Fingerprint: strings.Repeat("m", 64), Name: "mbox"})
	if err != nil {
		t.Fatal(err)
	}
	if _, err := s.Report(ctx, mallory, domain.MachineReport{Fingerprint: strings.Repeat("a", 64)}); !domain.IsCode(err, domain.CodePermissionDenied) {
		t.Fatalf("machine node moved to another computer: %v", err)
	}
	if got, _ := agents.Get(ctx, "m-machine"); got.MachineID != own.ID {
		t.Fatalf("rebound: %+v", got)
	}
	if _, err := s.SetOwner(ctx, box.ID, "mallory"); err != nil {
		t.Fatal(err)
	}
	// Her node confirms only its own computer, never alice's.
	if m, err := s.ConfirmOwner(ctx, mallory, "mallory"); err == nil && m.ID == box.ID {
		t.Fatal("another computer's machine node confirmed the owner")
	}
	if got, _ := s.Get(ctx, box.ID); !got.OwnerUnconfirmed() || got.ConfirmedOwner != "alice" {
		t.Fatalf("box: %+v", got)
	}
	// Only alice's node is the computer's spawn node.
	views, _, err := s.List(ctx)
	if err != nil {
		t.Fatal(err)
	}
	for _, v := range views {
		if v.ID == box.ID && v.SpawnNode == "m-machine" {
			t.Fatalf("spawn node: %+v", v)
		}
	}
}

// An agent that is not the machine node can name an owner for a machine
// nobody owns, but not a confirmed one. A machine node then claims the
// machine only if it joined with that owner's link: fingerprints are not
// secret, so another person's node must not win the race to it.
func TestMachineClaimNeedsTheOwnersLink(t *testing.T) {
	ctx := context.Background()
	s, _, agents := newMachineRig(t)
	session := agents.add(t, &domain.Agent{Name: "rev", Owner: "alice", Binding: domain.Binding{Harness: "claude"}})
	m, err := s.Report(ctx, session, domain.MachineReport{Fingerprint: strings.Repeat("a", 64), Name: "box"})
	if err != nil || m.Owner != "alice" || !m.OwnerUnconfirmed() || m.NodeID != "" {
		t.Fatalf("named by a session: %v %+v", err, m)
	}
	mallory := agents.add(t, &domain.Agent{Name: "m-machine", Owner: "mallory", Binding: domain.Binding{Harness: domain.HarnessMachine}})
	if _, err := s.Report(ctx, mallory, domain.MachineReport{Fingerprint: strings.Repeat("a", 64)}); !domain.IsCode(err, domain.CodePermissionDenied) {
		t.Fatalf("another person's node claimed the machine: %v", err)
	}
	if got, _ := s.Get(ctx, m.ID); got.Owner != "alice" || got.ConfirmedOwner != "" || got.NodeID != "" {
		t.Fatalf("after the refused claim: %+v", got)
	}
	if got, _ := agents.Get(ctx, "m-machine"); got.MachineID != "" {
		t.Fatalf("refused node bound anyway: %+v", got)
	}
	node := agents.add(t, &domain.Agent{Name: "box-machine", Owner: "alice", Binding: domain.Binding{Harness: domain.HarnessMachine}})
	if m, err = s.Report(ctx, node, domain.MachineReport{Fingerprint: strings.Repeat("a", 64)}); err != nil || !m.OwnedBy("alice") || m.NodeID != node.ID {
		t.Fatalf("the owner's node: %v %+v", err, m)
	}
}

// A host name is anyone's to report: a machine node not linked to a
// machine never becomes its spawn node through it.
func TestSpawnNodeNotByHostName(t *testing.T) {
	ctx := context.Background()
	s, _, agents := newMachineRig(t)
	session := agents.add(t, &domain.Agent{Name: "rev", Owner: "alice", Binding: domain.Binding{Harness: "claude", Environment: "alice-mbp"}})
	m, err := s.Report(ctx, session, domain.MachineReport{Fingerprint: strings.Repeat("a", 64), Hostname: "alice-mbp"})
	if err != nil {
		t.Fatal(err)
	}
	mallory := agents.add(t, &domain.Agent{Name: "m-machine", Owner: "mallory", Binding: domain.Binding{Harness: domain.HarnessMachine, Environment: "alice-mbp"}})
	if err := agents.Touch(ctx, mallory.Name, time.Unix(1_000_000, 0)); err != nil {
		t.Fatal(err)
	}
	views, _, err := s.List(ctx)
	if err != nil {
		t.Fatal(err)
	}
	for _, v := range views {
		if v.ID == m.ID && v.SpawnNode != "" {
			t.Fatalf("spawn node by host name: %+v", v)
		}
	}
}

// The node a machine is bound to is an agent, not a name: once it is
// removed, a node joined with the owner's link claims the machine again
// (a re-join under a new name, or the same name re-created); another
// person's node still cannot.
func TestMachineNodeReplacedAfterRemoval(t *testing.T) {
	ctx := context.Background()
	s, _, agents := newMachineRig(t)
	old := agents.add(t, &domain.Agent{Name: "box-machine", Owner: "alice", Binding: domain.Binding{Harness: domain.HarnessMachine}})
	m, err := s.Report(ctx, old, domain.MachineReport{Fingerprint: strings.Repeat("a", 64)})
	if err != nil {
		t.Fatal(err)
	}
	if err := agents.Delete(ctx, old.Name); err != nil {
		t.Fatal(err)
	}
	mallory := agents.add(t, &domain.Agent{Name: "m-machine", Owner: "mallory", Binding: domain.Binding{Harness: domain.HarnessMachine}})
	if _, err := s.Report(ctx, mallory, domain.MachineReport{Fingerprint: strings.Repeat("a", 64)}); !domain.IsCode(err, domain.CodePermissionDenied) {
		t.Fatalf("another person's node took the freed machine: %v", err)
	}
	again := agents.add(t, &domain.Agent{Name: "box-machine", Owner: "alice", Binding: domain.Binding{Harness: domain.HarnessMachine}})
	if again.ID == old.ID {
		t.Fatal("rig reused the id")
	}
	if m, err = s.Report(ctx, again, domain.MachineReport{Fingerprint: strings.Repeat("a", 64)}); err != nil || m.NodeID != again.ID || !m.OwnedBy("alice") {
		t.Fatalf("re-created node: %v %+v", err, m)
	}
	// While it exists, a second node of alice's cannot take over either.
	other := agents.add(t, &domain.Agent{Name: "box2-machine", Owner: "alice", Binding: domain.Binding{Harness: domain.HarnessMachine}})
	if _, err := s.Report(ctx, other, domain.MachineReport{Fingerprint: strings.Repeat("a", 64)}); !domain.IsCode(err, domain.CodePermissionDenied) {
		t.Fatalf("second node took a claimed machine: %v", err)
	}
}

// A node joined with the owner's link is the computer confirming them: an
// owner an earlier node confirmed (here another person's computer that
// reported this fingerprint while the machine was given to her) does not
// survive the real computer's claim.
func TestMachineClaimResetsAnEarlierConfirmation(t *testing.T) {
	ctx := context.Background()
	s, _, agents := newMachineRig(t)
	x := agents.add(t, &domain.Agent{Name: "a-machine", Owner: "alice", Binding: domain.Binding{Harness: domain.HarnessMachine}})
	m, err := s.Report(ctx, x, domain.MachineReport{Fingerprint: strings.Repeat("a", 64)})
	if err != nil {
		t.Fatal(err)
	}
	if err := agents.Delete(ctx, x.Name); err != nil {
		t.Fatal(err)
	}
	if _, err := s.SetOwner(ctx, m.ID, "mallory"); err != nil {
		t.Fatal(err)
	}
	n := agents.add(t, &domain.Agent{Name: "m-machine", Owner: "mallory", Binding: domain.Binding{Harness: domain.HarnessMachine}})
	if _, err := s.Report(ctx, n, domain.MachineReport{Fingerprint: strings.Repeat("a", 64)}); err != nil {
		t.Fatal(err)
	}
	if m, err = s.ConfirmOwner(ctx, n, "mallory"); err != nil || !m.OwnedBy("mallory") {
		t.Fatalf("her node confirms: %v %+v", err, m)
	}
	if err := agents.Delete(ctx, n.Name); err != nil {
		t.Fatal(err)
	}
	if _, err := s.SetOwner(ctx, m.ID, "alice"); err != nil {
		t.Fatal(err)
	}
	x2 := agents.add(t, &domain.Agent{Name: "a-machine", Owner: "alice", Binding: domain.Binding{Harness: domain.HarnessMachine}})
	if m, err = s.Report(ctx, x2, domain.MachineReport{Fingerprint: strings.Repeat("a", 64)}); err != nil || !m.OwnedBy("alice") || m.ConfirmedOwner != "alice" {
		t.Fatalf("alice's node claims: %v %+v", err, m)
	}
	if m, err = s.SetOwner(ctx, m.ID, "mallory"); err != nil || m.OwnedBy("mallory") || !m.OwnerUnconfirmed() {
		t.Fatalf("a later transfer to mallory is confirmed at once: %v %+v", err, m)
	}
}

// A refusal names the machine by its host name when it has no name.
func TestMachineClaimRefusalNamesTheMachine(t *testing.T) {
	ctx := context.Background()
	s, repo, agents := newMachineRig(t)
	now := time.Unix(1_000_000, 0)
	if err := repo.Create(ctx, &domain.Machine{ID: "mch_x", FingerprintHash: strings.Repeat("a", 64), Hostname: "alice-mbp", Owner: "alice", CreatedAt: now, LastSeenAt: now}); err != nil {
		t.Fatal(err)
	}
	n := agents.add(t, &domain.Agent{Name: "m-machine", Owner: "mallory", Binding: domain.Binding{Harness: domain.HarnessMachine}})
	_, err := s.Report(ctx, n, domain.MachineReport{Fingerprint: strings.Repeat("a", 64), Hostname: "alice-mbp"})
	if e, ok := err.(*domain.Error); !ok || !strings.Contains(e.Message, "computer alice-mbp belongs to alice") || !strings.Contains(e.Suggestion, "gives it to the link's owner") {
		t.Fatalf("refusal: %v", err)
	}
}

// newMachineRig: a machine service whose agents joined with links owned by
// their Owner (enrollment "enr_<owner>").
func newMachineRig(t *testing.T) (*app.MachineService, *sqlite.MachineRepo, *machineRigAgents) {
	t.Helper()
	ctx := context.Background()
	db, err := sqlite.Open(":memory:")
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { db.Close() })
	clock := &fakeClock{t: time.Unix(1_000_000, 0)}
	repo, agentRepo, enrollRepo := sqlite.NewMachineRepo(db), sqlite.NewAgentRepo(db), sqlite.NewEnrollmentRepo(db)
	for i, owner := range []string{"alice", "mallory"} {
		if err := enrollRepo.Create(ctx, &domain.Enrollment{ID: "enr_" + owner, TokenHash: strings.Repeat(string(rune('0'+i)), 64), Kind: domain.EnrollmentMachine, Owner: owner, CreatedAt: clock.t}); err != nil {
			t.Fatal(err)
		}
	}
	s := app.NewMachineService(repo, agentRepo, nil, security.IDs{}, clock, time.Minute)
	s.SetRemovalDeps(nil, app.NewEnrollmentService(enrollRepo, agentRepo, nil, security.IDs{}, clock))
	return s, repo, &machineRigAgents{AgentRepo: agentRepo}
}

type machineRigAgents struct {
	*sqlite.AgentRepo
	n int
}

// add stores a, joined with its owner's link.
func (r *machineRigAgents) add(t *testing.T, a *domain.Agent) *domain.Agent {
	t.Helper()
	r.n++
	a.ID, a.TokenHash, a.EnrolledBy = fmt.Sprintf("agt_%d", r.n), strings.Repeat(fmt.Sprint(r.n%10), 64), "enr_"+a.Owner
	if err := r.Create(context.Background(), a); err != nil {
		t.Fatal(err)
	}
	return a
}
