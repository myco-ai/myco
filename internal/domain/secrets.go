package domain

import (
	"context"
	"path"
	"regexp"
	"strings"
	"time"
)

// A secret is a value (an API key, a token) an agent may use without ever
// seeing it: its owner types it into the App, which seals it for the
// agent's secret receiving key; the hub keeps only who may use it where
// and, until the agent's computer fetches it, the sealed value it cannot
// open. The value lives on that computer; each use is checked here first.

// Secret states.
const (
	SecretPending = "pending" // asked for; waiting for its owner to enter it
	SecretActive  = "active"
	SecretDenied  = "denied"
	SecretRevoked = "revoked"
)

// Approval kinds for secrets.
const (
	// ApprovalKindSecretRequest: an agent asks its owner to enter a secret
	// (payload {"secret_id", "name", "commands"}); approving carries the
	// sealed value (api.SecretValue).
	ApprovalKindSecretRequest = "secret_request"
	// ApprovalKindSecretCommand: an agent wants to use secrets with a
	// command they were not allowed for (payload {"secret_ids", "names",
	// "command"}); approving allows it once, or for good
	// (api.SecretCommandNarrow).
	ApprovalKindSecretCommand = "secret_command"
)

// SecretValueType is the e2e header type of a sealed secret value.
const SecretValueType = "secret.value"

// Secret is the hub's record of one: never its value.
type Secret struct {
	ID         string
	Agent      AgentName // the agent it is for (sealed for its receiving key)
	Owner      string    // member id: who enters, revokes and approves it
	Name       string
	Reason     string
	Commands   []string // the commands it may be used with
	Once       []string // commands allowed for one more use each
	State      string
	Version    int // bumped each time a new value is entered
	ApprovalID string
	Local      bool // entered on the agent's computer (myco secret set), not through the App
	CreatedAt  time.Time
	UpdatedAt  time.Time
	ExpiresAt  time.Time // zero: never
	LastUsedAt time.Time
	LastUsed   string // the command it was last used with
}

// Expired reports whether s has passed its expiry at now.
func (s *Secret) Expired(now time.Time) bool {
	return !s.ExpiresAt.IsZero() && !now.Before(s.ExpiresAt)
}

// SecretDelivery is a sealed value waiting for the agent's computer.
type SecretDelivery struct {
	SecretID  string
	Agent     AgentName
	Version   int
	Sealed    string // an e2e envelope only the agent's receiving key opens
	SignKey   string // the key it was signed with (base64url Ed25519)
	CreatedAt time.Time
}

// SecretKey is an agent's secret receiving key (public halves).
type SecretKey struct {
	Agent     AgentName
	Enc       string
	Sign      string
	UpdatedAt time.Time
}

// SecretRepository stores secrets, their pending deliveries and agents'
// receiving keys.
type SecretRepository interface {
	Create(ctx context.Context, s *Secret) error
	Save(ctx context.Context, s *Secret) error
	Get(ctx context.Context, id string) (*Secret, error)
	ByName(ctx context.Context, agent AgentName, name string) (*Secret, error)
	ListByAgent(ctx context.Context, agent AgentName) ([]*Secret, error)
	ListByOwner(ctx context.Context, owner string) ([]*Secret, error)

	PutDelivery(ctx context.Context, d *SecretDelivery) error
	Deliveries(ctx context.Context, agent AgentName) ([]*SecretDelivery, error)
	// DeleteDeliveries drops a secret's deliveries up to version (all
	// when version is 0).
	DeleteDeliveries(ctx context.Context, secretID string, version int) error

	PutKey(ctx context.Context, k *SecretKey) error
	Key(ctx context.Context, agent AgentName) (*SecretKey, error)
}

var secretNamePattern = regexp.MustCompile(`^[A-Za-z_][A-Za-z0-9_.-]{0,63}$`)

// ParseSecretName checks a secret's name.
func ParseSecretName(s string) (string, error) {
	s = strings.TrimSpace(s)
	if !secretNamePattern.MatchString(s) {
		return "", Errf(CodeInvalidArgument, "invalid secret name %q", s).
			WithSuggestion("use letters, digits, _ . - (up to 64), starting with a letter or _, e.g. GITHUB_TOKEN")
	}
	return s, nil
}

var commandPattern = regexp.MustCompile(`^[A-Za-z0-9_.+-]{1,64}$`)

// SecretCommand is the name a command is allowed by: its file's base name,
// lower case, without a Windows program extension ("C:\\bin\\GH.exe" → "gh").
func SecretCommand(cmd string) string {
	cmd = strings.TrimSpace(strings.ReplaceAll(cmd, `\`, "/"))
	cmd = strings.ToLower(path.Base(cmd))
	for _, ext := range []string{".exe", ".cmd", ".bat", ".com", ".ps1"} {
		cmd = strings.TrimSuffix(cmd, ext)
	}
	return cmd
}

// ParseSecretCommands normalizes and checks a list of allowed commands.
func ParseSecretCommands(list []string) ([]string, error) {
	out := []string{}
	seen := map[string]bool{}
	for _, c := range list {
		n := SecretCommand(c)
		if n == "" || n == "." || n == "/" {
			continue
		}
		if !commandPattern.MatchString(n) {
			return nil, Errf(CodeInvalidArgument, "invalid command %q", c).
				WithSuggestion("name a program, such as gh or curl")
		}
		if !seen[n] {
			seen[n] = true
			out = append(out, n)
		}
	}
	if len(out) > 32 {
		return nil, Errf(CodeInvalidArgument, "too many commands (at most 32)")
	}
	return out, nil
}
