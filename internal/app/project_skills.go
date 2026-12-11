package app

import (
	"context"
	"encoding/json"
	"github.com/myco-ai/myco/internal/domain"
	"slices"
	"sync"
)

// ProjectSkillService deliberately does not reuse project edit rights: a
// coordinator or superagent may propose instructions, never approve execution.
type ProjectSkillService struct {
	repo     domain.ProjectSkillRepository
	projects *ProjectService
	ids      IDGenerator
	clock    Clock
	members  domain.MemberRepository
	machines domain.MachineRepository
	mu       sync.Mutex
}

func NewProjectSkillService(r domain.ProjectSkillRepository, p *ProjectService, m domain.MemberRepository, ids IDGenerator, clock Clock) *ProjectSkillService {
	return &ProjectSkillService{repo: r, projects: p, members: m, ids: ids, clock: clock}
}
func skillDenied(action string) error {
	return domain.Errf(domain.CodePermissionDenied, "you may not %s", action).WithSuggestion("ask the human project owner to review project skill permissions")
}
func skillActor(a Actor) string {
	if a.Agent != nil {
		return "agent:" + string(a.Agent.Name)
	}
	if a.Via != nil {
		return "agent:" + string(a.Via.Name)
	}
	if a.Member != nil {
		return "member:" + a.Member.ID
	}
	return "admin"
}
func (s *ProjectSkillService) read(ctx context.Context, by Actor, project string) (*ProjectView, *domain.ProjectSkillStore, error) {
	v, err := s.projects.Get(ctx, by, project)
	if err != nil {
		return nil, nil, err
	}
	// Team visibility grants reading ordinary project documents, not membership in
	// the software supply chain. Only involved members may read skill artifacts.
	if !s.projects.involved(ctx, by, v) && (by.Member == nil || by.Member.ID != v.Project.Owner) {
		return nil, nil, skillDenied("read project skills (project members only)")
	}
	st, err := s.repo.Get(ctx, v.Project.ID)
	return v, st, err
}
func (s *ProjectSkillService) human(ctx context.Context, by Actor, v *ProjectView, st *domain.ProjectSkillStore) bool {
	if by.Agent != nil || by.Via != nil || by.Member == nil || !by.Member.Active() {
		return false
	}
	m, err := s.members.Get(ctx, by.Member.ID)
	if err != nil || !m.Active() {
		return false
	}
	return by.Member.ID == v.Project.Owner || slices.Contains(st.Maintainers, by.Member.ID)
}
func (s *ProjectSkillService) List(ctx context.Context, by Actor, project string) (*domain.ProjectSkillStore, error) {
	_, st, err := s.read(ctx, by, project)
	if err != nil {
		return nil, err
	}
	// Agent distribution must use the separately authorized bundle channel.
	// Listing project state is not permission to obtain artifact contents.
	if by.Agent != nil || by.Via != nil {
		for i := range st.Skills {
			st.Skills[i].Content.Files = nil
		}
	}
	return st, nil
}
func (s *ProjectSkillService) Propose(ctx context.Context, by Actor, project string, c domain.ProjectSkillContent, dry bool) (*domain.ProjectSkill, error) {
	if err := ValidateProjectSkill(c); err != nil {
		return nil, err
	}
	s.mu.Lock()
	defer s.mu.Unlock()
	v, st, err := s.read(ctx, by, project)
	if err != nil {
		return nil, err
	}
	if v.Project.Archived {
		return nil, skillDenied("add skills to an archived project")
	}
	actor := skillActor(by)
	pending := 0
	version := 1
	for _, old := range st.Skills {
		if old.Content.Name == c.Name && old.Version >= version {
			version = old.Version + 1
		}
		if old.CreatedBy == actor && (old.State == "draft" || old.State == "pending") {
			pending++
		}
	}
	if pending >= 8 || len(st.Skills) >= 128 {
		return nil, domain.Errf(domain.CodeInvalidState, "project skill revision limit reached")
	}
	// Snapshot the caller's map: neither a caller nor a cache may mutate the
	// approved content through an aliased map after its digest was computed.
	files := map[string]string{}
	for k, b := range c.Files {
		files[k] = b
	}
	c.Files = files
	sk := domain.ProjectSkill{ID: s.ids.New("psk"), Project: v.Project.ID, Version: version, Content: c, SHA256: c.Digest(), State: "draft", CreatedBy: actor, Events: []domain.ProjectSkillEvent{{Action: "draft", Actor: actor, At: s.clock.Now()}}}
	st.Skills = append(st.Skills, sk)
	raw, _ := json.Marshal(st)
	if len(raw) > 4<<20 {
		return nil, domain.Errf(domain.CodeInvalidArgument, "project skill storage limit reached")
	}
	if !dry {
		if err = s.repo.Save(ctx, v.Project.ID, st, st.Generation); err != nil {
			return nil, err
		}
	}
	return &sk, nil
}
func (s *ProjectSkillService) Transition(ctx context.Context, by Actor, project, id, digest, action string, dry bool) (*domain.ProjectSkill, error) {
	s.mu.Lock()
	defer s.mu.Unlock()
	v, st, err := s.read(ctx, by, project)
	if err != nil {
		return nil, err
	}
	if v.Project.Archived {
		return nil, skillDenied("change skills in an archived project")
	}
	index := slices.IndexFunc(st.Skills, func(sk domain.ProjectSkill) bool { return sk.ID == id })
	if index < 0 {
		return nil, domain.Errf(domain.CodeNotFound, "project skill not found")
	}
	sk := &st.Skills[index]
	if digest == "" || digest != sk.SHA256 || ValidateProjectSkill(sk.Content) != nil || sk.Content.Digest() != digest {
		return nil, domain.Errf(domain.CodeConflict, "skill content changed; review its exact digest")
	}
	human := s.human(ctx, by, v, st)
	switch action {
	case "submit":
		if sk.State != "draft" {
			return nil, domain.Errf(domain.CodeInvalidState, "only drafts can be submitted")
		}
		if sk.CreatedBy != skillActor(by) && !human {
			return nil, skillDenied("submit another author's skill")
		}
		sk.State = "pending"
	case "publish":
		if !human {
			return nil, skillDenied("publish project skills (human owner or designated human maintainer only)")
		}
		if sk.State != "pending" {
			return nil, domain.Errf(domain.CodeInvalidState, "only reviewed pending revisions can be published")
		}
		for i := range st.Skills {
			old := &st.Skills[i]
			if old.Content.Name == sk.Content.Name && old.State == "published" {
				old.State = "disabled"
				st.Grants = slices.DeleteFunc(st.Grants, func(g domain.ProjectSkillGrant) bool { return g.SHA256 == old.SHA256 })
				old.Events = append(old.Events, domain.ProjectSkillEvent{Action: "superseded", Actor: skillActor(by), At: s.clock.Now()})
			}
		}
		sk.State = "published"
	case "disable", "delete":
		if !human {
			return nil, skillDenied("disable or delete project skills (human owner or designated human maintainer only)")
		}
		if sk.State == "deleted" || action == "disable" && sk.State == "disabled" {
			return nil, domain.Errf(domain.CodeInvalidState, "skill already deleted")
		}
		sk.State = "disabled"
		st.Grants = slices.DeleteFunc(st.Grants, func(g domain.ProjectSkillGrant) bool { return g.SHA256 == sk.SHA256 })
		if action == "delete" {
			sk.State = "deleted"
		}
	default:
		return nil, domain.Errf(domain.CodeInvalidArgument, "unknown skill transition")
	}
	sk.Events = append(sk.Events, domain.ProjectSkillEvent{Action: action, Actor: skillActor(by), At: s.clock.Now()})
	st.PolicyGeneration++
	if !dry {
		if err = s.repo.Save(ctx, v.Project.ID, st, st.Generation); err != nil {
			return nil, err
		}
	}
	return sk, nil
}
func (s *ProjectSkillService) SetMaintainers(ctx context.Context, by Actor, project string, ids []string, dry bool) error {
	s.mu.Lock()
	defer s.mu.Unlock()
	v, st, err := s.read(ctx, by, project)
	if err != nil {
		return err
	}
	if by.Member == nil || by.Agent != nil || by.Via != nil || by.Member.ID != v.Project.Owner || !s.human(ctx, by, v, st) {
		return skillDenied("choose skill maintainers (human project owner only)")
	}
	if v.Project.Archived {
		return skillDenied("change archived project skill policy")
	}
	if len(ids) > 20 {
		return domain.Errf(domain.CodeInvalidArgument, "at most 20 skill maintainers")
	}
	for _, id := range ids {
		m, e := s.members.Get(ctx, id)
		if e != nil || !m.Active() || !s.projects.involved(ctx, Actor{Member: m}, v) {
			return domain.Errf(domain.CodeInvalidArgument, "maintainer must be an active human member")
		}
	}
	st.PolicyGeneration++
	st.Maintainers = slices.Clone(ids)
	st.PolicyEvents = append(st.PolicyEvents, domain.ProjectSkillEvent{Action: "maintainers", Actor: skillActor(by), At: s.clock.Now()})
	if dry {
		return nil
	}
	return s.repo.Save(ctx, v.Project.ID, st, st.Generation)
}

// Rights is deliberately independent of generic project editor/coordinator roles.
func (s *ProjectSkillService) Rights(ctx context.Context, by Actor, project string) (publish, maintain bool) {
	v, st, err := s.read(ctx, by, project)
	if err != nil || v.Project.Archived {
		return false, false
	}
	publish = s.human(ctx, by, v, st)
	return publish, publish && by.Member.ID == v.Project.Owner
}
