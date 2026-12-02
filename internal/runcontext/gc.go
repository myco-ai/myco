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
// roots are preserved; a retired binding with a provably gone root is stale. The namespace lock remains permanently present.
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
			if strings.HasSuffix(name, ".lock") || strings.HasSuffix(name, ".epoch") {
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
			if json.Unmarshal(b, &r) != nil || r.Version != Protocol {
				continue
			}
			if r.Active {
				if r.Binding == s.binding || !OriginSupported || r.Root.PID <= 0 {
					continue
				}
				root, err := inspectProcess(r.Root.PID)
				if err != nil && !os.IsNotExist(err) {
					continue
				}
				if err == nil && root.ProcessIdentity == r.Root {
					continue
				}
			}
			if removeRecord(path) == nil {
				_ = removeRecord(path + ".lock")
				_ = removeRecord(path + ".epoch")
			}
		}
		return nil
	})
	if err == nil {
		s.lastPrune = now
	}
}

// A serialized journal tracks the two most recently selected binary versions.
// Only content-addressed child directories are removed, never arbitrary paths.
func pruneCLIs(cache, current string) {
	_ = withFileLock(context.Background(), filepath.Join(cache, "selection"), func() error {
		indexPath := filepath.Join(cache, "selection.json")
		var recent []string
		if b, err := os.ReadFile(indexPath); err == nil {
			_ = json.Unmarshal(b, &recent)
		}
		keep := []string{current}
		for _, v := range recent {
			if validDigest(v) && v != current {
				keep = append(keep, v)
				break
			}
		}
		b, _ := json.Marshal(keep)
		tmp, err := os.CreateTemp(cache, ".selection-*")
		if err != nil {
			return err
		}
		name := tmp.Name()
		defer os.Remove(name)
		_, err = tmp.Write(b)
		closeErr := tmp.Close()
		if err != nil {
			return err
		}
		if closeErr != nil {
			return closeErr
		}
		if err = replaceRecord(name, indexPath); err != nil {
			return err
		}
		entries, err := os.ReadDir(cache)
		if err != nil {
			return err
		}
		for _, entry := range entries {
			v := entry.Name()
			if !entry.IsDir() || !validDigest(v) || v == keep[0] || len(keep) > 1 && v == keep[1] {
				continue
			}
			_ = os.RemoveAll(filepath.Join(cache, v))
		}
		return nil
	})
}
func validDigest(s string) bool {
	if len(s) != 64 {
		return false
	}
	_, err := hex.DecodeString(s)
	return err == nil
}
