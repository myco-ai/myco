package api

import "time"

// Roster is everything a coordinator weighs when handing out work, one row
// per member (GET /v1/roster, from v0.25.15): what it does, where it runs,
// with what, how far it may go, its quota and how busy it is. Apps show it
// as the project's member view; `myco project roster` and `myco agent
// roster` print it.
type Roster struct {
	Version     int       `json:"version"`
	GeneratedAt time.Time `json:"generated_at"`
	// Project is set for a project's roster; empty for every agent the
	// caller can see.
	Project string         `json:"project,omitempty"`
	Members []RosterMember `json:"members"`
	// Pools are the quota pools of two or more members: agents that use
	// one subscription account (several Codex sessions on one ChatGPT
	// account), whose remaining quota is one number for all of them.
	Pools []QuotaPool `json:"pools"`
}

// RosterMember is one row of a Roster.
type RosterMember struct {
	Name        string `json:"name"`
	DisplayName string `json:"display_name,omitempty"`
	// Kind: agent, human, machine or shell (exec and shell nodes).
	Kind string `json:"kind"`
	// Role and Note are its role and what it does in the project
	// (project rosters only).
	Role         string   `json:"role,omitempty"`
	Note         string   `json:"note,omitempty"`
	Group        string   `json:"group,omitempty"`
	Description  string   `json:"description,omitempty"`
	Capabilities []string `json:"capabilities,omitempty"`
	Labels       []string `json:"labels,omitempty"`

	// Projects are the projects it is a member of that the caller can see
	// (names, earliest joined first). HomeProject is the one it works for:
	// its only project, or the one its home_project=<name> label names;
	// empty when that cannot be told. External: it does not work for the
	// project this roster is read for (the ?project, else the calling
	// agent's own projects); agent pick leaves it out unless asked. All
	// three are absent from Hubs before v0.25.26.
	Projects    []string `json:"projects,omitempty"`
	HomeProject string   `json:"home_project,omitempty"`
	External    bool     `json:"external,omitempty"`

	// Where it runs: a machine (ID and name), or an environment such as
	// claude.ai for a cloud session.
	MachineID   string `json:"machine_id,omitempty"`
	Machine     string `json:"machine,omitempty"`
	Environment string `json:"environment,omitempty"`

	CLI    string `json:"cli,omitempty"`
	Model  string `json:"model,omitempty"`
	Effort string `json:"effort,omitempty"`
	// Provider is who actually serves its model: anthropic, openai, or a
	// third party's host name (never a key, path or port); absent when its
	// runner predates reporting it. ThirdParty and ProviderLabel ("claude →
	// api.deepseek.com") flag a CLI that does not reach its own vendor;
	// Models are the models known there (third parties). From v0.25.26.
	Provider      string   `json:"provider,omitempty"`
	ThirdParty    bool     `json:"third_party,omitempty"`
	ProviderLabel string   `json:"provider_label,omitempty"`
	Models        []string `json:"models,omitempty"`
	// Access is what it runs with now; MaxAccess the most its machine lets
	// its owner give it (empty when its runner predates reporting it).
	Access    string `json:"access,omitempty"`
	MaxAccess string `json:"max_access,omitempty"`

	// State: working, pending, idle or offline. Away says why an offline
	// runner went away (updating, stopped). Updating is omitted after its restart lease expires.
	State  string `json:"state"`
	Online bool   `json:"online"`
	Away   string `json:"away,omitempty"`
	// Load: tasks queued for it, at work, on hold, open without life
	// (stale), and all of them together (OpenTasks).
	Queued     int `json:"queued"`
	InProgress int `json:"in_progress"`
	Held       int `json:"held"`
	Stale      int `json:"stale"`
	OpenTasks  int `json:"open_tasks"`

	Quota RosterQuota `json:"quota"`
}

// RosterQuota is a member's quota as a coordinator reads it.
type RosterQuota struct {
	// Availability: available, blocked or unknown (as agent pick), or
	// not_applicable for a person, shell or machine node. Unknown is never
	// taken as full.
	Availability string `json:"availability"`
	// Visible is false when the caller may not see this account's numbers
	// (another member's paid account): Availability is then unknown. When
	// true and At is absent, it never reported any.
	Visible bool `json:"visible"`
	// At is when the numbers were last read; AgeSeconds how long ago (set
	// whenever At is, also when they are too old to count: "unknown for N
	// hours"). Both absent when it never reported any.
	At         *time.Time `json:"at,omitempty"`
	AgeSeconds *int64     `json:"age_seconds,omitempty"`
	Status     string     `json:"status,omitempty"`
	Plan       string     `json:"plan,omitempty"`
	// Remaining is the share left of its tightest current window (0..1),
	// absent when unknown.
	Remaining *float64      `json:"remaining,omitempty"`
	Windows   []QuotaWindow `json:"windows,omitempty"`
	// RecoversAt, for a blocked quota, is when it resets: the latest
	// reset among the windows that block it. From v0.25.26.
	RecoversAt *time.Time `json:"recovers_at,omitempty"`
	// Pool is the opaque id of the quota pool it shares with other members
	// (see Roster.Pools); absent when it has its own account or it cannot
	// be told. The id says nothing about the account itself.
	Pool string `json:"pool,omitempty"`
}

// QuotaPool is one subscription account several members use.
type QuotaPool struct {
	ID       string   `json:"id"`
	Provider string   `json:"provider,omitempty"`
	Plan     string   `json:"plan,omitempty"`
	Members  []string `json:"members"`
	// The pool's quota: its newest reading among the members.
	Availability string        `json:"availability"`
	At           *time.Time    `json:"at,omitempty"`
	AgeSeconds   *int64        `json:"age_seconds,omitempty"`
	Remaining    *float64      `json:"remaining,omitempty"`
	Windows      []QuotaWindow `json:"windows,omitempty"`
}
