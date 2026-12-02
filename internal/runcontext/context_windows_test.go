package runcontext

import (
	"golang.org/x/sys/windows"
	"os"
	"path/filepath"
	"testing"
	"time"
)

func TestPublishRetriesWindowsReaderSharingViolation(t *testing.T) {
	store, err := New(filepath.Join(t.TempDir(), "state.json"))
	if err != nil {
		t.Fatal(err)
	}
	defer store.Close()
	a, err := store.Publish(t.Context(), "session", Data{Message: "msg_first", Type: "task"})
	if err != nil {
		t.Fatal(err)
	}
	// Simulate an older Check/AV reader without FILE_SHARE_DELETE.
	f, err := os.Open(a.path)
	if err != nil {
		t.Fatal(err)
	}
	defer f.Close()
	released := make(chan struct{})
	go func() { time.Sleep(50 * time.Millisecond); _ = f.Close(); close(released) }()
	b, err := store.Publish(t.Context(), "session", Data{Message: "msg_second", Type: "task"})
	if err != nil {
		t.Fatal("short-lived reader sharing violation blocked replacement", err)
	}
	if r, err := Read(b.path, b.record.Binding); err != nil || r.Message != "msg_second" {
		t.Fatal("replacement not readable", err)
	}
	<-released
	if OriginSupported {
		t.Fatal("Windows cross-task reuse must remain disabled")
	}
}

func TestWindowsRecordRetryIsBounded(t *testing.T) {
	start := time.Now()
	calls := 0
	err := retryRecordSharing(func() error {
		calls++
		return &os.PathError{Op: "rename", Path: "fixture", Err: windows.ERROR_ACCESS_DENIED}
	})
	if err == nil || calls < 2 || time.Since(start) > 2*time.Second {
		t.Fatal("sharing retry was absent or unbounded", calls, err)
	}
}
