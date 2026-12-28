package app

import (
	"context"
	"encoding/json"
	"slices"
	"strings"
	"time"

	"github.com/myco-ai/myco/internal/domain"
)

// MessagePolicy tunes delivery semantics.
type MessagePolicy struct {
	// Lease is how long a pulled message stays invisible before redelivery
	// unless acknowledged.
	Lease time.Duration
	// MaxAttempts bounds redeliveries of unacknowledged messages.
	MaxAttempts int
	// MaxWait caps long-poll durations.
	MaxWait time.Duration
}

// DefaultMessagePolicy returns sensible defaults.
func DefaultMessagePolicy() MessagePolicy {
	return MessagePolicy{Lease: 5 * time.Minute, MaxAttempts: 5, MaxWait: 60 * time.Second}
}

// MessageService implements messaging use cases for an authenticated agent.
type MessageService struct {
	watches *WatchService

	agents   domain.AgentRepository
	messages domain.MessageRepository
	notifier Notifier
	ids      IDGenerator
	clock    Clock
	policy   MessagePolicy
	// credential re-checks a waiting pull's credential (nil: never).
	credential func(ctx context.Context, a *domain.Agent) error
	observer   DeliveryObserver
	files      domain.FileRepository // nil: attachments disabled
	aliases    domain.AliasRepository
	presence   *Presence // nil: no session/runner arbitration
	// memberName resolves a member id to their name (nil: no members).
	memberName func(ctx context.Context, id string) string
	// wakeCreators: which of an agent's wakes a member set without owning
	// it (nil: none).
	wakeCreators func(ctx context.Context, agent *domain.Agent, member string) []string
	projects     domain.ProjectRepository // nil: no projects
	touched      touches
	// workflowHook is told when a task a workflow sent ends (nil: none).
	workflowHook func(runID string)
}

// SetWorkflowHook sets what is told when a task a workflow sent is
// answered, fails or is stopped.
func (s *MessageService) SetWorkflowHook(f func(runID string)) { s.workflowHook = f }

func (s *MessageService) workflowEnded(runID string) {
	if runID != "" && s.workflowHook != nil {
		s.workflowHook(runID)
	}
}

// SetProjects lets messages belong to a project.
func (s *MessageService) SetProjects(repo domain.ProjectRepository) { s.projects = repo }

// SetMemberNames lets messages record the person behind their sender.
func (s *MessageService) SetMemberNames(f func(ctx context.Context, id string) string) {
	s.memberName = f
}

// ownerName is the member name behind sender ("" if unknown).
func (s *MessageService) ownerName(ctx context.Context, sender *domain.Agent) string {
	if s.memberName == nil || sender == nil || sender.Owner == "" {
		return ""
	}
	return s.memberName(ctx, sender.Owner)
}

// SetPresence enables tracking of live `inbox wait` sessions, so runner
// pulls yield to them (see PullForRunner).
func (s *MessageService) SetPresence(p *Presence) { s.presence = p }

// Presence returns the presence tracker (nil when disabled).
func (s *MessageService) Presence() *Presence { return s.presence }

// SetAliases lets messages be addressed to aliases.
func (s *MessageService) SetAliases(repo domain.AliasRepository) { s.aliases = repo }

// SetFiles enables attachments backed by repo.
func (s *MessageService) SetFiles(repo domain.FileRepository) { s.files = repo }

// NewMessageService wires the messaging use cases.
func NewMessageService(agents domain.AgentRepository, messages domain.MessageRepository, n Notifier, ids IDGenerator, clock Clock, p MessagePolicy) *MessageService {
	return &MessageService{agents: agents, messages: messages, notifier: n, ids: ids, clock: clock, policy: p, observer: noopObserver{}}
}

// SetCredentialCheck sets the check a long pull makes after waiting: the
// agent's credential is still the one it authenticated with.
func (s *MessageService) SetCredentialCheck(fn func(ctx context.Context, a *domain.Agent) error) {
	s.credential = fn
}

// SetObserver registers the component told about inbox activity (the
// Dispatcher that wakes push agents).
func (s *MessageService) SetObserver(o DeliveryObserver) { s.observer = o }

// queued notifies long-pollers and the observer that agent has new mail.
func (s *MessageService) queued(agent domain.AgentName) {
	s.notifier.Publish(inboxTopic(string(agent)))
	s.observer.Queued(agent)
}

// SendInput describes a new message.
type SendInput struct {
	ParentID       string
	To             string
	Type           string
	Body           string
	ThreadID       string
	After          string
	IdempotencyKey string
	// Attachments are file ids (from upload) the sender may share.
	Attachments []string
	// Project puts a new thread in a project; a message in an existing
	// thread always belongs to the thread's project.
	Project string
	// Automation marks a task an automation sent (its id).
	Automation string
	// Workflow marks a task a workflow run sent (the run's id).
	Workflow string
	DryRun   bool
}

// SendOutput reports the stored message; Duplicate is true when an earlier
// message with the same idempotency key was returned instead.
type SendOutput struct {
	// EnqueuedAt is observed immediately after the new message is committed.
	// It is diagnostic only; duplicate and dry-run requests leave it zero.
	EnqueuedAt time.Time
	Message    *domain.Message
	Duplicate  bool
	// ViaAlias is the alias the sender used ("" if a real name).
	ViaAlias domain.AgentName
}

// Send queues a task or note from sender.
func (s *MessageService) Send(ctx context.Context, sender *domain.Agent, in SendInput) (*SendOutput, error) {
	return s.send(ctx, sender, in, false)
}

// send stores a message; asAdmin skips the recipient's allow_from (used only
// for MachineService.Spawn, sent as AdminSender, and explicitly authorized
// self-wake delivery, which keeps the actual agent sender).
func (s *MessageService) send(ctx context.Context, sender *domain.Agent, in SendInput, asAdmin bool) (*SendOutput, error) {
	to, err := domain.ParseAgentName(in.To)
	if err != nil {
		return nil, err
	}
	typ, err := domain.ParseSendableType(in.Type)
	if err != nil {
		return nil, err
	}
	if in.IdempotencyKey != "" {
		prev, err := s.messages.FindByIdempotencyKey(ctx, sender.Name, in.IdempotencyKey)
		if err == nil {
			return &SendOutput{Message: prev, Duplicate: true}, nil
		}
		if !domain.IsCode(err, domain.CodeNotFound) {
			return nil, err
		}
	}
	recipient, via, err := aliasResolver{agents: s.agents, aliases: s.aliases}.resolve(ctx, to)
	if err != nil {
		if domain.IsCode(err, domain.CodeNotFound) && !strings.Contains(err.Error(), "alias") {
			return nil, domain.Errf(domain.CodeNotFound, "agent %s not found", to).
				WithSuggestion("list agents with: myco agent list (aliases: myco agent alias list)")
		}
		return nil, err
	}
	to = recipient.Name // messages always store the real name
	var afterOpen bool
	if in.After != "" {
		parent, err := s.messages.Get(ctx, in.After)
		if err != nil {
			if !domain.IsCode(err, domain.CodeNotFound) {
				return nil, err
			}
			return nil, domain.Errf(domain.CodeInvalidArgument, "after must name a task sent by %s to %s", sender.Name, to)
		}
		if parent.Type != domain.TypeTask || parent.From != sender.Name || parent.To != to {
			return nil, domain.Errf(domain.CodeInvalidArgument, "after must name a task sent by %s to %s", sender.Name, to)
		}
		afterOpen = !parent.Status.Terminal()
	}
	if !domain.MaySendTo(sender, recipient) {
		return nil, domain.Errf(domain.CodePermissionDenied, "%s is private to its owner", to).
			WithSuggestion("only its owner and the owner's own agents can give it tasks; ask them to make it visible to the team")
	}
	project := ""
	if in.ThreadID != "" {
		msgs, err := s.threadOf(ctx, sender.Name, in.ThreadID)
		if err != nil {
			return nil, err
		}
		project = msgs[0].Project
	} else if in.Project != "" {
		if project, err = s.checkProject(ctx, sender, in.Project); err != nil {
			return nil, err
		}
	}
	grant := ""
	// A same-project spawn grant admits a machine that is not a project
	// member, even when the coordinator is already on its allow list.
	if !asAdmin && (!recipient.Accepts(sender.Name) || project != "" && typ == domain.TypeTask && recipient.Kind() == domain.KindMachine) {
		grant = s.projectSpawnGrant(ctx, sender, recipient, typ, in.Body, project)
	}
	if typ == domain.TypeTask && grant != "project:"+project {
		if err := s.checkProjectRecipient(ctx, project, to); err != nil {
			return nil, err
		}
	}
	if !asAdmin && !recipient.Accepts(sender.Name) && grant == "" {
		e := domain.Errf(domain.CodePermissionDenied, "agent %s does not accept messages from %s", to, sender.Name).
			WithSuggestion("ask the hub admin to add %s to %s's allow-from list", sender.Name, to)
		if recipient.Kind() == domain.KindMachine {
			e = e.WithSuggestion("as a project's coordinator, see which computers it may start agents on with: myco project machines --name <project>; ask for another with: myco project machine request --project <project> --machine <machine> --reason \"...\"")
		}
		return nil, e
	}
	if err := checkSpawnModel(recipient, typ, in.Body); err != nil {
		return nil, err
	}
	m, err := domain.NewMessage(s.ids.New("msg"), sender.Name, to, typ, in.Body, in.ThreadID, "", in.IdempotencyKey, s.clock.Now())
	if err != nil {
		return nil, err
	}
	m.Project = project
	if typ == domain.TypeTask && in.ParentID != "" {
		if m.ParentID, err = s.parentForSend(ctx, sender, in.ParentID); err != nil {
			return nil, err
		}
	}
	m.GrantedBy = grant
	m.Automation = in.Automation
	m.Workflow = in.Workflow
	m.After = in.After
	m.FromOwner = s.ownerName(ctx, sender)
	if m.Attachments, err = resolveAttachments(ctx, s.files, s.clock, sender.Name, in.Attachments); err != nil {
		return nil, err
	}
	if in.DryRun {
		return &SendOutput{Message: m, ViaAlias: via}, nil
	}
	if s.files != nil {
		if err := grantAttachments(ctx, s.files, m.Attachments, to); err != nil {
			return nil, err
		}
	}
	if err := s.messages.Create(ctx, m); err != nil {
		if domain.IsCode(err, domain.CodeConflict) && in.IdempotencyKey != "" {
			prev, ferr := s.messages.FindByIdempotencyKey(ctx, sender.Name, in.IdempotencyKey)
			if ferr == nil {
				return &SendOutput{Message: prev, Duplicate: true}, nil
			}
		}
		return nil, err
	}
	enqueuedAt := s.clock.Now()
	if afterOpen {
		// A close racing with Create may have happened before the close's
		// wake-up query. Recheck after storing so neither side misses it.
		if parent, err := s.messages.Get(ctx, in.After); err == nil && parent.Status.Terminal() {
			s.queued(to)
		}
	} else {
		s.queued(to)
	}
	return &SendOutput{Message: m, ViaAlias: via, EnqueuedAt: enqueuedAt}, nil
}

// wakeAfter releases the notification for messages gated on a closed task.
// Their eligibility is checked in the repository; a failed wake-up query is
// recovered by the dispatcher's periodic scan.
func (s *MessageService) wakeAfter(ctx context.Context, id string) {
	recipients, err := s.messages.AfterRecipients(ctx, id)
	if err != nil {
		return
	}
	for _, to := range recipients {
		s.queued(to)
	}
}

func (s *MessageService) requireThreadParticipant(ctx context.Context, agent domain.AgentName, threadID string) error {
	_, err := s.threadOf(ctx, agent, threadID)
	return err
}

// threadOf returns a thread's messages (oldest first) when agent takes part in it.
func (s *MessageService) threadOf(ctx context.Context, agent domain.AgentName, threadID string) ([]*domain.Message, error) {
	msgs, err := s.messages.ListThread(ctx, threadID)
	if err != nil {
		return nil, err
	}
	for _, m := range msgs {
		if m.Involves(agent) {
			return msgs, nil
		}
	}
	return nil, domain.Errf(domain.CodeNotFound, "thread %s not found", threadID).
		WithSuggestion("omit --thread to start a new thread")
}

// checkProject resolves the project a new thread is put in: it must exist
// and be active, and an agent must be one of its members. (Who may see a
// project from the app is checked by the caller.)
func (s *MessageService) checkProject(ctx context.Context, sender *domain.Agent, name string) (string, error) {
	if s.projects == nil {
		return "", domain.Errf(domain.CodeInvalidArgument, "this hub has no projects")
	}
	p, err := s.projects.Get(ctx, name)
	if err != nil {
		if domain.IsCode(err, domain.CodeNotFound) {
			return "", domain.Errf(domain.CodeNotFound, "project %s not found", name).
				WithSuggestion("list your projects with: myco project list")
		}
		return "", err
	}
	if p.Archived {
		return "", domain.Errf(domain.CodeInvalidState, "project %s is archived", p.Name).
			WithSuggestion("send without --project, or ask its owner to unarchive it")
	}
	if !IsConsoleSender(sender.Name) {
		members, err := s.projects.Members(ctx, p.ID)
		if err != nil {
			return "", err
		}
		if !slices.ContainsFunc(members, func(m *domain.ProjectMember) bool { return m.Agent == sender.Name }) {
			return "", domain.Errf(domain.CodePermissionDenied, "%s is not a member of project %s", sender.Name, p.Name).
				WithSuggestion("send without --project, or ask the project's owner to add you")
		}
	}
	return p.Name, nil
}

// checkProjectRecipient admits new project tasks, not replies or other
// continuations of existing work. Human console addresses have no agent
// membership. Callers resolve aliases before applying this boundary.
func (s *MessageService) checkProjectRecipient(ctx context.Context, project string, to domain.AgentName) error {
	if project == "" || IsConsoleSender(to) {
		return nil
	}
	if s.projects == nil {
		return domain.Errf(domain.CodeInvalidArgument, "this hub has no projects")
	}
	p, err := s.projects.Get(ctx, project)
	if err != nil {
		return err
	}
	members, err := s.projects.Members(ctx, p.ID)
	if err != nil {
		return err
	}
	if !slices.ContainsFunc(members, func(m *domain.ProjectMember) bool { return m.Agent == to }) {
		return domain.Errf(domain.CodePermissionDenied, "%s is not a member of project %s", to, p.Name).
			WithSuggestion("add it first: myco project add --name %s --agent %s; or send outside the project with --thread '' --project ''", p.Name, to)
	}
	return nil
}

// Pull claims up to limit due messages for a session, long-polling up to wait.
// Informational messages are consumed; tasks and steers keep their leases.
func (s *MessageService) Pull(ctx context.Context, agent *domain.Agent, limit int, waitFor time.Duration, types ...domain.MessageType) ([]*domain.Message, error) {
	return s.pull(ctx, agent, limit, waitFor, nil, false, true, types)
}

// PullForRunner is Pull for an agent's runner: while a session of the agent
// is live (keeps `inbox wait` running), the runner gets nothing, so it does
// not wake a session that is already receiving by itself. It still waits out
// waitFor so the runner's loop stays a slow long-poll.
func (s *MessageService) PullForRunner(ctx context.Context, agent *domain.Agent, limit int, waitFor time.Duration, types ...domain.MessageType) ([]*domain.Message, error) {
	return s.pullRunner(ctx, agent, limit, waitFor, false, types)
}

func (s *MessageService) PullWakingHeld(ctx context.Context, agent *domain.Agent, limit int, waitFor time.Duration, types ...domain.MessageType) ([]*domain.Message, error) {
	wake := agent.Binding.Harness != domain.HarnessExec && agent.Binding.Harness != domain.HarnessMachine
	return s.pullRunner(ctx, agent, limit, waitFor, wake, types)
}

func (s *MessageService) pullRunner(ctx context.Context, agent *domain.Agent, limit int, waitFor time.Duration, wakeHeld bool, types []domain.MessageType) ([]*domain.Message, error) {
	var yield func() bool
	if s.presence != nil {
		s.presence.RunnerPulled(agent.Name)
		yield = func() bool { return s.presence.Live(agent.Name) }
	}
	return s.pull(ctx, agent, limit, waitFor, yield, wakeHeld, false, types)
}

// pull leases due messages; when yield reports true it claims nothing and
// sleeps until the deadline instead.
func (s *MessageService) pull(ctx context.Context, agent *domain.Agent, limit int, waitFor time.Duration, yield func() bool, wakeHeld, consumeNotices bool, types []domain.MessageType) ([]*domain.Message, error) {
	if limit <= 0 || limit > 100 {
		limit = 10
	}
	s.observer.Pulled(agent.Name)
	waitFor = min(max(waitFor, 0), s.policy.MaxWait)
	deadline := s.clock.Now().Add(waitFor)
	for {
		// Subscribe before querying so a concurrent Send cannot be missed.
		if yield != nil && yield() {
			return nil, sleepUntil(ctx, deadline.Sub(s.clock.Now()))
		}
		ch, cancel := s.notifier.Subscribe(inboxTopic(string(agent.Name)))
		now := s.clock.Now()
		msgs, err := s.claimDue(ctx, agent.Name, now, limit, types, wakeHeld, consumeNotices)
		if err != nil || len(msgs) > 0 {
			cancel()
			return msgs, err
		}
		remaining := deadline.Sub(s.clock.Now())
		if remaining <= 0 {
			cancel()
			return nil, nil
		}
		fired := wait(ctx, ch, remaining)
		cancel()
		if s.credential != nil {
			// The credential may have been replaced while this pull waited
			// (a handover): the old session must not claim the new one's mail.
			if err := s.credential(ctx, agent); err != nil {
				return nil, err
			}
		}
		if !fired {
			if ctx.Err() != nil {
				return nil, ctx.Err()
			}
			// Timer elapsed: one final pass catches expired leases.
			if yield != nil && yield() {
				return nil, nil
			}
			now := s.clock.Now()
			return s.claimDue(ctx, agent.Name, now, limit, types, wakeHeld, consumeNotices)
		}
	}
}

func (s *MessageService) claimDue(ctx context.Context, recipient domain.AgentName, now time.Time, limit int, types []domain.MessageType, wakeHeld, consumeNotices bool) ([]*domain.Message, error) {
	if wakeHeld {
		changed, created, err := s.messages.WakeHeld(ctx, recipient, now, now.Add(-30*time.Minute), limit, func(m *domain.Message) *domain.Message {
			p, _ := m.Progress(recipient, s.ids.New("msg"), "自动唤醒：暂挂后没有能叫醒你的回复或回答。\nAutomatically resumed: this task was held without a reply or answer that could wake it.", now)
			return p
		})
		if err != nil {
			return nil, err
		}
		if len(changed) > 0 {
			s.notifier.Publish(inboxTopic(string(recipient)))
		}
		for _, p := range created {
			s.notifier.Publish(replyTopic(p.ReplyTo))
		}
	}
	var expired []string
	msgs, err := s.messages.ClaimDue(ctx, recipient, now, limit, types, func(m *domain.Message) bool {
		// A session pull is the delivery of an informational message. There is
		// no outstanding task to acknowledge. Keep runner claims leased until
		// its durable handoff, and keep steers leased until applied to the task.
		if consumeNotices && m.Type != domain.TypeTask && m.Type != domain.TypeSteer {
			m.Status, m.LeaseUntil = domain.StatusDone, time.Time{}
			m.EverDelivered = true
			m.Attempts++
			m.UpdatedAt = now
			return true
		}
		if m.Claim(now, s.policy.Lease, s.policy.MaxAttempts) {
			return true
		}
		expired = append(expired, m.ID)
		return false
	})
	if err == nil {
		for _, id := range expired {
			s.wakeAfter(ctx, id)
		}
	}
	return msgs, err
}

// Transition names a recipient-side state change.
type Transition string

const (
	TransitionAck      Transition = "ack"
	TransitionHold     Transition = "hold"
	TransitionComplete Transition = "done"
)

// Transition applies ack/hold/done to a message addressed to agent.
func (s *MessageService) Transition(ctx context.Context, agent *domain.Agent, id string, t Transition, dryRun bool) (*domain.Message, error) {
	apply := func(m *domain.Message) error {
		now := s.clock.Now()
		switch t {
		case TransitionAck:
			return m.Ack(agent.Name, now)
		case TransitionHold:
			return m.Hold(agent.Name, now)
		case TransitionComplete:
			return m.Complete(agent.Name, now)
		}
		return domain.Errf(domain.CodeInvalidArgument, "unknown transition %q", t)
	}
	if dryRun {
		m, err := s.messages.Get(ctx, id)
		if err != nil {
			return nil, err
		}
		return m, apply(m)
	}
	m, err := s.messages.Mutate(ctx, id, func(m *domain.Message) ([]*domain.Message, error) {
		return nil, apply(m)
	})
	if err == nil && t == TransitionComplete {
		s.wakeAfter(ctx, id)
		s.workflowEnded(m.Workflow)
	}
	return m, err
}

func (s *MessageService) SetWatches(w *WatchService) { s.watches = w }

// HoldUntil records an explicit dependency for a runner, or an intentional
// manual hold outside one. Legacy clients can still use TransitionHold.
func (s *MessageService) HoldUntil(ctx context.Context, agent *domain.Agent, id, until string, dry bool) (*domain.Message, error) {
	var child *domain.Message
	if until != "" {
		var err error
		child, err = s.messages.Get(ctx, until)
		if err != nil && !domain.IsCode(err, domain.CodeNotFound) {
			return nil, err
		}
		if child == nil || child.From != agent.Name || child.Type != domain.TypeTask || child.ID == id || child.To == agent.Name || child.After == id {
			return nil, domain.Errf(domain.CodeInvalidArgument, "hold must wait for a task you sent to another agent that can finish independently").
				WithSuggestion("send a task to another agent and pass its ID to --until")
		}
	} else {
		until = domain.ManualHold
	}
	var task *domain.Message
	apply := func(m *domain.Message) ([]*domain.Message, error) {
		if m.To != agent.Name {
			return nil, domain.Errf(domain.CodePermissionDenied, "only the recipient may hold this task")
		}
		if m.Type != domain.TypeTask {
			return nil, domain.Errf(domain.CodeInvalidArgument, "only tasks can be held")
		}
		if m.Status == domain.StatusHeld && (m.Asking != "" || m.HoldUntil != until) {
			return nil, domain.Errf(domain.CodeInvalidState, "this task is already held for another reason")
		}
		if err := m.Hold(agent.Name, s.clock.Now()); err != nil {
			return nil, err
		}
		m.HoldUntil = until
		task = m
		return nil, nil
	}
	if !dry && child != nil && s.watches != nil {
		return s.watches.Hold(ctx, agent, id, child, func(m *domain.Message) error { _, err := apply(m); return err })
	}
	err := s.mutateOrPreview(ctx, id, dry, apply)
	return task, err
}

// Release defers message id (addressed to agent) for redelivery after delay
// without counting a failed attempt.
func (s *MessageService) Release(ctx context.Context, agent *domain.Agent, id string, delay time.Duration, dryRun bool) (*domain.Message, error) {
	apply := func(m *domain.Message) error { return m.Release(agent.Name, delay, s.clock.Now()) }
	if dryRun {
		m, err := s.messages.Get(ctx, id)
		if err != nil {
			return nil, err
		}
		return m, apply(m)
	}
	return s.messages.Mutate(ctx, id, func(m *domain.Message) ([]*domain.Message, error) { return nil, apply(m) })
}

// Reply answers message id on behalf of agent and returns the reply.
func (s *MessageService) Reply(ctx context.Context, agent *domain.Agent, id, body string, dryRun bool) (*domain.Message, error) {
	return s.ReplyWith(ctx, agent, id, body, nil, dryRun)
}

// ReplyWith answers message id with optional attachments (file ids).
func (s *MessageService) ReplyWith(ctx context.Context, agent *domain.Agent, id, body string, attachIDs []string, dryRun bool) (*domain.Message, error) {
	return s.ReplyResult(ctx, agent, id, body, "", attachIDs, dryRun)
}

// MaxResultBytes bounds a reply's structured result.
const MaxResultBytes = 64 << 10

// ReplyResult answers message id with a structured result too (a JSON
// object, "" for none): what a workflow step hands back.
func (s *MessageService) ReplyResult(ctx context.Context, agent *domain.Agent, id, body, result string, attachIDs []string, dryRun bool) (*domain.Message, error) {
	if result = strings.TrimSpace(result); result != "" {
		if len(result) > MaxResultBytes {
			return nil, domain.Errf(domain.CodeInvalidArgument, "the result is %d bytes, more than %d", len(result), MaxResultBytes)
		}
		var obj map[string]any
		if err := json.Unmarshal([]byte(result), &obj); err != nil {
			return nil, domain.Errf(domain.CodeInvalidArgument, "the result must be a JSON object: %v", err).
				WithSuggestion(`write it like {"approved": true, "summary": "...", "reason": "..."}`)
		}
	}
	atts, err := resolveAttachments(ctx, s.files, s.clock, agent.Name, attachIDs)
	if err != nil {
		return nil, err
	}
	var reply *domain.Message
	var workflow string
	owner := s.ownerName(ctx, agent)
	fn := func(m *domain.Message) ([]*domain.Message, error) {
		workflow = m.Workflow
		r, err := m.Reply(agent.Name, s.ids.New("msg"), body, s.clock.Now())
		if err != nil {
			return nil, err
		}
		r.Attachments, r.FromOwner, r.Result = atts, owner, result
		closeIfResult(agent, r)
		reply = r
		return []*domain.Message{r}, nil
	}
	if err := s.mutateOrPreview(ctx, id, dryRun, fn); err != nil {
		return nil, err
	}
	// Grant outside the mutation's transaction (the store may serialize
	// connections). The reply is already stored, so a failure here only
	// delays the recipient's access; report it.
	if !dryRun && s.files != nil {
		if err := grantAttachments(ctx, s.files, atts, reply.To); err != nil {
			return nil, err
		}
	}
	if !dryRun {
		if !reply.Status.Terminal() {
			s.queued(reply.To)
		}
		s.notifier.Publish(replyTopic(id))
		s.wakeAfter(ctx, id)
		s.workflowEnded(workflow)
	}
	return reply, nil
}

// Progress records an interim update on task id from its recipient and
// wakes anyone waiting for the task's reply.
func (s *MessageService) Progress(ctx context.Context, agent *domain.Agent, id, body string, dryRun bool) (*domain.Message, error) {
	return s.ProgressWith(ctx, agent, id, body, nil, dryRun)
}

// ProgressWith is a progress update that shows files too (a screenshot of
// the page so far, a draft): the task's sender may read them.
func (s *MessageService) ProgressWith(ctx context.Context, agent *domain.Agent, id, body string, attachIDs []string, dryRun bool) (*domain.Message, error) {
	return s.update(ctx, agent, id, body, attachIDs, false, dryRun)
}

// Ask is a progress update that asks the task's sender to decide; the task
// waits (held) until they answer, and their answer resumes it.
func (s *MessageService) Ask(ctx context.Context, agent *domain.Agent, id, body string, attachIDs []string, dryRun bool) (*domain.Message, error) {
	return s.update(ctx, agent, id, body, attachIDs, true, dryRun)
}

func (s *MessageService) AskRunning(ctx context.Context, agent *domain.Agent, id, body string, attachIDs []string, dryRun bool) (*domain.Message, error) {
	return s.updateQuestion(ctx, agent, id, body, attachIDs, true, true, "", dryRun)
}
func (s *MessageService) CancelAsk(ctx context.Context, agent *domain.Agent, id, body, question string, dryRun bool) (*domain.Message, error) {
	return s.updateQuestion(ctx, agent, id, body, nil, false, false, question, dryRun)
}

func (s *MessageService) update(ctx context.Context, agent *domain.Agent, id, body string, attachIDs []string, ask, dryRun bool) (*domain.Message, error) {
	return s.updateQuestion(ctx, agent, id, body, attachIDs, ask, false, "", dryRun)
}
func (s *MessageService) updateQuestion(ctx context.Context, agent *domain.Agent, id, body string, attachIDs []string, ask, running bool, cancelAsk string, dryRun bool) (*domain.Message, error) {
	atts, err := resolveAttachments(ctx, s.files, s.clock, agent.Name, attachIDs)
	if err != nil {
		return nil, err
	}
	var out *domain.Message
	err = s.mutateOrPreview(ctx, id, dryRun, func(m *domain.Message) ([]*domain.Message, error) {
		if cancelAsk != "" {
			if err := m.CancelRunningQuestion(agent.Name, cancelAsk, s.clock.Now()); err != nil {
				return nil, err
			}
		}
		progress := m.Progress
		if ask {
			progress = m.AskSender
		}
		if running {
			progress = m.AskSenderRunning
		}
		p, err := progress(agent.Name, s.ids.New("msg"), body, s.clock.Now())
		if err != nil {
			return nil, err
		}
		p.Attachments = atts
		out = p
		return []*domain.Message{p}, nil
	})
	if err != nil {
		return nil, err
	}
	if !dryRun {
		if s.files != nil {
			if err := grantAttachments(ctx, s.files, atts, out.To); err != nil {
				return nil, err
			}
		}
		s.notifier.Publish(replyTopic(id))
	}
	return out, nil
}

// Suggest sets what task id's recipient thinks its sender may want to say
// next (the app offers it in the input; "" clears it).
func (s *MessageService) Suggest(ctx context.Context, agent *domain.Agent, id, text string, dryRun bool) (*domain.Message, error) {
	var out *domain.Message
	err := s.mutateOrPreview(ctx, id, dryRun, func(m *domain.Message) ([]*domain.Message, error) {
		if err := m.SuggestNext(agent.Name, text, s.clock.Now()); err != nil {
			return nil, err
		}
		out = m
		return nil, nil
	})
	if err != nil {
		return nil, err
	}
	return out, nil
}

// Steer sends a correction for open task id from its sender to the task's
// recipient.
func (s *MessageService) Steer(ctx context.Context, agent *domain.Agent, id, body string, dryRun bool) (*domain.Message, error) {
	return s.SteerWith(ctx, agent, id, body, nil, dryRun)
}

// SteerWith corrects a task and shares optional uploaded files with its recipient.
func (s *MessageService) SteerWith(ctx context.Context, agent *domain.Agent, id, body string, attachIDs []string, dryRun bool) (*domain.Message, error) {
	atts, err := resolveAttachments(ctx, s.files, s.clock, agent.Name, attachIDs)
	if err != nil {
		return nil, err
	}
	var out *domain.Message
	err = s.mutateOrPreview(ctx, id, dryRun, func(m *domain.Message) ([]*domain.Message, error) {
		st, err := m.Steer(agent.Name, s.ids.New("msg"), body, s.clock.Now())
		if err != nil {
			return nil, err
		}
		st.Attachments = atts
		out = st
		return []*domain.Message{st}, nil
	})
	if err != nil {
		return nil, err
	}
	if !dryRun {
		if s.files != nil {
			if err := grantAttachments(ctx, s.files, atts, out.To); err != nil {
				return nil, err
			}
		}
		s.queued(out.To)
	}
	return out, nil
}

// selfSteer delivers a wake of agent's into open task id it is working on,
// as a steer from itself (automation: the wake).
func (s *MessageService) selfSteer(ctx context.Context, agent domain.AgentName, id, body, automation string) (*domain.Message, error) {
	var out *domain.Message
	_, err := s.messages.Mutate(ctx, id, func(m *domain.Message) ([]*domain.Message, error) {
		st, err := m.SelfSteer(agent, s.ids.New("msg"), body, s.clock.Now())
		if err != nil {
			return nil, err
		}
		st.Automation = automation
		out = st
		return []*domain.Message{st}, nil
	})
	if err != nil {
		return nil, err
	}
	s.queued(out.To)
	return out, nil
}

// Steers lists a task's unhandled corrections for its recipient. Consuming
// marks the returned corrections done so an inbox agent need not pull them.
func (s *MessageService) Steers(ctx context.Context, recipient *domain.Agent, id string, consume bool) ([]*domain.Message, error) {
	task, err := s.messages.Get(ctx, id)
	if err != nil {
		return nil, err
	}
	if task.To != recipient.Name {
		return nil, domain.Errf(domain.CodePermissionDenied, "only the recipient of %s may read its steers", id)
	}
	if task.Type != domain.TypeTask {
		// Older CLIs query steers after every ack, including informational mail.
		return []*domain.Message{}, nil
	}
	return s.messages.ListOpenSteers(ctx, id, consume, s.clock.Now())
}

// WaitUpdate is WaitReply that also returns early with the task's progress
// updates created after since.
func (s *MessageService) WaitUpdate(ctx context.Context, agent *domain.Agent, id string, waitFor time.Duration, since time.Time) (*domain.Message, []*domain.Message, error) {
	orig, err := s.messages.Get(ctx, id)
	if err != nil {
		return nil, nil, err
	}
	if orig.From != agent.Name {
		return nil, nil, domain.Errf(domain.CodePermissionDenied, "only the sender of %s can wait for its reply", id)
	}
	waitFor = min(max(waitFor, 0), s.policy.MaxWait)
	deadline := s.clock.Now().Add(waitFor)
	for {
		ch, cancel := s.notifier.Subscribe(replyTopic(id))
		progress, err := s.progressSince(ctx, orig, since)
		if err != nil {
			cancel()
			return nil, nil, err
		}
		r, err := s.messages.FindReply(ctx, id)
		switch {
		case err == nil:
			cancel()
			r, err = s.consume(ctx, agent, r)
			return r, progress, err
		case !domain.IsCode(err, domain.CodeNotFound):
			cancel()
			return nil, nil, err
		case len(progress) > 0:
			cancel()
			return nil, progress, nil
		}
		remaining := deadline.Sub(s.clock.Now())
		if remaining <= 0 {
			cancel()
			return nil, nil, nil
		}
		fired := wait(ctx, ch, remaining)
		cancel()
		if !fired && ctx.Err() != nil {
			return nil, nil, ctx.Err()
		}
		if !fired {
			deadline = s.clock.Now()
		}
	}
}

func (s *MessageService) progressSince(ctx context.Context, task *domain.Message, since time.Time) ([]*domain.Message, error) {
	all, err := s.messages.ListThread(ctx, task.ThreadID)
	if err != nil {
		return nil, err
	}
	var out []*domain.Message
	for _, m := range all {
		if m.Type == domain.TypeProgress && m.ReplyTo == task.ID && m.CreatedAt.After(since) {
			out = append(out, m)
		}
	}
	return out, nil
}

// ReplyOnBehalf answers message id as its recipient. It is used by ingress
// adapters (e.g. a GitHub comment written by Codex cloud) that the hub has
// already authenticated; source is recorded in the reply body header.
func (s *MessageService) ReplyOnBehalf(ctx context.Context, id, body, source string) (*domain.Message, error) {
	m, err := s.messages.Get(ctx, id)
	if err != nil {
		return nil, err
	}
	recipient, err := s.agents.Get(ctx, m.To)
	if err != nil {
		return nil, err
	}
	if source != "" {
		body = "[via " + source + "]\n" + body
	}
	return s.Reply(ctx, recipient, id, body, false)
}

// Fail closes message id as failed; the sender is notified for tasks.
func (s *MessageService) Fail(ctx context.Context, agent *domain.Agent, id, reason string, dryRun bool) (*domain.Message, error) {
	var event *domain.Message
	fn := func(m *domain.Message) ([]*domain.Message, error) {
		ev, err := m.Fail(agent.Name, s.ids.New("msg"), reason, s.clock.Now())
		if err != nil || ev == nil {
			return nil, err
		}
		closeIfResult(agent, ev)
		event = ev
		return []*domain.Message{ev}, nil
	}
	if dryRun {
		m, err := s.messages.Get(ctx, id)
		if err != nil {
			return nil, err
		}
		_, err = fn(m)
		return m, err
	}
	m, err := s.messages.Mutate(ctx, id, fn)
	if err != nil {
		return nil, err
	}
	if event != nil {
		if !event.Status.Terminal() {
			s.queued(event.To)
		}
		s.notifier.Publish(replyTopic(id))
	}
	s.wakeAfter(ctx, id)
	s.workflowEnded(m.Workflow)
	return m, nil
}

// closeIfResult stores an exec node's answer (a command result, or the event
// for a failed command) already done. It only matters to whoever waits for it
// (myco exec, myco message wait finds it either way); a caller that gave up
// would otherwise find a stale result sitting in its inbox, waking its runner
// for nothing.
func closeIfResult(from *domain.Agent, m *domain.Message) {
	if from.Binding.Harness == domain.HarnessExec {
		m.Status = domain.StatusDone
	}
}

func (s *MessageService) mutateOrPreview(ctx context.Context, id string, dryRun bool, fn domain.MutateFunc) error {
	if dryRun {
		m, err := s.messages.Get(ctx, id)
		if err != nil {
			return err
		}
		_, err = fn(m)
		return err
	}
	_, err := s.messages.Mutate(ctx, id, fn)
	return err
}

// Get returns a message visible to agent.
func (s *MessageService) Get(ctx context.Context, agent *domain.Agent, id string) (*domain.Message, error) {
	m, err := s.messages.Get(ctx, id)
	if err != nil {
		return nil, err
	}
	if !m.Involves(agent.Name) {
		return nil, domain.Errf(domain.CodeNotFound, "message %s not found", id)
	}
	return m, nil
}

// Thread returns all messages of a thread agent participates in.
func (s *MessageService) Thread(ctx context.Context, agent *domain.Agent, threadID string) ([]*domain.Message, error) {
	if err := s.requireThreadParticipant(ctx, agent.Name, threadID); err != nil {
		return nil, err
	}
	return s.messages.ListThread(ctx, threadID)
}

// ThreadAll returns a thread without participant checks (admin views).
func (s *MessageService) ThreadAll(ctx context.Context, threadID string) ([]*domain.Message, error) {
	msgs, err := s.messages.ListThread(ctx, threadID)
	if err == nil && len(msgs) == 0 {
		err = domain.Errf(domain.CodeNotFound, "thread %s not found", threadID)
	}
	return msgs, err
}

// WaitReply blocks up to waitFor for the answer to a message agent sent.
// A returned reply is marked done so it is not delivered again via pull.
// It returns (nil, nil) on timeout.
func (s *MessageService) WaitReply(ctx context.Context, agent *domain.Agent, id string, waitFor time.Duration) (*domain.Message, error) {
	orig, err := s.messages.Get(ctx, id)
	if err != nil {
		return nil, err
	}
	if orig.From != agent.Name {
		return nil, domain.Errf(domain.CodePermissionDenied, "only the sender of %s can wait for its reply", id)
	}
	waitFor = min(max(waitFor, 0), s.policy.MaxWait)
	deadline := s.clock.Now().Add(waitFor)
	for {
		ch, cancel := s.notifier.Subscribe(replyTopic(id))
		r, err := s.messages.FindReply(ctx, id)
		if err == nil {
			cancel()
			return s.consume(ctx, agent, r)
		}
		if !domain.IsCode(err, domain.CodeNotFound) {
			cancel()
			return nil, err
		}
		remaining := deadline.Sub(s.clock.Now())
		if remaining <= 0 {
			cancel()
			return nil, nil
		}
		fired := wait(ctx, ch, remaining)
		cancel()
		if !fired && ctx.Err() != nil {
			return nil, ctx.Err()
		}
		if !fired {
			deadline = s.clock.Now() // one last lookup, then give up
		}
	}
}

// consume marks a reply as done so pull will not redeliver it.
func (s *MessageService) consume(ctx context.Context, agent *domain.Agent, r *domain.Message) (*domain.Message, error) {
	if r.Status.Terminal() {
		return r, nil
	}
	return s.messages.Mutate(ctx, r.ID, func(m *domain.Message) ([]*domain.Message, error) {
		if m.Status.Terminal() {
			return nil, nil
		}
		if m.Status == domain.StatusQueued {
			m.Claim(s.clock.Now(), 0, 0)
		}
		return nil, m.Complete(agent.Name, s.clock.Now())
	})
}

// WaitPending blocks up to waitFor until agent has deliverable messages and
// returns them without claiming (for "sleep until there is mail" loops).
func (s *MessageService) WaitPending(ctx context.Context, agent *domain.Agent, waitFor time.Duration) ([]*domain.Message, error) {
	waitFor = min(max(waitFor, 0), s.policy.MaxWait)
	if s.presence != nil {
		defer s.presence.Listen(agent.Name)()
	}
	deadline := s.clock.Now().Add(waitFor)
	for {
		ch, cancel := s.notifier.Subscribe(inboxTopic(string(agent.Name)))
		msgs, err := s.pendingDisclosure(ctx, agent.Name)
		if err != nil || len(msgs) > 0 {
			cancel()
			return msgs, err
		}
		remaining := deadline.Sub(s.clock.Now())
		if remaining <= 0 {
			cancel()
			return nil, nil
		}
		fired := wait(ctx, ch, remaining)
		cancel()
		if !fired {
			if ctx.Err() != nil {
				return nil, ctx.Err()
			}
			return s.pendingDisclosure(ctx, agent.Name)
		}
	}
}
