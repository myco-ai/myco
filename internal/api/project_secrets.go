package api

import "time"

// Project secrets: entered once by the project's owner, usable by the
// project's agents. Agents see them through the /v1/me/secrets routes with
// ?scope=all (left out, those routes answer an agent's own secrets only, as
// older clients expect).

// ProjectSecretRequest is the body of POST /v1/me/project-secrets/requests:
// an agent asks its project's owner to enter a secret for the project. A
// project that has it answers with it, unless Replace asks for a new value.
type ProjectSecretRequest struct {
	Project    string   `json:"project"`
	Name       string   `json:"name"`
	Reason     string   `json:"reason"`
	Commands   []string `json:"commands"`
	TTLSeconds int64    `json:"ttl_seconds,omitempty"`
	Replace    bool     `json:"replace,omitempty"`
}

// Where an agent's copy of a project secret is (ProjectSecretAgent.State).
const (
	SecretCopyReceived = "received" // its computer has the current value
	SecretCopyWaiting  = "waiting"  // sealed; its computer has not fetched it yet
	SecretCopyToSend   = "to_send"  // the owner's App sends it when it is open
	SecretCopyNoKey    = "no_key"   // its computer has not made a receiving key yet
	SecretCopyConfirm  = "confirm"  // the owner decides: someone else's agent, or its key changed
)

// ProjectSecretAgent is an agent's part of a project secret.
type ProjectSecretAgent struct {
	Agent      string     `json:"agent"`
	State      string     `json:"state"`
	KeyChanged bool       `json:"key_changed,omitempty"` // confirm: another receiving key than the one it was sent for
	LastUsedAt *time.Time `json:"last_used_at,omitempty"`
	LastUsed   string     `json:"last_used,omitempty"`
}

// ProjectSecret is a project secret's record, for people.
type ProjectSecret struct {
	ID          string               `json:"id"`
	Project     string               `json:"project"` // name
	ProjectID   string               `json:"project_id"`
	Name        string               `json:"name"`
	Reason      string               `json:"reason,omitempty"`
	Commands    []string             `json:"commands"`
	State       string               `json:"state"` // pending active denied revoked expired
	Version     int                  `json:"version"`
	Owner       string               `json:"owner,omitempty"`
	OwnerID     string               `json:"owner_id"`
	ApprovalID  string               `json:"approval_id,omitempty"`
	RequestedBy string               `json:"requested_by,omitempty"`
	CreatedAt   time.Time            `json:"created_at"`
	UpdatedAt   time.Time            `json:"updated_at"`
	ExpiresAt   *time.Time           `json:"expires_at,omitempty"`
	Agents      []ProjectSecretAgent `json:"agents"`
	// Sealed is the owner's own copy (e2e.ProjectSecretHeader), for their
	// devices only.
	Sealed  string `json:"sealed,omitempty"`
	SignKey string `json:"sign_key,omitempty"`
}

// ProjectSecretMember is an agent of the project a value can be sealed for.
type ProjectSecretMember struct {
	Agent string `json:"agent"`
	Owner string `json:"owner,omitempty"` // member name
	Mine  bool   `json:"mine"`            // the project secrets' owner's own agent
	// Recipient is its receiving key (none: not made yet).
	Recipient *SecretKey `json:"recipient,omitempty"`
}

// ProjectSecretList answers GET /v1/projects/{name}/secrets. CanManage: the
// caller enters and changes them; other callers may only revoke.
type ProjectSecretList struct {
	ProjectID string                `json:"project_id"`
	OwnerID   string                `json:"owner_id"` // who enters them
	Owner     string                `json:"owner"`
	CanManage bool                  `json:"can_manage"`
	Secrets   []ProjectSecret       `json:"secrets"`
	Members   []ProjectSecretMember `json:"members"`
}

// ProjectSecretCopy is a value sealed for one agent's receiving key
// (e2e.SecretHeader).
type ProjectSecretCopy struct {
	Agent  string `json:"agent"`
	EncKey string `json:"enc_key"`
	Sealed string `json:"sealed"`
}

// ProjectSecretValue is a new value: the body of PUT
// /v1/projects/{name}/secrets/{secret}, and what approves a
// project_secret_request. Sealed is for the owner's devices; everything is
// signed by the device entering it (SignKey). Version is the secret's plus
// one (1 for a new one, whose ID the App makes: psec_...). Commands left out
// keep what was asked for or is set.
type ProjectSecretValue struct {
	ID         string              `json:"id"`
	Version    int                 `json:"version"`
	Sealed     string              `json:"sealed"`
	SignKey    string              `json:"sign_key"`
	Copies     []ProjectSecretCopy `json:"copies"`
	Commands   []string            `json:"commands,omitempty"`
	Reason     string              `json:"reason,omitempty"`
	TTLSeconds int64               `json:"ttl_seconds,omitempty"`
}

// ProjectSecretEdit is the body of PATCH /v1/projects/{name}/secrets/{secret}.
type ProjectSecretEdit struct {
	Commands *[]string `json:"commands,omitempty"`
	Reason   *string   `json:"reason,omitempty"`
}

// ProjectSecretCopies is the body of POST
// /v1/projects/{name}/secrets/{secret}/copies: the current value for more
// agents, and (Sealed) for the owner's devices as they are now.
type ProjectSecretCopies struct {
	Version int                 `json:"version"`
	SignKey string              `json:"sign_key"`
	Sealed  string              `json:"sealed,omitempty"`
	Copies  []ProjectSecretCopy `json:"copies"`
}

// ProjectSecretSend is a secret whose value the owner's App should seal
// again: for Members (they joined, or got a receiving key), or (Rewrap) for
// the owner's devices, which changed.
type ProjectSecretSend struct {
	Secret  ProjectSecret         `json:"secret"`
	Members []ProjectSecretMember `json:"members"`
	Rewrap  bool                  `json:"rewrap,omitempty"`
}

// ProjectSecretSends answers GET /v1/console/project-secret-sends.
type ProjectSecretSends struct {
	Sends []ProjectSecretSend `json:"sends"`
}
