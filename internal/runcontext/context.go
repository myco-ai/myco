// Package runcontext binds CLI invocations to the active turn of a reusable
// session. Files contain routing metadata, never credentials or authority grants.
package runcontext

import (
	"context"
	"crypto/rand"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"errors"
	"io"
	"os"
	"path/filepath"
	"runtime"
	"strconv"
	"strings"
	"sync"
	"time"
)

const Protocol = 2
const PathEnv = "MYCO_RUN_CONTEXT"
const BindingEnv = "MYCO_RUN_CONTEXT_BINDING"

// Sentinel is deliberately not a valid message, thread, or project identifier.
const Sentinel = "@myco-run-context"
const maxBytes = 16 << 10

var variables = [...]string{"MYCO_MESSAGE_ID", "MYCO_THREAD_ID", "MYCO_FROM", "MYCO_MESSAGE_TYPE", "MYCO_PROJECT"}

type Data struct {
	Message string `json:"message"`
	Thread  string `json:"thread"`
	From    string `json:"from"`
	Type    string `json:"type"`
	Project string `json:"project"`
}
type record struct {
	Version    int             `json:"version"`
	Binding    string          `json:"binding"`
	Generation string          `json:"generation"`
	Active     bool            `json:"active"`
	Source     string          `json:"source,omitempty"`
	Root       ProcessIdentity `json:"root"`
	Fence      int64           `json:"-"`
	Data
}

type Error struct{}

func (*Error) Error() string {
	return "the runner task context is missing, invalid, inactive, or superseded"
}

type Snapshot struct {
	Data
	path, binding, generation string
	source                    string
	root                      ProcessIdentity
	fence                     int64
}
type snapshotKey struct{}

func FromContext(ctx context.Context) *Snapshot {
	s, _ := ctx.Value(snapshotKey{}).(*Snapshot)
	return s
}
func WithSnapshot(ctx context.Context, s *Snapshot) context.Context {
	return context.WithValue(ctx, snapshotKey{}, s)
}
func (s *Snapshot) Value(key string) (string, bool) {
	switch key {
	case "MYCO_MESSAGE_ID":
		return s.Message, true
	case "MYCO_THREAD_ID":
		return s.Thread, true
	case "MYCO_FROM":
		return s.From, true
	case "MYCO_MESSAGE_TYPE":
		return s.Type, true
	case "MYCO_PROJECT":
		return s.Project, true
	}
	return "", false
}
func (s *Snapshot) Check() error {
	r, err := read(s.path, s.binding)
	if err != nil || r.Generation != s.generation || r.Data != s.Data || r.Source != s.source || r.Root != s.root || r.Fence != s.fence {
		return &Error{}
	}
	return nil
}
func Read(path, binding string) (*Snapshot, error) {
	r, err := read(path, binding)
	if err != nil {
		return nil, err
	}
	return &Snapshot{Data: r.Data, path: path, binding: binding, generation: r.Generation, source: r.Source, root: r.Root, fence: r.Fence}, nil
}
func read(path, binding string) (record, error) { return readRecord(path, binding, true) }
func readRecord(path, binding string, active bool) (record, error) {
	var r record
	if !filepath.IsAbs(path) || binding == "" {
		return r, &Error{}
	}
	b, err := readPrivate(path)
	if err != nil || len(b) > maxBytes || json.Unmarshal(b, &r) != nil || r.Version != Protocol || r.Binding != binding || (active && !r.Active) || r.Generation == "" || r.Message == "" || r.Message == Sentinel || !validType(r.Type) {
		return r, &Error{}
	}
	if active {
		data, err := readPrivate(path + ".epoch")
		var epoch activation
		if err != nil || json.Unmarshal(data, &epoch) != nil || epoch.Binding != r.Binding || epoch.Generation != r.Generation || epoch.Fence <= 0 {
			return r, &Error{}
		}
		r.Fence = epoch.Fence
	}
	return r, nil
}

// The activation clock is sampled after the task record's atomic rename.
// A matching sidecar is required before any implicit routing is available.
// This closes the pre-rename interval (including filesystem/lock delays).
type activation struct {
	Binding    string `json:"binding"`
	Generation string `json:"generation"`
	Fence      int64  `json:"fence"`
}

func readPrivate(path string) ([]byte, error) {
	st, err := os.Lstat(path)
	if err != nil || !st.Mode().IsRegular() || runtime.GOOS != "windows" && st.Mode().Perm()&0077 != 0 {
		return nil, &Error{}
	}
	f, err := openRecord(path)
	if err != nil {
		return nil, &Error{}
	}
	defer f.Close()
	opened, err := f.Stat()
	if err != nil || !os.SameFile(st, opened) {
		return nil, &Error{}
	}
	b, err := io.ReadAll(io.LimitReader(f, maxBytes+1))
	if err != nil || len(b) > maxBytes {
		return nil, &Error{}
	}
	return b, nil
}

func validType(t string) bool {
	switch t {
	case "task", "note", "reply", "event", "steer":
		return true
	}
	return false
}

func randomID() (string, error) {
	var b [32]byte
	if _, err := rand.Read(b[:]); err != nil {
		return "", err
	}
	return hex.EncodeToString(b[:]), nil
}

// Store has a stable namespace for a runner/profile, but a fresh binding per
// runner incarnation. Replacing a runner fences its predecessor's snapshots.
type Store struct {
	mu           sync.Mutex
	pinMu        sync.Mutex
	pin          cliPin
	dir, binding string
	active       map[string]record
	lastPrune    time.Time
}

func New(statePath string, namespace ...string) (*Store, error) {
	abs, err := filepath.Abs(statePath)
	if err != nil {
		return nil, err
	}
	scope, _ := json.Marshal(append([]string{abs, strconv.Itoa(Protocol)}, namespace...))
	h := sha256.Sum256(scope)
	dir := filepath.Join(filepath.Dir(abs), "run-context", hex.EncodeToString(h[:16]))
	if err := privateDir(dir); err != nil {
		return nil, err
	}
	id, err := randomID()
	if err != nil {
		return nil, err
	}
	s := &Store{dir: dir, binding: id, active: map[string]record{}}
	s.pruneContexts(time.Now())
	return s, nil
}
func privateDir(dir string) error {
	if err := os.MkdirAll(dir, 0700); err != nil {
		return err
	}
	st, err := os.Lstat(dir)
	if err != nil || !st.IsDir() || st.Mode()&os.ModeSymlink != 0 || runtime.GOOS != "windows" && st.Mode().Perm()&0077 != 0 {
		return errors.New("run context directory is not private")
	}
	return nil
}
func (s *Store) Publish(ctx context.Context, session string, data Data, source ...string) (*Turn, error) {
	s.mu.Lock()
	defer s.mu.Unlock()
	if err := ctx.Err(); err != nil {
		return nil, err
	}
	if data.Message == "" || data.Message == Sentinel || !validType(data.Type) {
		return nil, &Error{}
	}
	s.pruneContexts(time.Now())
	g, err := randomID()
	if err != nil {
		return nil, err
	}
	h := sha256.Sum256([]byte(session))
	path := filepath.Join(s.dir, hex.EncodeToString(h[:])+".json")
	r := record{Version: Protocol, Binding: s.binding, Generation: g, Active: true, Data: data}
	if len(source) > 0 {
		r.Source = source[0]
	}
	var t *Turn
	err = withFileLock(ctx, path, func() error {
		if err := ctx.Err(); err != nil {
			return err
		}
		if previous, err := readRecord(path, s.binding, false); err == nil {
			r.Root = previous.Root
		}
		if err := write(path, r); err != nil {
			return err
		}
		r.Fence = originNow()
		s.active[path] = r
		epoch, _ := json.Marshal(activation{Binding: r.Binding, Generation: r.Generation, Fence: r.Fence})
		if err := writeBytes(path+".epoch", epoch); err != nil {
			r.Active = false
			if write(path, r) == nil {
				delete(s.active, path)
			}
			return err
		}
		t = &Turn{store: s, path: path, record: r}
		if err := ctx.Err(); err != nil {
			r.Active = false
			if write(path, r) == nil {
				delete(s.active, path)
			} else if removeErr := removeRecord(path); removeErr == nil || os.IsNotExist(removeErr) {
				delete(s.active, path)
			} // otherwise retain it for shutdown's invalidation retry
			return err
		}
		return nil
	})
	if err != nil {
		return nil, err
	}
	return t, nil
}

type Turn struct {
	store  *Store
	path   string
	record record
}

func (t *Turn) Environment() []string {
	out := []string{PathEnv + "=" + t.path, BindingEnv + "=" + t.record.Binding}
	for _, k := range variables {
		out = append(out, k+"="+Sentinel)
	}
	return out
}
func (t *Turn) End() error {
	t.store.mu.Lock()
	defer t.store.mu.Unlock()
	return t.store.end(t.path, t.record)
}
func (s *Store) end(path string, r record) error {
	if cur, ok := s.active[path]; !ok || cur.Generation != r.Generation {
		return nil
	}
	err := withFileLock(context.Background(), path, func() error {
		current, err := readRecord(path, r.Binding, false)
		if err != nil || current.Generation != r.Generation {
			return nil
		}
		r = current
		r.Active = false
		if err := write(path, r); err != nil {
			if removeErr := removeRecord(path); removeErr != nil && !os.IsNotExist(removeErr) {
				return errors.New("cannot invalidate runner task context")
			}
		}
		return nil
	})
	if err == nil {
		delete(s.active, path)
	}
	return err
}
func (s *Store) Close() {
	s.mu.Lock()
	defer s.mu.Unlock()
	for path, r := range s.active {
		_ = s.end(path, r)
	}
}
func write(path string, r record) error {
	b, err := json.Marshal(r)
	if err != nil || len(b) > maxBytes {
		return errors.New("runner task context exceeds its limit")
	}
	return writeBytes(path, b)
}
func writeBytes(path string, b []byte) error {
	if len(b) > maxBytes {
		return errors.New("runner task context exceeds its limit")
	}
	f, err := os.CreateTemp(filepath.Dir(path), ".context-*")
	if err != nil {
		return err
	}
	tmp := f.Name()
	defer removeRecord(tmp)
	if err = f.Chmod(0600); err == nil {
		_, err = f.Write(b)
	}
	if err == nil {
		err = f.Sync()
	}
	closeErr := f.Close()
	if err != nil {
		return err
	}
	if closeErr != nil {
		return closeErr
	}
	return replaceRecord(tmp, path)
}

// Legacy clears inherited context indirection before setting fresh task values.
func Legacy(data Data) []string {
	s := &Snapshot{Data: data}
	out := []string{PathEnv + "=", BindingEnv + "="}
	for _, k := range variables {
		v, _ := s.Value(k)
		out = append(out, k+"="+v)
	}
	return out
}
func Reserved(key string) bool {
	key = strings.ToUpper(key)
	if key == PathEnv || key == BindingEnv {
		return true
	}
	for _, k := range variables {
		if k == key {
			return true
		}
	}
	return false
}

// Resolve returns one coherent snapshot getter, never a mix of two turns.
func Resolve(getenv func(string) string) (*Snapshot, func(string) string, error) {
	if getenv == nil {
		getenv = func(string) string { return "" }
	}
	path := getenv(PathEnv)
	if path == "" {
		for _, k := range variables {
			if getenv(k) == Sentinel {
				return nil, nil, &Error{}
			}
		}
		return nil, getenv, nil
	}
	s, err := Read(path, getenv(BindingEnv))
	if err != nil {
		return nil, nil, err
	}
	r, err := read(path, getenv(BindingEnv))
	if err != nil {
		return nil, nil, err
	}
	if r.Generation != s.generation {
		return nil, nil, &Error{}
	}
	if err := checkOrigin(r); err != nil {
		return nil, nil, err
	}
	return s, func(k string) string {
		if v, ok := s.Value(k); ok {
			return v
		}
		return getenv(k)
	}, nil
}
func EnvValue(env []string, key string) string {
	for i := len(env) - 1; i >= 0; i-- {
		k, v, ok := strings.Cut(env[i], "=")
		if ok && (k == key || runtime.GOOS == "windows" && strings.EqualFold(k, key)) {
			return v
		}
	}
	return ""
}

// Executable keeps persistent service/update/status-line paths anchored to the
// installation, even when this invocation executes a pinned private CLI copy.
func Executable(getenv func(string) string) (string, error) {
	if getenv != nil && getenv(PathEnv) != "" {
		s, err := Read(getenv(PathEnv), getenv(BindingEnv))
		if err != nil {
			return "", err
		}
		if message := getenv("MYCO_MESSAGE_ID"); message != "" && message != Sentinel && message != s.Message {
			return "", &Error{}
		}
		if s.source != "" {
			if !filepath.IsAbs(s.source) {
				return "", &Error{}
			}
			return s.source, nil
		}
	}
	return os.Executable()
}
