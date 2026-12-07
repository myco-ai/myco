package codex

import (
	"context"
	"github.com/myco-ai/myco/internal/harness"
)

func asideGuard(ctx context.Context, dir string, paths []string) ([]string, error) {
	return harness.AsideGuard(ctx, dir, paths)
}
