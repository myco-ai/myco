package machinenode

import (
	"bufio"
	"os"
	"runtime"
	"strconv"
	"strings"
	"sync"

	"github.com/myco-ai/myco/internal/api"
)

// systemInfo says which Linux this is, read once: the App shows its
// distribution's logo. Nil on other systems or when nothing is known.
var systemInfo = sync.OnceValue(func() *api.MachineSystem {
	if runtime.GOOS != "linux" {
		return nil
	}
	var rel string
	for _, p := range []string{"/etc/os-release", "/usr/lib/os-release"} {
		if b, err := os.ReadFile(p); err == nil {
			rel = string(b)
			break
		}
	}
	kernel, _ := os.ReadFile("/proc/sys/kernel/osrelease")
	return parseSystem(rel, string(kernel), os.Getenv("WSL_DISTRO_NAME") != "")
})

// parseSystem reads an os-release file and the kernel release.
func parseSystem(osRelease, kernel string, wslEnv bool) *api.MachineSystem {
	s := &api.MachineSystem{}
	sc := bufio.NewScanner(strings.NewReader(osRelease))
	for sc.Scan() {
		k, v, ok := strings.Cut(strings.TrimSpace(sc.Text()), "=")
		if !ok || strings.HasPrefix(k, "#") {
			continue
		}
		if u, err := strconv.Unquote(v); err == nil {
			v = u
		} else {
			v = strings.Trim(v, `"'`)
		}
		v = clip(v, 80)
		switch k {
		case "ID":
			s.ID = strings.ToLower(v)
		case "ID_LIKE":
			s.IDLike = strings.ToLower(v)
		case "NAME":
			if s.Name == "" {
				s.Name = v
			}
		case "PRETTY_NAME":
			s.Name = v
		case "VERSION_ID":
			s.Version = v
		}
	}
	k := strings.ToLower(kernel)
	s.WSL = wslEnv || strings.Contains(k, "microsoft") || strings.Contains(k, "wsl")
	if *s == (api.MachineSystem{}) {
		return nil
	}
	return s
}

func clip(s string, n int) string {
	if len(s) <= n {
		return s
	}
	return s[:n]
}
