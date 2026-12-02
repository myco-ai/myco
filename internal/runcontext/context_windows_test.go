package runcontext

import (
	"path/filepath"
	"testing"
)

func TestPublishWhileWindowsReaderRemainsOpen(t *testing.T) {
	store, err := New(filepath.Join(t.TempDir(), "state.json"))
	if err != nil {
		t.Fatal(err)
	}
	defer store.Close()
	a, err := store.Publish(t.Context(), "session", Data{Message: "msg_first", Type: "task"})
	if err != nil {
		t.Fatal(err)
	}
	f, err := openRecord(a.path)
	if err != nil {
		t.Fatal(err)
	}
	defer f.Close()
	b, err := store.Publish(t.Context(), "session", Data{Message: "msg_second", Type: "task"})
	if err != nil {
		t.Fatal("sharing read handle blocked replacement", err)
	}
	if r, err := Read(b.path, b.record.Binding); err != nil || r.Message != "msg_second" {
		t.Fatal("replacement not readable", err)
	}
	if OriginSupported {
		t.Fatal("Windows cross-task reuse must remain disabled")
	}
}
