package runcontext

import (
	"context"
	"os"
	"path/filepath"
	"runtime"
	"strings"
	"testing"
)

func fixture(t *testing.T) (*Store, *Turn, func(string) string) {
	t.Helper()
	s, err := New(filepath.Join(t.TempDir(), "runner.json"))
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(s.Close)
	turn, err := s.Publish(t.Context(), "session", Data{Message: "msg_first", Thread: "thread_first", From: "first", Type: "task", Project: "project_first"})
	if err != nil {
		t.Fatal(err)
	}
	if OriginSupported {
		if err := BindProcess(os.Getpid(), turn.Environment()); err != nil {
			t.Fatal(err)
		}
	}
	env := turn.Environment()
	return s, turn, func(k string) string { return EnvValue(env, k) }
}
func TestSnapshotsFenceOldTurnsAndPreserveStableEnvironment(t *testing.T) {
	if !OriginSupported {
		t.Skip("implicit context intentionally unavailable on this platform")
	}
	s, first, get := fixture(t)
	old, resolved, err := Resolve(get)
	if err != nil {
		t.Fatal(err)
	}
	if resolved("MYCO_MESSAGE_ID") != "msg_first" {
		t.Fatal("wrong first task")
	}
	if err := first.End(); err != nil {
		t.Fatal(err)
	}
	if old.Check() == nil {
		t.Fatal("ended snapshot remained active")
	}
	next, err := s.Publish(t.Context(), "session", Data{Message: "msg_second", Thread: "thread_second", From: "second", Type: "task", Project: "project_second"})
	if err != nil {
		t.Fatal(err)
	}
	if EnvValue(first.Environment(), PathEnv) != EnvValue(next.Environment(), PathEnv) || EnvValue(first.Environment(), BindingEnv) != EnvValue(next.Environment(), BindingEnv) {
		t.Fatal("launch environment changed")
	}
	if old.Check() == nil || resolved("MYCO_MESSAGE_ID") != "msg_first" {
		t.Fatal("old invocation adopted new task")
	}
	// Read verifies publication only. An old child must not use this as a
	// resolver; the separate real-process regression proves that denial.
	currentSnapshot, err := Read(get(PathEnv), get(BindingEnv))
	current := func(k string) string { v, _ := currentSnapshot.Value(k); return v }
	if err != nil {
		t.Fatal(err)
	}
	if current("MYCO_MESSAGE_ID") != "msg_second" || current("MYCO_THREAD_ID") != "thread_second" || current("MYCO_FROM") != "second" || current("MYCO_PROJECT") != "project_second" {
		t.Fatal("mixed or stale snapshot")
	}
	_ = first.End() // a late old cleanup cannot invalidate the new generation
	if _, _, err := Resolve(get); err != nil {
		t.Fatal(err)
	}
	s.Close()
	if _, _, err := Resolve(get); err == nil {
		t.Fatal("shutdown left an active context")
	}
}
func TestInvalidContextNeverFallsBackToLegacyID(t *testing.T) {
	_, turn, get := fixture(t)
	path := get(PathEnv)
	if runtime.GOOS != "windows" {
		st, _ := os.Stat(path)
		if st.Mode().Perm() != 0600 {
			t.Fatal("context permissions")
		}
	}
	for _, kind := range []string{"missing", "binding", "malformed", "version", "type", "inactive", "activation", "symlink"} {
		t.Run(kind, func(t *testing.T) {
			p := path
			binding := get(BindingEnv)
			switch kind {
			case "missing":
				p = filepath.Join(t.TempDir(), "absent")
			case "binding":
				binding = "another-runner"
			case "malformed":
				p = filepath.Join(t.TempDir(), "bad")
				_ = os.WriteFile(p, []byte("{"), 0600)
			case "version":
				p = filepath.Join(t.TempDir(), "bad")
				r := turn.record
				r.Version++
				_ = write(p, r)
			case "type":
				p = filepath.Join(t.TempDir(), "bad")
				r := turn.record
				r.Type = "unknown"
				_ = write(p, r)
			case "inactive":
				p = filepath.Join(t.TempDir(), "bad")
				r := turn.record
				r.Active = false
				_ = write(p, r)
			case "activation":
				p = filepath.Join(t.TempDir(), "without-activation")
				_ = write(p, turn.record)
			case "symlink":
				p = filepath.Join(t.TempDir(), "link")
				if err := os.Symlink(path, p); err != nil {
					t.Skip("symlinks unavailable")
				}
			}
			if _, _, err := Resolve(func(k string) string {
				switch k {
				case PathEnv:
					return p
				case BindingEnv:
					return binding
				case "MYCO_MESSAGE_ID":
					return "msg_stale"
				}
				return ""
			}); err == nil {
				t.Fatal("invalid context adopted stale environment")
			}
		})
	}
	if _, _, err := Resolve(func(k string) string {
		if k == "MYCO_MESSAGE_ID" {
			return Sentinel
		}
		return ""
	}); err == nil {
		t.Fatal("sentinel without a file was accepted")
	}
}

type cancelDuringPublish struct {
	context.Context
	path string
}

func (c *cancelDuringPublish) Err() error {
	b, _ := os.ReadFile(c.path)
	if strings.Contains(string(b), `"message":"msg_cancelled"`) && strings.Contains(string(b), `"active":true`) {
		return context.Canceled
	}
	return nil
}
func TestCancellationAtAtomicPublicationLeavesNoActiveTurn(t *testing.T) {
	s, first, get := fixture(t)
	_ = first.End()
	ctx := &cancelDuringPublish{Context: t.Context(), path: get(PathEnv)}
	if _, err := s.Publish(ctx, "session", Data{Message: "msg_cancelled", Type: "task"}); err == nil {
		t.Fatal("cancelled publication succeeded")
	}
	if _, _, err := Resolve(get); err == nil {
		t.Fatal("cancelled publication left active routing")
	}
}
func TestNewRunnerIncarnationFencesOldSnapshot(t *testing.T) {
	path := filepath.Join(t.TempDir(), "runner.json")
	first, _ := New(path)
	defer first.Close()
	a, _ := first.Publish(t.Context(), "session", Data{Message: "msg_first", Type: "task"})
	get := func(k string) string { return EnvValue(a.Environment(), k) }
	old, _ := Read(get(PathEnv), get(BindingEnv))
	second, _ := New(path)
	defer second.Close()
	_, _ = second.Publish(t.Context(), "session", Data{Message: "msg_second", Type: "task"})
	if old.Check() == nil {
		t.Fatal("old runner still authorized")
	}
	first.Close()
	if _, err := Read(EnvValue(a.Environment(), PathEnv), second.binding); err != nil {
		t.Fatal("old runner cleanup destroyed the new binding")
	}

}

func TestProfileNamespacesNeverShareContext(t *testing.T) {
	path := filepath.Join(t.TempDir(), "same-agent-state.json")
	a, err := New(path, "hub-a", "profile-a")
	if err != nil {
		t.Fatal(err)
	}
	defer a.Close()
	b, err := New(path, "hub-b", "profile-b")
	if err != nil {
		t.Fatal(err)
	}
	defer b.Close()
	x, _ := a.Publish(t.Context(), "agent", Data{Message: "msg_first", Type: "task"})
	y, _ := b.Publish(t.Context(), "agent", Data{Message: "msg_second", Type: "task"})
	if x.path == y.path {
		t.Fatal("two profiles shared routing metadata")
	}
	if s, err := Read(x.path, x.record.Binding); err != nil || s.Message != "msg_first" {
		t.Fatal("other profile replaced current context")
	}
}

// A transient filesystem/lock failure must not forget an active generation:
// shutdown still needs to invalidate it after stopping the retained process.
func TestFailedInvalidationIsRetriedOnShutdown(t *testing.T) {
	s, turn, get := fixture(t)
	moved := s.dir + "-moved"
	if err := os.Rename(s.dir, moved); err != nil {
		t.Fatal(err)
	}
	err := turn.End()
	if restore := os.Rename(moved, s.dir); restore != nil {
		t.Fatal(restore)
	}
	if err == nil {
		t.Fatal("missing invalidation failure")
	}
	s.Close()
	if _, _, err := Resolve(get); err == nil {
		t.Fatal("shutdown forgot the failed invalidation")
	}
}

func TestProcessOriginRejectsChangedRootBirthIdentity(t *testing.T) {
	if !OriginSupported {
		t.Skip("origin verification is intentionally unavailable")
	}
	_, turn, get := fixture(t)
	r, err := read(turn.path, turn.record.Binding)
	if err != nil {
		t.Fatal(err)
	}
	r.Root.Born++
	if err := write(turn.path, r); err != nil {
		t.Fatal(err)
	}
	if _, _, err := Resolve(get); err == nil {
		t.Fatal("reused root PID accepted with a different birth identity")
	}
}

func TestIncompleteActivationNeverExposesTaskDefaults(t *testing.T) {
	s, turn, get := fixture(t)
	_ = turn.End()
	if err := os.Remove(turn.path + ".epoch"); err != nil {
		t.Fatal(err)
	}
	// Force the activation rename to fail after the new task record commits.
	if err := os.Mkdir(turn.path+".epoch", 0700); err != nil {
		t.Fatal(err)
	}
	if _, err := s.Publish(t.Context(), "session", Data{Message: "msg_second", Type: "task"}); err == nil {
		t.Fatal("partial publication succeeded")
	}
	if _, _, err := Resolve(get); err == nil {
		t.Fatal("partially published task exposed implicit defaults")
	}
}
