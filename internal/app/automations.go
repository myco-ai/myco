package app

import (
	"context"
	"encoding/json"
	"log/slog"
	"slices"
	"strings"
	"sync"
	"time"

	"github.com/myco-ai/myco/internal/domain"
)

// AutomationService keeps automations and runs them: on their schedule
// (RunDue, from the hub's loop), when their webhook is called, or by hand.
// A run sends the automation's message as an ordinary task from its owner.
type AutomationService struct {
	repo     domain.AutomationRepository
	messages *MessageService
	msgRepo  domain.MessageRepository
	tokens   TokenIssuer
	ids      IDGenerator
	clock    Clock
	log      *slog.Logger
	// One run at a time per automation (a webhook racing the schedule).
	mu sync.Mutex
	// workflows starts the workflows automations run (nil: none).
	workflows    *WorkflowService
	projectGuard func(context.Context, *domain.Automation) error
	wakes        *WakeService
	// events hears of runs that could not start (nil: nobody).
	events *EventBus
}

// SetEvents lets runs that could not start be told to their owner.
func (s *AutomationService) SetEvents(bus *EventBus) { s.events = bus }

// failed tells the owner a run on its own (a schedule, a webhook) could not
// start: a run started by hand shows its outcome where it was started.
func (s *AutomationService) failed(ctx context.Context, a *domain.Automation, r *domain.AutomationRun) {
	if s.events == nil || r.Outcome != domain.RunFailed || r.Trigger == domain.TriggerManual || a.OwnerID == "" {
		return
	}
	s.events.Publish(ctx, domain.AutomationFailed{Owner: a.OwnerID, Automation: a.ID, Run: r.ID, Name: a.Name,
		Agent: string(a.To), Workflow: a.Workflow, Project: a.Project, Error: r.Error})
}

// SetWorkflows lets automations start workflows.
func (s *AutomationService) SetWorkflows(w *WorkflowService) { s.workflows = w }

// WebhookRate is how many webhook calls an automation takes per hour.
const WebhookRate = 30

func NewAutomationService(repo domain.AutomationRepository, messages *MessageService, msgRepo domain.MessageRepository,
	tokens TokenIssuer, ids IDGenerator, clock Clock, log *slog.Logger) *AutomationService {
	if log == nil {
		log = slog.Default()
	}
	return &AutomationService{repo: repo, messages: messages, msgRepo: msgRepo, tokens: tokens, ids: ids, clock: clock, log: log}
}

// Caller is who asks: the member (or the admin's device) using the app,
// and whether they manage the hub.
type Caller struct {
	Name     string // member name, or the console device's
	MemberID string
	Manages  bool
	// Agent is set when an agent asks (with its own token) on its
	// person's behalf.
	ProjectScope string
	ApprovedBy   string
	Agent        domain.AgentName
}

func (c Caller) owns(a *domain.Automation) bool {
	if c.Manages {
		return true
	}
	if a.OwnerID != "" {
		return a.OwnerID == c.MemberID
	}
	return a.Owner == c.Name
}

// AutomationInput is what people set (nil: unchanged on update).
type AutomationInput struct {
	Name          *string `json:"name,omitempty"`
	To            *string `json:"to,omitempty"`
	Project       *string `json:"project,omitempty"`
	Body          *string `json:"body,omitempty"`
	Cron          *string `json:"cron,omitempty"`
	TZ            *string `json:"tz,omitempty"`
	ClearSchedule bool    `json:"clear_schedule,omitempty"`
	Webhook       *bool   `json:"webhook,omitempty"`
	RotateSecret  bool    `json:"rotate_secret,omitempty"`
	SkipIfBusy    *bool   `json:"skip_if_busy,omitempty"`
	Enabled       *bool   `json:"enabled,omitempty"`
	// Workflow (its id or name; "" = send a task instead) and the run's
	// inputs (templates over {{payload}}).
	Workflow *string           `json:"workflow,omitempty"`
	Inputs   map[string]string `json:"inputs,omitempty"`
	StartsAt *string           `json:"starts_at,omitempty"`
	EndsAt   *string           `json:"ends_at,omitempty"`
	Once     *bool             `json:"once,omitempty"`
}

// AutomationOut is an automation and, when one was just made, its webhook
// secret (shown once).
type AutomationOut struct {
	Automation *domain.Automation
	Secret     string
	LastRun    *domain.AutomationRun
}

func (s *AutomationService) apply(a *domain.Automation, in AutomationInput) (secret string, err error) {
	set := func(dst *string, v *string) {
		if v != nil {
			*dst = *v
		}
	}
	set(&a.Name, in.Name)
	set(&a.Body, in.Body)
	set(&a.Project, in.Project)
	set(&a.Workflow, in.Workflow)
	if in.Inputs != nil {
		a.Inputs = in.Inputs
	}
	if in.To != nil && strings.TrimSpace(*in.To) != "" {
		to, err := domain.ParseAgentName(strings.TrimSpace(*in.To))
		if err != nil {
			return "", err
		}
		a.To = to
	}
	if in.ClearSchedule {
		a.Cron, a.TZ = "", ""
	}
	if in.Cron != nil {
		a.Cron = strings.Join(strings.Fields(*in.Cron), " ")
		a.TZ = ""
		if in.TZ != nil {
			a.TZ = strings.TrimSpace(*in.TZ)
		}
	} else if in.TZ != nil && a.Cron != "" {
		a.TZ = strings.TrimSpace(*in.TZ)
	}
	if in.SkipIfBusy != nil {
		a.SkipIfBusy = *in.SkipIfBusy
	}
	if in.Enabled != nil {
		a.Enabled = *in.Enabled
	}
	for _, v := range []struct {
		in  *string
		out *time.Time
	}{{in.StartsAt, &a.StartsAt}, {in.EndsAt, &a.EndsAt}} {
		if v.in != nil {
			*v.out = time.Time{}
			if *v.in != "" {
				parsed, e := time.Parse(time.RFC3339, *v.in)
				if e != nil {
					return "", domain.Errf(domain.CodeInvalidArgument, "dates must be RFC3339 timestamps (or empty to clear)")
				}
				*v.out = parsed.UTC()
			}
		}
	}
	if in.Once != nil {
		a.Once = *in.Once
	}
	if in.Enabled != nil && *in.Enabled {
		a.DisabledReason = ""
	}
	newSecret := in.RotateSecret && a.WebhookHash != ""
	if in.Webhook != nil {
		switch {
		case *in.Webhook && a.WebhookHash == "":
			newSecret = true
		case !*in.Webhook:
			a.WebhookHash, newSecret = "", false
		}
	}
	if newSecret {
		plain, hash, err := s.tokens.Issue()
		if err != nil {
			return "", err
		}
		a.WebhookHash, secret = hash, "whk_"+plain
	}
	return secret, nil
}

// schedule sets the next run from now (none when disabled or unscheduled).
func (s *AutomationService) schedule(a *domain.Automation, now time.Time) {
	a.NextRunAt = time.Time{}
	if a.Kind == "wake" && a.Once && a.Enabled && a.DisabledReason == "" {
		a.NextRunAt = a.StartsAt
		return
	}
	if a.Enabled && !a.EndsAt.IsZero() && !now.Before(a.EndsAt) {
		a.Enabled = false
		a.DisabledReason = "expired"
	}
	if !a.Enabled || a.Cron == "" {
		return
	}
	if sc, err := domain.ParseSchedule(a.Cron, a.TZ); err == nil {
		after := now
		if a.StartsAt.After(now) {
			after = a.StartsAt.Add(-time.Nanosecond)
		}
		a.NextRunAt = sc.Next(after)
		if !a.EndsAt.IsZero() && !a.NextRunAt.Before(a.EndsAt) {
			a.NextRunAt = time.Time{}
		}
	}
}

// BusySkip is an automation's latest run skipped because the last task it
// sent was not finished, with no run sent since.
type BusySkip struct {
	Automation *domain.Automation
	Run        *domain.AutomationRun
}

// busySkipped reports whether r was skipped because the last task was busy.
func busySkipped(r *domain.AutomationRun) bool {
	return r.Outcome == domain.RunSkipped && (r.Error == "the last task it sent is not finished" || r.Error == "the last task or workflow is not finished")
}

// BusySkips lists, for the chat between from (a person's console) and to,
// the enabled automations sending from from to to with skip-if-busy whose
// latest busy skip is newer than their latest sent run: one each, the
// latest, read from their runs (no message is sent, so nothing wakes the
// busy agent). Once a later run is sent it is gone.
func (s *AutomationService) BusySkips(ctx context.Context, from, to domain.AgentName) []BusySkip {
	if !IsConsoleSender(from) || IsConsoleSender(to) {
		return nil
	}
	all, err := s.repo.SkipIfBusy(ctx, from, to)
	if err != nil || len(all) == 0 {
		return nil
	}
	var ids []string
	for _, a := range all {
		if a.Kind == "wake" || a.StartsWorkflow() || !a.SkipIfBusy || !a.Enabled || a.From != from || a.To != to {
			continue
		}
		ids = append(ids, a.ID)
	}
	if len(ids) == 0 {
		return nil
	}
	// (every candidate's latest runs in one read, not one read each)
	runs, err := s.repo.RunsOf(ctx, ids, 20)
	if err != nil {
		return nil
	}
	var out []BusySkip
	for _, a := range all {
		for _, r := range runs[a.ID] {
			if r.Outcome == domain.RunSent {
				break
			}
			if busySkipped(r) {
				out = append(out, BusySkip{Automation: a, Run: r})
				break
			}
		}
	}
	slices.SortFunc(out, func(x, y BusySkip) int { return x.Run.At.Compare(y.Run.At) })
	return out
}

// Create makes an automation owned by the caller, sending from their
// console address.
func (s *AutomationService) Create(ctx context.Context, c Caller, in AutomationInput) (*AutomationOut, error) {
	s.mu.Lock()
	defer s.mu.Unlock()
	return s.create(ctx, c, in)
}
func (s *AutomationService) create(ctx context.Context, c Caller, in AutomationInput) (*AutomationOut, error) {
	if n, err := s.repo.Count(ctx); err != nil {
		return nil, err
	} else if n >= domain.MaxAutomations {
		return nil, domain.Errf(domain.CodeInvalidArgument, "this workspace has %d automations, the most it can have", domain.MaxAutomations).
			WithSuggestion("remove ones no longer needed: myco automation remove --id <id>")
	}
	now := s.clock.Now()
	a := &domain.Automation{ID: s.ids.New("aut"), Owner: c.Name, OwnerID: c.MemberID, From: ConsoleSender(c.Name),
		Enabled: true, CreatedAt: now, UpdatedAt: now, CreatedBy: string(c.Agent), ApprovedBy: c.ApprovedBy, ProjectScoped: c.ProjectScope != ""}
	secret, err := s.apply(a, in)
	if err != nil {
		return nil, err
	}
	if err := a.Validate(); err != nil {
		return nil, err
	}
	if err := s.checkTarget(ctx, c, a); err != nil {
		return nil, err
	}
	s.schedule(a, now)
	if err := s.repo.Create(ctx, a); err != nil {
		return nil, err
	}
	return &AutomationOut{Automation: a, Secret: secret}, nil
}

// checkTarget: the agent exists (or is an alias of one); or the workflow
// does and the caller may run it (kept by its id).
func (s *AutomationService) checkTarget(ctx context.Context, c Caller, a *domain.Automation) error {
	if a.StartsWorkflow() {
		if s.workflows == nil {
			return domain.Errf(domain.CodeInvalidArgument, "this hub cannot start workflows")
		}
		w, err := s.workflows.find(ctx, c, a.Workflow)
		if err != nil {
			return err
		}
		a.Workflow, a.To, a.Body = w.ID, "", ""
		return nil
	}
	recipient, _, err := (aliasResolver{agents: s.messages.agents, aliases: s.messages.aliases}).resolve(ctx, a.To)
	if err != nil {
		if domain.IsCode(err, domain.CodeNotFound) {
			return domain.Errf(domain.CodeNotFound, "agent %s not found", a.To).WithSuggestion("list agents with: myco agent list")
		}
		return err
	}
	return s.messages.checkProjectRecipient(ctx, a.Project, recipient.Name)
}

// get loads one the caller may see and change (others: not found).
func (s *AutomationService) get(ctx context.Context, c Caller, id string) (*domain.Automation, error) {
	a, err := s.repo.Get(ctx, id)
	if err != nil {
		return nil, err
	}
	if a.Kind == "wake" || !c.owns(a) {
		return nil, domain.Errf(domain.CodeNotFound, "automation %s not found", id)
	}
	return a, nil
}

// List: everything for those who manage the hub, else the caller's own.
func (s *AutomationService) List(ctx context.Context, c Caller) ([]*AutomationOut, error) {
	all, err := s.repo.List(ctx)
	if err != nil {
		return nil, err
	}
	out := []*AutomationOut{}
	for _, a := range all {
		if a.Kind == "wake" || !c.owns(a) {
			continue
		}
		o := &AutomationOut{Automation: a}
		if runs, err := s.repo.Runs(ctx, a.ID, 1); err == nil && len(runs) > 0 {
			o.LastRun = runs[0]
		}
		out = append(out, o)
	}
	return out, nil
}

// Get returns one with its newest runs.
func (s *AutomationService) Get(ctx context.Context, c Caller, id string, runs int) (*AutomationOut, []*domain.AutomationRun, error) {
	a, err := s.get(ctx, c, id)
	if err != nil {
		return nil, nil, err
	}
	rs, err := s.repo.Runs(ctx, id, runs)
	if err != nil {
		return nil, nil, err
	}
	o := &AutomationOut{Automation: a}
	if len(rs) > 0 {
		o.LastRun = rs[0]
	}
	return o, rs, nil
}

// Update changes what is set in in.
func (s *AutomationService) Update(ctx context.Context, c Caller, id string, in AutomationInput) (*AutomationOut, error) {
	s.mu.Lock()
	defer s.mu.Unlock()
	return s.update(ctx, c, id, in)
}
func (s *AutomationService) update(ctx context.Context, c Caller, id string, in AutomationInput) (*AutomationOut, error) {
	a, err := s.get(ctx, c, id)
	if err != nil {
		return nil, err
	}
	was := *a
	secret, err := s.apply(a, in)
	if err != nil {
		return nil, err
	}
	if err := a.Validate(); err != nil {
		return nil, err
	}
	if a.To != was.To || a.Workflow != was.Workflow || a.Project != was.Project || a.Project != "" && !a.StartsWorkflow() {
		if err := s.checkTarget(ctx, c, a); err != nil {
			return nil, err
		}
	}
	now := s.clock.Now()
	if c.Agent != "" {
		a.ApprovedBy = c.ApprovedBy
		a.ProjectScoped = c.ProjectScope != "" || a.ProjectScoped
	}
	a.UpdatedAt = now
	if a.StartsAt != was.StartsAt || a.EndsAt != was.EndsAt || a.Once != was.Once || a.Cron != was.Cron || a.TZ != was.TZ || a.Enabled != was.Enabled || (a.Enabled && a.Cron != "" && a.NextRunAt.IsZero()) {
		s.schedule(a, now)
	}
	if err := s.repo.Save(ctx, a); err != nil {
		return nil, err
	}
	o := &AutomationOut{Automation: a, Secret: secret}
	if runs, err := s.repo.Runs(ctx, a.ID, 1); err == nil && len(runs) > 0 {
		o.LastRun = runs[0]
	}
	return o, nil
}

// Delete removes one and its runs (the messages it sent stay).
func (s *AutomationService) Delete(ctx context.Context, c Caller, id string) error {
	s.mu.Lock()
	defer s.mu.Unlock()
	return s.delete(ctx, c, id)
}
func (s *AutomationService) delete(ctx context.Context, c Caller, id string) error {
	if _, err := s.get(ctx, c, id); err != nil {
		return err
	}
	return s.repo.Delete(ctx, id)
}

// RunNow runs one by hand (also when it is turned off).
func (s *AutomationService) RunNow(ctx context.Context, c Caller, id string) (*domain.AutomationRun, error) {
	a, err := s.get(ctx, c, id)
	if err != nil {
		return nil, err
	}
	return s.run(ctx, a, domain.TriggerManual, nil)
}

// Webhook runs one whose webhook was called with secret and what the call
// carried (its body goes into the message; all of it is kept with the
// run). Any reason not to (no such automation, wrong secret, turned off,
// no webhook) is the same not_found, so a caller learns nothing.
func (s *AutomationService) Webhook(ctx context.Context, id, secret string, call *domain.WebhookRequest) (*domain.AutomationRun, error) {
	notFound := domain.Errf(domain.CodeNotFound, "not found")
	a, err := s.repo.Get(ctx, id)
	if err != nil || !a.Enabled || a.WebhookHash == "" || secret == "" {
		return nil, notFound
	}
	if s.tokens.Hash(strings.TrimPrefix(secret, "whk_")) != a.WebhookHash {
		return nil, notFound
	}
	now := s.clock.Now()
	n, err := s.repo.RunsSince(ctx, id, domain.TriggerWebhook, now.Add(-time.Hour))
	if err != nil {
		return nil, err
	}
	if n >= WebhookRate {
		return nil, domain.Errf(domain.CodeRateLimited, "this webhook was called %d times in the last hour, the most it takes", WebhookRate).
			WithSuggestion("call it less often; it takes %d calls an hour", WebhookRate)
	}
	if call == nil {
		call = &domain.WebhookRequest{}
	}
	return s.run(ctx, a, domain.TriggerWebhook, call)
}

// GetRun is one run of one the caller may see, with what its webhook call
// carried.
func (s *AutomationService) GetRun(ctx context.Context, c Caller, id, runID string) (*domain.AutomationRun, error) {
	if _, err := s.get(ctx, c, id); err != nil {
		return nil, err
	}
	return s.repo.Run(ctx, id, runID)
}

// RetryAfter is how long a rate-limited webhook should wait.
func (s *AutomationService) RetryAfter(ctx context.Context, id string) time.Duration {
	runs, err := s.repo.Runs(ctx, id, domain.MaxAutomationRuns)
	if err != nil {
		return time.Minute
	}
	cut := s.clock.Now().Add(-time.Hour)
	var oldest time.Time
	for _, r := range runs {
		if r.Trigger == domain.TriggerWebhook && r.At.After(cut) {
			oldest = r.At // newest first: the last one seen is the oldest
		}
	}
	if oldest.IsZero() {
		return time.Minute
	}
	return max(oldest.Add(time.Hour).Sub(s.clock.Now()), time.Second)
}

// RunDue runs the scheduled automations whose time has come. One missed
// while the hub was down runs once, then its schedule goes on from now.
func (s *AutomationService) RunDue(ctx context.Context) {
	now := s.clock.Now()
	due, err := s.repo.Due(ctx, now)
	if err != nil {
		s.log.Warn("automations: reading due ones failed", "err", err)
		return
	}
	for _, a := range due {
		if ctx.Err() != nil {
			return
		}
		if _, err := s.run(ctx, a, domain.TriggerSchedule, nil); err != nil {
			s.log.Warn("automations: run failed", "automation", a.ID, "err", err)
		}
	}
}

// Run calls RunDue every tick until ctx is done.
func (s *AutomationService) Run(ctx context.Context, tick time.Duration) {
	t := time.NewTicker(tick)
	defer t.Stop()
	s.RunDue(ctx)
	for {
		select {
		case <-ctx.Done():
			return
		case <-t.C:
			s.RunDue(ctx)
		}
	}
}

// run sends the message (or records why not) and the run.
func (s *AutomationService) run(ctx context.Context, a *domain.Automation, trigger string, call *domain.WebhookRequest) (*domain.AutomationRun, error) {
	s.mu.Lock()
	defer s.mu.Unlock()
	fresh, err := s.repo.Get(ctx, a.ID)
	if err != nil {
		return nil, err
	}
	a = fresh
	if a.Kind == "wake" {
		if s.wakes == nil {
			return nil, domain.Errf(domain.CodeUnsupported, "wake scheduling unavailable")
		}
		return s.wakes.fireLocked(ctx, a, trigger)
	}
	now := s.clock.Now()
	if trigger == domain.TriggerSchedule && (!a.Enabled || (a.NextRunAt.After(now) && (a.EndsAt.IsZero() || now.Before(a.EndsAt)))) {
		return nil, nil
	}
	r := &domain.AutomationRun{ID: s.ids.New("arun"), AutomationID: a.ID, At: s.clock.Now(), Trigger: trigger, Request: call}
	reason := ""
	if !a.EndsAt.IsZero() && !now.Before(a.EndsAt) {
		reason = "expired"
	} else if a.Once && a.DisabledReason == "once" {
		reason = "once"
	} else if !a.StartsAt.IsZero() && now.Before(a.StartsAt) {
		r.Outcome, r.Error = domain.RunSkipped, "active period has not started"
	}
	if reason == "" && a.ProjectScoped && s.projectGuard != nil {
		if e := s.projectGuard(ctx, a); e != nil {
			reason = "project_scope_changed"
		}
	}
	if reason != "" {
		a.Enabled = false
		a.DisabledReason = reason
		a.NextRunAt = time.Time{}
		if e := s.repo.Save(ctx, a); e != nil {
			return nil, e
		}
		r.Outcome, r.Error = domain.RunSkipped, reason
	}
	if r.Outcome != "" {
		return r, s.repo.AddRun(ctx, r, domain.MaxAutomationRuns)
	}
	if trigger != domain.TriggerManual && !a.Enabled {
		return nil, domain.Errf(domain.CodeInvalidState, "automation is disabled")
	}
	// Membership and alias targets may change after setup. Record a skipped
	// run in the App's history, advance schedules, and do not consume once.
	if a.Project != "" && !a.StartsWorkflow() {
		if err := s.checkTarget(ctx, Caller{}, a); err != nil {
			if !domain.IsCode(err, domain.CodePermissionDenied) && !domain.IsCode(err, domain.CodeNotFound) {
				return nil, err
			}
			r.Outcome, r.Error = domain.RunSkipped, errText(err)
			if trigger == domain.TriggerSchedule {
				s.schedule(a, now)
				if err := s.repo.Save(ctx, a); err != nil {
					return nil, err
				}
			}
			return r, s.repo.AddRun(ctx, r, domain.MaxAutomationRuns)
		}
	}
	// A busy skip does not consume once. Claim the execution before dispatch,
	// so a second webhook or a restart cannot dispatch a one-shot again.
	busy := false
	if a.SkipIfBusy && a.LastTask != "" {
		if a.StartsWorkflow() && s.workflows != nil {
			if last, e := s.workflows.repo.GetRun(ctx, a.LastTask); e == nil {
				busy = !domain.FlowOver(last.Status)
			}
		} else if last, e := s.msgRepo.Get(ctx, a.LastTask); e == nil {
			busy = !last.Status.Terminal()
		}
	}
	if busy {
		r.Outcome, r.Error = domain.RunSkipped, "the last task or workflow is not finished"
	}
	if trigger == domain.TriggerSchedule {
		s.schedule(a, now)
	}
	if a.Once && !busy {
		a.Enabled = false
		a.DisabledReason = "once"
		a.NextRunAt = time.Time{}
	}
	if e := s.repo.Save(ctx, a); e != nil {
		return nil, e
	}
	if busy {
		return r, s.repo.AddRun(ctx, r, domain.MaxAutomationRuns)
	}
	if a.StartsWorkflow() {
		s.startWorkflow(ctx, a, r, call)
		if err := s.repo.AddRun(ctx, r, domain.MaxAutomationRuns); err != nil {
			return nil, err
		}
		s.failed(ctx, a, r)
		return r, nil
	}
	if a.SkipIfBusy && a.LastTask != "" {
		if m, err := s.msgRepo.Get(ctx, a.LastTask); err == nil && !m.Status.Terminal() {
			r.Outcome, r.Error = domain.RunSkipped, "the last task it sent is not finished"
		}
	}
	if r.Outcome == "" {
		body := a.Body
		if call != nil {
			body = domain.WithPayload(a.Body, call.Body)
		}
		out, err := s.messages.SendFromMember(ctx, a.Owner, a.OwnerID, SendInput{
			To: string(a.To), Type: string(domain.TypeTask), Body: body, Project: a.Project, Automation: a.ID,
		})
		if err != nil {
			r.Outcome, r.Error = domain.RunFailed, errText(err)
		} else {
			r.Outcome, r.MessageID = domain.RunSent, out.Message.ID
			a.LastTask = out.Message.ID
			if fresh, err := s.repo.Get(ctx, a.ID); err == nil {
				fresh.LastTask = a.LastTask
				if err := s.repo.Save(ctx, fresh); err != nil {
					s.log.Warn("automations: recording the last task failed", "automation", a.ID, "err", err)
				}
			}
		}
	}
	if err := s.repo.AddRun(ctx, r, domain.MaxAutomationRuns); err != nil {
		return nil, err
	}
	s.failed(ctx, a, r)
	return r, nil
}

// errText is an error's message without its suggestion, short.
func errText(err error) string {
	msg := err.Error()
	if e, ok := err.(*domain.Error); ok {
		msg = e.Message
	}
	if len(msg) > 300 {
		msg = msg[:300]
	}
	return msg
}

// startWorkflow is a run of an automation that starts a workflow: its
// inputs filled from the webhook call, skipped while the last run it
// started is still going (with skip-if-busy).
func (s *AutomationService) startWorkflow(ctx context.Context, a *domain.Automation, r *domain.AutomationRun, call *domain.WebhookRequest) {
	if s.workflows == nil {
		r.Outcome, r.Error = domain.RunFailed, "this hub cannot start workflows"
		return
	}
	if a.SkipIfBusy && a.LastTask != "" {
		if last, err := s.workflows.repo.GetRun(ctx, a.LastTask); err == nil && !domain.FlowOver(last.Status) {
			r.Outcome, r.Error = domain.RunSkipped, "the last workflow run it started is not finished"
			return
		}
	}
	var payload any = ""
	if call != nil {
		payload = call.Body
		var v any
		if json.Unmarshal([]byte(call.Body), &v) == nil {
			payload = v
		}
	}
	env := map[string]any{"payload": payload}
	inputs := map[string]any{}
	for k, t := range a.Inputs {
		v, err := domain.RenderTemplate(t, env)
		if err != nil {
			r.Outcome, r.Error = domain.RunFailed, errText(domain.Errf(domain.CodeInvalidArgument, "input %s: %v", k, err))
			return
		}
		inputs[k] = v
	}
	owner := Caller{Name: a.Owner, MemberID: a.OwnerID, Manages: !a.ProjectScoped}
	if a.ProjectScoped {
		owner.ProjectScope = a.Project
	}
	d, _, err := s.workflows.Start(ctx, owner, a.Workflow, StartInput{Inputs: inputs, Trigger: domain.FlowByAutomation})
	if err != nil {
		r.Outcome, r.Error = domain.RunFailed, errText(err)
		return
	}
	r.Outcome, r.WorkflowRun = domain.RunSent, d.Run.ID
	if fresh, err := s.repo.Get(ctx, a.ID); err == nil {
		fresh.LastTask = d.Run.ID
		if err := s.repo.Save(ctx, fresh); err != nil {
			s.log.Warn("automations: recording the last run failed", "automation", a.ID, "err", err)
		}
	}
}
