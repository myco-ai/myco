package app

import (
	"context"
	"crypto/sha256"
	"fmt"
	"log/slog"
	"sort"
	"strings"
	"sync"
	"time"

	"github.com/myco-ai/myco/internal/api"
	"github.com/myco-ai/myco/internal/domain"
)

const TaskAlertCooldown = 5 * time.Minute
const TaskFailureWindow = 10 * time.Minute
const TaskMonitorTick = 30 * time.Second

// TaskMonitorService evaluates only metadata. Delivery and rate limits are
// persisted atomically by the repository, so restarts do not repeat wakeups.
type TaskMonitorService struct {
	repo         domain.TaskMonitorRepository
	projects     *ProjectService
	messages     *MessageService
	bus          *EventBus
	ids          IDGenerator
	clock        Clock
	onlineWindow time.Duration
	mu           sync.Mutex
	// For state cards and heartbeats (SetCoordinator); nil disables
	// heartbeats.
	agents   domain.AgentRepository
	settings domain.SettingRepository
	wakes    *WakeService
}

func NewTaskMonitorService(repo domain.TaskMonitorRepository, projects *ProjectService, messages *MessageService, bus *EventBus, ids IDGenerator, clock Clock, onlineWindow time.Duration) *TaskMonitorService {
	return &TaskMonitorService{repo: repo, projects: projects, messages: messages, bus: bus, ids: ids, clock: clock, onlineWindow: onlineWindow}
}
func taskActor(by Actor) domain.AgentName {
	if by.Agent != nil {
		return by.Agent.Name
	}
	if by.Member != nil {
		return ConsoleSender(by.Member.Name)
	}
	return ConsoleSender("")
}
func (s *TaskMonitorService) project(ctx context.Context, by Actor, name string, manage bool) (*ProjectView, error) {
	if s.projects == nil {
		return nil, domain.Errf(domain.CodeUnsupported, "task projects are unavailable").WithSuggestion("upgrade the workspace Hub")
	}
	p, err := s.projects.Get(ctx, by, name)
	if err != nil {
		return nil, err
	}
	if manage && !by.Manages() && !(by.Member != nil && p.Project.Owner == by.Member.ID) && !(by.Agent != nil && p.coordinates(by.Agent)) {
		return nil, domain.Errf(domain.CodePermissionDenied, "task board --all and alert settings require a project coordinator or owner").WithSuggestion("use your sent-task board without --all, or ask the project's owner")
	}
	return p, nil
}
func validTaskStale(d time.Duration) error {
	if d < time.Second || d > 7*24*time.Hour || d%time.Second != 0 {
		return domain.Errf(domain.CodeInvalidArgument, "stale threshold must be whole seconds from 1s to 168h").WithSuggestion("use a duration such as 15m")
	}
	return nil
}
func (s *TaskMonitorService) Board(ctx context.Context, by Actor, project string, all bool, stale time.Duration) (api.TaskBoard, error) {
	out := api.TaskBoard{ObservedAt: s.clock.Now(), Tasks: []api.TaskBoardItem{}}
	if by.Agent == nil && by.Member == nil && !by.Admin {
		return out, domain.Errf(domain.CodeUnauthenticated, "task board requires an authenticated caller").WithSuggestion("use your agent or console credentials")
	}
	if all && project == "" {
		return out, domain.Errf(domain.CodeInvalidArgument, "--all requires --project").WithSuggestion("use myco task board --project <name> --all")
	}
	if stale != 0 {
		if err := validTaskStale(stale); err != nil {
			return out, err
		}
	}
	f := domain.TaskFilter{Sender: taskActor(by), Project: project}
	if by.Member != nil {
		f.ConsoleOwner = by.Member.ID
	}
	if project != "" {
		p, err := s.project(ctx, by, project, all)
		if err != nil {
			return out, err
		}
		f.Project = p.Project.Name
	}
	if all {
		f.Sender = ""
		f.ConsoleOwner = ""
	}
	rows, err := s.repo.ListTasks(ctx, f)
	if err != nil {
		return out, err
	}
	for _, r := range rows {
		threshold := r.StaleAfter
		if stale != 0 {
			threshold = stale
		}
		last := r.LastActivity()
		row := api.TaskBoardItem{ID: r.ID, From: string(r.Sender), To: string(r.Recipient), ThreadID: r.ThreadID, Project: r.Project, Status: string(r.Status), CreatedAt: r.CreatedAt, LastActivityAt: last, AgeMS: max(int64(0), out.ObservedAt.Sub(r.CreatedAt).Milliseconds()), IdleMS: max(int64(0), out.ObservedAt.Sub(last).Milliseconds()), StaleAfterMS: threshold.Milliseconds()}
		if !r.ActiveAt.IsZero() {
			at := r.ActiveAt
			row.ActiveAt = &at
		}
		if r.Status == domain.StatusQueued {
			row.QueuedForMS = row.AgeMS
		}
		row.Stale = !out.ObservedAt.Before(last.Add(threshold))
		if !r.ExpectAt.IsZero() {
			at := r.ExpectAt
			row.ExpectAt = &at
			row.Overdue = r.Overdue(out.ObservedAt)
		}
		out.Tasks = append(out.Tasks, row)
	}
	sort.Slice(out.Tasks, func(i, j int) bool {
		a, b := out.Tasks[i], out.Tasks[j]
		if a.Stale != b.Stale {
			return a.Stale
		}
		if a.Overdue != b.Overdue {
			return a.Overdue
		}
		if a.IdleMS != b.IdleMS {
			return a.IdleMS > b.IdleMS
		}
		return a.ID < b.ID
	})
	return out, nil
}
func (s *TaskMonitorService) AlertPolicy(ctx context.Context, by Actor, name string, set *time.Duration, dry bool) (api.TaskAlertPolicy, error) {
	p, err := s.project(ctx, by, name, true)
	if err != nil {
		return api.TaskAlertPolicy{}, err
	}
	d, err := s.repo.TaskAlertThreshold(ctx, p.Project.ID)
	if err != nil {
		return api.TaskAlertPolicy{}, err
	}
	if set != nil {
		if err := validTaskStale(*set); err != nil {
			return api.TaskAlertPolicy{}, err
		}
		d = *set
		if !dry {
			if err := s.repo.SetTaskAlertThreshold(ctx, p.Project.ID, d); err != nil {
				return api.TaskAlertPolicy{}, err
			}
		}
	}
	return api.TaskAlertPolicy{Project: p.Project.Name, StaleSeconds: int(d / time.Second)}, nil
}

// TaskReminderGaps are the gaps between reminders about one quiet task,
// the first coming when it crosses its stale threshold: then 30 minutes,
// 2 hours and 8 hours later. Activity on the task starts a new series.
var TaskReminderGaps = []time.Duration{0, 30 * time.Minute, 2 * time.Hour, 8 * time.Hour}

// taskReminderStep is the reminder a task quiet for idle is due (1 to
// len(TaskReminderGaps)), or 0 before its stale threshold.
func taskReminderStep(idle, stale time.Duration) int {
	step, at := 0, stale
	for i, gap := range TaskReminderGaps {
		at += gap
		if idle < at {
			break
		}
		step = i + 1
	}
	return step
}

// remindsAgent: reminders go to agent sessions only. A shell, exec or
// machine node would take a note as input, and a person reads the board.
func remindsAgent(harness string) bool {
	switch harness {
	case "", domain.HarnessExec, domain.HarnessMachine, "shell", "workflow":
		return false
	}
	return true
}

// taskReminderKey names one reminder: the task, the activity it counts
// from (new activity, a new series) and its step. The note's wording reads
// the quiet time and step back from it.
func taskReminderKey(kind, taskID string, since time.Time, step int, to domain.AgentName) string {
	key := fmt.Sprintf("%s:%s:%d:%d", kind, taskID, since.UnixMilli(), step)
	if to != "" {
		key += ":" + string(to)
	}
	return key
}

func parseTaskReminderKey(key string) (since time.Time, step int, ok bool) {
	parts := strings.Split(key, ":")
	if len(parts) < 4 {
		return time.Time{}, 0, false
	}
	var ms int64
	if _, err := fmt.Sscan(parts[2], &ms); err != nil {
		return time.Time{}, 0, false
	}
	if _, err := fmt.Sscan(parts[3], &step); err != nil {
		return time.Time{}, 0, false
	}
	return time.UnixMilli(ms), step, true
}

// taskAlertCandidates is pure and keeps event time separate from observation time.
// coordinators lists each project's coordinators (by project name), for
// reminders about tasks a person gave to one of its members.
func taskAlertCandidates(tasks []domain.TaskRecord, failures []domain.TaskFailure, now time.Time, onlineWindow time.Duration, coordinators ...map[string][]domain.AgentName) []domain.TaskAlert {
	var out []domain.TaskAlert
	for _, t := range tasks {
		if IsConsoleSender(t.Sender) && t.SenderOwner == "" {
			continue
		}
		// Past the time its sender expected it finished (message send
		// --expect): once per expectation. A task waiting on its sender's
		// answer is the sender's to move.
		if t.Overdue(now) && t.Asking == "" {
			out = append(out, domain.TaskAlert{Key: fmt.Sprintf("overdue:%s:%d", t.ID, t.ExpectAt.UnixMilli()), Kind: "overdue", TaskID: t.ID, Project: t.Project, SenderOwner: t.SenderOwner, Sender: t.Sender, Recipient: t.Recipient, At: now})
		}
		if !now.Before(t.LastActivity().Add(t.StaleAfter)) {
			out = append(out, domain.TaskAlert{Key: "stale:" + t.ID, Kind: "stale", TaskID: t.ID, Project: t.Project, SenderOwner: t.SenderOwner, Sender: t.Sender, Recipient: t.Recipient, At: now})
		}
		// (A task waiting on its sender's answer is staged but not sent:
		// delivery checks asking, which the open-task indexes do not cover.)
		// The agent that holds a quiet task hears about it too, again
		// after each gap, until it moves. (Not its own wakeups: the stale
		// alert above already reaches it as their sender.) Only one step is
		// staged: after a long outage it says the latest, not every missed one.
		if (t.Status == domain.StatusAcked || t.Status == domain.StatusDelivered) && t.Sender != t.Recipient && remindsAgent(t.RecipientHarness) {
			since := t.LastActivity()
			if step := taskReminderStep(now.Sub(since), t.StaleAfter); step > 0 {
				out = append(out, domain.TaskAlert{Key: taskReminderKey("remind", t.ID, since, step, ""), Kind: "remind", TaskID: t.ID, Project: t.Project,
					Sender: t.Recipient, Recipient: t.Recipient, At: now})
				// A person's task in a project: its coordinators follow it up.
				if IsConsoleSender(t.Sender) && t.Project != "" && len(coordinators) > 0 {
					for _, c := range coordinators[0][t.Project] {
						if c == t.Recipient {
							continue
						}
						out = append(out, domain.TaskAlert{Key: taskReminderKey("coordinate", t.ID, since, step, c), Kind: "coordinate", TaskID: t.ID, Project: t.Project,
							Sender: c, Recipient: t.Recipient, At: now})
					}
				}
			}
		}
		if (t.Status == domain.StatusAcked || t.Status == domain.StatusDelivered) && !t.RecipientSeenAt.IsZero() && !t.RecipientSeenAt.Add(onlineWindow).Before(t.CreatedAt) && now.Sub(t.RecipientSeenAt) > onlineWindow {
			out = append(out, domain.TaskAlert{Key: "offline:" + t.ID, Kind: "offline", TaskID: t.ID, Project: t.Project, SenderOwner: t.SenderOwner, Sender: t.Sender, Recipient: t.Recipient, At: now})
		}
	}
	groups := map[string][]domain.TaskFailure{}
	for _, f := range failures {
		if f.At.After(now) || f.At.Before(now.Add(-TaskFailureWindow)) {
			continue
		}
		key := fmt.Sprintf("%x", sha256.Sum256([]byte(fmt.Sprintf("%q/%q/%d", f.Machine, f.MachineOwner, f.Incident))))
		groups[key] = append(groups[key], f)
	}
	for key, fs := range groups {
		agents := map[domain.AgentName]bool{}
		for _, f := range fs {
			agents[f.Recipient] = true
		}
		if len(agents) < 3 {
			continue
		}
		sent := map[string]bool{}
		for _, f := range fs {
			if IsConsoleSender(f.Sender) && f.SenderOwner == "" {
				continue
			}
			identity := (domain.TaskAlert{Sender: f.Sender, SenderOwner: f.SenderOwner}).DeliveryKey()
			if sent[identity] {
				continue
			}
			sent[identity] = true
			out = append(out, domain.TaskAlert{Key: "machine:" + key + ":" + identity, Kind: "machine", TaskID: f.ID, Project: f.Project, SenderOwner: f.SenderOwner, Sender: f.Sender, Recipient: f.Recipient, Agents: len(agents), At: now})
		}
	}
	return out
}
func (s *TaskMonitorService) Tick(ctx context.Context) error {
	s.mu.Lock()
	defer s.mu.Unlock()
	tasks, err := s.repo.ListTasks(ctx, domain.TaskFilter{})
	if err != nil {
		return err
	}
	now := s.clock.Now()
	failures, err := s.repo.TaskFailures(ctx, now.Add(-TaskFailureWindow))
	if err != nil {
		return err
	}
	if err = s.repo.StageTaskAlerts(ctx, taskAlertCandidates(tasks, failures, now, s.onlineWindow, s.coordinators(ctx, tasks))); err != nil {
		return err
	}
	senders, err := s.repo.PendingTaskAlertSenders(ctx)
	if err != nil {
		return err
	}
	for _, to := range senders {
		note, err := s.repo.DeliverTaskAlerts(ctx, to, now, TaskAlertCooldown, s.onlineWindow, func(batch []domain.TaskAlert) *domain.Message {
			var b strings.Builder
			var mine, others []domain.TaskAlert
			for _, a := range batch {
				if a.Kind == "remind" {
					mine = append(mine, a)
				} else {
					others = append(others, a)
				}
			}
			if len(mine) > 0 {
				b.WriteString(taskReminderText(mine, now))
			}
			if len(others) > 0 && len(mine) > 0 {
				b.WriteString("\n")
			}
			if len(others) > 0 {
				b.WriteString("Task alerts:\n")
			}
			for _, a := range others {
				switch a.Kind {
				case "stale":
					fmt.Fprintf(&b, "- %s to %s: no recipient activity for the configured stale threshold. Inspect: myco task board; follow up: myco message steer --id %s --body <update>.\n", a.TaskID, a.Recipient, a.TaskID)
				case "overdue":
					fmt.Fprintf(&b, "- %s to %s: past the time you expected it finished. Ask where it stands: myco message steer --id %s --body <question>; or move it (myco message reassign --id %s --to <member> while it is queued). Inspect: myco task board.\n", a.TaskID, a.Recipient, a.TaskID, a.TaskID)
				case "offline":
					fmt.Fprintf(&b, "- %s to %s: recipient heartbeat expired while the task was in progress. Inspect: myco task board; follow up after reconnecting: myco message steer --id %s --body <update>.\n", a.TaskID, a.Recipient, a.TaskID)
				case "machine":
					fmt.Fprintf(&b, "- A task you sent (%s to %s) failed in a same-machine incident involving at least %d agents within 10 minutes. This does not establish a root cause. Inspect: myco task board.\n", a.TaskID, a.Recipient, a.Agents)
				case "coordinate":
					fmt.Fprintf(&b, "- %s, a task a person gave %s in project %s, has had no activity for %s%s. As its coordinator: look (myco task board --project %s --all), ask %s where it stands (myco message send --to %s --project %s --body <question>), or hand the work to another member and say so to the person.\n",
						a.TaskID, a.Recipient, a.Project, reminderQuiet(a, now), reminderOf(a), a.Project, a.Recipient, a.Recipient, a.Project)
				}
			}
			n, _ := domain.NewMessage(s.ids.New("msg"), AdminSender, batch[0].Sender, domain.TypeNote, b.String(), "", "", "", now)
			return n
		})
		if err != nil {
			return err
		}
		if note != nil {
			if s.bus != nil {
				s.bus.Publish(ctx, domain.MessageCreated{Message: note})
			}
			s.messages.queued(note.To)
		}
	}
	// After the alert notes: a coordinator a note just woke needs no
	// heartbeat.
	s.heartbeats(ctx, tasks, now)
	return nil
}

// taskReminderText is the note to an agent about tasks it holds that went
// quiet: what to do with each, in the commands it would use.
func taskReminderText(batch []domain.TaskAlert, now time.Time) string {
	var b strings.Builder
	if len(batch) == 1 {
		b.WriteString("Reminder: a task you were given has gone quiet.\n")
	} else {
		b.WriteString("Reminder: tasks you were given have gone quiet.\n")
	}
	for _, a := range batch {
		in := ""
		if a.Project != "" {
			in = " (project " + a.Project + ")"
		}
		fmt.Fprintf(&b, "- %s%s: no activity for %s%s.\n", a.TaskID, in, reminderQuiet(a, now), reminderOf(a))
	}
	id := batch[0].TaskID
	if len(batch) > 1 {
		id = "<task id>"
	}
	fmt.Fprintf(&b, "For each, say where it stands. Still working: myco message progress --id %s --body \"<where it stands>\". Finished: myco message reply --id %s --body-file <answer>. Need the sender to decide: myco message ask --id %s --question \"...\" --option \"...\". Nothing more to do: myco message done --id %s.\n", id, id, id, id)
	return b.String()
}

func reminderQuiet(a domain.TaskAlert, now time.Time) string {
	since, _, ok := parseTaskReminderKey(a.Key)
	if !ok || !since.Before(now) {
		return "a while"
	}
	d := now.Sub(since)
	if d >= time.Hour {
		return d.Truncate(time.Hour).String()
	}
	return d.Truncate(time.Minute).String()
}

func reminderOf(a domain.TaskAlert) string {
	if _, step, ok := parseTaskReminderKey(a.Key); ok {
		return fmt.Sprintf(" (reminder %d of %d)", step, len(TaskReminderGaps))
	}
	return ""
}

// coordinators are the coordinators of the projects of open tasks a
// person sent (only those get coordinator reminders). Best effort: a
// project it cannot read just gets none.
func (s *TaskMonitorService) coordinators(ctx context.Context, tasks []domain.TaskRecord) map[string][]domain.AgentName {
	if s.projects == nil {
		return nil
	}
	out := map[string][]domain.AgentName{}
	for _, t := range tasks {
		if t.Project == "" || !IsConsoleSender(t.Sender) {
			continue
		}
		if _, done := out[t.Project]; done {
			continue
		}
		out[t.Project] = nil
		p, err := s.projects.projects.Get(ctx, t.Project)
		if err != nil || p.Archived {
			continue
		}
		members, err := s.projects.projects.Members(ctx, p.ID)
		if err != nil {
			continue
		}
		for _, m := range members {
			if m.Role == domain.ProjectRoleCoordinator {
				out[t.Project] = append(out[t.Project], m.Agent)
			}
		}
	}
	return out
}

func (s *TaskMonitorService) Run(ctx context.Context) {
	tick := time.NewTicker(TaskMonitorTick)
	defer tick.Stop()
	for {
		select {
		case <-ctx.Done():
			return
		case <-tick.C:
			if err := s.Tick(ctx); err != nil && ctx.Err() == nil {
				slog.Warn("task monitor evaluation failed")
			}
		}
	}
}
