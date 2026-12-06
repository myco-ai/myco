package config

import (
	"fmt"
	"os"
	"path/filepath"
	"reflect"
	"strings"
	"sync"
	"testing"
)

func TestSetSpawnDirs(t *testing.T) {
	dir := t.TempDir()
	def := filepath.Join(dir, "config.yaml")
	home := "/home/alice"
	if _, err := SetSpawnDirs(def, home, []string{"~/code/x"}, nil); err != ErrNotJoined {
		t.Fatalf("no machine.yaml: %v", err)
	}
	yml := "hub: https://hub.example\nspawn:\n  dirs: [\"~/code/demo-team\"]\n  max_access: full\nunknown_key: kept\n"
	if err := os.WriteFile(MachinePath(def), []byte(yml), 0o600); err != nil {
		t.Fatal(err)
	}
	ch, err := SetSpawnDirs(def, home, []string{"~/code/acme/", "~/code/demo-team/sub"}, nil)
	if err != nil || !ch.Changed || !reflect.DeepEqual(ch.Dirs, []string{"~/code/demo-team", "~/code/acme"}) || !reflect.DeepEqual(ch.Covered, []string{"~/code/demo-team/sub"}) {
		t.Fatalf("add: %+v %v", ch, err)
	}
	b, _ := os.ReadFile(MachinePath(def))
	if !strings.Contains(string(b), "unknown_key: kept") || !strings.Contains(string(b), "max_access: full") || !strings.Contains(string(b), "~/code/acme") {
		t.Fatalf("machine.yaml:\n%s", b)
	}
	m, err := LoadMachine(def)
	if err != nil || !reflect.DeepEqual(m.Spawn.Dirs, []string{"~/code/demo-team", "~/code/acme"}) {
		t.Fatalf("loaded: %+v %v", m, err)
	}
	// A parent takes the place of the folders inside it.
	if ch, _ := SetSpawnDirs(def, home, []string{"~/code"}, nil); !reflect.DeepEqual(ch.Dirs, []string{"~/code"}) {
		t.Fatalf("parent: %+v", ch)
	}
	// The last one stays: none would mean all of home.
	if _, err := SetSpawnDirs(def, home, nil, []string{"~/code"}); err != ErrLastDir {
		t.Fatalf("last: %v", err)
	}
	if ch, err := SetSpawnDirs(def, home, []string{"/srv/data"}, []string{"/home/alice/code"}); err != nil || !reflect.DeepEqual(ch.Dirs, []string{filepath.Clean("/srv/data")}) {
		t.Fatalf("swap: %+v %v", ch, err)
	}
	if ch, _ := SetSpawnDirs(def, home, nil, []string{"~/nope"}); ch.Changed || len(ch.Missing) != 1 {
		t.Fatalf("missing: %+v", ch)
	}
	for _, bad := range []string{"", "/", "code/x", "C:\\"} {
		if _, err := SetSpawnDirs(def, home, []string{bad}, nil); err == nil && !(bad == "C:\\" && filepath.Separator == '/') {
			t.Fatalf("%q was taken", bad)
		}
	}
}

func TestCleanSpawnDirNormalizesBeforeScopeChecks(t *testing.T) {
	for _, bad := range []string{"/.", "/tmp/..", "~/..", "~/code/../..", `~\..`, `C:\.`, `C:\folder\..`} {
		if got, err := CleanSpawnDir(bad); err == nil {
			t.Errorf("%q allowed as %q", bad, got)
		}
	}
	for _, tc := range []struct{ in, want string }{
		{"~/code/./app/../project/", "~/code/project"},
		{"~/code/..", "~"},
		{"/srv/./data/../project/", filepath.Clean("/srv/project")},
	} {
		if got, err := CleanSpawnDir(tc.in); err != nil || got != tc.want {
			t.Errorf("%q: got %q, %v; want %q", tc.in, got, err, tc.want)
		}
	}
	def := filepath.Join(t.TempDir(), "config.yaml")
	original := []byte("spawn:\n  dirs: [\"~/code\"]\n")
	if err := os.WriteFile(MachinePath(def), original, 0o600); err != nil {
		t.Fatal(err)
	}
	for _, bad := range []string{"/.", "/tmp/..", "~/..", `C:\.`} {
		if _, err := SetSpawnDirs(def, "/home/alice", []string{bad}, nil); err == nil {
			t.Fatalf("unsafe policy %q saved", bad)
		}
	}
	if b, err := os.ReadFile(MachinePath(def)); err != nil || string(b) != string(original) {
		t.Fatalf("refused input changed policy: %q, %v", b, err)
	}
	ch, err := SetSpawnDirs(def, "/home/alice", []string{"~/other/./app/.."}, nil)
	if err != nil || !reflect.DeepEqual(ch.Dirs, []string{"~/code", "~/other"}) {
		t.Fatalf("saved policy is not clean: %+v %v", ch, err)
	}
}

func TestSetSpawnDirsConcurrentWorkspacesKeepAllChanges(t *testing.T) {
	def := filepath.Join(t.TempDir(), "config.yaml")
	if err := os.WriteFile(MachinePath(def), []byte("hub: https://hub.example\nspawn:\n  dirs: [\"~/original\"]\n  max_access: workspace\n"), 0o600); err != nil {
		t.Fatal(err)
	}
	const nodes = 16
	start := make(chan struct{})
	errs := make(chan error, nodes)
	var wg sync.WaitGroup
	for i := 0; i < nodes; i++ {
		wg.Add(1)
		go func(i int) {
			defer wg.Done()
			<-start
			_, err := SetSpawnDirs(def, "/home/alice", []string{fmt.Sprintf("~/project-%d", i)}, nil)
			errs <- err
		}(i)
	}
	close(start)
	wg.Wait()
	close(errs)
	for err := range errs {
		if err != nil {
			t.Fatal(err)
		}
	}
	m, err := LoadMachine(def)
	if err != nil || len(m.Spawn.Dirs) != nodes+1 {
		t.Fatalf("lost a workspace's update: %+v %v", m, err)
	}
	for i := 0; i < nodes; i++ {
		want, found := fmt.Sprintf("~/project-%d", i), false
		for _, d := range m.Spawn.Dirs {
			found = found || d == want
		}
		if !found {
			t.Errorf("missing %s", want)
		}
	}
	b, err := os.ReadFile(MachinePath(def))
	if err != nil || !strings.Contains(string(b), "max_access: workspace") || !strings.Contains(string(b), "hub: https://hub.example") {
		t.Fatalf("lost other settings: %s %v", b, err)
	}
}

func TestSpawnDirsDefaultIsHome(t *testing.T) {
	dir := t.TempDir()
	def := filepath.Join(dir, "config.yaml")
	os.WriteFile(MachinePath(def), []byte("hub: https://hub.example\n"), 0o600)
	// Home is allowed already: nothing to add.
	ch, err := SetSpawnDirs(def, "/home/g", []string{"~/code/x"}, nil)
	if err != nil || ch.Changed || !reflect.DeepEqual(ch.Dirs, []string{"~"}) || len(ch.Covered) != 1 {
		t.Fatalf("default: %+v %v", ch, err)
	}
}
