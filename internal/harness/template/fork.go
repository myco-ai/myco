package template

import (
	"context"
	"slices"
	"strings"

	"github.com/myco-ai/myco/internal/harness"
)

type forkingTemplate struct{ *tmpl }

func (*forkingTemplate) CanFork() {}
func (t *forkingTemplate) CheckFork(ctx context.Context, req harness.Request) error {
	// Pi versions before --fork must be refused before enrollment or any prompt.
	// Other templates are an explicit owner-supplied native-fork contract.
	if t.name != "pi" {
		return nil
	}
	out, err := harness.Exec(ctx, harness.Process{Binary: t.spec.Binary, Args: []string{"--help"}, Workdir: req.Workdir, Env: req.Env})
	if err != nil || !slices.Contains(strings.Fields(out.Stdout), "--fork") {
		return harness.ErrForkUnsupported
	}
	return nil
}
