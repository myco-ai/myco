package cli

import (
	"path/filepath"
	"testing"
	"time"

	"github.com/myco-ai/myco/internal/runnerupdate"
	"github.com/myco-ai/myco/internal/service"
)

type stoppedRestartManager struct{}

func (*stoppedRestartManager) Name() string { return "fake" }
func (*stoppedRestartManager) PlanInstall(service.Spec) (service.Plan, error) {
	return service.Plan{}, nil
}
func (*stoppedRestartManager) PlanUninstall() service.Plan { return service.Plan{} }
func (*stoppedRestartManager) Status() (service.Status, error) {
	return service.Status{Installed: true, LastExitCode: 78, Detail: "spawn scheduled; last exit code 78"}, nil
}
func (*stoppedRestartManager) Restart() error { return nil }

func TestRunnerRestartFailureIsNotReportedAsSuccess(t *testing.T) {
	e := &env{defaultPath: filepath.Join(t.TempDir(), "config.yaml")}
	_, err := e.restartManagedRunner(&stoppedRestartManager{}, "request", "old")
	if err == nil {
		t.Fatal("restart returned success although the service is not running")
	}
	var rt runnerupdate.Runtime
	if err := runnerupdate.Read(filepath.Dir(e.defaultPath), "restart-failure", &rt); err != nil || rt.State != "failed" || rt.RequestID != "request" {
		t.Fatalf("failure receipt missing: %+v %v", rt, err)
	}
}

type runningRestartManager struct{ stoppedRestartManager }

func (*runningRestartManager) Name() string { return "launchd" }
func (*runningRestartManager) Status() (service.Status, error) {
	return service.Status{Installed: true, Running: true, PID: 84}, nil
}

func TestPlannedRunnerRestartRequiresFreshReplacementAcknowledgement(t *testing.T) {
	oldWait, oldPoll := runnerAcknowledgementWait, runnerAcknowledgementPoll
	runnerAcknowledgementWait, runnerAcknowledgementPoll = 5*time.Millisecond, time.Millisecond
	defer func() { runnerAcknowledgementWait, runnerAcknowledgementPoll = oldWait, oldPoll }()
	started := time.Now()
	for _, tc := range []struct {
		name, instance, version string
		pid                     int
		at                      time.Time
		ok                      bool
	}{
		{"fresh replacement", "new", Version, 84, started, true},
		{"old instance", "old", Version, 84, started, false},
		{"another process", "new", Version, 83, started, false},
		{"old acknowledgement", "new", Version, 84, started.Add(-time.Minute), false},
		{"wrong executable", "new", Version + "-other", 84, started, false},
	} {
		t.Run(tc.name, func(t *testing.T) {
			base := t.TempDir()
			if err := runnerupdate.Write(base, "runtime", runnerupdate.Runtime{Instance: tc.instance, Version: tc.version, PID: tc.pid, At: tc.at}); err != nil {
				t.Fatal(err)
			}
			_, err := waitRunnerAcknowledgement(&runningRestartManager{}, base, "old", started)
			if (err == nil) != tc.ok {
				t.Fatalf("acknowledgement accepted=%v, want %v: %v", err == nil, tc.ok, err)
			}
		})
	}
	// launchd can report xpcproxy as running even when myco never executes.
	e := &env{defaultPath: filepath.Join(t.TempDir(), "config.yaml")}
	if _, err := e.restartManagedRunner(&runningRestartManager{}, "request", "old"); err == nil {
		t.Fatal("xpcproxy without runner acknowledgement was accepted")
	}
}
