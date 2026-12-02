package runcontext

import (
	"encoding/binary"
	"errors"
	"os"
	"strconv"
	"strings"
	"syscall"

	"golang.org/x/sys/unix"
)

const OriginSupported = true

func originNow() int64 {
	var ts unix.Timespec
	if unix.ClockGettime(unix.CLOCK_BOOTTIME, &ts) != nil {
		return 0
	}
	return ts.Nano()
}
func processTicks() int64 {
	b, err := os.ReadFile("/proc/self/auxv")
	if err != nil {
		return 0
	}
	width := strconv.IntSize / 8
	get := func(b []byte) uint64 {
		if width == 8 {
			return binary.NativeEndian.Uint64(b)
		}
		return uint64(binary.NativeEndian.Uint32(b))
	}
	for i := 0; i+2*width <= len(b); i += 2 * width {
		if get(b[i:]) == 17 {
			return int64(get(b[i+width:]))
		}
	}
	return 0
}
func inspectProcess(pid int) (processOrigin, error) {
	dir := "/proc/" + strconv.Itoa(pid)
	st, err := os.Stat(dir)
	if err != nil {
		return processOrigin{}, err
	}
	stat, ok := st.Sys().(*syscall.Stat_t)
	if !ok || stat.Uid != uint32(os.Geteuid()) {
		return processOrigin{}, errors.New("unverifiable process")
	}
	b, err := os.ReadFile(dir + "/stat")
	if err != nil {
		return processOrigin{}, err
	}
	s := string(b)
	end := strings.LastIndexByte(s, ')')
	if end < 0 {
		return processOrigin{}, errors.New("invalid process stat")
	}
	f := strings.Fields(s[end+1:])
	if len(f) < 20 {
		return processOrigin{}, errors.New("short process stat")
	}
	parent, e1 := strconv.Atoi(f[1])
	ticks, e2 := strconv.ParseInt(f[19], 10, 64)
	hz := processTicks()
	if e1 != nil || e2 != nil || hz <= 0 {
		return processOrigin{}, errors.New("process clock unavailable")
	}
	return processOrigin{ProcessIdentity: ProcessIdentity{PID: pid, Born: ticks/hz*1e9 + ticks%hz*1e9/hz}, Parent: parent}, nil
}
