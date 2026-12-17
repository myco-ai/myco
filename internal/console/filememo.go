package console

import (
	"context"
	"sync"
	"time"

	"github.com/myco-ai/myco/internal/api"
)

// fileMemo keeps the files of messages the app fetched lately, in memory.
// A video asks for its file many times over (a few bytes first, then pieces,
// then again on each seek), and the system player drops a request as soon as
// it has what it wants. Without this, each of those asks fetched the whole
// file from the hub again, and a dropped one cancelled that fetch half way:
// the player spun forever on a file that downloads in seconds.
//
// A file id never names other content, so a kept copy never goes stale. The
// least recently used go first past fileMemoMax, and any unused for
// fileMemoFor; files larger than fileMemoOne are not kept (they are fetched
// once per request, as before).
type fileMemo struct {
	mu       sync.Mutex
	files    map[string]*memoFile
	inflight map[string]*memoFetch
	size     int64
	tick     int64
}

const (
	fileMemoMax = 256 << 20
	fileMemoOne = 128 << 20
	fileMemoFor = 15 * time.Minute
)

type memoFile struct {
	hub  string
	file api.File
	data []byte
	used int64
	at   time.Time
}

type memoFetch struct {
	done chan struct{}
	file *api.File
	data []byte
	err  error
}

func fileMemoKey(hub, id string) string { return hub + "\x00" + id }

// get returns hub's file id, from memory or by fetch. Callers asking for the
// same file at once share one fetch, which runs on its own (with ctx's values
// but not its cancel, up to timeout) so that one caller giving up does not
// spoil it for the others.
func (m *fileMemo) get(ctx context.Context, hub, id string, timeout time.Duration, fetch func(context.Context) (*api.File, []byte, error)) (*api.File, []byte, error) {
	key := fileMemoKey(hub, id)
	m.mu.Lock()
	m.expireLocked()
	if f, ok := m.files[key]; ok {
		m.tick++
		f.used, f.at = m.tick, time.Now()
		file := f.file
		m.mu.Unlock()
		return &file, f.data, nil
	}
	fl, ok := m.inflight[key]
	if !ok {
		fl = &memoFetch{done: make(chan struct{})}
		if m.inflight == nil {
			m.inflight = map[string]*memoFetch{}
		}
		m.inflight[key] = fl
		go func() {
			fctx, cancel := context.WithTimeout(context.WithoutCancel(ctx), timeout)
			defer cancel()
			fl.file, fl.data, fl.err = fetch(fctx)
			m.mu.Lock()
			delete(m.inflight, key)
			if fl.err == nil && fl.file != nil {
				m.putLocked(key, hub, *fl.file, fl.data)
			}
			m.mu.Unlock()
			close(fl.done)
		}()
	}
	m.mu.Unlock()
	select {
	case <-fl.done:
	case <-ctx.Done():
		return nil, nil, ctx.Err()
	}
	if fl.err != nil {
		return nil, nil, fl.err
	}
	file := *fl.file
	return &file, fl.data, nil
}

func (m *fileMemo) putLocked(key, hub string, file api.File, data []byte) {
	if int64(len(data)) > fileMemoOne {
		return
	}
	if m.files == nil {
		m.files = map[string]*memoFile{}
	}
	if old, ok := m.files[key]; ok {
		m.size -= int64(len(old.data))
	}
	m.tick++
	m.files[key] = &memoFile{hub: hub, file: file, data: data, used: m.tick, at: time.Now()}
	m.size += int64(len(data))
	for m.size > fileMemoMax {
		var oldest string
		var at int64
		for k, f := range m.files {
			if oldest == "" || f.used < at {
				oldest, at = k, f.used
			}
		}
		m.size -= int64(len(m.files[oldest].data))
		delete(m.files, oldest)
	}
}

// expireLocked drops the files nobody asked for lately.
func (m *fileMemo) expireLocked() {
	for k, f := range m.files {
		if time.Since(f.at) > fileMemoFor {
			m.size -= int64(len(f.data))
			delete(m.files, k)
		}
	}
}

// forgetHub drops a hub's files: its token no longer works, so what it gave
// may no longer be this person's to see.
func (m *fileMemo) forgetHub(hub string) {
	m.mu.Lock()
	defer m.mu.Unlock()
	for k, f := range m.files {
		if f.hub == hub {
			m.size -= int64(len(f.data))
			delete(m.files, k)
		}
	}
}
