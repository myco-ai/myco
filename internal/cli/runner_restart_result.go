package cli

import (
	"fmt"
	"time"

	"github.com/myco-ai/myco/internal/config"
	"github.com/myco-ai/myco/internal/runnerupdate"
	"github.com/myco-ai/myco/internal/service"
)

func (e *env) restartManagedRunner(m service.Manager, request, instance string) (st service.Status, err error) {
	started := time.Now()
	defer func() {
		if err != nil {
			e.reportRunnerRestartFailure(m.Name(), request, instance, st)
			err = errorf("service_failed", ExitError, "inspect `myco runner service status` and `myco runner service logs`; restart has not been confirmed", "%v", err)
		}
	}()
	if err = m.Restart(); err != nil {
		st, _ = m.Status()
		return st, err
	}
	if m.Name() == "launchd" && request != "" {
		return waitRunnerAcknowledgement(m, config.Dir(e.defaultPath), instance, started)
	}
	st = waitRunning(m)
	if !st.Running {
		err = fmt.Errorf("runner service did not return after restart (%s)", st.Detail)
	}
	return st, err
}

var runnerAcknowledgementWait = 20 * time.Second
var runnerAcknowledgementPoll = 100 * time.Millisecond

// A launchctl success (or an xpcproxy PID) is not a replacement runner's
// acknowledgement. The idle handoff must return from a fresh instance of this
// installed CLI, with the same PID that the manager currently reports.
func waitRunnerAcknowledgement(m service.Manager, base, oldInstance string, started time.Time) (service.Status, error) {
	deadline := time.Now().Add(runnerAcknowledgementWait)
	for {
		st, err := m.Status()
		if err != nil {
			return st, err
		}
		var rt runnerupdate.Runtime
		if runnerupdate.Read(base, "runtime", &rt) == nil && st.Running && st.PID > 0 &&
			rt.PID == st.PID && rt.Instance != "" && rt.Instance != oldInstance && rt.Version == Version &&
			!rt.At.Before(started) && runnerupdate.Fresh(&rt, time.Now()) {
			return st, nil
		}
		if !time.Now().Before(deadline) {
			return st, fmt.Errorf("replacement runner did not acknowledge startup (%s)", st.Detail)
		}
		time.Sleep(runnerAcknowledgementPoll)
	}
}

// Keep a credential-free local receipt even if the service and its helper
// cannot reach a Hub. The Hub independently monitors the restart lease.
func (e *env) reportRunnerRestartFailure(manager, request, instance string, st service.Status) {
	now := time.Now().UTC()
	if request == "" {
		request = fmt.Sprintf("manual-%d", now.UnixNano())
	}
	failure := runnerupdate.Runtime{RequestID: request, Instance: instance, Version: Version, State: "failed", At: now,
		Error: fmt.Sprintf("runner restart was not confirmed (%s; exit %d); inspect service status and runner.log", manager, st.LastExitCode)}
	_ = runnerupdate.Write(config.Dir(e.defaultPath), "restart-failure", failure)
}
