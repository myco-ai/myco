package domain

import (
	"context"
	"strings"
	"time"
)

// TaskRecord contains only scheduling metadata, never message contents.
type TaskRecord struct {
	ID, ThreadID, Project, SenderOwner string
	Sender, Recipient                  AgentName
	Status                             Status
	CreatedAt, UpdatedAt, ActiveAt     time.Time
	RecipientSeenAt                    time.Time
	StaleAfter                         time.Duration
	// RecipientHarness is the recipient's harness ("" when unknown): only
	// agent sessions are sent reminders, never shell, exec or machine nodes.
	RecipientHarness string
	// ExpectAt is when the sender expected it finished (message send
	// --expect); zero when no time was given.
	ExpectAt time.Time
	// Asking is the id of its question still waiting for an answer, and
	// AskingSince when that question was asked.
	Asking      string
	AskingSince time.Time
}

// HeartbeatAutomation marks a coordinator heartbeat task (Message.Automation):
// coordination statistics leave these out.
const HeartbeatAutomation = "coord-heartbeat"

// Overdue reports whether the task is past the time its sender expected
// it finished.
func (t TaskRecord) Overdue(now time.Time) bool {
	return !t.ExpectAt.IsZero() && !now.Before(t.ExpectAt)
}

// LastActivity follows Message.LastActive: a fresh state transition also
// establishes activity even if the stored recipient heartbeat is older.
func (t TaskRecord) LastActivity() time.Time {
	at := t.ActiveAt
	if t.UpdatedAt.After(at) {
		at = t.UpdatedAt
	}
	if at.IsZero() {
		return t.CreatedAt
	}
	return at
}

type TaskFilter struct {
	Sender       AgentName
	ConsoleOwner string
	Project      string
}

// TaskFailure is captured atomically when a task first fails, including the
// verified machine/owner at that moment. Later agent moves cannot rewrite it.
type TaskFailure struct {
	ID, Project, Machine, MachineOwner, SenderOwner string
	Sender, Recipient                               AgentName
	At                                              time.Time
	Incident                                        int64
}

type TaskAlert struct {
	Key, Kind, TaskID, Project, SenderOwner string
	Sender, Recipient                       AgentName
	Agents                                  int
	At                                      time.Time
}

// DeliveryKey follows a human account across renames without merging agents
// owned by that person. Agent names remain their existing logical identities.
func (a TaskAlert) DeliveryKey() string {
	if strings.HasPrefix(string(a.Sender), "@console:") && a.SenderOwner != "" {
		return "@member:" + a.SenderOwner
	}
	return string(a.Sender)
}

// TaskMonitorRepository keeps alert decisions and their inbox delivery durable.
// DeliverTaskAlerts checks the cooldown and commits the note, all dedup verdicts
// and the cooldown together. build must not do I/O while the transaction is held.
type TaskMonitorRepository interface {
	ListTasks(context.Context, TaskFilter) ([]TaskRecord, error)
	TaskFailures(context.Context, time.Time) ([]TaskFailure, error)
	TaskAlertThreshold(context.Context, string) (time.Duration, error)
	SetTaskAlertThreshold(context.Context, string, time.Duration) error
	StageTaskAlerts(context.Context, []TaskAlert) error
	PendingTaskAlertSenders(context.Context) ([]string, error)
	DeliverTaskAlerts(context.Context, string, time.Time, time.Duration, time.Duration, func([]TaskAlert) *Message) (*Message, error)
	// SetTaskExpectation keeps when a task's sender expects it finished.
	SetTaskExpectation(ctx context.Context, taskID string, at time.Time) error
	// ClosedTasks are sender's tasks in project that finished (done or
	// failed) since a time; UpdatedAt is when they closed. Newest first.
	ClosedTasks(ctx context.Context, sender AgentName, project string, since time.Time, limit int) ([]TaskRecord, int, error)
	// LastReceived is when the newest message to agent was created (zero
	// when none).
	LastReceived(ctx context.Context, agent AgentName) (time.Time, error)
}
