package console

import (
	"context"
	"errors"
	"sync"
	"sync/atomic"
	"testing"
	"time"

	"github.com/myco-ai/myco/internal/api"
)

// A video asks for its file many times, at once, and drops asks half way:
// the hub is asked once, a dropped ask does not spoil the fetch, and later
// asks are answered from memory until the hub's token stops working.
func TestFileMemoFetchesOnce(t *testing.T) {
	var m fileMemo
	var fetches atomic.Int32
	release := make(chan struct{})
	fetch := func(ctx context.Context) (*api.File, []byte, error) {
		fetches.Add(1)
		select {
		case <-release:
		case <-ctx.Done():
			return nil, nil, ctx.Err()
		}
		return &api.File{ID: "f1", Name: "G3.mp4"}, []byte("0123456789"), nil
	}

	// The first ask gives up while the hub is still sending.
	quit, cancel := context.WithCancel(context.Background())
	gaveUp := make(chan error, 1)
	go func() {
		_, _, err := m.get(quit, "h1", "f1", time.Minute, fetch)
		gaveUp <- err
	}()
	for fetches.Load() == 0 {
		time.Sleep(time.Millisecond)
	}
	cancel()
	if err := <-gaveUp; !errors.Is(err, context.Canceled) {
		t.Fatalf("a dropped ask: %v", err)
	}

	// Others ask meanwhile, and get the same fetch.
	var wg sync.WaitGroup
	for i := 0; i < 5; i++ {
		wg.Add(1)
		go func() {
			defer wg.Done()
			f, data, err := m.get(context.Background(), "h1", "f1", time.Minute, fetch)
			if err != nil || f.Name != "G3.mp4" || string(data) != "0123456789" {
				t.Errorf("a shared ask: %v %v %q", err, f, data)
			}
		}()
	}
	time.Sleep(20 * time.Millisecond)
	close(release)
	wg.Wait()
	if _, _, err := m.get(context.Background(), "h1", "f1", time.Minute, fetch); err != nil {
		t.Fatal(err)
	}
	if n := fetches.Load(); n != 1 {
		t.Fatalf("the hub was asked %d times, want 1", n)
	}

	// Another hub's file of the same id is its own.
	if _, _, err := m.get(context.Background(), "h2", "f1", time.Minute, fetch); err != nil || fetches.Load() != 2 {
		t.Fatalf("another hub: %v, %d fetches", err, fetches.Load())
	}

	m.forgetHub("h1")
	if _, _, err := m.get(context.Background(), "h1", "f1", time.Minute, fetch); err != nil || fetches.Load() != 3 {
		t.Fatalf("after forgetting the hub: %v, %d fetches", err, fetches.Load())
	}
}

// A failed fetch is not kept: the next ask tries the hub again.
func TestFileMemoKeepsNoFailure(t *testing.T) {
	var m fileMemo
	var fetches int
	fetch := func(ctx context.Context) (*api.File, []byte, error) {
		fetches++
		if fetches == 1 {
			return nil, nil, errors.New("hub away")
		}
		return &api.File{ID: "f1"}, []byte("x"), nil
	}
	if _, _, err := m.get(context.Background(), "h", "f1", time.Minute, fetch); err == nil {
		t.Fatal("want the hub's error")
	}
	if _, data, err := m.get(context.Background(), "h", "f1", time.Minute, fetch); err != nil || string(data) != "x" {
		t.Fatalf("retry: %v %q", err, data)
	}
}

// Past its budget the memo lets the least recently used files go.
func TestFileMemoBudget(t *testing.T) {
	var m fileMemo
	big := make([]byte, fileMemoMax/2)
	for _, id := range []string{"a", "b"} {
		m.mu.Lock()
		m.putLocked(fileMemoKey("h", id), "h", api.File{ID: id}, big)
		m.mu.Unlock()
	}
	// a is used again, so b is the one to go.
	if _, _, err := m.get(context.Background(), "h", "a", time.Minute, nil); err != nil {
		t.Fatal(err)
	}
	m.mu.Lock()
	m.putLocked(fileMemoKey("h", "c"), "h", api.File{ID: "c"}, big)
	_, hasA := m.files[fileMemoKey("h", "a")]
	_, hasB := m.files[fileMemoKey("h", "b")]
	size := m.size
	m.mu.Unlock()
	if !hasA || hasB || size > fileMemoMax {
		t.Fatalf("kept a=%v b=%v size=%d", hasA, hasB, size)
	}
	// One file over the per-file limit is not kept at all.
	m.mu.Lock()
	m.putLocked(fileMemoKey("h", "huge"), "h", api.File{ID: "huge"}, make([]byte, fileMemoOne+1))
	_, hasHuge := m.files[fileMemoKey("h", "huge")]
	m.mu.Unlock()
	if hasHuge {
		t.Fatal("kept a file over the per-file limit")
	}
	// A file nobody asked for lately goes.
	m.mu.Lock()
	m.files[fileMemoKey("h", "a")].at = time.Now().Add(-fileMemoFor - time.Second)
	m.expireLocked()
	_, hasA = m.files[fileMemoKey("h", "a")]
	m.mu.Unlock()
	if hasA {
		t.Fatal("kept a file unused past fileMemoFor")
	}
}
