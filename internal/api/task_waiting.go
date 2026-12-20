package api

import "time"

// TaskWaiting is a read-only, caller-authorized projection of actionable waits.
type TaskWaiting struct {
	ObservedAt time.Time         `json:"observed_at"`
	Project    string            `json:"project"`
	For        string            `json:"for"`
	Truncated  bool              `json:"truncated"`
	Items      []TaskWaitingItem `json:"items"`
}
type TaskWaitingItem struct {
	ID         string           `json:"id"`
	Kind       string           `json:"kind"`
	TaskID     string           `json:"task_id"`
	ThreadID   string           `json:"thread_id"`
	Project    string           `json:"project"`
	From       string           `json:"from"`
	To         string           `json:"to"`
	WaitingFor string           `json:"waiting_for"`
	Since      time.Time        `json:"since"`
	Summary    string           `json:"summary"`
	Encrypted  bool             `json:"encrypted,omitempty"`
	QuestionID string           `json:"question_id,omitempty"`
	ApprovalID string           `json:"approval_id,omitempty"`
	SecretID   string           `json:"secret_id,omitempty"`
	Agent      TaskWaitingAgent `json:"agent"`
}
type TaskWaitingAgent struct {
	Name        string  `json:"name"`
	DisplayName string  `json:"display_name"`
	MachineID   string  `json:"machine_id"`
	Binding     Binding `json:"binding"`
}

// ApprovalTaskHeader binds newly requested approvals to a task. It grants no authority.
const ApprovalTaskHeader = "X-Myco-Task"

// QuestionAnswerRequest requires an exact question on the dedicated answer route.
// Older Hubs have no such route and must never receive a fallback steer.
type QuestionAnswerRequest struct {
	Body           string   `json:"body"`
	QuestionID     string   `json:"question_id"`
	IdempotencyKey string   `json:"idempotency_key,omitempty"`
	Attachments    []string `json:"attachments,omitempty"`
}
