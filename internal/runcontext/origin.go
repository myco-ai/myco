package runcontext

import (
	"context"
	"os"
)

// ProcessIdentity includes kernel birth time, so PID reuse cannot establish
// ancestry. Birth/fence clocks use platform-specific units on the same host.
type ProcessIdentity struct {
	PID  int   `json:"pid"`
	Born int64 `json:"born"`
}
type processOrigin struct {
	ProcessIdentity
	Parent int
}

type OriginError struct{}

func (*OriginError) Error() string {
	return "background process belongs to an earlier turn, or its current-turn ancestry cannot be proven; pass an explicit original task ID"
}

// BindProcess is called immediately after the harness root starts, before its
// initialization or any user input. A changed launch replaces the root identity.
func BindProcess(pid int, env []string) error {
	path, binding := EnvValue(env, PathEnv), EnvValue(env, BindingEnv)
	if path == "" {
		return nil
	}
	root, err := inspectProcess(pid)
	if err != nil {
		return &OriginError{}
	}
	return withFileLock(context.Background(), path, func() error {
		r, err := read(path, binding)
		if err != nil {
			return err
		}
		r.Root = root.ProcessIdentity
		return write(path, r)
	})
}

func checkOrigin(r record) error {
	if !OriginSupported {
		return &OriginError{}
	}
	return checkOriginWith(r, os.Getpid(), inspectProcess)
}
func checkOriginWith(r record, pid int, inspect func(int) (processOrigin, error)) error {
	if r.Root.PID <= 0 || r.Root.Born <= 0 || r.Fence <= 0 {
		return &OriginError{}
	}
	root, err := inspect(r.Root.PID)
	if err != nil || root.ProcessIdentity != r.Root {
		return &OriginError{}
	}
	seen := map[int]bool{}
	var chain []processOrigin
	for n := 0; n < 128 && pid > 1 && !seen[pid]; n++ {
		seen[pid] = true
		p, err := inspect(pid)
		if err != nil {
			return &OriginError{}
		}
		chain = append(chain, p)
		if p.ProcessIdentity == r.Root {
			// Revalidate descendants after inspecting their parents. A parent that
			// exited and had its PID reused cannot manufacture a fresh ancestry edge.
			for i := len(chain) - 1; i >= 0; i-- {
				again, err := inspect(chain[i].PID)
				if err != nil || again != chain[i] {
					return &OriginError{}
				}
			}
			return nil
		}
		// Strict comparison also catches an old shell that execs myco without
		// changing its kernel birth identity; coarse boundaries fail closed.
		if p.Born <= r.Fence {
			return &OriginError{}
		}
		pid = p.Parent
	}
	return &OriginError{}
}

// Only the runner's explicit launch context authorizes root registration.
// Merely inheriting MYCO_* in unrelated harness tests/processes is insufficient.
type launchKey struct{}

func WithLaunch(ctx context.Context, env []string) context.Context {
	if EnvValue(env, PathEnv) == "" {
		return ctx
	}
	return context.WithValue(ctx, launchKey{}, []string{PathEnv + "=" + EnvValue(env, PathEnv), BindingEnv + "=" + EnvValue(env, BindingEnv)})
}
func LaunchEnvironment(ctx context.Context) []string {
	v, _ := ctx.Value(launchKey{}).([]string)
	return v
}
