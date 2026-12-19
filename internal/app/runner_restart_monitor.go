package app

import (
	"context"
	"crypto/sha256"
	"fmt"
	"log/slog"
	"time"

	"github.com/myco-ai/myco/internal/domain"
)

// RunnerRestartMonitor lives on the Hub, independently of the computer that
// is restarting. Only the enrolled machine node represents its service: an
// unrelated interactive runner must neither hide nor create an incident.
type RunnerRestartMonitor struct {
	machines domain.MachineRepository
	agents   domain.AgentRepository
	members  domain.MemberRepository
	clock    Clock
	bus      *EventBus
}

func NewRunnerRestartMonitor(machines domain.MachineRepository, agents domain.AgentRepository, members domain.MemberRepository, clock Clock, bus *EventBus) *RunnerRestartMonitor {
	return &RunnerRestartMonitor{machines: machines, agents: agents, members: members, clock: clock, bus: bus}
}

type runnerRestartExpired struct {
	machine, node, instance string
	until                   time.Time
}

func (runnerRestartExpired) EventName() string { return "runner.restart_expired" }

func (s *RunnerRestartMonitor) Name() string { return "runner restarts" }

func (s *RunnerRestartMonitor) expired(a *domain.Agent) bool {
	rt := a.Runtime
	return rt.Away == "updating" && rt.RunnerInstance != "" && !rt.RestartingUntil.IsZero() && !rt.RestartingUntil.After(s.clock.Now())
}

func (s *RunnerRestartMonitor) Tick(ctx context.Context) error {
	machines, err := s.machines.List(ctx)
	if err != nil {
		return err
	}
	all, err := s.agents.List(ctx)
	if err != nil {
		return err
	}
	byID := map[string]*domain.Agent{}
	for _, a := range all {
		byID[a.ID] = a
	}
	for _, m := range machines {
		a := byID[m.NodeID]
		if a != nil && a.MachineID == m.ID && a.Owner == m.Owner && !m.OwnerUnconfirmed() && s.expired(a) {
			s.bus.Publish(ctx, runnerRestartExpired{machine: m.ID, node: string(a.Name), instance: a.Runtime.RunnerInstance, until: a.Runtime.RestartingUntil})
		}
	}
	return nil
}

// Re-read when the queued event is handled: a healthy replacement or owner
// transfer after the poll must not generate a stale or misaddressed alert.
func (s *RunnerRestartMonitor) Notices(ctx context.Context, event domain.Event) NoticeChange {
	ev, ok := event.(runnerRestartExpired)
	if !ok {
		return NoticeChange{}
	}
	m, err := s.machines.Get(ctx, ev.machine)
	if err != nil || m.Owner == "" || m.OwnerUnconfirmed() {
		return NoticeChange{}
	}
	a, err := s.agents.Get(ctx, domain.AgentName(ev.node))
	if err != nil || a.ID != m.NodeID || a.MachineID != m.ID || a.Owner != m.Owner || !s.expired(a) || a.Runtime.RunnerInstance != ev.instance || !a.Runtime.RestartingUntil.Equal(ev.until) {
		return NoticeChange{}
	}
	owner, err := s.members.Get(ctx, m.Owner)
	if err != nil || !owner.Active() {
		return NoticeChange{}
	}
	key := fmt.Sprintf("runner-restart:%x", sha256.Sum256([]byte(m.ID+"/"+a.Runtime.RunnerInstance+"/"+ev.until.UTC().Format(time.RFC3339Nano)+"/"+owner.ID)))
	return NoticeChange{Add: []*domain.Notice{{Recipient: owner.ID, Key: key, Ref: "runner-restart:" + m.ID, Kind: domain.NoticeFailed,
		Subject: fmt.Sprintf("Runner restart failed on %s: no replacement reported before the restart deadline. Open Computers and check the runner service.", m.Name)}}}
}

func (s *RunnerRestartMonitor) Run(ctx context.Context, log *slog.Logger) {
	if log == nil {
		log = slog.Default()
	}
	tick := time.NewTicker(15 * time.Second)
	defer tick.Stop()
	for {
		check, cancel := context.WithTimeout(ctx, 10*time.Second)
		err := s.Tick(check)
		cancel()
		if err != nil && ctx.Err() == nil {
			log.Warn("runner restart monitor failed", "err", err)
		}
		select {
		case <-ctx.Done():
			return
		case <-tick.C:
		}
	}
}
