//go:build !windows

package config

import (
	"os"

	"golang.org/x/sys/unix"
)

// lockFile holds an exclusive lock on path (created if missing) until the
// returned function is called; it waits for other processes holding it.
func lockFile(path string) (func(), error) {
	f, err := os.OpenFile(path, os.O_CREATE|os.O_RDWR, 0o600)
	if err != nil {
		return nil, err
	}
	if err := unix.Flock(int(f.Fd()), unix.LOCK_EX); err != nil {
		f.Close()
		return nil, err
	}
	return func() { _ = f.Close() }, nil
}
