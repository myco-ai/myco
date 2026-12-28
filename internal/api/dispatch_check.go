package api

// Dispatch check codes: the Hub holds back a project coordinator's task
// (POST /v1/messages, type task, with a project) for one of these, from
// v0.25.26. The sender may resend with force and a force_reason.
const (
	// DispatchWrongProject: the recipient does not work for the project.
	DispatchWrongProject = "wrong_project"
	// DispatchOverloaded: the recipient already has two or more tasks
	// queued or at work, and an idle member with the same skills exists.
	DispatchOverloaded = "overloaded"
	// DispatchTargetUnavailable: the recipient is offline or its quota is
	// used up, or its quota is unknown or over an hour old while a member
	// with the same skills and known quota is free.
	DispatchTargetUnavailable = "target_unavailable"
)

// DispatchCheck is the detail of a held-back task: api.Error.Dispatch.
type DispatchCheck struct {
	Check   string `json:"check"`
	Target  string `json:"target"`
	Project string `json:"project"`
	// TargetProjects are the projects the recipient works for that the
	// sender can see (wrong_project).
	TargetProjects []string `json:"target_projects,omitempty"`
	// Reasons are the facts behind the check: offline, away, quota_blocked,
	// quota_unknown, quota_stale, queue (open tasks), not_member, home.
	Reasons    []string            `json:"reasons"`
	Candidates []DispatchCandidate `json:"candidates"`
	NextSteps  []NextStep          `json:"next_steps,omitempty"`
}

// DispatchCandidate is a member that could take the task instead.
type DispatchCandidate struct {
	Name       string `json:"name"`
	Queued     int    `json:"queued"`
	InProgress int    `json:"in_progress"`
	// Quota: available, blocked or unknown (as agent pick); QuotaAgeSeconds
	// how old its numbers are, absent when it never reported any.
	Quota           string `json:"quota"`
	QuotaAgeSeconds *int64 `json:"quota_age_seconds,omitempty"`
	Model           string `json:"model,omitempty"`
	CLI             string `json:"cli,omitempty"`
	// Skills are the skills it shares with the recipient.
	Skills []string `json:"skills,omitempty"`
}

// NextStep is a suggested command, with its arguments filled in.
type NextStep struct {
	// Kind: send (to a candidate), force, add (the recipient to the
	// project), fork (copy a member), invite (a new cloud Claude Code agent).
	Kind    string `json:"kind"`
	Command string `json:"command"`
	Note    string `json:"note,omitempty"`
}
