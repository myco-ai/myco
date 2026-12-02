package runcontext

import (
	"errors"
	"golang.org/x/sys/windows"
	"os"
	"time"
)

// MoveFileEx can reject replacement even with shared-delete readers (and AV
// readers may use legacy share modes). Bound retries to short read lifetimes;
// a permanent permissions problem still fails instead of stalling a turn.
func retryRecordSharing(op func() error) error {
	deadline := time.Now().Add(350 * time.Millisecond)
	delay := 5 * time.Millisecond
	for {
		err := op()
		if err == nil || !errors.Is(err, windows.ERROR_SHARING_VIOLATION) && !errors.Is(err, windows.ERROR_LOCK_VIOLATION) && !errors.Is(err, windows.ERROR_ACCESS_DENIED) {
			return err
		}
		left := time.Until(deadline)
		if left <= 0 {
			return err
		}
		if delay > left {
			delay = left
		}
		time.Sleep(delay)
		if delay < 40*time.Millisecond {
			delay *= 2
		}
	}
}
func replaceRecord(from, to string) error {
	return retryRecordSharing(func() error { return os.Rename(from, to) })
}
func removeRecord(path string) error {
	return retryRecordSharing(func() error { return os.Remove(path) })
}
