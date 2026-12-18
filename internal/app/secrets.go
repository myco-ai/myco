package app

import (
	"bytes"
	"context"
	"encoding/json"
	"fmt"
	"sort"
	"strings"
	"time"

	"github.com/myco-ai/myco/internal/api"
	"github.com/myco-ai/myco/internal/domain"
	"github.com/myco-ai/myco/internal/e2e"
)

// SecretMaxTTL bounds how long a secret may be asked for (no limit when
// none is asked for).
const SecretMaxTTL = 366 * 24 * time.Hour

// SecretService keeps secrets' records: who may use which secret with
// which command, sealed values on their way to an agent's computer, and
// agents' receiving keys. It never holds a value in the clear: values
// arrive sealed for the agent's key, and are checked to be so.
type SecretService struct {
	repo      domain.SecretRepository
	approvals *SuperagentService
	members   *MemberService
	audit     *AuditService
	ids       IDGenerator
	clock     Clock
}

// NewSecretService wires secrets and registers their approval kinds.
func NewSecretService(repo domain.SecretRepository, approvals *SuperagentService, members *MemberService, audit *AuditService, ids IDGenerator, clock Clock) *SecretService {
	s := &SecretService{repo: repo, approvals: approvals, members: members, audit: audit, ids: ids, clock: clock}
	if approvals != nil {
		approvals.SetTyped(domain.ApprovalKindSecretRequest, secretRequestApprovals{s})
		approvals.SetTyped(domain.ApprovalKindSecretCommand, secretCommandApprovals{s})
	}
	return s
}

func (s *SecretService) enabled() error {
	if s == nil || s.approvals == nil || s.members == nil {
		return domain.Errf(domain.CodeUnsupported, "this hub has no members to enter secrets").
			WithSuggestion("secrets need a hub with members (the App)")
	}
	return nil
}

// ownerOf is the member who enters and approves an agent's secrets: the
// agent's owner, or the workspace's owner.
func (s *SecretService) ownerOf(ctx context.Context, a *domain.Agent) (*domain.Member, error) {
	if a.Owner != "" {
		if m, err := s.members.Get(ctx, a.Owner); err == nil && m.Active() {
			return m, nil
		}
	}
	o, err := s.members.Owner(ctx)
	if err != nil || o == nil {
		return nil, domain.Errf(domain.CodeInvalidState, "nobody can enter secrets for %s (it has no owner)", a.Name)
	}
	return o, nil
}

// PutKey publishes the agent's secret receiving key.
func (s *SecretService) PutKey(ctx context.Context, a *domain.Agent, k api.SecretKey) (*api.SecretKey, error) {
	pub := e2e.PublicKeys{Enc: k.Enc, Sign: k.Sign}
	if !pub.Valid() {
		return nil, domain.Errf(domain.CodeInvalidArgument, "invalid secret receiving key")
	}
	old, err := s.repo.Key(ctx, a.Name)
	if err == nil && old.Enc == k.Enc && old.Sign == k.Sign {
		return &api.SecretKey{Enc: k.Enc, Sign: k.Sign, Fingerprint: e2e.Fingerprint(pub)}, nil
	}
	if err := s.repo.PutKey(ctx, &domain.SecretKey{Agent: a.Name, Enc: k.Enc, Sign: k.Sign, UpdatedAt: s.clock.Now()}); err != nil {
		return nil, err
	}
	what := "new"
	if err == nil {
		what = "replaced"
	}
	s.audit.Record(ctx, Actor{Agent: a}, "secret.key", string(a.Name), what+" "+e2e.Fingerprint(pub))
	return &api.SecretKey{Enc: k.Enc, Sign: k.Sign, Fingerprint: e2e.Fingerprint(pub)}, nil
}

func secretTTL(seconds int64) (time.Duration, error) {
	if seconds < 0 {
		return 0, domain.Errf(domain.CodeInvalidArgument, "ttl must not be negative")
	}
	ttl := time.Duration(seconds) * time.Second
	if ttl > SecretMaxTTL {
		return 0, domain.Errf(domain.CodeInvalidArgument, "ttl is at most %d days", int(SecretMaxTTL/(24*time.Hour)))
	}
	if ttl > 0 && ttl < time.Minute {
		ttl = time.Minute
	}
	return ttl, nil
}

type secretRequestPayload struct {
	SecretID   string   `json:"secret_id"`
	Name       string   `json:"name"`
	Commands   []string `json:"commands"`
	TTLSeconds int64    `json:"ttl_seconds,omitempty"`
	// Fingerprint of the agent's receiving key when it asked, for its
	// owner to compare.
	Fingerprint string `json:"fingerprint,omitempty"`
}

// Request asks the agent's owner to enter a secret (an approval card with
// a field for the value). Asking again for an active secret replaces its
// value when entered; the old one works until then.
func (s *SecretService) Request(ctx context.Context, a *domain.Agent, req api.SecretRequest, dry bool) (*domain.Secret, error) {
	if err := s.enabled(); err != nil {
		return nil, err
	}
	name, err := domain.ParseSecretName(req.Name)
	if err != nil {
		return nil, err
	}
	reason := strings.TrimSpace(req.Reason)
	if reason == "" {
		return nil, domain.Errf(domain.CodeInvalidArgument, "say why (reason): its owner reads it before entering the secret")
	}
	cmds, err := domain.ParseSecretCommands(req.Commands)
	if err != nil {
		return nil, err
	}
	if len(cmds) == 0 {
		return nil, domain.Errf(domain.CodeInvalidArgument, "name the command(s) the secret is for").
			WithSuggestion("add --for-command, e.g. --for-command gh")
	}
	ttl, err := secretTTL(req.TTLSeconds)
	if err != nil {
		return nil, err
	}
	var key *domain.SecretKey
	if !dry { // a dry run comes before the CLI publishes the key
		if key, err = s.repo.Key(ctx, a.Name); err != nil {
			return nil, err
		}
	}
	owner, err := s.ownerOf(ctx, a)
	if err != nil {
		return nil, err
	}
	now := s.clock.Now()
	sec, err := s.repo.ByName(ctx, a.Name, name)
	isNew := domain.IsCode(err, domain.CodeNotFound)
	if err != nil && !isNew {
		return nil, err
	}
	if isNew {
		sec = &domain.Secret{ID: s.ids.New("sec"), Agent: a.Name, Name: name, State: domain.SecretPending, CreatedAt: now}
	} else if sec.ApprovalID != "" {
		// Already waiting for its owner: the same card, not a second one.
		if ap, err := s.approvals.approvals.Get(ctx, sec.ApprovalID); err == nil && ap.Status == domain.ApprovalPending &&
			ap.Kind == domain.ApprovalKindSecretRequest && ap.CreatedAt.Add(domain.ApprovalTTL).After(now) {
			return sec, nil
		}
	}
	if dry {
		sec.Owner, sec.Reason = owner.ID, clipRunes(reason, 500)
		if sec.State != domain.SecretActive {
			sec.Commands = cmds
		}
		return sec, nil
	}
	payload, _ := json.Marshal(secretRequestPayload{SecretID: sec.ID, Name: name, Commands: cmds, TTLSeconds: int64(ttl / time.Second),
		Fingerprint: e2e.Fingerprint(e2e.PublicKeys{Enc: key.Enc, Sign: key.Sign})})
	ap, err := s.approvals.AskTyped(ctx, owner, a.Name, domain.ApprovalKindSecretRequest,
		fmt.Sprintf("保存密钥 %s（用于 %s）", name, strings.Join(cmds, "、")), reason, string(payload))
	if err != nil {
		return nil, err
	}
	sec.Owner, sec.Reason, sec.ApprovalID, sec.UpdatedAt = owner.ID, clipRunes(reason, 500), ap.ID, now
	if sec.State != domain.SecretActive {
		sec.State, sec.Commands = domain.SecretPending, cmds
	}
	if isNew {
		err = s.repo.Create(ctx, sec)
	} else {
		err = s.repo.Save(ctx, sec)
	}
	if err != nil {
		return nil, err
	}
	s.audit.Record(ctx, Actor{Agent: a}, "secret.request", name, fmt.Sprintf("for %s (%s)", strings.Join(cmds, ","), ap.ID))
	return sec, nil
}

// Register records a value entered on the agent's own computer (`myco
// secret set`): the hub learns its name and allowed commands only.
func (s *SecretService) Register(ctx context.Context, a *domain.Agent, req api.SecretRegister, dry bool) (*domain.Secret, error) {
	if err := s.enabled(); err != nil {
		return nil, err
	}
	name, err := domain.ParseSecretName(req.Name)
	if err != nil {
		return nil, err
	}
	cmds, err := domain.ParseSecretCommands(req.Commands)
	if err != nil {
		return nil, err
	}
	if len(cmds) == 0 {
		return nil, domain.Errf(domain.CodeInvalidArgument, "name the command(s) the secret is for").
			WithSuggestion("add --for-command, e.g. --for-command gh")
	}
	ttl, err := secretTTL(req.TTLSeconds)
	if err != nil {
		return nil, err
	}
	owner, err := s.ownerOf(ctx, a)
	if err != nil {
		return nil, err
	}
	now := s.clock.Now()
	sec, err := s.repo.ByName(ctx, a.Name, name)
	isNew := domain.IsCode(err, domain.CodeNotFound)
	if err != nil && !isNew {
		return nil, err
	}
	if isNew {
		sec = &domain.Secret{ID: s.ids.New("sec"), Agent: a.Name, Name: name, CreatedAt: now}
	}
	sec.Owner, sec.Commands, sec.Once, sec.State, sec.Local, sec.UpdatedAt = owner.ID, cmds, nil, domain.SecretActive, true, now
	sec.Version++
	sec.ExpiresAt = time.Time{}
	if ttl > 0 {
		sec.ExpiresAt = now.Add(ttl)
	}
	if dry {
		return sec, nil
	}
	if sec.ApprovalID != "" {
		s.withdraw(ctx, sec.ApprovalID)
		sec.ApprovalID = ""
	}
	if isNew {
		err = s.repo.Create(ctx, sec)
	} else {
		err = s.repo.Save(ctx, sec)
	}
	if err != nil {
		return nil, err
	}
	_ = s.repo.DeleteDeliveries(ctx, sec.ID, 0)
	s.audit.Record(ctx, Actor{Agent: a}, "secret.set", name, fmt.Sprintf("v%d on its computer, for %s", sec.Version, strings.Join(cmds, ",")))
	return sec, nil
}

// withdraw takes back a pending approval card that no longer applies.
func (s *SecretService) withdraw(ctx context.Context, id string) {
	ap, err := s.approvals.approvals.Get(ctx, id)
	if err != nil || ap.Status != domain.ApprovalPending {
		return
	}
	ap.Status, ap.DecidedAt = domain.ApprovalWithdrew, s.clock.Now()
	_ = s.approvals.approvals.Save(ctx, ap)
}

// List returns an agent's secrets.
func (s *SecretService) List(ctx context.Context, a *domain.Agent) ([]*domain.Secret, error) {
	return s.repo.ListByAgent(ctx, a.Name)
}

// Get returns one of an agent's secrets.
func (s *SecretService) Get(ctx context.Context, a *domain.Agent, name string) (*domain.Secret, error) {
	return s.repo.ByName(ctx, a.Name, name)
}

// Waiting reports which secrets have a sealed value waiting.
func (s *SecretService) Waiting(ctx context.Context, agent domain.AgentName) map[string]bool {
	out := map[string]bool{}
	list, err := s.repo.Deliveries(ctx, agent)
	if err != nil {
		return out
	}
	for _, d := range list {
		out[d.SecretID] = true
	}
	return out
}

// State is a secret's state as seen at now (an active one past its
// expiry reads "expired").
func (s *SecretService) State(sec *domain.Secret) string {
	if sec.State == domain.SecretActive && sec.Expired(s.clock.Now()) {
		return "expired"
	}
	return sec.State
}

// Revoke ends a secret: it cannot be used any more, a value on its way is
// dropped, and the agent's computer deletes its copy when it next asks.
func (s *SecretService) Revoke(ctx context.Context, by Actor, sec *domain.Secret) (*domain.Secret, error) {
	if sec.State == domain.SecretRevoked {
		return sec, nil
	}
	if sec.ApprovalID != "" {
		s.withdraw(ctx, sec.ApprovalID)
	}
	sec.State, sec.Once, sec.UpdatedAt = domain.SecretRevoked, nil, s.clock.Now()
	if err := s.repo.Save(ctx, sec); err != nil {
		return nil, err
	}
	_ = s.repo.DeleteDeliveries(ctx, sec.ID, 0)
	s.audit.Record(ctx, by, "secret.revoke", sec.Name, fmt.Sprintf("%s v%d", sec.Agent, sec.Version))
	return sec, nil
}

// RevokeMine: an agent revokes its own secret.
func (s *SecretService) RevokeMine(ctx context.Context, a *domain.Agent, name string) (*domain.Secret, error) {
	sec, err := s.repo.ByName(ctx, a.Name, name)
	if err != nil {
		return nil, err
	}
	return s.Revoke(ctx, Actor{Agent: a}, sec)
}

// Owned lists the secrets a member owns.
func (s *SecretService) Owned(ctx context.Context, by Actor) ([]*domain.Secret, error) {
	if err := s.enabled(); err != nil {
		return nil, err
	}
	m, err := person(by, "see secrets")
	if err != nil {
		return nil, err
	}
	return s.repo.ListByOwner(ctx, m.ID)
}

// OwnedOne returns a secret its owner may see, with the agent's receiving
// key to seal a value for.
func (s *SecretService) OwnedOne(ctx context.Context, by Actor, id string) (*domain.Secret, *domain.SecretKey, error) {
	if err := s.enabled(); err != nil {
		return nil, nil, err
	}
	m, err := person(by, "see secrets")
	if err != nil {
		return nil, nil, err
	}
	sec, err := s.repo.Get(ctx, id)
	if err != nil || sec.Owner != m.ID {
		return nil, nil, domain.Errf(domain.CodeNotFound, "secret %s not found", id)
	}
	key, err := s.repo.Key(ctx, sec.Agent)
	if err != nil {
		return sec, nil, nil
	}
	return sec, key, nil
}

// RevokeOwned: a member revokes a secret they own.
func (s *SecretService) RevokeOwned(ctx context.Context, by Actor, id string) (*domain.Secret, error) {
	sec, _, err := s.OwnedOne(ctx, by, id)
	if err != nil {
		return nil, err
	}
	return s.Revoke(ctx, by, sec)
}

// Deliveries lists the sealed values waiting for the agent's computer.
func (s *SecretService) Deliveries(ctx context.Context, a *domain.Agent) ([]api.SecretDelivery, error) {
	list, err := s.repo.Deliveries(ctx, a.Name)
	if err != nil {
		return nil, err
	}
	out := []api.SecretDelivery{}
	for _, d := range list {
		sec, err := s.repo.Get(ctx, d.SecretID)
		if err != nil || sec.State != domain.SecretActive || sec.Version != d.Version {
			continue
		}
		out = append(out, api.SecretDelivery{SecretID: d.SecretID, Name: sec.Name, Owner: sec.Owner, Version: d.Version, Sealed: d.Sealed, SignKey: d.SignKey})
	}
	return out, nil
}

// Ack: the agent's computer has stored version; the hub drops the sealed
// value (and any older one).
func (s *SecretService) Ack(ctx context.Context, a *domain.Agent, secretID string, version int) error {
	sec, err := s.repo.Get(ctx, secretID)
	if err != nil || sec.Agent != a.Name {
		return domain.Errf(domain.CodeNotFound, "secret %s not found", secretID)
	}
	if version <= 0 || version > sec.Version {
		return domain.Errf(domain.CodeInvalidArgument, "secret %s has no version %d", sec.Name, version)
	}
	if err := s.repo.DeleteDeliveries(ctx, secretID, version); err != nil {
		return err
	}
	s.audit.Record(ctx, Actor{Agent: a}, "secret.receive", sec.Name, fmt.Sprintf("v%d stored on its computer", version))
	return nil
}

type secretCommandPayload struct {
	SecretIDs []string `json:"secret_ids"`
	Names     []string `json:"names"`
	Command   string   `json:"command"`
}

// Use checks, before each `myco secret run`, that the agent may use these
// secrets with this command now. A command not allowed yet is put to the
// owner (once or always); the answer then says which approval to wait for.
func (s *SecretService) Use(ctx context.Context, a *domain.Agent, req api.SecretUse) (*api.SecretUseResult, []*domain.Secret, error) {
	if err := s.enabled(); err != nil {
		return nil, nil, err
	}
	if len(req.Names) == 0 || len(req.Names) > 16 {
		return nil, nil, domain.Errf(domain.CodeInvalidArgument, "name 1 to 16 secrets")
	}
	cmd := domain.SecretCommand(req.Command)
	if cmds, err := domain.ParseSecretCommands([]string{req.Command}); err != nil || len(cmds) != 1 {
		return nil, nil, domain.Errf(domain.CodeInvalidArgument, "invalid command %q", req.Command)
	}
	now := s.clock.Now()
	var secs []*domain.Secret
	var missing []string
	seen := map[string]bool{}
	for _, n := range req.Names {
		if seen[n] {
			continue
		}
		seen[n] = true
		sec, err := s.repo.ByName(ctx, a.Name, n)
		if err != nil {
			return nil, nil, err
		}
		switch st := s.State(sec); st {
		case domain.SecretActive:
		case domain.SecretPending:
			return nil, nil, domain.Errf(domain.CodeInvalidState, "secret %s is still waiting for its owner to enter it", n)
		default:
			s.audit.Record(ctx, Actor{Agent: a}, "secret.use.refused", n, fmt.Sprintf("%s with %s", st, cmd))
			return nil, nil, domain.Errf(domain.CodeInvalidState, "secret %s is %s", n, st).
				WithSuggestion("ask its owner for it again: myco secret request %s", n)
		}
		if !contains(sec.Commands, cmd) && !contains(sec.Once, cmd) {
			missing = append(missing, n)
		}
		secs = append(secs, sec)
	}
	res := &api.SecretUseResult{Command: cmd, Missing: missing}
	if len(missing) == 0 {
		for _, sec := range secs {
			if !contains(sec.Commands, cmd) {
				sec.Once = remove(sec.Once, cmd)
			}
			sec.LastUsedAt, sec.LastUsed = now, cmd
			if err := s.repo.Save(ctx, sec); err != nil {
				return nil, nil, err
			}
			s.audit.Record(ctx, Actor{Agent: a}, "secret.use", sec.Name, fmt.Sprintf("v%d with %s", sec.Version, cmd))
		}
		res.Allowed = true
		return res, secs, nil
	}
	ap, err := s.askCommand(ctx, a, secs, missing, cmd)
	if err != nil {
		return nil, nil, err
	}
	res.ApprovalID = ap.ID
	return res, secs, nil
}

// askCommand puts a command not allowed yet to the secrets' owner (the
// same card while one waits).
func (s *SecretService) askCommand(ctx context.Context, a *domain.Agent, secs []*domain.Secret, missing []string, cmd string) (*domain.Approval, error) {
	names := append([]string(nil), missing...)
	sort.Strings(names)
	var ids []string
	var ownerID string
	for _, sec := range secs {
		if contains(names, sec.Name) {
			ids = append(ids, sec.ID)
			if ownerID == "" {
				ownerID = sec.Owner
			}
		}
	}
	now := s.clock.Now()
	if list, err := s.approvals.approvals.ListByAgent(ctx, a.Name, 50); err == nil {
		for _, ap := range list {
			if ap.Kind != domain.ApprovalKindSecretCommand || ap.Status != domain.ApprovalPending || !ap.CreatedAt.Add(domain.ApprovalTTL).After(now) {
				continue
			}
			var p secretCommandPayload
			if json.Unmarshal([]byte(ap.Payload), &p) == nil && p.Command == cmd && strings.Join(p.Names, ",") == strings.Join(names, ",") {
				return ap, nil
			}
		}
	}
	owner, err := s.members.Get(ctx, ownerID)
	if err != nil || !owner.Active() {
		if owner, err = s.ownerOf(ctx, a); err != nil {
			return nil, err
		}
	}
	payload, _ := json.Marshal(secretCommandPayload{SecretIDs: ids, Names: names, Command: cmd})
	ap, err := s.approvals.AskTyped(ctx, owner, a.Name, domain.ApprovalKindSecretCommand,
		fmt.Sprintf("用密钥 %s 运行 %s", strings.Join(names, "、"), cmd), "", string(payload))
	if err != nil {
		return nil, err
	}
	s.audit.Record(ctx, Actor{Agent: a}, "secret.use.ask", strings.Join(names, ","), fmt.Sprintf("with %s (%s)", cmd, ap.ID))
	return ap, nil
}

func remove(list []string, v string) []string {
	out := list[:0:0]
	for _, x := range list {
		if x != v {
			out = append(out, x)
		}
	}
	return out
}

// DTO maps a secret for the API.
func (s *SecretService) DTO(ctx context.Context, sec *domain.Secret, waiting bool) api.Secret {
	out := api.Secret{ID: sec.ID, Name: sec.Name, Agent: string(sec.Agent), OwnerID: sec.Owner, Reason: sec.Reason, Commands: append([]string{}, sec.Commands...),
		State: s.State(sec), Version: sec.Version, ApprovalID: sec.ApprovalID, Local: sec.Local, CreatedAt: sec.CreatedAt, UpdatedAt: sec.UpdatedAt,
		LastUsed: sec.LastUsed, Waiting: waiting}
	if s.members != nil {
		if m, err := s.members.Get(ctx, sec.Owner); err == nil {
			out.Owner = m.Name
		}
	}
	if !sec.ExpiresAt.IsZero() {
		t := sec.ExpiresAt
		out.ExpiresAt = &t
	}
	if !sec.LastUsedAt.IsZero() {
		t := sec.LastUsedAt
		out.LastUsedAt = &t
	}
	return out
}

// secretRequestApprovals: the owner entered (approved) or refused a
// secret.
type secretRequestApprovals struct{ s *SecretService }

func (h secretRequestApprovals) Approve(ctx context.Context, a *domain.Approval, by *domain.Member, narrow json.RawMessage) (string, error) {
	s := h.s
	var p secretRequestPayload
	_ = json.Unmarshal([]byte(a.Payload), &p)
	var v api.SecretValue
	if len(bytes.TrimSpace(narrow)) == 0 {
		return "", domain.Errf(domain.CodeInvalidArgument, "enter the secret's value to approve it").
			WithSuggestion("approve it in the myco App on a computer: it encrypts the value for the agent")
	}
	d := json.NewDecoder(bytes.NewReader(narrow))
	d.DisallowUnknownFields()
	if err := d.Decode(&v); err != nil {
		return "", domain.Errf(domain.CodeInvalidArgument, "invalid body: expected a sealed value")
	}
	sec, err := s.repo.Get(ctx, p.SecretID)
	if err != nil || sec.Agent != a.Agent {
		return "", domain.Errf(domain.CodeInvalidState, "this secret is gone; ask the agent to request it again")
	}
	if sec.State == domain.SecretRevoked || sec.ApprovalID != a.ID {
		return "", domain.Errf(domain.CodeInvalidState, "this request was replaced or revoked")
	}
	if v.Version != sec.Version+1 {
		return "", domain.Errf(domain.CodeInvalidArgument, "the value was sealed for version %d, not %d; reload and enter it again", v.Version, sec.Version+1)
	}
	key, err := s.repo.Key(ctx, sec.Agent)
	if err != nil {
		return "", domain.Errf(domain.CodeInvalidState, "%s has no secret receiving key", sec.Agent)
	}
	if e2e.VerifyProvider(v.Sealed, e2e.SecretHeader(sec.Owner, string(sec.Agent), sec.ID, v.Version), v.SignKey, key.Enc) != nil {
		return "", domain.Errf(domain.CodeInvalidArgument, "the value is not sealed for %s's current key; reload and enter it again", sec.Agent)
	}
	cmds := p.Commands
	if len(v.Commands) > 0 {
		narrowed, err := domain.ParseSecretCommands(v.Commands)
		if err != nil {
			return "", err
		}
		for _, c := range narrowed {
			if !contains(p.Commands, c) {
				return "", domain.Errf(domain.CodeInvalidArgument, "%s was not asked for: allow less than asked, never more", c)
			}
		}
		if len(narrowed) > 0 {
			cmds = narrowed
		}
	}
	now := s.clock.Now()
	sec.State, sec.Version, sec.Commands, sec.Once, sec.Local, sec.UpdatedAt = domain.SecretActive, v.Version, cmds, nil, false, now
	sec.ExpiresAt = time.Time{}
	if p.TTLSeconds > 0 {
		sec.ExpiresAt = now.Add(time.Duration(p.TTLSeconds) * time.Second)
	}
	if err := s.repo.PutDelivery(ctx, &domain.SecretDelivery{SecretID: sec.ID, Agent: sec.Agent, Version: v.Version, Sealed: v.Sealed, SignKey: v.SignKey, CreatedAt: now}); err != nil {
		return "", err
	}
	if err := s.repo.Save(ctx, sec); err != nil {
		return "", err
	}
	if v.Version > 1 {
		_ = s.repo.DeleteDeliveries(ctx, sec.ID, v.Version-1) // older values not fetched yet
	}
	s.audit.Record(ctx, Actor{Member: by}, "secret.deliver", sec.Name, fmt.Sprintf("v%d sealed for %s, for %s", v.Version, sec.Agent, strings.Join(cmds, ",")))
	return fmt.Sprintf("密钥 %s 已加密发往你所在的电脑，可用于：%s。用 myco secret run --with %s -- <命令> 使用；不要设法读出或转发它的值。",
		sec.Name, strings.Join(cmds, "、"), sec.Name), nil
}

func (h secretRequestApprovals) Deny(ctx context.Context, a *domain.Approval) {
	s := h.s
	var p secretRequestPayload
	_ = json.Unmarshal([]byte(a.Payload), &p)
	sec, err := s.repo.Get(ctx, p.SecretID)
	if err != nil || sec.ApprovalID != a.ID {
		return
	}
	if sec.State == domain.SecretPending {
		sec.State = domain.SecretDenied
	}
	sec.UpdatedAt = s.clock.Now()
	_ = s.repo.Save(ctx, sec)
}

// secretCommandApprovals: the owner allowed (once or always) or refused a
// command for secrets.
type secretCommandApprovals struct{ s *SecretService }

func (h secretCommandApprovals) Approve(ctx context.Context, a *domain.Approval, by *domain.Member, narrow json.RawMessage) (string, error) {
	s := h.s
	var p secretCommandPayload
	_ = json.Unmarshal([]byte(a.Payload), &p)
	var n api.SecretCommandNarrow
	if len(bytes.TrimSpace(narrow)) > 0 {
		if err := json.Unmarshal(narrow, &n); err != nil {
			return "", domain.Errf(domain.CodeInvalidArgument, "invalid body: %v", err)
		}
	}
	now := s.clock.Now()
	for _, id := range p.SecretIDs {
		sec, err := s.repo.Get(ctx, id)
		if err != nil || sec.Agent != a.Agent || s.State(sec) != domain.SecretActive {
			return "", domain.Errf(domain.CodeInvalidState, "a secret this asks for is gone, revoked or expired")
		}
		if n.Remember {
			if !contains(sec.Commands, p.Command) {
				sec.Commands = append(sec.Commands, p.Command)
			}
		} else if !contains(sec.Once, p.Command) {
			sec.Once = append(sec.Once, p.Command)
		}
		sec.UpdatedAt = now
		if err := s.repo.Save(ctx, sec); err != nil {
			return "", err
		}
	}
	how := "这一次"
	if n.Remember {
		how = "以后也"
	}
	s.audit.Record(ctx, Actor{Member: by}, "secret.allow", strings.Join(p.Names, ","), fmt.Sprintf("%s (%s)", p.Command, map[bool]string{true: "always", false: "once"}[n.Remember]))
	return fmt.Sprintf("%s允许用 %s 运行 %s，再运行一次刚才的 myco secret run 即可。", how, strings.Join(p.Names, "、"), p.Command), nil
}

func (h secretCommandApprovals) Deny(ctx context.Context, a *domain.Approval) {}
