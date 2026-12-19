package domain

import (
	"context"
	"encoding/json"
	"time"
)

// PushDevice is bound to a personal console credential, never an agent token.
// Tokens are private routing data and must not appear in responses or audits.
type PushDevice struct {
	Owner, ID, Environment, Generation string
	WorkspaceID, CallMode, Locale      string
	Preferences                        PushPreferences
	AlertToken, VoIPToken              string
	UpdatedAt, ExpiresAt               time.Time
}
type PushPreferences struct {
	Enabled      bool     `json:"enabled"`
	ProgressToo  bool     `json:"progress_too"`
	QuietHours   bool     `json:"quiet_hours"`
	QuietFrom    int      `json:"quiet_from"`
	QuietTo      int      `json:"quiet_to"`
	Zone         string   `json:"zone"`
	MutedTargets []string `json:"muted_targets"`
	// Preview is what an alert shows of a message: "full" (the start of
	// the question, reply or message), "none" (only that there is news),
	// or "" (clients that do not say: older ones), which shows the task's title.
	Preview string `json:"preview,omitempty"`
}

// Push preview modes (PushPreferences.Preview).
const (
	PushPreviewFull = "full"
	PushPreviewNone = "none"
)

type PushMessage struct {
	Device     PushDevice
	Kind       string
	Payload    json.RawMessage
	ExpiresAt  time.Time
	CollapseID string
}

// PushResult contains only bounded provider outcome metadata, not raw errors.
type PushResult struct {
	Status       int
	Reason       string
	RetryAfter   time.Duration
	InvalidToken bool
}

type PushSender interface {
	Send(context.Context, PushMessage) PushResult
}

// PushJob persists intent without copying a device token into the queue.
type PushJob struct {
	ID, Owner, DeviceID, Generation, Kind, Ref, Agent string
	Payload                                           json.RawMessage
	CreatedAt, ExpiresAt, DueAt                       time.Time
	Attempts                                          int
}

type PushRepository interface {
	PutDevice(context.Context, PushDevice) error
	DeleteDevice(context.Context, string, string) error
	Devices(context.Context, string) ([]PushDevice, error)
	Invalidate(context.Context, PushDevice, string) error
	Enqueue(context.Context, PushJob) error
	Claim(context.Context, time.Time) (*PushJob, error)
	Finish(context.Context, PushJob, string, time.Time) error
}
