package console

import (
	"fmt"
	"io"
	"os"
	"strings"
	"sync"
	"time"
)

// exportRuns is what is being saved for the app's export dialog, by the id
// the dialog gave it, so that it can be called off: a canceled export
// leaves no file, and one that was saved first says where.
type exportRuns struct {
	mu   sync.Mutex
	runs map[string]*exportRun
}

type exportRun struct {
	canceled bool
	started  bool          // its content came, and is being written
	done     chan struct{} // closed once it is over
	path     string        // where it was saved; "" for no file
	at       time.Time
}

// exportsKept is how long an export that is over can still be asked about.
const exportsKept = 10 * time.Minute

// get returns the run of an id, made when there is none.
func (e *exportRuns) get(id string) *exportRun {
	if e.runs == nil {
		e.runs = map[string]*exportRun{}
	}
	for k, r := range e.runs {
		over := !r.started
		select {
		case <-r.done:
			over = true
		default:
		}
		if over && time.Since(r.at) > exportsKept {
			delete(e.runs, k)
		}
	}
	r := e.runs[id]
	if r == nil {
		r = &exportRun{done: make(chan struct{}), at: time.Now()}
		e.runs[id] = r
	}
	return r
}

// save writes an export to Downloads; ok is false when it was canceled, and
// no file is left then.
func (e *exportRuns) save(id, name, content string) (path string, ok bool, err error) {
	if id == "" {
		path, err = writeToDownloads(name, strings.NewReader(content))
		return path, true, err
	}
	e.mu.Lock()
	r := e.get(id)
	if r.canceled {
		e.mu.Unlock()
		return "", false, nil
	}
	if r.started {
		e.mu.Unlock()
		return "", false, fmt.Errorf("this export is already being saved")
	}
	r.started = true
	e.mu.Unlock()
	path, err = writeToDownloads(name, &exportReader{r: strings.NewReader(content), e: e, run: r})
	e.mu.Lock()
	defer e.mu.Unlock()
	defer close(r.done)
	if r.canceled {
		if path == "" || os.Remove(path) == nil {
			return "", false, nil
		}
		// It cannot be taken away: say that it is there.
		err = nil
	}
	if err == nil {
		r.path = path
	}
	return path, true, err
}

// cancel calls an export off, also one whose content is still on its way,
// and returns where it was saved if it is too late ("" for no file).
func (e *exportRuns) cancel(id string) string {
	e.mu.Lock()
	r := e.get(id)
	r.canceled = true
	started := r.started
	e.mu.Unlock()
	if !started {
		return ""
	}
	<-r.done
	return r.path
}

// exportReader stops the writing once the export is canceled.
type exportReader struct {
	r   io.Reader
	e   *exportRuns
	run *exportRun
}

func (x *exportReader) Read(p []byte) (int, error) {
	x.e.mu.Lock()
	canceled := x.run.canceled
	x.e.mu.Unlock()
	if canceled {
		return 0, io.ErrUnexpectedEOF
	}
	return x.r.Read(p)
}
