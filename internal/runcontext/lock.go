package runcontext

import (
	"context"
	"os"
	"time"
)

// The short OS lock serializes publication/CAS with cleanup by an older runner.
// The lock file is retained: unlinking a locked file would create two locks.
func withFileLock(ctx context.Context, path string, fn func() error) error {
	ctx, cancel := context.WithTimeout(ctx, 2*time.Second)
	defer cancel()
	file, err := os.OpenFile(path+".lock", os.O_CREATE|os.O_RDWR, 0600)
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
