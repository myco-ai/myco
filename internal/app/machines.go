package app

import (
	"context"
	"encoding/json"
	"fmt"
	"slices"
	"sort"
	"strings"
	"sync"
	"time"

	"github.com/myco-ai/myco/internal/domain"
)

// AdminSender is the sender of messages the hub sends on an administrator's
// behalf (starting a session on a machine from the console). Agent names
// cannot contain "@", so no agent can send as it.
const AdminSender domain.AgentName = "@admin"

// MachineService tracks the machines agents run on, from what their
// runners report, and starts sessions on them for administrators.
type MachineService struct {
	// Reports, renames and owner transfers all read then save a machine.
	// Serialize them so a stale runtime report cannot undo a control change.
	machineMu      sync.Mutex
	runtimeMu      sync.Mutex
	healthProjects domain.ProjectRepository
	machines       domain.MachineRepository
	agents         domain.AgentRepository
	agentService   *AgentService
	enroll         *EnrollmentService
	messages       *MessageService
	ids            IDGenerator
	clock          Clock
	window         time.Duration
}

// SetRemovalDeps wires the existing agent cleanup and enrollment revocation paths.
func (s *MachineService) SetRemovalDeps(agents *AgentService, enroll *EnrollmentService) {
	s.agentService, s.enroll = agents, enroll
}

// Remove revokes the machine enrollment before deleting its nodes, then the
// machine record. Retrying after a partial failure is safe.
func (s *MachineService) Remove(ctx context.Context, id string, dry bool) (*domain.Machine, []string, error) {
	if strings.HasPrefix(id, "env:") {
		return s.removeLegacy(ctx, id, dry)
	}
	m, err := s.machines.Get(ctx, id)
	if err != nil {
		return nil, nil, err
	}
	all, err := s.agents.List(ctx)
	if err != nil {
		return nil, nil, err
	}
	enrollments, err := s.enroll.List(ctx)
	if err != nil {
		return nil, nil, err
	}
	byID := map[string]*domain.Enrollment{}
	for _, e := range enrollments {
		byID[e.ID] = e
	}
	ownedEnrollment := map[string]bool{}
	for _, a := range all {
		if a.MachineID == id {
			if e := byID[a.EnrolledBy]; e != nil && e.Kind == domain.EnrollmentMachine {
				ownedEnrollment[e.ID] = true
			}
		}
	}
	// A machine whose node was already removed can still have its enrollment.
	if len(ownedEnrollment) == 0 {
		linkedElsewhere := map[string]bool{}
		for _, a := range all {
			if a.MachineID != "" && a.MachineID != id {
				linkedElsewhere[a.EnrolledBy] = true
			}
		}
		for _, e := range enrollments {
			if e.Kind == domain.EnrollmentMachine && e.Owner == m.Owner && !linkedElsewhere[e.ID] &&
				(e.Machine == m.Name || e.Machine == hostKey(m.Hostname)) {
				ownedEnrollment[e.ID] = true
			}
		}
	}
	names := make([]string, 0)
	for _, a := range all {
		if a.MachineID == id || ownedEnrollment[a.EnrolledBy] {
			names = append(names, string(a.Name))
		}
	}
	sort.Strings(names)
	if dry {
		return m, names, nil
	}
	for eid := range ownedEnrollment {
		if _, err := s.enroll.Revoke(ctx, eid, false); err != nil {
			return nil, nil, err
		}
	}
	// An enrollment may have registered a node between the first list and
	// revocation. Include it now that no further registrations can start.
	all, err = s.agents.List(ctx)
	if err != nil {
		return nil, nil, err
	}
	names = names[:0]
	for _, a := range all {
		if a.MachineID == id || ownedEnrollment[a.EnrolledBy] {
			names = append(names, string(a.Name))
		}
	}
	sort.Strings(names)
	for _, name := range names {
		if _, err := s.agentService.Remove(ctx, name, false); err != nil {
			return nil, nil, err
		}
	}
	if err := s.machines.Delete(ctx, id); err != nil {
		return nil, nil, err
	}
	return m, names, nil
}

// removeLegacy removes a machine the hub only knows from its agents (runners
// older than machine reporting, grouped by host name as "env:<host>"): its
// agents, and machine nodes of that host without a machine record. There
// is no machine record or machine enrollment to remove.
func (s *MachineService) removeLegacy(ctx context.Context, id string, dry bool) (*domain.Machine, []string, error) {
	views, where, err := s.List(ctx)
	if err != nil {
		return nil, nil, err
	}
	var view *MachineView
	for _, v := range views {
		if v.ID == id {
			view = v
		}
	}
	if view == nil {
		return nil, nil, domain.Errf(domain.CodeNotFound, "machine %s not found", id).WithSuggestion("it has no agents left; refresh the list")
	}
	machines, err := s.machines.List(ctx)
	if err != nil {
		return nil, nil, err
	}
	known := map[string]bool{}
	for _, m := range machines {
		known[m.ID] = true
	}
	all, err := s.agents.List(ctx)
	if err != nil {
		return nil, nil, err
	}
	names := make([]string, 0)
	for _, a := range all {
		switch {
		case where[a.Name] == id:
			names = append(names, string(a.Name))
		case a.Kind() == domain.KindMachine && !known[a.MachineID] && "env:"+hostKey(a.Binding.Environment) == id:
			names = append(names, string(a.Name))
		}
	}
	sort.Strings(names)
	m := view.Machine
	if dry {
		return &m, names, nil
	}
	for _, name := range names {
		if _, err := s.agentService.Remove(ctx, name, false); err != nil {
			return nil, nil, err
		}
	}
	return &m, names, nil
}

// NewMachineService wires the machine use cases.
func NewMachineService(machines domain.MachineRepository, agents domain.AgentRepository, messages *MessageService, ids IDGenerator, clock Clock, onlineWindow time.Duration) *MachineService {
	return &MachineService{machines: machines, agents: agents, messages: messages, ids: ids, clock: clock, window: onlineWindow}
}

// Report records the machine an agent's runner runs on: the machine with
// that fingerprint, created on first report, and links the agent to it.
//
// A machine node speaks for its computer, so it is held to it: once bound
// it does not move to another machine, and a machine is claimed by one
// machine node (Machine.NodeID). Fingerprints are not secret, so a node
// claims a machine only when the owner of the link it joined with is the
// machine's owner, or the machine has no owner yet; a claim never makes
// anyone else the confirmed owner. Other agents can name an owner for a
// machine nobody owns, but not a confirmed one.
func (s *MachineService) Report(ctx context.Context, a *domain.Agent, r domain.MachineReport) (*domain.Machine, error) {
	if err := r.Validate(); err != nil {
		return nil, err
	}
	if a.InCloud() {
		return nil, domain.Errf(domain.CodeInvalidArgument, "cloud sessions are not on a machine")
	}
	s.machineMu.Lock()
	defer s.machineMu.Unlock()
	isNode := a.Binding.Harness == domain.HarnessMachine
	if isNode && a.MachineID != "" {
		bound, err := s.machines.Get(ctx, a.MachineID)
		switch {
		case err == nil && bound.FingerprintHash != r.Fingerprint:
			return nil, domain.Errf(domain.CodePermissionDenied, "machine node %s belongs to computer %s and cannot report another", a.Name, bound.Name).
				WithSuggestion("if this really is another computer now, remove the old one (myco machine remove) and join this one with a link")
		case err != nil && !domain.IsCode(err, domain.CodeNotFound):
			return nil, err
		}
	}
	now := s.clock.Now()
	m, err := s.machines.GetByFingerprint(ctx, r.Fingerprint)
	switch {
	case domain.IsCode(err, domain.CodeNotFound):
		m = &domain.Machine{ID: s.ids.New("mch"), FingerprintHash: r.Fingerprint, Name: s.uniqueName(ctx, defaultMachineName(r)),
			Hostname: r.Hostname, OS: r.OS, Arch: r.Arch, MycoVersion: r.MycoVersion, CreatedAt: now, LastSeenAt: now, Owner: a.Owner}
		if r.Service != nil {
			m.ServiceManager, m.ServiceError = r.Service.Manager, r.Service.Error
		}
		if isNode {
			// Nobody owns it yet: the node's join owner does, confirmed.
			m.NodeID = a.ID
			if owner := s.joinOwner(ctx, a); owner != "" {
				m.Owner, m.ConfirmedOwner = owner, owner
			}
		}
		if err := s.machines.Create(ctx, m); err != nil {
			if !domain.IsCode(err, domain.CodeConflict) {
				return nil, err
			}
			// Another of its agents reported it first.
			if m, err = s.machines.GetByFingerprint(ctx, r.Fingerprint); err != nil {
				return nil, err
			}
			if err := s.reportExisting(ctx, m, a, r, isNode, now); err != nil {
				return nil, err
			}
		}
	case err != nil:
		return nil, err
	default:
		if err := s.reportExisting(ctx, m, a, r, isNode, now); err != nil {
			return nil, err
		}
	}
	if a.MachineID != m.ID {
		if err := s.agents.SetMachine(ctx, a.Name, m.ID); err != nil {
			return nil, err
		}
		a.MachineID = m.ID
	}
	return m, nil
}

func (s *MachineService) reportExisting(ctx context.Context, m *domain.Machine, a *domain.Agent, r domain.MachineReport, isNode bool, now time.Time) error {
	if isNode && m.NodeID != a.ID {
		if err := s.claimForNode(ctx, m, a); err != nil {
			return err
		}
	}
	m.Hostname, m.OS, m.Arch, m.MycoVersion, m.LastSeenAt = r.Hostname, r.OS, r.Arch, r.MycoVersion, now
	if r.Service != nil {
		m.ServiceManager, m.ServiceError = r.Service.Manager, r.Service.Error
	}
	if m.Name == "" {
		m.Name = s.uniqueName(ctx, defaultMachineName(r))
	}
	if m.Owner == "" {
		// Named by an agent on it, but not confirmed by the computer.
		m.Owner = a.Owner
	}
	return s.machines.Save(ctx, m)
}

// claimForNode makes node the machine node of m, which another node does
// not hold (it has none, or its node agent is gone: removed, retired, or
// re-created under its name as a new agent). Only a node whose join link
// owner is m's owner may, or any node when nobody owns m; that owner is
// then the confirmed one.
func (s *MachineService) claimForNode(ctx context.Context, m *domain.Machine, node *domain.Agent) error {
	if m.NodeID != "" {
		all, err := s.agents.List(ctx)
		if err != nil {
			return err
		}
		for _, o := range all {
			if o.ID == m.NodeID && o.Binding.Harness == domain.HarnessMachine {
				return domain.Errf(domain.CodePermissionDenied, "computer %s already has its machine node (%s)", machineLabel(m), o.Name).
					WithSuggestion("if this computer was joined again, remove the old node (myco agent remove --name %s), then restart this runner", o.Name)
			}
		}
	}
	owner := s.joinOwner(ctx, node)
	switch {
	case m.Owner == "" && m.ConfirmedOwner == "":
		m.Owner, m.ConfirmedOwner = owner, owner
	case owner != "" && owner == m.Owner:
		// A node joined with the owner's link is this computer confirming
		// them, over whatever an earlier node (perhaps another computer's,
		// reporting this fingerprint) confirmed.
		m.ConfirmedOwner = owner
	default:
		return domain.Errf(domain.CodePermissionDenied, "machine node %s joined with %s's link, but computer %s belongs to %s on this hub, so it cannot speak for it",
			node.Name, orUnknown(owner), machineLabel(m), orUnknown(m.Owner)).
			WithSuggestion("if it is the same computer, an administrator gives it to the link's owner (PUT /v1/machines/%s/owner); this runner then claims it at its next start", m.ID)
	}
	m.NodeID = node.ID
	return nil
}

// machineLabel names a machine in a message: its name, else its host
// name, else its id.
func machineLabel(m *domain.Machine) string {
	for _, s := range []string{m.Name, m.Hostname, m.ID} {
		if s != "" {
			return s
		}
	}
	return "?"
}

func orUnknown(s string) string {
	if s == "" {
		return "nobody"
	}
	return s
}

// joinOwner is the owner of the link an agent joined with ("" if unknown).
func (s *MachineService) joinOwner(ctx context.Context, a *domain.Agent) string {
	if s.enroll == nil || a.EnrolledBy == "" {
		return ""
	}
	e, err := s.enroll.Get(ctx, a.EnrolledBy)
	if err != nil {
		return ""
	}
	return e.Owner
}

func defaultMachineName(r domain.MachineReport) string {
	if n := strings.TrimSpace(r.Name); n != "" {
		return n
	}
	return strings.ToLower(strings.TrimSuffix(strings.TrimSpace(r.Hostname), ".local"))
}

// SetRuntime records an agent's CLI and model as its runner reports them.
func (s *MachineService) SetRuntime(ctx context.Context, a *domain.Agent, rt domain.Runtime) error {
	s.runtimeMu.Lock()
	defer s.runtimeMu.Unlock()
	if err := rt.Validate(); err != nil {
		return err
	}
	// Re-read: authentication may have raced a restart announcement/report.
	current, err := s.agents.Get(ctx, a.Name)
	if err != nil {
		return err
	}
	if rt.MachineHealth != "" {
		var health domain.MachineHealth
		_ = json.Unmarshal([]byte(rt.MachineHealth), &health)
		if health.OwnerID != current.Owner {
			return domain.Errf(domain.CodePermissionDenied, "machine health owner changed; refresh the runner binding")
		}
		if current.MachineID != "" {
			machine, err := s.machines.Get(ctx, current.MachineID)
			if err != nil {
				return err
			}
			if machine.Owner != health.OwnerID {
				return domain.Errf(domain.CodePermissionDenied, "machine health owner changed; refresh the runner binding")
			}
		}
	}
	now := s.clock.Now()
	if rt.Away == "updating" {
		if rt.RestartingUntil.IsZero() || rt.RestartingUntil.After(now.Add(domain.RestartLease)) {
			rt.RestartingUntil = now.Add(domain.RestartLease)
		}
	}
	old := current.Runtime
	// Reports from the stopping process must not erase its lease. A new
	// instance's healthy report clears it immediately, including after force-kill.
	if old.Updating(now) && (rt.RunnerInstance == "" || rt.RunnerInstance == old.RunnerInstance) {
		rt.Away, rt.RestartingUntil = "updating", old.RestartingUntil
	}
	if rt.Away != "" && old.RunnerInstance != "" && old.RunnerInstance != rt.RunnerInstance {
		a.Runtime = old
		return nil // a late goodbye from a process the new runner replaced
	}
	// Older reporters omit identity fields, and metadata-only session reports
	// omit quota. Compare against storage, never the caller's filtered DTO.
	accountChanged := rt.Account != "" && old.Account != "" &&
		!strings.EqualFold(strings.TrimSpace(rt.Account), strings.TrimSpace(old.Account))
	idChanged := rt.AccountIDHash != "" && old.AccountIDHash != "" && rt.AccountIDHash != old.AccountIDHash
	identityChanged := accountChanged || idChanged
	if rt.Account == "" {
		rt.Account = old.Account
	}
	if rt.AccountIDHash == "" && !identityChanged {
		rt.AccountIDHash = old.AccountIDHash
	}
	if identityChanged && rt.Quota != nil && old.Quota != nil &&
		rt.Quota.At.Equal(old.Quota.At) && rt.Quota.CheckedAt.Equal(old.Quota.CheckedAt) {
		rt.Quota = nil // an older client echoed the previous identity's observation
	}
	if rt.Quota == nil && !identityChanged && quotaCLI(rt.CLI, current.Binding.Harness) == quotaCLI(old.CLI, current.Binding.Harness) && rt.Provider == old.Provider && rt.ProviderHost == old.ProviderHost {
		rt.Quota = old.Quota
	}
	if rt.Quota != nil && (rt.Quota.At.After(now.Add(5*time.Minute)) || rt.Quota.ProfileRef != "" && (rt.Quota.CheckedAt.After(now.Add(5*time.Minute)) || rt.Quota.At.After(rt.Quota.CheckedAt.Add(time.Minute)))) {
		return domain.Errf(domain.CodeInvalidArgument, "quota observation time is in the future; check the computer clock")
	}
	if rt.Quota != nil && rt.Quota.ProfileRef != "" {
		q := *rt.Quota
		q.MachineID = current.MachineID
		rt.Quota = &q
		if q.MachineID == "" {
			return domain.Errf(domain.CodeConflict, "report the machine before account quota")
		}
	}
	// Keep an incident identity through runner restarts so recovery and retry
	// notifications remain idempotent across processes.
	if rt.MachineHealth != "" {
		var h, prior domain.MachineHealth
		_ = json.Unmarshal([]byte(rt.MachineHealth), &h)
		_ = json.Unmarshal([]byte(old.MachineHealth), &prior)
		if h.Incident == "" {
			h.Incident = prior.Incident
		}
		b, _ := json.Marshal(h)
		rt.MachineHealth = string(b)
	}
	rt.QuotaReportedAt = now
	a.Runtime = rt
	if err := s.agents.SetRuntime(ctx, a.Name, rt); err != nil {
		return err
	}
	s.notifyHealth(ctx, a, old, rt)
	return nil
}

// Old cloud sessions reported "inbox"; correcting that label is not a change
// of paid account/provider. Keep different CLI provider families separate.
func quotaCLI(cli, binding string) string {
	if cli == "" || cli == "inbox" {
		cli = binding
	}
	switch cli {
	case "claude", "claude-cloud":
		return "claude"
	case "codex", "codex-cloud":
		return "codex"
	}
	return cli
}

// MachineView is a machine with its agents, for lists and the overview.
// Machines whose agents' runners have not reported yet (older myco) are
// grouped by the agents' environment (host name) and marked Legacy.
type MachineView struct {
	ProjectSkills  bool
	Health         *domain.MachineHealth
	CanStopProcess bool
	domain.Machine
	Legacy bool
	// Agents are the names of the nodes on it (machine nodes excluded).
	Agents   []domain.AgentName
	Online   bool
	Updating bool
	// SpawnNode is its online machine node ("" = cannot start sessions).
	SpawnNode domain.AgentName
}

// List returns the machines with their agents, and which machine each
// agent is on (by agent name).
func (s *MachineService) List(ctx context.Context) ([]*MachineView, map[domain.AgentName]string, error) {
	agents, err := s.agents.List(ctx)
	if err != nil {
		return nil, nil, err
	}
	return s.ListWithAgents(ctx, agents)
}

// ListWithAgents builds machine views from an already read agent snapshot.
// The overview uses the same agents for counters, visibility and machines instead
// of decoding the entire fleet's runtime inventories again within one request.
// The supplied agents are read only and must not be cached across requests.
func (s *MachineService) ListWithAgents(ctx context.Context, agents []*domain.Agent) ([]*MachineView, map[domain.AgentName]string, error) {
	machines, err := s.machines.List(ctx)
	if err != nil {
		return nil, nil, err
	}
	now := s.clock.Now()
	views := map[string]*MachineView{}
	var order []string
	byHost := map[string]string{} // lower host name -> machine id
	for _, m := range machines {
		views[m.ID] = &MachineView{Machine: *m}
		order = append(order, m.ID)
		if h := hostKey(m.Hostname); h != "" {
			byHost[h] = m.ID
		}
	}
	where := map[domain.AgentName]string{}
	controlRunners := map[domain.AgentName]string{}
	for _, a := range agents {
		if a.Kind() == domain.KindHuman || a.InCloud() {
			continue // people and cloud sandboxes are not on machines
		}
		id := a.MachineID
		byHostname := false
		if _, ok := views[id]; !ok || id == "" {
			// Not reported yet: the machine with that host name, or a
			// legacy machine for the environment.
			env := strings.TrimSpace(a.Binding.Environment)
			if env == "" {
				continue
			}
			if mid, ok := byHost[hostKey(env)]; ok {
				id, byHostname = mid, true
			} else {
				id = "env:" + hostKey(env)
				if _, ok := views[id]; !ok {
					views[id] = &MachineView{Legacy: true, Machine: domain.Machine{ID: id, Name: env, Hostname: env}}
					order = append(order, id)
				}
			}
		}
		v := views[id]
		// A single-agent runner can still report pressure without a machine node.
		// Prefer the machine node's equally fresh sample for process controls.
		if a.Owner == v.Owner && a.Runtime.MachineHealth != "" {
			var h domain.MachineHealth
			if json.Unmarshal([]byte(a.Runtime.MachineHealth), &h) == nil && h.OwnerID == v.Owner {
				if v.Health == nil || h.At.After(v.Health.At) || (h.At.Equal(v.Health.At) && a.Kind() == domain.KindMachine) {
					v.Health = &h
				}
			}
		}
		v.Updating = v.Updating || a.Runtime.Updating(now)
		online := a.IsOnline(now, s.window)
		if online {
			v.Online = true
			if a.LastSeenAt.After(v.LastSeenAt) {
				v.LastSeenAt = a.LastSeenAt
			}
		}
		if a.Kind() == domain.KindMachine {
			// Only the node that claimed a machine speaks for it; a host
			// name is anyone's to report. Legacy machines (runners from
			// before machine reports) have nothing else to go by.
			if !v.Legacy && (byHostname || v.NodeID == "" || v.NodeID != a.ID) {
				continue
			}
			v.ProjectSkills = slices.Contains(strings.Fields(a.Runtime.Features), "project_skills_consent_v1")
			if online {
				v.SpawnNode = a.Name
				controlRunners[a.Name] = a.Runtime.RunnerInstance
			}
			continue
		}
		v.Agents = append(v.Agents, a.Name)
		where[a.Name] = id
	}
	for _, v := range views {
		if v.Health != nil && v.Health.RunnerInstance != "" {
			v.CanStopProcess = controlRunners[v.SpawnNode] == v.Health.RunnerInstance
		}
	}
	out := make([]*MachineView, 0, len(order))
	for _, id := range order {
		v := views[id]
		if v.Legacy && len(v.Agents) == 0 && v.SpawnNode == "" {
			continue
		}
		sort.Slice(v.Agents, func(i, j int) bool { return v.Agents[i] < v.Agents[j] })
		out = append(out, v)
	}
	return out, where, nil
}

func hostKey(h string) string {
	return strings.ToLower(strings.TrimSuffix(strings.TrimSpace(h), ".local"))
}

// Rename changes a machine's display name.
func (s *MachineService) Rename(ctx context.Context, id, name string) (*domain.Machine, error) {
	name = strings.TrimSpace(name)
	if name == "" || len(name) > 64 || strings.ContainsAny(name, "\x00\n\r") {
		return nil, domain.Errf(domain.CodeInvalidArgument, "machine name must be 1-64 characters on one line")
	}
	if strings.HasPrefix(id, "env:") {
		return nil, domain.Errf(domain.CodeInvalidState, "this machine's myco is too old to be identified").
			WithSuggestion("upgrade myco on it (myco upgrade) and restart its runner; it then shows up as a real machine")
	}
	s.machineMu.Lock()
	defer s.machineMu.Unlock()
	m, err := s.machines.Get(ctx, id)
	if err != nil {
		return nil, err
	}
	if other, _ := s.nameTaken(ctx, name, id); other {
		return nil, domain.Errf(domain.CodeConflict, "another computer in this workspace is already called %q", name).
			WithSuggestion("pick another name")
	}
	m.Name = name
	return m, s.machines.Save(ctx, m)
}

// nameTaken says whether a machine other than except has this name
// (letter case aside).
func (s *MachineService) nameTaken(ctx context.Context, name, except string) (bool, error) {
	all, err := s.machines.List(ctx)
	if err != nil {
		return false, err
	}
	for _, m := range all {
		if m.ID != except && strings.EqualFold(strings.TrimSpace(m.Name), strings.TrimSpace(name)) {
			return true, nil
		}
	}
	return false, nil
}

// uniqueName is name, or name-2, name-3… when another machine has it.
func (s *MachineService) uniqueName(ctx context.Context, name string) string {
	for i := 1; i < 100; i++ {
		try := name
		if i > 1 {
			try = fmt.Sprintf("%s-%d", name, i)
		}
		if taken, err := s.nameTaken(ctx, try, ""); err != nil || !taken {
			return try
		}
	}
	return name
}

// Spawn starts a session on machine id for an administrator: the request
// goes to the machine's node from AdminSender (not subject to the node's
// allow_from; the machine's own directory and access rules still apply),
// and Spawn waits for the answer.
func (s *MachineService) Spawn(ctx context.Context, id string, body []byte, wait time.Duration) (*domain.Message, error) {
	node, err := s.SpawnNode(ctx, id)
	if err != nil {
		return nil, err
	}
	if !json.Valid(body) {
		return nil, domain.Errf(domain.CodeInvalidArgument, "spawn request must be JSON")
	}
	admin := &domain.Agent{Name: AdminSender}
	out, err := s.messages.send(ctx, admin, SendInput{To: string(node), Type: string(domain.TypeTask), Body: string(body)}, true)
	if err != nil {
		return nil, err
	}
	return s.messages.WaitReply(ctx, admin, out.Message.ID, wait)
}

// SpawnNode returns the machine node that starts sessions on machine id.
func (s *MachineService) SpawnNode(ctx context.Context, id string) (domain.AgentName, error) {
	views, _, err := s.List(ctx)
	if err != nil {
		return "", err
	}
	var node domain.AgentName
	found := false
	for _, v := range views {
		if v.ID == id {
			found, node = true, v.SpawnNode
		}
	}
	if !found {
		return "", domain.Errf(domain.CodeNotFound, "machine %s not found", id)
	}
	if node == "" {
		return "", domain.Errf(domain.CodeInvalidState, "machine %s cannot start sessions now", id).
			WithSuggestion("its myco must be v0.16.5 or newer, joined with a link, and its runner running (myco runner service status)")
	}
	return node, nil
}

// Get returns a machine by id.
func (s *MachineService) Get(ctx context.Context, id string) (*domain.Machine, error) {
	return s.machines.Get(ctx, id)
}

// SetOwner gives a machine to a member. It is an administrator's action on
// the hub, not the computer's: unless memberID is the owner the computer
// agreed to, they hold it unconfirmed, without the owner-only controls that
// widen what the machine exposes, until the computer confirms them
// (ConfirmOwner). Giving it back to the confirmed owner restores them.
func (s *MachineService) SetOwner(ctx context.Context, id, memberID string) (*domain.Machine, error) {
	s.machineMu.Lock()
	defer s.machineMu.Unlock()
	m, err := s.machines.Get(ctx, id)
	if err != nil {
		return nil, err
	}
	if m.Owner == memberID {
		return m, nil
	}
	m.Owner = memberID
	return m, s.machines.Save(ctx, m)
}

// ConfirmOwner records that the computer itself accepted its owner on the
// hub: called with its machine node's own credential, from that computer
// (myco machine owner confirm). expected is the owner the person there
// saw, so a transfer made meanwhile is not confirmed by mistake.
func (s *MachineService) ConfirmOwner(ctx context.Context, node *domain.Agent, expected string) (*domain.Machine, error) {
	deny := domain.Errf(domain.CodePermissionDenied, "only a computer's own machine node may confirm its owner").
		WithSuggestion("run myco machine owner confirm on that computer")
	if node == nil || node.MachineID == "" || node.Binding.Harness != domain.HarnessMachine {
		return nil, deny
	}
	s.machineMu.Lock()
	defer s.machineMu.Unlock()
	m, err := s.machines.Get(ctx, node.MachineID)
	if err != nil {
		return nil, err
	}
	if m.NodeID == "" || m.NodeID != node.ID {
		return nil, deny
	}
	if m.Owner == "" {
		return nil, domain.Errf(domain.CodeInvalidState, "this computer has no owner on the hub to confirm")
	}
	if expected != m.Owner {
		return nil, domain.Errf(domain.CodeConflict, "the owner on the hub changed; check it again before confirming")
	}
	if m.ConfirmedOwner == m.Owner {
		return m, nil
	}
	m.ConfirmedOwner = m.Owner
	return m, s.machines.Save(ctx, m)
}

// AccountQuota is the shared resolver used by display, pick and fork checks.
func (s *MachineService) AccountQuota(ctx context.Context, a *domain.Agent) *domain.Quota {
	return s.accountQuota(ctx, directQuotas{s}, a)
}

// QuotaOwner follows the computer's owner for machine-local paid accounts.
// Transferring an agent must not transfer the former owner's login statistics.
func (s *MachineService) QuotaOwner(ctx context.Context, a *domain.Agent) string {
	return directQuotas{s}.owner(ctx, a)
}

// quotaSource is where accountQuota reads machines and stored snapshots:
// one read each (directQuotas), or a request's QuotaReader.
type quotaSource interface {
	owner(ctx context.Context, a *domain.Agent) string
	profile(ctx context.Context, owner, machine, provider, ref string) *domain.Quota
	shared(ctx context.Context, owner string, a *domain.Agent) *domain.Quota
}

func (s *MachineService) accountQuota(ctx context.Context, src quotaSource, a *domain.Agent) *domain.Quota {
	owner := src.owner(ctx, a)
	var profile, shared *domain.Quota
	if q := a.Runtime.Quota; q != nil && q.ProfileRef != "" {
		profile = src.profile(ctx, owner, a.MachineID, q.Provider, q.ProfileRef)
	}
	target := a
	if profile != nil && a.Runtime.Quota != nil && a.Runtime.Quota.Plan == "" {
		copyAgent := *a
		own := *a.Runtime.Quota
		own.Plan = profile.Plan
		own.SourceKind = profile.SourceKind
		copyAgent.Runtime.Quota = &own
		target = &copyAgent
	}
	if owner != "" && a.Owner == owner {
		shared = src.shared(ctx, owner, target)
	}
	return domain.ResolveQuotaNumbers(a, profile, shared, s.clock.Now())
}

type directQuotas struct{ s *MachineService }

func (d directQuotas) owner(ctx context.Context, a *domain.Agent) string {
	if a.MachineID != "" {
		m, err := d.s.machines.Get(ctx, a.MachineID)
		if err != nil {
			return ""
		}
		if m.Owner != "" {
			return m.Owner
		}
	}
	return a.Owner
}

func (d directQuotas) profile(ctx context.Context, owner, machine, provider, ref string) *domain.Quota {
	if repo, ok := d.s.agents.(domain.QuotaRepository); ok {
		q, _ := repo.GetQuota(ctx, owner, machine, provider, ref)
		return q
	}
	return nil
}

func (d directQuotas) shared(ctx context.Context, owner string, a *domain.Agent) *domain.Quota {
	if repo, ok := d.s.agents.(domain.AccountQuotaRepository); ok {
		q, _ := repo.GetAccountQuota(ctx, owner, a)
		return q
	}
	return nil
}

// QuotaReader resolves the quotas of many agents within one request (a
// listing): machines are read once, and each owner's stored snapshots once,
// instead of up to six reads per agent, each waiting its turn for the
// hub's one database connection. It is a snapshot of that moment: make
// one per request, never keep it. Safe for concurrent use.
type QuotaReader struct {
	s  *MachineService
	mu sync.Mutex
	// machines is nil until read; machinesErr falls back to direct reads.
	machines    map[string]*domain.Machine
	machinesErr bool
	books       map[string]domain.QuotaBook // nil entry: fall back
}

// QuotaReader starts a request's reader.
func (s *MachineService) QuotaReader() *QuotaReader {
	return &QuotaReader{s: s, books: map[string]domain.QuotaBook{}}
}

// Owner is QuotaOwner.
func (r *QuotaReader) Owner(ctx context.Context, a *domain.Agent) string { return r.owner(ctx, a) }

// AccountQuota is MachineService.AccountQuota.
func (r *QuotaReader) AccountQuota(ctx context.Context, a *domain.Agent) *domain.Quota {
	return r.s.accountQuota(ctx, r, a)
}

// Pool is the opaque id of the quota pool a draws on (see
// domain.QuotaPoolBook), or "" when it cannot be told.
func (r *QuotaReader) Pool(ctx context.Context, a *domain.Agent) string {
	owner := r.owner(ctx, a)
	if owner == "" {
		return ""
	}
	b, ok := r.book(ctx, owner).(domain.QuotaPoolBook)
	if !ok {
		return ""
	}
	// (the account is looked up with the plan its profile says, as
	// accountQuota does, or the key would not be the one its quota is under)
	if q := a.Runtime.Quota; q != nil && q.ProfileRef != "" && q.Plan == "" {
		if profile := r.profile(ctx, owner, a.MachineID, q.Provider, q.ProfileRef); profile != nil {
			copyAgent := *a
			own := *q
			own.Plan, own.SourceKind = profile.Plan, profile.SourceKind
			copyAgent.Runtime.Quota = &own
			a = &copyAgent
		}
	}
	return b.AccountPool(a)
}

func (r *QuotaReader) owner(ctx context.Context, a *domain.Agent) string {
	if a.MachineID == "" {
		return a.Owner
	}
	r.mu.Lock()
	if r.machines == nil && !r.machinesErr {
		if list, err := r.s.machines.List(ctx); err == nil {
			r.machines = make(map[string]*domain.Machine, len(list))
			for _, m := range list {
				r.machines[m.ID] = m
			}
		} else {
			r.machinesErr = true
		}
	}
	m, listed := r.machines[a.MachineID], r.machines != nil
	r.mu.Unlock()
	if !listed {
		return directQuotas{r.s}.owner(ctx, a)
	}
	if m == nil {
		return ""
	}
	if m.Owner != "" {
		return m.Owner
	}
	return a.Owner
}

func (r *QuotaReader) book(ctx context.Context, owner string) domain.QuotaBook {
	repo, ok := r.s.agents.(domain.QuotaBookRepository)
	if !ok {
		return nil
	}
	r.mu.Lock()
	defer r.mu.Unlock()
	b, done := r.books[owner]
	if !done {
		var err error
		if b, err = repo.QuotaBook(ctx, owner); err != nil {
			b = nil
		}
		r.books[owner] = b
	}
	return b
}

func (r *QuotaReader) profile(ctx context.Context, owner, machine, provider, ref string) *domain.Quota {
	if b := r.book(ctx, owner); b != nil {
		return b.Quota(machine, provider, ref)
	}
	return directQuotas{r.s}.profile(ctx, owner, machine, provider, ref)
}

func (r *QuotaReader) shared(ctx context.Context, owner string, a *domain.Agent) *domain.Quota {
	if b := r.book(ctx, owner); b != nil {
		return b.AccountQuota(a)
	}
	return directQuotas{r.s}.shared(ctx, owner, a)
}
