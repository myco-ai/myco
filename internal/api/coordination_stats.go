package api

import "time"

// TimingSummary uses seconds. Missing samples are null, never zero.
type TimingSummary struct {
	Samples       int      `json:"samples"`
	MedianSeconds *float64 `json:"median_seconds"`
	P90Seconds    *float64 `json:"p90_seconds"`
}
type AgentTaskStats struct {
	Name            string        `json:"name"`
	Tasks           int           `json:"tasks"`
	Done            int           `json:"done"`
	Failed          int           `json:"failed"`
	Stopped         int           `json:"stopped"`
	SuccessRate     *float64      `json:"success_rate"`
	Redone          int           `json:"redone"`
	RedoneShare     *float64      `json:"redone_share"`
	ReceiptToReply  TimingSummary `json:"receipt_to_reply"`
	QueueWait       TimingSummary `json:"queue_wait"`
	CommonTaskTypes []string      `json:"common_task_types"`
}
type AgentStatsList struct {
	Version int              `json:"version"`
	Since   time.Time        `json:"since"`
	Until   time.Time        `json:"until"`
	Scope   string           `json:"scope"`
	Agents  []AgentTaskStats `json:"agents"`
}
type AgentPick struct {
	Name            string  `json:"name"`
	Score           float64 `json:"score"`
	Available       bool    `json:"available"`
	Online          bool    `json:"online"`
	Queued          int     `json:"queued"`
	InProgress      int     `json:"in_progress"`
	RunnerSlotsFree *int    `json:"runner_slots_free"`
	Quota           string  `json:"quota"`
	// Access and Model are the agent's (from its runner; "" unknown);
	// AccessFit and ModelFit say whether they meet the access and model
	// asked for (true when none was). From v0.25.15.
	Access    string `json:"access,omitempty"`
	Model     string `json:"model,omitempty"`
	AccessFit bool   `json:"access_fit"`
	ModelFit  bool   `json:"model_fit"`
	// CLI and Projects (as in the roster) from v0.25.26; External is set
	// only when the caller asked to include external agents.
	CLI      string   `json:"cli,omitempty"`
	Projects []string `json:"projects,omitempty"`
	External bool     `json:"external,omitempty"`
	// Provider is who actually serves its model (anthropic, openai, or a
	// third party's host name; absent when its runner predates reporting
	// it). ProviderLabel marks a third party ("claude → api.deepseek.com").
	// From v0.25.26.
	Provider      string `json:"provider,omitempty"`
	ThirdParty    bool   `json:"third_party,omitempty"`
	ProviderLabel string `json:"provider_label,omitempty"`
	// ModelUnavailable: --model was asked and its provider is known not
	// to have it; AvailableModels are the models known there.
	ModelUnavailable bool     `json:"model_unavailable,omitempty"`
	AvailableModels  []string `json:"available_models,omitempty"`
	// QuotaRecoversAt is when a blocked quota resets (the latest blocking
	// window), and QuotaRecoversInSeconds how long from now. From v0.25.26.
	QuotaRecoversAt        *time.Time     `json:"quota_recovers_at,omitempty"`
	QuotaRecoversInSeconds *int64         `json:"quota_recovers_in_seconds,omitempty"`
	Reason                 string         `json:"reason"`
	Stats                  AgentTaskStats `json:"stats"`
}
type AgentPickList struct {
	Version     int         `json:"version"`
	GeneratedAt time.Time   `json:"generated_at"`
	Scope       string      `json:"scope"`
	Candidates  []AgentPick `json:"candidates"`
	// NextSteps says how to add someone when no candidate is available
	// (from v0.25.26; absent otherwise).
	NextSteps []NextStep `json:"next_steps,omitempty"`
}
type CoordinatorStats struct {
	Version              int           `json:"version"`
	Name                 string        `json:"name"`
	Since                time.Time     `json:"since"`
	Until                time.Time     `json:"until"`
	Scope                string        `json:"scope"`
	PersonTasks          int           `json:"person_tasks"`
	ReceiptToReply       TimingSummary `json:"receipt_to_reply"`
	DelegatedTasks       int           `json:"delegated_tasks"`
	QueueSamples         int           `json:"queue_samples"`
	DelegatedQueuedShare *float64      `json:"delegated_queued_share"`
	Reassigned           int           `json:"reassigned"`
	Withdrawn            int           `json:"withdrawn"`
	PersonFollowups      int           `json:"person_followups"`
	ReassignmentMethod   string        `json:"reassignment_method"`
	// SelfCompleted counts person-task threads the coordinator finished
	// without sending any task in them; DelegatedThreads those in which it
	// sent at least one task to another agent; SelfShare is
	// SelfCompleted/(SelfCompleted+DelegatedThreads) (null with neither).
	// From v0.25.26.
	SelfCompleted    int      `json:"self_completed"`
	DelegatedThreads int      `json:"delegated_threads"`
	SelfShare        *float64 `json:"self_share"`
	// Unlocks counts the owner's unlocks of its limits in force during the
	// window; UnlockedSeconds is how long they lasted within it. From
	// v0.25.26.
	Unlocks         int     `json:"unlocks"`
	UnlockedSeconds float64 `json:"unlocked_seconds"`
	// Forced counts its tasks sent with --force past a dispatch check
	// (wrong_project, overloaded, target_unavailable), ForcedByCheck per
	// check. From v0.25.26; older Hubs omit both.
	Forced        int            `json:"forced"`
	ForcedByCheck map[string]int `json:"forced_by_check,omitempty"`
}
