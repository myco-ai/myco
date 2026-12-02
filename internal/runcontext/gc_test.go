package runcontext

import (
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"
)

func TestPinnedCacheKeepsCurrentAndPrevious(t *testing.T) {
	dir := t.TempDir()
	a, b, c := strings.Repeat("a", 64), strings.Repeat("b", 64), strings.Repeat("c", 64)
	for _, v := range []string{a, b, c} {
		if err := os.Mkdir(filepath.Join(dir, v), 0700); err != nil {
			t.Fatal(err)
		}
	}
	pruneCLIs(dir, a) // candidates not yet selected may have been collected
	for _, v := range []string{b, c} {
		_ = os.Mkdir(filepath.Join(dir, v), 0700)
	}
	pruneCLIs(dir, b)
	_ = os.Mkdir(filepath.Join(dir, c), 0700)
	pruneCLIs(dir, c)
	for _, v := range []string{b, c} {
		if _, err := os.Stat(filepath.Join(dir, v)); err != nil {
			t.Fatal("selected version collected", v, err)
		}
	}
	if _, err := os.Stat(filepath.Join(dir, a)); !os.IsNotExist(err) {
		t.Fatal("old pinned binary retained")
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
	collected := []string{stale.path, lock, stale.path + ".epoch"}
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
