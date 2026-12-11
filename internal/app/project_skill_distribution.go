package app

import (
	"context"
	"slices"
	"strings"

	"github.com/myco-ai/myco/internal/domain"
)

func (s *ProjectSkillService) SetMachines(r domain.MachineRepository) { s.machines = r }

// PrepareConsent snapshots the approval generation before the remote write. A
// concurrent publish/revoke makes Consent fail closed, never resurrecting
// a late approval. Owner checks deliberately exclude delegated human identities.
func (s *ProjectSkillService) PrepareConsent(ctx context.Context, by Actor, project, digest, machine string) (string, int64, error) {
	v, st, err := s.read(ctx, by, project)
	if err != nil {
		return "", 0, err
	}
	if by.Agent != nil || by.Via != nil || by.Member == nil || !by.Member.Active() || s.machines == nil || v.Project.Archived {
		return "", 0, skillDenied("approve skills on a computer")
	}
	m, err := s.machines.Get(ctx, machine)
	if err != nil {
		return "", 0, err
	}
	if !m.OwnedBy(by.Member.ID) {
		return "", 0, skillDenied("approve skills on someone else's computer")
	}
	found := slices.ContainsFunc(st.Skills, func(x domain.ProjectSkill) bool { return x.SHA256 == digest && x.State == "published" })
	if !found {
		return "", 0, domain.Errf(domain.CodeInvalidState, "review a currently published digest first")
	}
	return v.Project.ID, st.PolicyGeneration, nil
}
func (s *ProjectSkillService) Consent(ctx context.Context, by Actor, project string, g domain.ProjectSkillGrant, generation int64, allow bool) error {
	s.mu.Lock()
	defer s.mu.Unlock()
	pid, gen, err := s.PrepareConsent(ctx, by, project, g.SHA256, g.Machine)
	if err != nil {
		return err
	}
	if gen != generation {
		return domain.Errf(domain.CodeConflict, "skill policy changed; review and approve again")
	}
	st, err := s.repo.Get(ctx, pid)
	if err != nil {
		return err
	}
	if st.PolicyGeneration != generation {
		return domain.Errf(domain.CodeConflict, "skill policy changed; review and approve again")
	}
	st.Grants = slices.DeleteFunc(st.Grants, func(x domain.ProjectSkillGrant) bool { return x.Machine == g.Machine && x.SHA256 == g.SHA256 })
	if allow {
		if len(st.Grants) >= 1024 || g.Nonce == "" || !domain.ValidProjectSkillPublicKey(g.PublicKey) {
			return domain.Errf(domain.CodeInvalidState, "project skill computer approval limit reached")
		}
		g.Owner = by.Member.ID
		g.At = s.clock.Now()
		st.Grants = append(st.Grants, g)
	}
	action := "computer.revoke:"
	if allow {
		action = "computer.approve:"
	}
	st.PolicyEvents = append(st.PolicyEvents, domain.ProjectSkillEvent{Action: action + g.Machine + ":" + g.SHA256, Actor: skillActor(by), At: s.clock.Now()})
	st.PolicyGeneration++
	return s.repo.Save(ctx, pid, st, st.Generation)
}

// Manifest is the only agent artifact channel. It is recalculated for every
// task; membership, publication, machine ownership and digest approval all bind.
func (s *ProjectSkillService) Manifest(ctx context.Context, a *domain.Agent, project string) ([]domain.ProjectSkill, []domain.ProjectSkillGrant, error) {
	out := []domain.ProjectSkill{}
	grants := []domain.ProjectSkillGrant{}
	if a == nil || a.Kind() != domain.KindAgent || a.MachineID == "" || s.machines == nil {
		return out, grants, nil
	}
	v, st, err := s.read(ctx, Actor{Agent: a}, project)
	if err != nil {
		return nil, nil, err
	}
	if v.Project.Archived {
		return out, grants, nil
	}
	m, err := s.machines.Get(ctx, a.MachineID)
	if err != nil {
		return nil, nil, err
	}
	if !m.OwnedBy(m.Owner) {
		return out, grants, nil
	}
	for _, sk := range st.Skills {
		if sk.State != "published" {
			continue
		}
		for _, g := range st.Grants {
			if g.Machine == m.ID && g.Owner == m.Owner && g.SHA256 == sk.SHA256 && g.Nonce != "" {
				out = append(out, sk)
				grants = append(grants, g)
				break
			}
		}
	}
	return out, grants, nil
}
func (s *ProjectSkillService) Receipt(ctx context.Context, a *domain.Agent, project string, r domain.ProjectSkillReceipt) error {
	if a == nil || r.Task == "" || len(r.CLIVersion) > 100 || strings.ContainsAny(r.CLIVersion, "\r\n\x00") {
		return domain.Errf(domain.CodeInvalidArgument, "invalid project skill receipt")
	}
	// This lock also orders receipts with publish/revoke on this service; CAS
	// retains the same guarantee for independent writers.
	s.mu.Lock()
	defer s.mu.Unlock()
	skills, grants, err := s.Manifest(ctx, a, project)
	if err != nil {
		return err
	}
	for i, sk := range skills {
		if sk.SHA256 != r.SHA256 || grants[i].Nonce != r.Nonce || !domain.VerifyProjectSkillProof(grants[i], sk.Project, r.Task, string(a.Name), "receipt:"+r.CLIVersion, r.Signature) {
			continue
		}
		st, e := s.repo.Get(ctx, sk.Project)
		if e != nil {
			return e
		}
		st.Receipts = slices.DeleteFunc(st.Receipts, func(x domain.ProjectSkillReceipt) bool { return x.Agent == string(a.Name) && x.SHA256 == r.SHA256 })
		if len(st.Receipts) >= 2048 {
			return domain.Errf(domain.CodeInvalidState, "project skill receipt limit reached")
		}
		r.Signature = ""
		r.Agent = string(a.Name)
		r.Machine = a.MachineID
		r.At = s.clock.Now()
		st.Receipts = append(st.Receipts, r)
		return s.repo.Save(ctx, sk.Project, st, st.Generation)
	}
	return skillDenied("acknowledge a skill that is not authorized on this computer")
}
