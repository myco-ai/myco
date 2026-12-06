package harness

import (
	"os"
	"path/filepath"
	"strconv"
	"strings"
)

func asideGuardCommand(dir string, paths []string) ([]string, error) {
	var profile strings.Builder
	profile.WriteString("(version 1)\n(allow default)\n")
	var all []string
	for _, path := range paths {
		all = append(all, path)
		if real, e := filepath.EvalSymlinks(path); e == nil && real != path {
			all = append(all, real)
		}
	}
	for _, path := range all {
		profile.WriteString("(deny file-read* (literal " + strconv.Quote(path) + ") (subpath " + strconv.Quote(path) + "))\n")
	}
	file := filepath.Join(dir, "credentials.sb")
	if e := os.WriteFile(file, []byte(profile.String()), 0600); e != nil {
		return nil, e
	}
	return []string{"/usr/bin/sandbox-exec", "-f", file}, nil
}
