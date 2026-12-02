//go:build !windows

package runcontext

import "os"

func replaceRecord(from, to string) error { return os.Rename(from, to) }
func removeRecord(path string) error      { return os.Remove(path) }
