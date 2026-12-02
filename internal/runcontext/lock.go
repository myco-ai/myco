package runcontext

import (
	"context"
	"os"
	"path/filepath"
	"time"
)

// Protocol v2 namespaces use one retained directory lock. No per-thread lock
// can race stale-file collection: publishers, root registration and collectors
// all enter this lock before touching records. Never unlink this lock.
func withFileLock(ctx context.Context, path string, fn func() error) error {
	ctx, cancel := context.WithTimeout(ctx, 2*time.Second)
	defer cancel()
	file, err := os.OpenFile(filepath.Join(filepath.Dir(path), ".context-lock"), os.O_CREATE|os.O_RDWR, 0600)
	if err != nil {
		return err
	}
	defer file.Close()
	for {
		if err := ctx.Err(); err != nil {
			return err
		}
		locked, err := tryLock(file)
		if err != nil {
			return err
		}
		if locked {
			defer unlockFile(file)
			return fn()
		}
		select {
		case <-ctx.Done():
			return ctx.Err()
		case <-time.After(5 * time.Millisecond):
		}
	}
}
