package runcontext

import (
	"os"
	"os/exec"
	"testing"
)

func TestDarwinDeadProcessIsCollectable(t *testing.T) {
	cmd := exec.Command("/usr/bin/true")
	if err := cmd.Run(); err != nil {
		t.Fatal(err)
	}
	if _, err := inspectProcess(cmd.Process.Pid); !os.IsNotExist(err) {
		t.Fatal("dead PID was not classified as gone", err)
	}
}
