package codex

import (
	"os"
	"os/exec"
	"path/filepath"
)

func asideGuard(dir string, paths []string) ([]string, error) {
	binary, e := exec.LookPath("bwrap")
	if e != nil {
		return nil, e
	}
	empty := filepath.Join(dir, "empty-credentials")
	if e = os.MkdirAll(empty, 0700); e != nil {
		return nil, e
	}
	args := []string{binary, "--die-with-parent", "--unshare-user", "--ro-bind", "/", "/", "--bind", dir, dir, "--dev-bind", "/dev", "/dev", "--tmpfs", "/proc"}
	for _, path := range paths {
		st, e := os.Lstat(path)
		if e != nil || st.Mode()&os.ModeSymlink != 0 {
			continue
		}
		src := "/dev/null"
		if st.IsDir() {
			src = empty
		}
		args = append(args, "--ro-bind", src, path)
	}
	args = append(args, "--")
	return args, nil
}
