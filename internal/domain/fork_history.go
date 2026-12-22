package domain

import (
	"context"
	"time"
)

// ForkHistory records server-verified provenance for an ordinary session copy.
// It is independent of the managed AgentFork lifecycle and never overwritten.
type ForkHistory struct {
	TargetID          string
	MachineID         string
	SourceID          string
	SourceName        AgentName
	SourceDisplayName string
	CopiedAt          time.Time
}

type ForkHistoryRepository interface {
	Create(context.Context, ForkHistory) error
	Get(context.Context, string) (*ForkHistory, error)
	Messages(ctx context.Context, source, viewer AgentName, after, cutoff, before int64, beforeID string, hidden []string, limit int) ([]*Message, error)
}
