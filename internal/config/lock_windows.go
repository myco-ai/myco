package config

import (
	"os"

	"golang.org/x/sys/windows"
)

// lockFile holds an exclusive lock on path (created if missing) until the
// returned function is called; it waits for other processes holding it.
func lockFile(path string) (func(), error) {
	f, err := os.OpenFile(path, os.O_CREATE|os.O_RDWR, 0o600)
	if err != nil {
		return nil, err
	}
	ov := &windows.Overlapped{}
	if err := windows.LockFileEx(windows.Handle(f.Fd()), windows.LOCKFILE_EXCLUSIVE_LOCK, 0, 1, 0, ov); err != nil {
		f.Close()
		return nil, err
	}
	return func() { _ = f.Close() }, nil
}
