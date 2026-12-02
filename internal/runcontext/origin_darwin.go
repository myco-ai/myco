package runcontext

import (
	"errors"
	"os"
	"time"

	"golang.org/x/sys/unix"
)

const OriginSupported = true

func originNow() int64 { return time.Now().UnixNano() }
func inspectProcess(pid int) (processOrigin, error) {
	k, err := unix.SysctlKinfoProc("kern.proc.pid", pid)
	if errors.Is(err, unix.EIO) {
		return processOrigin{}, os.ErrNotExist
	}
	if err != nil {
		return processOrigin{}, err
	}
	if k.Proc.P_pid != int32(pid) {
		return processOrigin{}, os.ErrNotExist
	}
	if k.Eproc.Ucred.Uid != uint32(os.Geteuid()) {
		return processOrigin{}, errors.New("unverifiable process")
	}
	return processOrigin{ProcessIdentity: ProcessIdentity{PID: pid, Born: k.Proc.P_starttime.Sec*1e9 + int64(k.Proc.P_starttime.Usec)*1000}, Parent: int(k.Eproc.Ppid)}, nil
}
