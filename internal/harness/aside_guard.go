package harness

import (
	"context"
	"errors"
	"os/exec"
	"time"
)

// AsideGuard tests only the host's empty OS boundary before constructing the
// request-specific credential policy. Bad paths or a full temporary disk must
// not permanently disable an otherwise working runner.
func AsideGuard(ctx context.Context, dir string, paths []string) ([]string, error) {
	probeWrapper, e := asideGuardCommand(dir, nil)
	if e != nil {
		if errors.Is(e, exec.ErrNotFound) || errors.Is(e, ErrAsideUnsupported) {
			return nil, ErrAsideUnsupported
		}
		return nil, e
	}
	probe, end := context.WithTimeout(ctx, 5*time.Second)
	defer end()
	args := append(append([]string{}, probeWrapper[1:]...), "/usr/bin/true")
	_, e = Exec(probe, Process{Binary: probeWrapper[0], Args: args, Workdir: dir, Env: AsideProbeEnvironment(dir), CleanEnv: true, MaxOutput: 4096})
	if e != nil {
		if ctx.Err() != nil {
			return nil, ctx.Err()
		}
		if probe.Err() != nil {
			return nil, ErrForkUnsupported
		}
		return nil, ErrAsideUnsupported
	}
	return asideGuardCommand(dir, paths)
}
