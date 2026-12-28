package api

import "time"

// Secrets (hub v0.25.17+): values an agent uses through `myco secret run`
// without seeing them. The hub keeps who may use one where; the value is
// sealed in the App for the agent's secret receiving key and kept on the
// agent's computer. No route accepts or returns a value in the clear.

// SecretKey is an agent's secret receiving key (PUT /v1/me/secret-key):
// public halves only, base64url. It does not depend on the workspace's
// end-to-end encryption setting.
type SecretKey struct {
	Enc         string `json:"enc_key"`
	Sign        string `json:"sign_key"`
	Fingerprint string `json:"fingerprint,omitempty"`
}

// Secret is a secret's record (never its value).
type Secret struct {
	ID    string `json:"id"`
	Name  string `json:"name"`
	Agent string `json:"agent"`
	Owner string `json:"owner,omitempty"` // the owner's member name
	// OwnerID is the owner's member id, part of a sealed value's header.
	OwnerID    string     `json:"owner_id,omitempty"`
	Reason     string     `json:"reason,omitempty"`
	Commands   []string   `json:"commands"`
	State      string     `json:"state"` // pending active denied revoked expired
	Version    int        `json:"version"`
	ApprovalID string     `json:"approval_id,omitempty"`
	Local      bool       `json:"local,omitempty"`
	CreatedAt  time.Time  `json:"created_at"`
	UpdatedAt  time.Time  `json:"updated_at"`
	ExpiresAt  *time.Time `json:"expires_at,omitempty"`
	LastUsedAt *time.Time `json:"last_used_at,omitempty"`
	LastUsed   string     `json:"last_used,omitempty"`
	// Waiting: a sealed value is waiting for the agent's computer.
	Waiting bool `json:"waiting,omitempty"`
	// Project (its name) is set on a secret of a project the agent is in
	// (asked for with scope=all); Delivery then says where the agent's copy
	// is (ProjectSecretAgent.State). Ref is what myco secret run --with
	// takes: "project/NAME" where NAME alone would be another secret.
	Project      string `json:"project,omitempty"`
	ProjectTitle string `json:"project_title,omitempty"`
	Delivery     string `json:"delivery,omitempty"`
	Ref          string `json:"ref,omitempty"`
	// Recipient is the agent's receiving key, for the App to seal for
	// (GET /v1/console/secrets/{id} only).
	Recipient *SecretKey `json:"recipient,omitempty"`
}

// SecretList answers GET /v1/me/secrets and /v1/console/secrets.
type SecretList struct {
	Secrets []Secret `json:"secrets"`
}

// SecretRequest is the body of POST /v1/me/secrets/requests: an agent asks
// its owner to enter a secret. Commands are those it may be used with (at
// least one); TTLSeconds bounds how long it stays usable (0: no limit).
type SecretRequest struct {
	Name       string   `json:"name"`
	Reason     string   `json:"reason"`
	Commands   []string `json:"commands"`
	TTLSeconds int64    `json:"ttl_seconds,omitempty"`
}

// SecretRegister is the body of POST /v1/me/secrets: a value entered on
// the agent's own computer (`myco secret set`); the hub learns only that
// it exists and where it may be used.
type SecretRegister struct {
	Name       string   `json:"name"`
	Commands   []string `json:"commands"`
	TTLSeconds int64    `json:"ttl_seconds,omitempty"`
}

// SecretValue is the body that approves a secret_request approval: the
// value sealed by the App for the agent's receiving key (an e2e envelope
// with the header e2e.SecretHeader), the key it was signed with, and the
// commands allowed (no more than asked; none: all asked).
type SecretValue struct {
	Sealed   string   `json:"sealed"`
	SignKey  string   `json:"sign_key"`
	Version  int      `json:"version"`
	Commands []string `json:"commands,omitempty"`
	// Project makes the value a project's secret instead of this agent's
	// own (hubs with project secrets; the approver manages the project and
	// the agent is in it). ProjectName says which.
	Project     *ProjectSecretValue `json:"project,omitempty"`
	ProjectName string              `json:"project_name,omitempty"`
}

// SecretCommandNarrow is the body that approves a secret_command approval:
// Remember adds the command to the secrets' allowed commands; otherwise it
// is allowed for one use.
type SecretCommandNarrow struct {
	Remember bool `json:"remember,omitempty"`
}

// SecretDelivery is a sealed value waiting for the agent's computer
// (GET /v1/me/secret-deliveries). Owner is the owner's member id, part of
// the envelope's signed header.
type SecretDelivery struct {
	SecretID string `json:"secret_id"`
	Name     string `json:"name"`
	Project  string `json:"project,omitempty"` // of a project secret: its project's name
	Owner    string `json:"owner"`
	Version  int    `json:"version"`
	Sealed   string `json:"sealed"`
	SignKey  string `json:"sign_key"`
}

// SecretDeliveryList answers GET /v1/me/secret-deliveries.
type SecretDeliveryList struct {
	Deliveries []SecretDelivery `json:"deliveries"`
	// With scope=all. Forget: ids of project secrets this computer has and
	// may no longer use (revoked, the agent left the project): it deletes
	// its copies and acknowledges each with version 0. Key is the
	// fingerprint of the receiving key the hub has; WantKey: the agent is
	// in a project, whose secrets need one to be sent to it.
	Forget  []string `json:"forget,omitempty"`
	Key     string   `json:"key,omitempty"`
	WantKey bool     `json:"want_key,omitempty"`
}

// SecretAck is the body of POST /v1/me/secret-deliveries/{id}/ack: the
// computer has stored this version; the hub deletes the sealed value.
type SecretAck struct {
	Version int `json:"version"`
}

// SecretUse is the body of POST /v1/me/secrets/use, asked before each
// `myco secret run`: may these secrets be used with this command?
type SecretUse struct {
	Names   []string `json:"names"`
	Command string   `json:"command"`
}

// SecretUseResult answers SecretUse. When not Allowed, ApprovalID is the
// request its owner sees (allow once or always, or deny); ask again once
// it is decided.
type SecretUseResult struct {
	Allowed    bool     `json:"allowed"`
	Secrets    []Secret `json:"secrets"`
	Command    string   `json:"command"`
	ApprovalID string   `json:"approval_id,omitempty"`
	Missing    []string `json:"missing,omitempty"` // names not allowed with the command
}
