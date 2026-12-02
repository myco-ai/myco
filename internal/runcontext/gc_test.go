package runcontext

import (
	"encoding/json"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"
)

func TestPinnedCacheRetainsAllLiveRunnersAndAgesOutUnusedCopies(t *testing.T) {
	dir := t.TempDir()
	root, err := inspectProcess(os.Getpid())
	if err != nil {
		t.Skip("origin inspection unavailable")
	}
	hashes := []string{strings.Repeat("a", 64), strings.Repeat("b", 64), strings.Repeat("c", 64)}
	for _, digest := range hashes {
		if err := os.Mkdir(filepath.Join(dir, digest), 0700); err != nil {
			t.Fatal(err)
		}
		s := &Store{binding: digest}
		if err := s.retainCLI(dir, digest, true); err != nil {
			t.Fatal(err)
		}
	}
	old := time.Now().Add(-2 * cliMaxAge)
	for _, digest := range hashes {
		if err := os.Chtimes(filepath.Join(dir, digest, cliManaged), old, old); err != nil {
			t.Fatal(err)
		}
	}
	pruneCLIs(dir, hashes[2])
	for _, digest := range hashes {
		if _, err := os.Stat(filepath.Join(dir, digest)); err != nil {
			t.Fatal("another runner's live copy collected", err)
		}
	}
	// A provably stale runner's aged copy may be collected; a new copy is kept.
	root.Born++
	b, _ := json.Marshal(root.ProcessIdentity)
	if err := os.WriteFile(filepath.Join(dir, hashes[0], hashes[0]+".lease.json"), b, 0600); err != nil {
		t.Fatal(err)
	}
	pruneCLIs(dir, hashes[2])
	if _, err := os.Stat(filepath.Join(dir, hashes[0])); !os.IsNotExist(err) {
		t.Fatal("unreferenced aged binary retained")
	}
}
func TestPinnedCachePreservesLegacyUnleasedCopies(t *testing.T) {
	dir := t.TempDir()
	digest := strings.Repeat("a", 64)
	if err := os.Mkdir(filepath.Join(dir, digest), 0700); err != nil {
		t.Fatal(err)
	}
	old := time.Now().Add(-2 * cliMaxAge)
	_ = os.Chtimes(filepath.Join(dir, digest), old, old)
	pruneCLIs(dir, "")
	if _, err := os.Stat(filepath.Join(dir, digest)); err != nil {
		t.Fatal("legacy runner's unleased binary collected", err)
	}
}
func TestStaleContextCollectionKeepsActiveAndNamespaceLock(t *testing.T) {
	s, err := New(filepath.Join(t.TempDir(), "state.json"))
	if err != nil {
		t.Fatal(err)
	}
	defer s.Close()
	stale, _ := s.Publish(t.Context(), "old", Data{Message: "msg_old", Type: "task"})
	_ = stale.End()
	active, _ := s.Publish(t.Context(), "active", Data{Message: "msg_active", Type: "task"})
	old := time.Now().Add(-2 * contextMaxAge)
	for _, p := range []string{stale.path, active.path} {
		if err := os.Chtimes(p, old, old); err != nil {
			t.Fatal(err)
		}
	}
	lock := stale.path + ".lock"
	if err := os.WriteFile(lock, nil, 0600); err != nil {
		t.Fatal(err)
	}
	_ = os.Chtimes(lock, old, old)
	orphanPath := filepath.Join(s.dir, "orphan.json")
	if OriginSupported {
		orphan := record{Version: Protocol, Binding: "retired", Generation: "old", Active: true, Root: ProcessIdentity{PID: os.Getpid(), Born: 1}, Data: Data{Message: "msg_orphan", Type: "task"}}
		if err := write(orphanPath, orphan); err != nil {
			t.Fatal(err)
		}
		_ = os.Chtimes(orphanPath, old, old)
	}
	s.lastPrune = time.Time{}
	s.pruneContexts(time.Now())
	collected := []string{stale.path, stale.path + ".epoch"}
	if OriginSupported {
		collected = append(collected, orphanPath)
	}
	for _, p := range collected {
		if _, err := os.Stat(p); !os.IsNotExist(err) {
			t.Fatal("stale file retained", p)
		}
	}
	if _, err := Read(active.path, active.record.Binding); err != nil {
		t.Fatal("active context collected", err)
	}
	if _, err := os.Stat(filepath.Join(s.dir, ".context-lock")); err != nil {
		t.Fatal("namespace lock removed", err)
	}
}

func TestCollectionVisitsInactiveLegacyNamespaces(t *testing.T) {
	state := filepath.Join(t.TempDir(), "state.json")
	dir := filepath.Join(filepath.Dir(state), "run-context", strings.Repeat("a", 32))
	if err := os.MkdirAll(dir, 0700); err != nil {
		t.Fatal(err)
	}
	old := time.Now().Add(-2 * contextMaxAge)
	for _, active := range []bool{false, true} {
		name := "inactive"
		if active {
			name = "active"
		}
		b, _ := json.Marshal(record{Version: 1, Active: active, Data: Data{Message: "msg_old", Type: "task"}})
		path := filepath.Join(dir, name+".json")
		if err := os.WriteFile(path, b, 0600); err != nil {
			t.Fatal(err)
		}
		_ = os.Chtimes(path, old, old)
	}
	CollectStale(state)
	if _, err := os.Stat(filepath.Join(dir, "inactive.json")); !os.IsNotExist(err) {
		t.Fatal("legacy inactive record retained", err)
	}
	if _, err := os.Stat(filepath.Join(dir, "active.json")); err != nil {
		t.Fatal("unverifiable legacy active record collected", err)
	}
	if _, err := os.Stat(filepath.Join(dir, "inactive.json.lock")); err != nil {
		t.Fatal("legacy lock inode unlinked", err)
	}
}
