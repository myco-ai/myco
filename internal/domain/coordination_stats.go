package domain

import (
	"context"
	"time"
)

// CoordinationFilter restricts metadata to messages the caller may read.
// Names nil means all; a non-nil empty slice means none.
type CoordinationFilter struct {
	Since, Until time.Time
	Project      string
	Agent        AgentName // optional participant selector for --name
	Names        []AgentName
}

// TaskTiming contains no message content, credentials, or error text.
type TaskTiming struct {
	ID, Thread                                string
	From, To                                  AgentName
	Created, Updated, Replied, Started        time.Time
	Done, Failed, Stopped, Redone, Reassigned bool
	Followups                                 int
}

type CoordinationRepository interface {
	TaskTimings(context.Context, CoordinationFilter) ([]TaskTiming, error)
}

// DispatchOverride records a coordinator's task sent with --force past a
// Hub dispatch check (wrong_project, overloaded, target_unavailable).
type DispatchOverride struct {
	MessageID string
	Sender    AgentName
	Target    AgentName
	Project   string // project name
	Checks    []string
	Reason    string
	At        time.Time
}

// DispatchOverrideRepository stores those records. It is separate from
// CoordinationRepository so older adapters keep compiling; without it the
// Hub neither records nor counts overrides.
type DispatchOverrideRepository interface {
	RecordDispatchOverride(context.Context, DispatchOverride) error
	// DispatchOverrides lists a sender's overrides within f.Since..f.Until
	// (and f.Project when set).
	DispatchOverrides(ctx context.Context, f CoordinationFilter, sender AgentName) ([]DispatchOverride, error)
}
