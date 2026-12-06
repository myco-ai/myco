//go:build !darwin && !linux

package codex

import "github.com/myco-ai/myco/internal/harness"

func asideGuard(string, []string) ([]string, error) { return nil, harness.ErrForkUnsupported }
