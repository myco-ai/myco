//go:build !unix && !windows

package runcontext

import (
	"errors"
	"os"
)

func tryLock(*os.File) (bool, error) {
	return false, errors.New("task context locking is unavailable on this platform")
}
func unlockFile(*os.File) {}
