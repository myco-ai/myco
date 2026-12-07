//go:build !darwin && !linux

package harness

func asideGuardCommand(string, []string) ([]string, error) { return nil, ErrAsideUnsupported }
