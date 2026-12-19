package domain

import (
	"context"
	"time"
)

type TaskWaitingFilter struct {
	Project    string
	Address    AgentName
	MemberID   string    // stable member identity for console senders and approval owners
	AgentScope AgentName // an agent may only read waits in its own work
	Now        time.Time
	Limit      int
}
type TaskWaitingRecord struct {
	Kind, ID, TaskID, ThreadID, Project, Summary string
	From, To                                     AgentName
	Since                                        time.Time
	ApprovalID, SecretID                         string
	AgentOwner, DisplayName, MachineID           string
	Binding                                      Binding
}
type TaskWaitingRepository interface {
	ListWaiting(context.Context, TaskWaitingFilter) ([]TaskWaitingRecord, error)
}
