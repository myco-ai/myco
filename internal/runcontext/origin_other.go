//go:build !darwin && !linux

package runcontext

import (
	"errors"
	"time"
)

const OriginSupported = false

func originNow() int64 { return time.Now().UnixNano() }
func inspectProcess(int) (processOrigin, error) {
	return processOrigin{}, errors.New("process origin verification unavailable")
}
