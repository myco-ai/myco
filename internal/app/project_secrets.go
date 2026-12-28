package app

import (
	"bytes"
	"context"
	"encoding/json"
	"fmt"
	"slices"
	"strings"
	"time"

	"github.com/myco-ai/myco/internal/api"
	"github.com/myco-ai/myco/internal/domain"
	"github.com/myco-ai/myco/internal/e2e"
)

// MaxProjectSecrets bounds a project's secrets.
const MaxProjectSecrets = 100

// SetProjects enables project secrets: entered once by the project's owner,
// used by its agents. The owner's devices (keys) keep a sealed copy, so
// their App can send it to agents that join later.
func (s *SecretService) SetProjects(repo domain.ProjectSecretRepository, projects *ProjectService, devices *E2EService) {
	s.shared, s.projects, s.devices = repo, projects, devices
	if s.approvals != nil {
		s.approvals.SetTyped(domain.ApprovalKindProjectSecretRequest, projectSecretApprovals{s})
	}
}

func (s *SecretService) projectsEnabled() error {
	if err := s.enabled(); err != nil {
		return err
	}
	if s.shared == nil || s.projects == nil || s.devices == nil {
		return domain.Errf(domain.CodeUnsupported, "this hub has no project secrets")
	}
	return nil
}

// projectKeeper is the member who enters a project's secrets: its owner, or
// the workspace's owner when it has none (or they left).
func (s *SecretService) projectKeeper(ctx context.Context, p *domain.Project) (*domain.Member, error) {
	if p.Owner != "" {
		if m, err := s.members.Get(ctx, p.Owner); err == nil && m.Active() {
			return m, nil
		}
	}
	o, err := s.members.Owner(ctx)
	if err != nil || o == nil {
		return nil, domain.Errf(domain.CodeInvalidState, "nobody can enter secrets for project %s (it has no owner)", p.Name)
	}
	return o, nil
}

// sharedSecret is a project secret as one of its agents sees it.
type sharedSecret struct {
	sec     *domain.ProjectSecret
	project *domain.Project
	grant   *domain.ProjectSecretGrant // nil: nothing sent yet
}

// sharedOf lists the secrets of the projects agent is in (not archived),
// in the order of their projects' names.
func (s *SecretService) sharedOf(ctx context.Context, agent domain.AgentName) ([]sharedSecret, error) {
	if s.projectsEnabled() != nil {
		return nil, nil
	}
	_, byID, err := s.projects.Of(ctx, agent)
	if err != nil || len(byID) == 0 {
		return nil, err
	}
	grants, err := s.shared.GrantsOf(ctx, agent)
	if err != nil {
		return nil, err
	}
	of := map[string]*domain.ProjectSecretGrant{}
	for _, g := range grants {
		of[g.SecretID] = g
	}
	var out []sharedSecret
	for _, p := range byID {
		if p.Archived {
			continue
		}
		list, err := s.shared.ListByProject(ctx, p.ID)
		if err != nil {
			return nil, err
		}
		for _, sec := range list {
			out = append(out, sharedSecret{sec: sec, project: p, grant: of[sec.ID]})
		}
	}
	slices.SortFunc(out, func(a, b sharedSecret) int {
		if c := strings.Compare(a.project.Name, b.project.Name); c != 0 {
			return c
		}
		return strings.Compare(a.sec.Name, b.sec.Name)
	})
	return out, nil
}

// keepersAgent reports whether agent is the keeper's own: their App sends
// it values by itself. Anyone else's agent takes their word first, since a
// project the team sees may be joined by agents its owner never chose.
func (s *SecretService) keepersAgent(a *domain.Agent, keeper *domain.Member) bool {
	return a.Owner == keeper.ID || (a.Owner == "" && keeper.Role == domain.RoleOwner)
}

// copyState says where an agent's copy of sec is. key is its receiving key
// now (nil: none), mine whether it is the keeper's own agent.
func copyState(sec *domain.ProjectSecret, g *domain.ProjectSecretGrant, key *domain.SecretKey, mine bool) (state string, keyChanged bool) {
	switch {
	case key == nil:
		return api.SecretCopyNoKey, false
	case g == nil || g.Key == "":
		if mine {
			return api.SecretCopyToSend, false
		}
		return api.SecretCopyConfirm, false
	case g.Key != key.Enc:
		return api.SecretCopyConfirm, true
	case g.Received == sec.Version:
		return api.SecretCopyReceived, false
	case g.Sealed != "" && g.Version == sec.Version:
		return api.SecretCopyWaiting, false
	}
	return api.SecretCopyToSend, false
}

func (s *SecretService) keyOf(ctx context.Context, agent domain.AgentName) *domain.SecretKey {
	k, err := s.repo.Key(ctx, agent)
	if err != nil {
		return nil
	}
	return k
}

func (s *SecretService) sharedState(sec *domain.ProjectSecret) string {
	if sec.State == domain.SecretActive && sec.Expired(s.clock.Now()) {
		return "expired"
	}
	return sec.State
}

// sharedDTO is a project secret as one of its agents sees it.
func (s *SecretService) sharedDTO(ctx context.Context, a *domain.Agent, v sharedSecret) api.Secret {
	sec := v.sec
	out := api.Secret{ID: sec.ID, Name: sec.Name, Agent: string(a.Name), OwnerID: sec.Owner, Reason: sec.Reason, Commands: append([]string{}, sec.Commands...),
		State: s.sharedState(sec), Version: sec.Version, ApprovalID: sec.ApprovalID, CreatedAt: sec.CreatedAt, UpdatedAt: sec.UpdatedAt,
		Project: v.project.Name, ProjectTitle: v.project.Title, Ref: v.project.Name + "/" + sec.Name}
	if m, err := s.members.Get(ctx, sec.Owner); err == nil {
		out.Owner = m.Name
	}
	if !sec.ExpiresAt.IsZero() {
		t := sec.ExpiresAt
		out.ExpiresAt = &t
	}
	if g := v.grant; g != nil && !g.LastUsedAt.IsZero() {
		t := g.LastUsedAt
		out.LastUsedAt, out.LastUsed = &t, g.LastUsed
	}
	if out.State == domain.SecretActive {
		if keeper, err := s.projectKeeper(ctx, v.project); err == nil {
			out.Delivery, _ = copyState(sec, v.grant, s.keyOf(ctx, a.Name), s.keepersAgent(a, keeper))
			out.Waiting = out.Delivery == api.SecretCopyWaiting
		}
	}
	return out
}

// Shared lists the project secrets an agent may use or is waiting for.
func (s *SecretService) Shared(ctx context.Context, a *domain.Agent) ([]api.Secret, error) {
	list, err := s.sharedOf(ctx, a.Name)
	if err != nil {
		return nil, err
	}
	out := []api.Secret{}
	for _, v := range list {
		if v.sec.State == domain.SecretActive || v.sec.State == domain.SecretPending {
			out = append(out, s.sharedDTO(ctx, a, v))
		}
	}
	return out, nil
}

// resolveShared finds the project secret ref names: "project/NAME", or
// "NAME" when one project the agent is in has it. usable leaves out those
// that cannot be used now. Not found is (nil, nil).
func (s *SecretService) resolveShared(ctx context.Context, a *domain.Agent, ref string, usable bool) (*sharedSecret, error) {
	project, name, qualified := strings.Cut(ref, "/")
	if !qualified {
		name = ref
	}
	list, err := s.sharedOf(ctx, a.Name)
	if err != nil {
		return nil, err
	}
	var found []sharedSecret
	for _, v := range list {
		if v.sec.Name != name || (qualified && v.project.Name != project) || (usable && !v.sec.Usable(s.clock.Now())) {
			continue
		}
		found = append(found, v)
	}
	if len(found) > 1 {
		var refs []string
		for _, v := range found {
			refs = append(refs, v.project.Name+"/"+v.sec.Name)
		}
		return nil, domain.Errf(domain.CodeConflict, "more than one of your projects has a secret %s", name).
			WithSuggestion("say which: --with %s", strings.Join(refs, " or --with "))
	}
	if len(found) == 0 {
		return nil, nil
	}
	return &found[0], nil
}

// GetAny is Get, with the secrets of the agent's projects: its own wins
// while it is usable (as in Use).
func (s *SecretService) GetAny(ctx context.Context, a *domain.Agent, ref string) (*domain.Secret, *api.Secret, error) {
	var own *domain.Secret
	var ownErr error = domain.Errf(domain.CodeNotFound, "secret %s not found", ref)
	if !strings.Contains(ref, "/") {
		own, ownErr = s.repo.ByName(ctx, a.Name, ref)
		if ownErr == nil && s.State(own) == domain.SecretActive {
			return own, nil, nil
		}
	}
	for _, usable := range []bool{true, false} {
		v, err := s.resolveShared(ctx, a, ref, usable)
		if err != nil {
			return nil, nil, err
		}
		if v != nil {
			d := s.sharedDTO(ctx, a, *v)
			return nil, &d, nil
		}
		if own != nil {
			break
		}
	}
	return own, nil, ownErr
}

// Offered is the project secret an agent can use instead of asking its
// owner for name again (nil: none, or it has its own).
func (s *SecretService) Offered(ctx context.Context, a *domain.Agent, name string) (*api.Secret, error) {
	if own, err := s.repo.ByName(ctx, a.Name, name); err == nil && s.State(own) == domain.SecretActive {
		return nil, nil
	}
	list, err := s.sharedOf(ctx, a.Name)
	if err != nil {
		return nil, err
	}
	for _, v := range list {
		if v.sec.Name == name && v.sec.Usable(s.clock.Now()) {
			d := s.sharedDTO(ctx, a, v)
			return &d, nil
		}
	}
	return nil, nil
}

type projectSecretPayload struct {
	SecretID     string   `json:"secret_id"`
	Project      string   `json:"project"` // id
	ProjectName  string   `json:"project_name"`
	ProjectTitle string   `json:"project_title,omitempty"`
	Name         string   `json:"name"`
	Commands     []string `json:"commands"`
	TTLSeconds   int64    `json:"ttl_seconds,omitempty"`
	Replace      bool     `json:"replace,omitempty"`
}

func projectLabel(p *domain.Project) string {
	if p.Title != "" {
		return p.Title
	}
	return p.Name
}

// RequestShared asks a project's owner to enter a secret for the whole
// project. One it already has is answered as it is, unless the agent asks
// for a new value; one that waits keeps its one card, whoever asks.
func (s *SecretService) RequestShared(ctx context.Context, a *domain.Agent, req api.ProjectSecretRequest, dry bool) (*api.Secret, error) {
	if err := s.projectsEnabled(); err != nil {
		return nil, err
	}
	name, err := domain.ParseSecretName(req.Name)
	if err != nil {
		return nil, err
	}
	reason := strings.TrimSpace(req.Reason)
	if reason == "" {
		return nil, domain.Errf(domain.CodeInvalidArgument, "say why (reason): the project's owner reads it before entering the secret")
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
	view, err := s.projects.Get(ctx, Actor{Agent: a}, req.Project)
	if err != nil {
		return nil, err
	}
	p := view.Project
	if view.member(a.Name) == nil {
		return nil, domain.Errf(domain.CodePermissionDenied, "%s is not in project %s", a.Name, p.Name)
	}
	if p.Archived {
		return nil, domain.Errf(domain.CodeInvalidState, "project %s is archived", p.Name)
	}
	keeper, err := s.projectKeeper(ctx, p)
	if err != nil {
		return nil, err
	}
	now := s.clock.Now()
	sec, err := s.shared.ByName(ctx, p.ID, name)
	isNew := domain.IsCode(err, domain.CodeNotFound)
	if err != nil && !isNew {
		return nil, err
	}
	answer := func() (*api.Secret, error) {
		v := sharedSecret{sec: sec, project: p}
		if grants, err := s.shared.GrantsOf(ctx, a.Name); err == nil {
			for _, g := range grants {
				if g.SecretID == sec.ID {
					v.grant = g
				}
			}
		}
		d := s.sharedDTO(ctx, a, v)
		return &d, nil
	}
	if isNew {
		if err := s.roomFor(ctx, p); err != nil {
			return nil, err
		}
		sec = &domain.ProjectSecret{ID: s.newSharedID(), Project: p.ID, Owner: keeper.ID, Name: name, State: domain.SecretPending, CreatedAt: now}
	} else {
		if sec.ApprovalID != "" {
			if ap, err := s.approvals.approvals.Get(ctx, sec.ApprovalID); err == nil && ap.Status == domain.ApprovalPending &&
				ap.CreatedAt.Add(domain.ApprovalTTL).After(now) {
				return answer()
			}
		}
		if sec.Usable(now) && !req.Replace {
			return answer()
		}
	}
	active := sec.State == domain.SecretActive
	sec.Reason, sec.RequestedBy, sec.UpdatedAt = clipRunes(reason, 500), a.Name, now
	if !active {
		sec.State, sec.Commands = domain.SecretPending, cmds
	}
	if dry {
		return answer()
	}
	payload, _ := json.Marshal(projectSecretPayload{SecretID: sec.ID, Project: p.ID, ProjectName: p.Name, ProjectTitle: p.Title, Name: name,
		Commands: cmds, TTLSeconds: int64(ttl / time.Second), Replace: active})
	ap, err := s.approvals.AskTyped(ctx, keeper, a.Name, domain.ApprovalKindProjectSecretRequest,
		fmt.Sprintf("为项目「%s」保存密钥 %s（用于 %s）", projectLabel(p), name, strings.Join(cmds, "、")), reason, string(payload))
	if err != nil {
		return nil, err
	}
	sec.ApprovalID = ap.ID
	if isNew {
		err = s.shared.Create(ctx, sec)
	} else {
		err = s.shared.Save(ctx, sec)
	}
	if err != nil {
		s.withdraw(ctx, ap.ID)
		return nil, err
	}
	s.audit.Record(ctx, Actor{Agent: a}, "secret.project.request", name, fmt.Sprintf("project %s, for %s (%s)", p.Name, strings.Join(cmds, ","), ap.ID))
	return answer()
}

func (s *SecretService) newSharedID() string {
	return "psec_" + strings.ToLower(strings.TrimPrefix(s.ids.New("psec"), "psec_"))
}

func (s *SecretService) roomFor(ctx context.Context, p *domain.Project) error {
	list, err := s.shared.ListByProject(ctx, p.ID)
	if err != nil {
		return err
	}
	if len(list) >= MaxProjectSecrets {
		return domain.Errf(domain.CodeInvalidArgument, "project %s has %d secrets already, the most it can have", p.Name, len(list))
	}
	return nil
}

// projectSecretsOf is the project name as a person may handle its secrets:
// its keeper enters and changes them, the hub's managers may revoke them,
// nobody else sees them.
func (s *SecretService) projectSecretsOf(ctx context.Context, by Actor, name string) (v *ProjectView, keeper *domain.Member, keeps bool, err error) {
	if err := s.projectsEnabled(); err != nil {
		return nil, nil, false, err
	}
	if by.Agent != nil || by.Via != nil {
		return nil, nil, false, domain.Errf(domain.CodePermissionDenied, "an agent cannot manage a project's secrets; it asks for one with myco secret request NAME --project %s", name)
	}
	if v, err = s.projects.Get(ctx, by, name); err != nil {
		return nil, nil, false, err
	}
	if keeper, err = s.projectKeeper(ctx, v.Project); err != nil {
		return nil, nil, false, err
	}
	keeps = by.Member != nil && by.Member.ID == keeper.ID
	if !keeps && !by.Manages() {
		return nil, nil, false, domain.Errf(domain.CodePermissionDenied, "only the project's owner manages its secrets")
	}
	return v, keeper, keeps, nil
}

func (s *SecretService) kept(ctx context.Context, by Actor, name string) (*ProjectView, *domain.Member, error) {
	v, keeper, keeps, err := s.projectSecretsOf(ctx, by, name)
	if err != nil {
		return nil, nil, err
	}
	if !keeps {
		return nil, nil, domain.Errf(domain.CodePermissionDenied, "only %s, who owns project %s, enters its secrets", keeper.Name, v.Project.Name)
	}
	return v, keeper, nil
}

// memberAgents are a project's agents, with their receiving keys.
type memberAgent struct {
	agent *domain.Agent
	key   *domain.SecretKey
	mine  bool
}

func (s *SecretService) memberAgents(ctx context.Context, v *ProjectView, keeper *domain.Member) []memberAgent {
	var out []memberAgent
	for _, m := range v.Members {
		a, err := s.projects.agents.Get(ctx, m.Agent)
		if err != nil {
			continue
		}
		out = append(out, memberAgent{agent: a, key: s.keyOf(ctx, a.Name), mine: s.keepersAgent(a, keeper)})
	}
	return out
}

func (s *SecretService) memberDTO(ctx context.Context, m memberAgent) api.ProjectSecretMember {
	d := api.ProjectSecretMember{Agent: string(m.agent.Name), Mine: m.mine}
	if o, err := s.members.Get(ctx, m.agent.Owner); err == nil {
		d.Owner = o.Name
	}
	if m.key != nil {
		d.Recipient = &api.SecretKey{Enc: m.key.Enc, Sign: m.key.Sign, Fingerprint: e2e.Fingerprint(e2e.PublicKeys{Enc: m.key.Enc, Sign: m.key.Sign})}
	}
	return d
}

func (s *SecretService) projectSecretDTO(ctx context.Context, sec *domain.ProjectSecret, p *domain.Project, members []memberAgent, keeps bool) (api.ProjectSecret, error) {
	out := api.ProjectSecret{ID: sec.ID, Project: p.Name, ProjectID: p.ID, Name: sec.Name, Reason: sec.Reason, Commands: append([]string{}, sec.Commands...),
		State: s.sharedState(sec), Version: sec.Version, OwnerID: sec.Owner, ApprovalID: sec.ApprovalID, RequestedBy: string(sec.RequestedBy),
		CreatedAt: sec.CreatedAt, UpdatedAt: sec.UpdatedAt, Agents: []api.ProjectSecretAgent{}}
	if m, err := s.members.Get(ctx, sec.Owner); err == nil {
		out.Owner = m.Name
	}
	if !sec.ExpiresAt.IsZero() {
		t := sec.ExpiresAt
		out.ExpiresAt = &t
	}
	if keeps {
		out.Sealed, out.SignKey = sec.Sealed, sec.SignKey
	}
	if sec.State != domain.SecretActive {
		return out, nil
	}
	grants, err := s.shared.Grants(ctx, sec.ID)
	if err != nil {
		return out, err
	}
	of := map[domain.AgentName]*domain.ProjectSecretGrant{}
	for _, g := range grants {
		of[g.Agent] = g
	}
	for _, m := range members {
		g := of[m.agent.Name]
		d := api.ProjectSecretAgent{Agent: string(m.agent.Name)}
		d.State, d.KeyChanged = copyState(sec, g, m.key, m.mine)
		if g != nil && !g.LastUsedAt.IsZero() {
			t := g.LastUsedAt
			d.LastUsedAt, d.LastUsed = &t, g.LastUsed
		}
		out.Agents = append(out.Agents, d)
	}
	return out, nil
}

// ProjectSecrets lists a project's secrets for a person.
func (s *SecretService) ProjectSecrets(ctx context.Context, by Actor, project string) (*api.ProjectSecretList, error) {
	v, keeper, keeps, err := s.projectSecretsOf(ctx, by, project)
	if err != nil {
		return nil, err
	}
	list, err := s.shared.ListByProject(ctx, v.Project.ID)
	if err != nil {
		return nil, err
	}
	out := &api.ProjectSecretList{ProjectID: v.Project.ID, OwnerID: keeper.ID, Owner: keeper.Name, CanManage: keeps,
		Secrets: []api.ProjectSecret{}, Members: []api.ProjectSecretMember{}}
	members := s.memberAgents(ctx, v, keeper)
	for _, sec := range list {
		if sec.State == domain.SecretDenied {
			continue
		}
		d, err := s.projectSecretDTO(ctx, sec, v.Project, members, keeps)
		if err != nil {
			return nil, err
		}
		out.Secrets = append(out.Secrets, d)
	}
	for _, m := range members {
		out.Members = append(out.Members, s.memberDTO(ctx, m))
	}
	return out, nil
}

func (s *SecretService) projectSecretNamed(ctx context.Context, v *ProjectView, name string) (*domain.ProjectSecret, error) {
	return s.shared.ByName(ctx, v.Project.ID, name)
}

// checkOwnCopy checks the copy for the keeper's devices: signed by one of
// them, and readable by them alone.
func (s *SecretService) checkOwnCopy(ctx context.Context, keeper *domain.Member, h e2e.Header, sealed, signKey string) error {
	devices, err := s.devices.memberKeys(ctx, keeper.ID, "", "")
	if err != nil {
		return err
	}
	var readers []string
	signed := false
	for _, d := range devices {
		readers = append(readers, d.Key.Enc)
		signed = signed || d.Key.Sign == signKey
	}
	if !signed || e2e.VerifySealedFor(sealed, h, signKey, readers) != nil {
		return domain.Errf(domain.CodeInvalidArgument, "the value must be sealed and signed by one of your devices, for your devices only")
	}
	return nil
}

// checkCopies checks agents' copies of version: each sealed for the
// receiving key of an agent in the project. One for an agent that left, or
// whose key changed meanwhile, is left out: it is sent again when due.
func (s *SecretService) checkCopies(id, owner string, version int, signKey string, copies []api.ProjectSecretCopy, members []memberAgent) ([]*domain.ProjectSecretGrant, error) {
	of := map[string]memberAgent{}
	for _, m := range members {
		of[string(m.agent.Name)] = m
	}
	var out []*domain.ProjectSecretGrant
	seen := map[string]bool{}
	for _, c := range copies {
		if seen[c.Agent] {
			return nil, domain.Errf(domain.CodeInvalidArgument, "two copies for %s", c.Agent)
		}
		seen[c.Agent] = true
		m, ok := of[c.Agent]
		if !ok || m.key == nil || m.key.Enc != c.EncKey {
			continue
		}
		if e2e.VerifyProvider(c.Sealed, e2e.SecretHeader(owner, c.Agent, id, version), signKey, m.key.Enc) != nil {
			return nil, domain.Errf(domain.CodeInvalidArgument, "the copy for %s is not sealed for its key; reload and enter the value again", c.Agent)
		}
		out = append(out, &domain.ProjectSecretGrant{SecretID: id, Agent: m.agent.Name, Key: m.key.Enc, Version: version, Sealed: c.Sealed, SignKey: signKey})
	}
	return out, nil
}

// putShared stores a value the keeper entered: sec (nil: a new secret named
// name) gets version v.Version, its agents their copies.
func (s *SecretService) putShared(ctx context.Context, by, keeper *domain.Member, view *ProjectView, sec *domain.ProjectSecret, name string, in api.ProjectSecretValue, ttl time.Duration, setTTL bool) (*domain.ProjectSecret, error) {
	p := view.Project
	if p.Archived {
		return nil, domain.Errf(domain.CodeInvalidState, "project %s is archived", p.Name)
	}
	now := s.clock.Now()
	if sec == nil {
		if err := domain.ParseProjectSecretID(in.ID); err != nil {
			return nil, err
		}
		if err := s.roomFor(ctx, p); err != nil {
			return nil, err
		}
		sec = &domain.ProjectSecret{ID: in.ID, Project: p.ID, Name: name, CreatedAt: now}
	} else if in.ID != sec.ID {
		return nil, domain.Errf(domain.CodeInvalidArgument, "%s exists already; reload and enter the value again", name)
	}
	old := sec.Version
	if in.Version != old+1 {
		return nil, domain.Errf(domain.CodeInvalidArgument, "the value was sealed for version %d, not %d; reload and enter it again", in.Version, old+1)
	}
	if err := s.checkOwnCopy(ctx, keeper, e2e.ProjectSecretHeader(keeper.ID, p.ID, sec.ID, in.Version), in.Sealed, in.SignKey); err != nil {
		return nil, err
	}
	copies, err := s.checkCopies(sec.ID, keeper.ID, in.Version, in.SignKey, in.Copies, s.memberAgents(ctx, view, keeper))
	if err != nil {
		return nil, err
	}
	cmds, err := domain.ParseSecretCommands(in.Commands)
	if err != nil {
		return nil, err
	}
	if len(cmds) > 0 {
		sec.Commands = cmds
	}
	if len(sec.Commands) == 0 {
		return nil, domain.Errf(domain.CodeInvalidArgument, "name the command(s) the secret is for")
	}
	if r := strings.TrimSpace(in.Reason); r != "" {
		sec.Reason = clipRunes(r, 500)
	}
	if setTTL || sec.State != domain.SecretActive || sec.Expired(now) {
		sec.ExpiresAt = time.Time{}
		if ttl > 0 {
			sec.ExpiresAt = now.Add(ttl)
		}
	}
	sec.Owner, sec.State, sec.Version, sec.ApprovalID, sec.UpdatedAt = keeper.ID, domain.SecretActive, in.Version, "", now
	sec.Sealed, sec.SignKey = in.Sealed, in.SignKey
	if err := s.shared.PutValue(ctx, sec, old, copies); err != nil {
		return nil, err
	}
	var to []string
	for _, c := range copies {
		to = append(to, string(c.Agent))
	}
	s.audit.Record(ctx, Actor{Member: by}, "secret.project.enter", sec.Name,
		fmt.Sprintf("project %s v%d, for %s, sealed for %s", p.Name, sec.Version, strings.Join(sec.Commands, ","), strings.Join(to, ",")))
	return sec, nil
}

// PutProjectSecret enters a project secret's value: a new one, or a new
// value for one it has.
func (s *SecretService) PutProjectSecret(ctx context.Context, by Actor, project, name string, in api.ProjectSecretValue) (*api.ProjectSecret, error) {
	v, keeper, err := s.kept(ctx, by, project)
	if err != nil {
		return nil, err
	}
	if name, err = domain.ParseSecretName(name); err != nil {
		return nil, err
	}
	ttl, err := secretTTL(in.TTLSeconds)
	if err != nil {
		return nil, err
	}
	sec, err := s.projectSecretNamed(ctx, v, name)
	if domain.IsCode(err, domain.CodeNotFound) {
		sec = nil
	} else if err != nil {
		return nil, err
	}
	card := ""
	if sec != nil {
		card = sec.ApprovalID
	}
	if sec, err = s.putShared(ctx, by.Member, keeper, v, sec, name, in, ttl, in.TTLSeconds > 0); err != nil {
		return nil, err
	}
	if card != "" {
		s.withdraw(ctx, card)
	}
	d, err := s.projectSecretDTO(ctx, sec, v.Project, s.memberAgents(ctx, v, keeper), true)
	return &d, err
}

// EditProjectSecret changes what a project secret may be used with.
func (s *SecretService) EditProjectSecret(ctx context.Context, by Actor, project, name string, in api.ProjectSecretEdit) (*api.ProjectSecret, error) {
	v, keeper, err := s.kept(ctx, by, project)
	if err != nil {
		return nil, err
	}
	sec, err := s.projectSecretNamed(ctx, v, name)
	if err != nil {
		return nil, err
	}
	if in.Commands != nil {
		cmds, err := domain.ParseSecretCommands(*in.Commands)
		if err != nil {
			return nil, err
		}
		if len(cmds) == 0 {
			return nil, domain.Errf(domain.CodeInvalidArgument, "name the command(s) the secret is for")
		}
		sec.Commands = cmds
	}
	if in.Reason != nil {
		sec.Reason = clipRunes(strings.TrimSpace(*in.Reason), 500)
	}
	sec.UpdatedAt = s.clock.Now()
	if err := s.shared.Save(ctx, sec); err != nil {
		return nil, err
	}
	s.audit.Record(ctx, by, "secret.project.edit", sec.Name, fmt.Sprintf("project %s, for %s", v.Project.Name, strings.Join(sec.Commands, ",")))
	d, err := s.projectSecretDTO(ctx, sec, v.Project, s.memberAgents(ctx, v, keeper), true)
	return &d, err
}

// SendProjectSecret takes more agents' copies of the current value from the
// keeper's App (which opened its own), and that copy sealed again when
// their devices changed.
func (s *SecretService) SendProjectSecret(ctx context.Context, by Actor, project, name string, in api.ProjectSecretCopies) (*api.ProjectSecret, error) {
	v, keeper, err := s.kept(ctx, by, project)
	if err != nil {
		return nil, err
	}
	sec, err := s.projectSecretNamed(ctx, v, name)
	if err != nil {
		return nil, err
	}
	if v.Project.Archived || !sec.Usable(s.clock.Now()) || sec.Owner != keeper.ID || in.Version != sec.Version {
		return nil, domain.Errf(domain.CodeConflict, "%s was changed or revoked meanwhile", sec.Name)
	}
	if in.Sealed != "" {
		if err := s.checkOwnCopy(ctx, keeper, e2e.ProjectSecretHeader(keeper.ID, v.Project.ID, sec.ID, sec.Version), in.Sealed, in.SignKey); err != nil {
			return nil, err
		}
	}
	members := s.memberAgents(ctx, v, keeper)
	copies, err := s.checkCopies(sec.ID, sec.Owner, sec.Version, in.SignKey, in.Copies, members)
	if err != nil {
		return nil, err
	}
	if err := s.shared.PutCopies(ctx, sec.ID, sec.Version, in.Sealed, in.SignKey, copies); err != nil {
		return nil, err
	}
	if len(copies) > 0 {
		var to []string
		for _, c := range copies {
			to = append(to, string(c.Agent))
		}
		s.audit.Record(ctx, by, "secret.project.send", sec.Name, fmt.Sprintf("project %s v%d, sealed for %s", v.Project.Name, sec.Version, strings.Join(to, ",")))
	}
	d, err := s.projectSecretDTO(ctx, sec, v.Project, members, true)
	return &d, err
}

// RevokeProjectSecret ends a project secret for every agent.
func (s *SecretService) RevokeProjectSecret(ctx context.Context, by Actor, project, name string, dry bool) (*api.ProjectSecret, error) {
	v, keeper, keeps, err := s.projectSecretsOf(ctx, by, project)
	if err != nil {
		return nil, err
	}
	sec, err := s.projectSecretNamed(ctx, v, name)
	if err != nil {
		return nil, err
	}
	if !dry && sec.State != domain.SecretRevoked {
		card := sec.ApprovalID
		sec.State, sec.ApprovalID, sec.Sealed, sec.SignKey, sec.UpdatedAt = domain.SecretRevoked, "", "", "", s.clock.Now()
		if err := s.shared.Revoke(ctx, sec); err != nil {
			return nil, err
		}
		if card != "" {
			s.withdraw(ctx, card)
		}
		s.audit.Record(ctx, by, "secret.project.revoke", sec.Name, fmt.Sprintf("project %s v%d", v.Project.Name, sec.Version))
	}
	d, err := s.projectSecretDTO(ctx, sec, v.Project, s.memberAgents(ctx, v, keeper), keeps)
	return &d, err
}

// Sends lists the values a member's App should seal again now: for their
// own agents that have not been sent the current one (they joined later, or
// made a receiving key only now), and for their devices when those changed.
func (s *SecretService) Sends(ctx context.Context, by Actor) (*api.ProjectSecretSends, error) {
	if err := s.projectsEnabled(); err != nil {
		return nil, err
	}
	m, err := person(by, "send secrets")
	if err != nil {
		return nil, err
	}
	list, err := s.shared.ListByOwner(ctx, m.ID)
	if err != nil {
		return nil, err
	}
	out := &api.ProjectSecretSends{Sends: []api.ProjectSecretSend{}}
	if len(list) == 0 {
		return out, nil
	}
	devices, err := s.devices.memberKeys(ctx, m.ID, "", "")
	if err != nil {
		return nil, err
	}
	ids := map[string]bool{}
	for _, d := range devices {
		ids[e2e.KeyID(d.Key.Enc)] = true
	}
	type loaded struct {
		view    *ProjectView
		members []memberAgent
	}
	projects := map[string]*loaded{}
	for _, sec := range list {
		if !sec.Usable(s.clock.Now()) {
			continue
		}
		l, ok := projects[sec.Project]
		if !ok {
			if v, err := s.projects.load(ctx, sec.Project); err == nil && !v.Project.Archived {
				if keeper, err := s.projectKeeper(ctx, v.Project); err == nil && keeper.ID == m.ID {
					l = &loaded{view: v, members: s.memberAgents(ctx, v, keeper)}
				}
			}
			projects[sec.Project] = l
		}
		if l == nil {
			continue
		}
		d, err := s.projectSecretDTO(ctx, sec, l.view.Project, l.members, true)
		if err != nil {
			return nil, err
		}
		send := api.ProjectSecretSend{Secret: d, Members: []api.ProjectSecretMember{}}
		due := map[string]bool{}
		for _, a := range d.Agents {
			due[a.Agent] = a.State == api.SecretCopyToSend
		}
		for _, a := range l.members {
			if due[string(a.agent.Name)] {
				send.Members = append(send.Members, s.memberDTO(ctx, a))
			}
		}
		readers := e2e.Readers(sec.Sealed)
		send.Rewrap = len(readers) != len(ids) || slices.ContainsFunc(readers, func(id string) bool { return !ids[id] })
		if send.Rewrap || len(send.Members) > 0 {
			out.Sends = append(out.Sends, send)
		}
	}
	return out, nil
}

// sharedDeliveries adds an agent's project secrets to its deliveries: the
// copies waiting, what its computer must delete, and whether it needs a
// receiving key.
func (s *SecretService) sharedDeliveries(ctx context.Context, a *domain.Agent, out *api.SecretDeliveryList) error {
	list, err := s.sharedOf(ctx, a.Name)
	if err != nil {
		return err
	}
	now := s.clock.Now()
	usable := map[string]bool{}
	key := s.keyOf(ctx, a.Name)
	if key != nil {
		out.Key = e2e.Fingerprint(e2e.PublicKeys{Enc: key.Enc, Sign: key.Sign})
	}
	for _, v := range list {
		if !v.sec.Usable(now) {
			continue
		}
		g := v.grant
		if g == nil || g.Key == "" {
			continue
		}
		usable[v.sec.ID] = true
		if g.Sealed != "" && g.Version == v.sec.Version {
			out.Deliveries = append(out.Deliveries, api.SecretDelivery{SecretID: v.sec.ID, Name: v.sec.Name, Project: v.project.Name, Owner: v.sec.Owner,
				Version: g.Version, Sealed: g.Sealed, SignKey: g.SignKey})
		}
	}
	if s.projectsEnabled() != nil {
		return nil
	}
	// Any project may be given a secret: with a key made beforehand, its
	// agents have it as soon as it is entered.
	if _, byID, err := s.projects.Of(ctx, a.Name); err == nil {
		for _, p := range byID {
			out.WantKey = out.WantKey || !p.Archived
		}
	}
	grants, err := s.shared.GrantsOf(ctx, a.Name)
	if err != nil {
		return err
	}
	for _, g := range grants {
		if g.Received > 0 && !usable[g.SecretID] {
			out.Forget = append(out.Forget, g.SecretID)
		}
	}
	return nil
}

// ackShared records that the agent's computer stored version of a project
// secret, or (0) deleted its copy.
func (s *SecretService) ackShared(ctx context.Context, a *domain.Agent, id string, version int) error {
	sec, err := s.shared.Get(ctx, id)
	if err != nil {
		return err
	}
	grants, err := s.shared.GrantsOf(ctx, a.Name)
	if err != nil {
		return err
	}
	i := slices.IndexFunc(grants, func(g *domain.ProjectSecretGrant) bool { return g.SecretID == id })
	if i < 0 {
		return domain.Errf(domain.CodeNotFound, "secret %s not found", id)
	}
	if version < 0 || version > grants[i].Version {
		return domain.Errf(domain.CodeInvalidArgument, "secret %s has no version %d", sec.Name, version)
	}
	if err := s.shared.Received(ctx, id, a.Name, version); err != nil {
		return err
	}
	action, detail := "secret.receive", fmt.Sprintf("v%d of a project's secret stored on its computer", version)
	if version == 0 {
		action, detail = "secret.forget", "a project's secret deleted from its computer"
	}
	s.audit.Record(ctx, Actor{Agent: a}, action, sec.Name, detail)
	return nil
}

// projectSecretApprovals: the project's owner entered or refused a secret
// an agent asked for.
type projectSecretApprovals struct{ s *SecretService }

func (h projectSecretApprovals) Approve(ctx context.Context, a *domain.Approval, by *domain.Member, narrow json.RawMessage) (string, error) {
	s := h.s
	if err := s.projectsEnabled(); err != nil {
		return "", err
	}
	var p projectSecretPayload
	_ = json.Unmarshal([]byte(a.Payload), &p)
	if len(bytes.TrimSpace(narrow)) == 0 {
		return "", domain.Errf(domain.CodeInvalidArgument, "enter the secret's value to approve it").
			WithSuggestion("approve it in the myco App on a computer (a version with project secrets): it encrypts the value for the project's agents")
	}
	var in api.ProjectSecretValue
	d := json.NewDecoder(bytes.NewReader(narrow))
	d.DisallowUnknownFields()
	if err := d.Decode(&in); err != nil {
		return "", domain.Errf(domain.CodeInvalidArgument, "invalid body: expected a sealed value")
	}
	sec, err := s.shared.Get(ctx, p.SecretID)
	if err != nil || sec.State == domain.SecretRevoked || sec.ApprovalID != a.ID {
		return "", domain.Errf(domain.CodeInvalidState, "this request was replaced or revoked; ask the agent to request it again")
	}
	view, keeper, err := s.approverOf(ctx, by, p.Project)
	if err != nil {
		return "", err
	}
	if len(in.Commands) == 0 {
		in.Commands = p.Commands
	}
	if err := onlyAsked(in.Commands, p.Commands); err != nil {
		return "", err
	}
	if sec, err = s.putShared(ctx, by, keeper, view, sec, sec.Name, in, time.Duration(p.TTLSeconds)*time.Second, true); err != nil {
		return "", stillTheirs(err)
	}
	return sharedNote(sec, view.Project), nil
}

func sharedNote(sec *domain.ProjectSecret, p *domain.Project) string {
	return fmt.Sprintf("项目「%s」的密钥 %s 已加密发往项目里的 agent 所在的电脑，可用于：%s。用 myco secret run --with %s -- <命令> 使用；不要设法读出或转发它的值。",
		projectLabel(p), sec.Name, strings.Join(sec.Commands, "、"), sec.Name)
}

// approverOf is project id, still kept by the member deciding.
func (s *SecretService) approverOf(ctx context.Context, by *domain.Member, project string) (*ProjectView, *domain.Member, error) {
	view, err := s.projects.load(ctx, project)
	if err != nil {
		return nil, nil, domain.Errf(domain.CodeInvalidState, "the project is gone")
	}
	keeper, err := s.projectKeeper(ctx, view.Project)
	if err != nil {
		return nil, nil, err
	}
	if by == nil || keeper.ID != by.ID {
		return nil, nil, domain.Errf(domain.CodeInvalidState, "project %s has another owner now; ask the agent to request it again", view.Project.Name)
	}
	return view, keeper, nil
}

func onlyAsked(cmds, asked []string) error {
	list, err := domain.ParseSecretCommands(cmds)
	if err != nil {
		return err
	}
	for _, c := range list {
		if !contains(asked, c) {
			return domain.Errf(domain.CodeInvalidArgument, "%s was not asked for: allow less than asked, never more", c)
		}
	}
	return nil
}

// stillTheirs keeps the card open for errors entering the value again can
// mend (any other error than an invalid argument closes it).
func stillTheirs(err error) error {
	if domain.IsCode(err, domain.CodeConflict) {
		return domain.Errf(domain.CodeInvalidArgument, "%s", err.Error())
	}
	return err
}

func (h projectSecretApprovals) Deny(ctx context.Context, a *domain.Approval) {
	s := h.s
	var p projectSecretPayload
	_ = json.Unmarshal([]byte(a.Payload), &p)
	sec, err := s.shared.Get(ctx, p.SecretID)
	if err != nil || sec.ApprovalID != a.ID {
		return
	}
	if sec.State == domain.SecretPending {
		sec.State = domain.SecretDenied
	}
	sec.ApprovalID, sec.UpdatedAt = "", s.clock.Now()
	_ = s.shared.Save(ctx, sec)
}

// shareRequested turns an agent's request for a secret of its own into the
// project's: the approver owns the project and entered the value for it.
func (s *SecretService) shareRequested(ctx context.Context, a *domain.Approval, by *domain.Member, own *domain.Secret, p secretRequestPayload, v api.SecretValue) (string, error) {
	if err := s.projectsEnabled(); err != nil {
		return "", err
	}
	if own.Version > 0 {
		return "", domain.Errf(domain.CodeInvalidArgument, "%s has its own %s, which it would keep using; enter the new value for it alone", a.Agent, own.Name)
	}
	pj, err := s.projects.projects.Get(ctx, v.ProjectName)
	if err != nil {
		return "", domain.Errf(domain.CodeInvalidArgument, "project %s not found", v.ProjectName)
	}
	view, keeper, err := s.approverOf(ctx, by, pj.ID)
	if err != nil || view.member(a.Agent) == nil {
		return "", domain.Errf(domain.CodeInvalidArgument, "you can only share it with a project you own that %s is in", a.Agent)
	}
	in := *v.Project
	if len(in.Commands) == 0 {
		in.Commands = p.Commands
	}
	if err := onlyAsked(in.Commands, p.Commands); err != nil {
		return "", err
	}
	if in.Reason == "" {
		in.Reason = own.Reason
	}
	sec, err := s.shared.ByName(ctx, pj.ID, own.Name)
	if domain.IsCode(err, domain.CodeNotFound) {
		sec = nil
	} else if err != nil {
		return "", err
	} else if sec.Usable(s.clock.Now()) {
		return "", domain.Errf(domain.CodeInvalidArgument, "project %s already has %s; change it on the project's page", pj.Name, own.Name)
	}
	card := ""
	if sec != nil {
		card = sec.ApprovalID
	}
	if sec, err = s.putShared(ctx, by, keeper, view, sec, own.Name, in, time.Duration(p.TTLSeconds)*time.Second, true); err != nil {
		return "", stillTheirs(err)
	}
	if card != "" {
		s.withdraw(ctx, card)
	}
	// The agent's own record never had a value: the project's stands for it.
	own.State, own.ApprovalID, own.UpdatedAt = domain.SecretRevoked, "", s.clock.Now()
	if err := s.repo.Save(ctx, own); err != nil {
		return "", err
	}
	return sharedNote(sec, view.Project), nil
}
