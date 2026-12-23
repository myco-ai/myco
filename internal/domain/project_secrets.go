package domain

import (
	"context"
	"regexp"
	"time"
)

// A project secret is entered once by the project's owner and usable by the
// project's agents. The hub keeps one copy sealed for the owner's own
// devices (so their App can send it to an agent that joins later) and, for
// each agent, a copy sealed for its receiving key until its computer has
// fetched it. It can open neither.

// ApprovalKindProjectSecretRequest: an agent asks the project's owner to
// enter a secret for the whole project (payload {"secret_id", "project",
// "project_name", "project_title", "name", "commands"}); approving carries
// the sealed value (api.ProjectSecretValue). It is a kind of its own: Apps
// from before project secrets cannot seal it and must not try.
const ApprovalKindProjectSecretRequest = "project_secret_request"

// ProjectSecret is the hub's record of one: never its value.
type ProjectSecret struct {
	ID          string
	Project     string // project id
	Owner       string // member id: whose devices can open Sealed
	Name        string
	Reason      string
	Commands    []string // what every agent may use it with
	State       string   // as a Secret's
	Version     int
	ApprovalID  string
	RequestedBy AgentName // the agent that asked for it, if one did
	Sealed      string    // sealed for the owner's devices
	SignKey     string
	CreatedAt   time.Time
	UpdatedAt   time.Time
	ExpiresAt   time.Time // zero: never
}

// Expired reports whether s has passed its expiry at now.
func (s *ProjectSecret) Expired(now time.Time) bool {
	return !s.ExpiresAt.IsZero() && !now.Before(s.ExpiresAt)
}

// Usable reports whether s has a value that may be used at now.
func (s *ProjectSecret) Usable(now time.Time) bool {
	return s.State == SecretActive && !s.Expired(now)
}

// ProjectSecretGrant is one agent's part of a project secret.
type ProjectSecretGrant struct {
	SecretID string
	Agent    AgentName
	Key      string // the receiving key (X25519) the owner's App sealed for; "": not given to the agent
	Version  int    // the version Sealed holds
	Sealed   string // waiting for the agent's computer ("" once it has it)
	SignKey  string
	Received int      // the version the agent's computer has (0: none)
	Once     []string // commands allowed for one more use each

	LastUsedAt time.Time
	LastUsed   string
}

// ProjectSecretRepository stores project secrets and their agents' copies.
type ProjectSecretRepository interface {
	Create(ctx context.Context, s *ProjectSecret) error
	// Save updates a record, except its value and version (PutValue).
	Save(ctx context.Context, s *ProjectSecret) error
	Get(ctx context.Context, id string) (*ProjectSecret, error)
	ByName(ctx context.Context, project, name string) (*ProjectSecret, error)
	ListByProject(ctx context.Context, project string) ([]*ProjectSecret, error)
	// ListByOwner lists the active secrets a member's devices can open.
	ListByOwner(ctx context.Context, owner string) ([]*ProjectSecret, error)

	// PutValue stores s with a new value and the agents' copies, if its
	// stored version is still old (else a conflict); copies of older
	// values not fetched yet are dropped.
	PutValue(ctx context.Context, s *ProjectSecret, old int, copies []*ProjectSecretGrant) error
	// PutCopies stores agents' copies of version, and the owner's copy
	// sealed again when sealed is not "", if version is still current.
	PutCopies(ctx context.Context, id string, version int, sealed, signKey string, copies []*ProjectSecretGrant) error
	// Revoke ends a secret: no copy stays on the hub, no agent has it.
	Revoke(ctx context.Context, s *ProjectSecret) error

	Grants(ctx context.Context, id string) ([]*ProjectSecretGrant, error)
	GrantsOf(ctx context.Context, agent AgentName) ([]*ProjectSecretGrant, error)
	// Received records that the agent's computer has version (0: it
	// deleted its copy) and drops the sealed copy it fetched.
	Received(ctx context.Context, id string, agent AgentName, version int) error
	// AllowOnce lets agent use the secret with cmd one more time.
	AllowOnce(ctx context.Context, id string, agent AgentName, cmd string) error
	// Used records a use, spending cmd's one-time permission when once.
	Used(ctx context.Context, id string, agent AgentName, cmd string, once bool, at time.Time) error
}

var projectSecretID = regexp.MustCompile(`^psec_[a-z0-9]{8,40}$`)

// ParseProjectSecretID checks an id an App made (it is part of what it
// seals, so the App picks it).
func ParseProjectSecretID(id string) error {
	if !projectSecretID.MatchString(id) {
		return Errf(CodeInvalidArgument, "id must be psec_ and 8 to 40 lowercase letters or digits")
	}
	return nil
}
