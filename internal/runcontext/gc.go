package runcontext

import (
	"context"
	"encoding/hex"
	"encoding/json"
	"io"
	"os"
	"path/filepath"
	"strings"
	"time"
)

const contextMaxAge = 24 * time.Hour

// Called under Store.mu (or before the new Store is exposed). Active/unknown
// roots are preserved; a retired binding with a provably gone root is stale.
// The namespace lock remains permanently present.
func (s *Store) pruneContexts(now time.Time) {
	if !s.lastPrune.IsZero() && now.Sub(s.lastPrune) < time.Hour {
		return
	}
	err := withFileLock(context.Background(), filepath.Join(s.dir, "collection"), func() error {
		entries, err := os.ReadDir(s.dir)
		if err != nil {
			return err
		}
		for _, e := range entries {
			name := e.Name()
			if e.IsDir() || (!strings.HasSuffix(name, ".json") && !strings.HasSuffix(name, ".json.lock") && !strings.HasSuffix(name, ".json.epoch")) {
				continue
			}
			info, err := e.Info()
			if err != nil || !info.Mode().IsRegular() || now.Sub(info.ModTime()) < contextMaxAge {
				continue
			}
			path := filepath.Join(s.dir, name)
			if strings.HasSuffix(name, ".lock") {
				continue
			}
			if strings.HasSuffix(name, ".epoch") {
				recordPath := strings.TrimSuffix(strings.TrimSuffix(path, ".lock"), ".epoch")
				if _, err := os.Lstat(recordPath); !os.IsNotExist(err) {
					continue
				}
				_ = removeRecord(path)
				continue
			}
			f, err := openRecord(path)
			if err != nil {
				continue
			}
			b, err := io.ReadAll(io.LimitReader(f, maxBytes+1))
			_ = f.Close()
			if err != nil || len(b) > maxBytes {
				continue
			}
			var r record
			if json.Unmarshal(b, &r) != nil || (r.Version != Protocol && r.Version != 1) {
				continue
			}
			if r.Version == 1 {
				// Old publishers lock the record, not the namespace. Never unlink
				// their lock inode: an older runner may still be waiting on it.
				pruneLegacyRecord(path, now)
				continue
			}
			if r.Active && (r.Binding == s.binding || !processGone(r.Root)) {
				continue
			}

			if removeRecord(path) == nil {
				_ = removeRecord(path + ".epoch")
			}
		}
		return nil
	})
	if err == nil {
		s.lastPrune = now
	}
}

// A runner lease protects every binary this runner has selected, including old
// transports that have not yet expired. Leases are retired only when the runner
// process is provably gone (or its PID was reused). Pre-lease cache directories
// are never deleted: an older runner may still be using them.
const cliMaxAge = 30 * 24 * time.Hour
const cliManaged = ".lease-managed"

func (s *Store) retainCLI(cache, digest string, created bool) error {
	return withFileLock(context.Background(), filepath.Join(cache, "selection"), func() error {
		dir := filepath.Join(cache, digest)
		marker := filepath.Join(dir, cliManaged)
		if created {
			if err := os.WriteFile(marker, nil, 0600); err != nil {
				return err
			}
		}
		if _, err := os.Stat(marker); err == nil {
			now := time.Now()
			if err := os.Chtimes(marker, now, now); err != nil {
				return err
			}
		}
		root, err := inspectProcess(os.Getpid())
		if err != nil {
			root.ProcessIdentity = ProcessIdentity{PID: os.Getpid()}
		}
		b, _ := json.Marshal(root.ProcessIdentity)
		return writeBytes(filepath.Join(dir, s.binding+".lease.json"), b)
	})
}

func pruneCLIs(cache, current string) {
	_ = withFileLock(context.Background(), filepath.Join(cache, "selection"), func() error {
		entries, err := os.ReadDir(cache)
		if err != nil {
			return err
		}
		for _, entry := range entries {
			if !entry.IsDir() || !validDigest(entry.Name()) || entry.Name() == current {
				continue
			}
			dir := filepath.Join(cache, entry.Name())
			marker, err := os.Lstat(filepath.Join(dir, cliManaged))
			if err != nil || !marker.Mode().IsRegular() || time.Since(marker.ModTime()) < cliMaxAge {
				continue
			}
			leases, err := os.ReadDir(dir)
			if err != nil {
				continue
			}
			safe := true
			for _, lease := range leases {
				if !strings.HasSuffix(lease.Name(), ".lease.json") {
					continue
				}
				b, err := readPrivate(filepath.Join(dir, lease.Name()))
				var owner ProcessIdentity
				if err != nil || json.Unmarshal(b, &owner) != nil || !processGone(owner) {
					safe = false
					break
				}
			}
			if safe {
				_ = os.RemoveAll(dir)
			}
		}
		return nil
	})
}

func processGone(owner ProcessIdentity) bool {
	if !OriginSupported || owner.PID <= 0 || owner.Born <= 0 {
		return false
	}
	root, err := inspectProcess(owner.PID)
	return os.IsNotExist(err) || err == nil && root.ProcessIdentity != owner
}

func validDigest(s string) bool {
	if len(s) != 64 {
		return false
	}
	_, err := hex.DecodeString(s)
	return err == nil
}

// CollectStale visits old protocol namespaces too. It only collects records;
// lock inodes/directories are retained to coordinate with older running writers.
// Active v1 records have no root identity and cannot safely be collected.
func CollectStale(statePath string) {
	if statePath == "" {
		return
	}
	abs, err := filepath.Abs(statePath)
	if err != nil {
		return
	}
	parent := filepath.Join(filepath.Dir(abs), "run-context")
	entries, err := os.ReadDir(parent)
	if err != nil {
		return
	}
	for _, e := range entries {
		if !e.IsDir() || len(e.Name()) != 32 {
			continue
		}
		if _, err := hex.DecodeString(e.Name()); err != nil {
			continue
		}
		dir := filepath.Join(parent, e.Name())
		st, err := os.Lstat(dir)
		if err != nil || !st.IsDir() || st.Mode()&os.ModeSymlink != 0 {
			continue
		}
		s := &Store{dir: dir}
		s.pruneContexts(time.Now())
	}
	pruneCLIs(filepath.Join(parent, "cli"), "")
}

func pruneLegacyRecord(path string, now time.Time) {
	// Nonblocking: maintenance never stalls another runner's publication.
	lock, err := os.OpenFile(path+".lock", os.O_CREATE|os.O_RDWR, 0600)
	if err != nil {
		return
	}
	defer lock.Close()
	ok, err := tryLock(lock)
	if err != nil || !ok {
		return
	}
	defer unlockFile(lock)
	b, err := readPrivate(path)
	var r record
	st, statErr := os.Stat(path)
	if err != nil || statErr != nil || now.Sub(st.ModTime()) < contextMaxAge || json.Unmarshal(b, &r) != nil || r.Version != 1 || r.Active {
		return
	}
	_ = removeRecord(path)
}
