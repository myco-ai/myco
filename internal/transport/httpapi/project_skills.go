package httpapi

import (
	"encoding/json"
	"github.com/myco-ai/myco/internal/api"
	"github.com/myco-ai/myco/internal/app"
	"github.com/myco-ai/myco/internal/domain"
	"github.com/myco-ai/myco/internal/infra/security"
	"net/http"
	"time"
)

func (s *Server) SetProjectSkills(v *app.ProjectSkillService) { s.projectSkills = v }
func (s *Server) projectSkillRoutes(m *http.ServeMux) {
	m.HandleFunc("POST /v1/projects/{name}/skills/{skill}/bundle", s.projectCaller(s.skillBundle))
	m.HandleFunc("GET /v1/projects/{name}/skill-manifest", s.projectCaller(s.skillManifest))
	m.HandleFunc("POST /v1/projects/{name}/skill-receipts", s.projectCaller(s.skillReceipt))
	m.HandleFunc("POST /v1/projects/{name}/skill-computers/{machine}", s.projectCaller(s.consentProjectSkill))
	m.HandleFunc("GET /v1/projects/{name}/skills/{skill}", s.projectCaller(s.getProjectSkill))
	m.HandleFunc("GET /v1/projects/{name}/skills", s.projectCaller(s.listProjectSkills))
	m.HandleFunc("POST /v1/projects/{name}/skills", s.projectCaller(s.proposeProjectSkill))
	m.HandleFunc("POST /v1/projects/{name}/skills/{skill}/actions", s.projectCaller(s.actProjectSkill))
	m.HandleFunc("PUT /v1/projects/{name}/skill-maintainers", s.projectCaller(s.projectSkillMaintainers))
}
func (s *Server) skillsEnabled(w http.ResponseWriter) bool {
	if s.projectSkills != nil {
		return true
	}
	writeError(w, domain.Errf(domain.CodeNotFound, "project skills unavailable"))
	return false
}
func (s *Server) listProjectSkills(w http.ResponseWriter, r *http.Request, c projectCall) {
	if !s.skillsEnabled(w) {
		return
	}
	st, err := s.projectSkills.List(r.Context(), c.by, r.PathValue("name"))
	if err != nil {
		writeError(w, err)
		return
	}
	for i := range st.Skills {
		st.Skills[i].Content.Files = nil
	}
	// Metadata is not a computer credential. Only currently matching receipts
	// survive nonce redaction, so a renewed grant never inherits an old receipt.
	receipts := []domain.ProjectSkillReceipt{}
	for _, rec := range st.Receipts {
		for _, grant := range st.Grants {
			if grant.SHA256 == rec.SHA256 && grant.Machine == rec.Machine && grant.Nonce == rec.Nonce {
				rec.Nonce = ""
				receipts = append(receipts, rec)
				break
			}
		}
	}
	st.Receipts = receipts
	for i := range st.Grants {
		st.Grants[i].Nonce = ""
		st.Grants[i].PublicKey = ""
	}
	pub, maint := s.projectSkills.Rights(r.Context(), c.by, r.PathValue("name"))
	writeJSON(w, 200, api.ProjectSkillList{Grants: st.Grants, Receipts: st.Receipts, Protocol: 1, Skills: st.Skills, Maintainers: st.Maintainers, PolicyEvents: st.PolicyEvents, CanPublish: pub, CanMaintain: maint})
}
func (s *Server) proposeProjectSkill(w http.ResponseWriter, r *http.Request, c projectCall) {
	if !s.skillsEnabled(w) {
		return
	}
	var in api.ProjectSkillContent
	if !decode(w, r, &in) {
		return
	}
	out, err := s.projectSkills.Propose(r.Context(), c.by, r.PathValue("name"), in, dryRun(r))
	if err != nil {
		writeError(w, err)
		return
	}
	if !dryRun(r) {
		s.recordAs(r, c.by, "project.skill.draft", out.Project, out.ID)
	}
	writeJSON(w, 201, out)
}
func (s *Server) actProjectSkill(w http.ResponseWriter, r *http.Request, c projectCall) {
	if !s.skillsEnabled(w) {
		return
	}
	var in api.ProjectSkillAction
	if !decode(w, r, &in) {
		return
	}
	out, err := s.projectSkills.Transition(r.Context(), c.by, r.PathValue("name"), r.PathValue("skill"), in.SHA256, in.Action, dryRun(r))
	if err != nil {
		writeError(w, err)
		return
	}
	if !dryRun(r) {
		s.recordAs(r, c.by, "project.skill."+in.Action, out.Project, out.ID)
	}
	if c.by.Agent != nil || c.by.Via != nil {
		out.Content.Files = nil
	}
	writeJSON(w, 200, out)
}
func (s *Server) projectSkillMaintainers(w http.ResponseWriter, r *http.Request, c projectCall) {
	if !s.skillsEnabled(w) {
		return
	}
	var in api.ProjectSkillMaintainers
	if !decode(w, r, &in) {
		return
	}
	if err := s.projectSkills.SetMaintainers(r.Context(), c.by, r.PathValue("name"), in.Members, dryRun(r)); err != nil {
		writeError(w, err)
		return
	}
	if !dryRun(r) {
		s.recordAs(r, c.by, "project.skill.maintainers", r.PathValue("name"), "")
	}
	writeJSON(w, 200, map[string]bool{"ok": true})
}

// consentProjectSkill is a direct-person endpoint, never a generic spawn. Both
// Hub ownership and the computer's accepted owner are checked before any grant.
func (s *Server) consentProjectSkill(w http.ResponseWriter, r *http.Request, c projectCall) {
	if !s.skillsEnabled(w) {
		return
	}
	var in api.ProjectSkillConsentRequest
	if !decode(w, r, &in) {
		return
	}
	machine := r.PathValue("machine")
	pid, gen, err := s.projectSkills.PrepareConsent(r.Context(), c.by, r.PathValue("name"), in.SHA256, machine)
	if err != nil {
		writeError(w, err)
		return
	}
	consent := api.ProjectSkillComputerConsent{Project: pid, Owner: c.by.Member.ID, SHA256: in.SHA256, Nonce: security.IDs{}.New("psc"), Allow: in.Allow}
	g := domain.ProjectSkillGrant{Machine: machine, SHA256: in.SHA256, Nonce: consent.Nonce}
	if dryRun(r) {
		writeJSON(w, 200, map[string]bool{"dry_run": true})
		return
	}
	// Revoke Hub access first. A delayed local reply cannot re-enable it.
	if !in.Allow {
		if err = s.projectSkills.Consent(r.Context(), c.by, r.PathValue("name"), g, gen, false); err != nil {
			writeError(w, err)
			return
		}
	}
	b, _ := json.Marshal(api.SpawnRequest{CLI: api.ProjectSkillConsentCLI, SkillConsent: &consent})
	reply, err := s.machines.Spawn(r.Context(), machine, b, 40*time.Second)
	var res api.SpawnResult
	valid := false
	if err == nil && reply != nil && json.Unmarshal([]byte(reply.Body), &res) == nil && res.SkillConsent != nil {
		ack := *res.SkillConsent
		ack.PublicKey = ""
		valid = ack == consent && (!in.Allow || domain.ValidProjectSkillPublicKey(res.SkillConsent.PublicKey))
	}
	if !valid {
		if !in.Allow {
			writeJSON(w, 200, api.ProjectSkillConsentResult{Allowed: false, LocalCleanupPending: true})
			return
		}
		writeError(w, domain.Errf(domain.CodeInvalidState, "computer did not confirm project skill approval; check it is online and upgraded"))
		return
	}
	if in.Allow {
		g.PublicKey = res.SkillConsent.PublicKey
		if err = s.projectSkills.Consent(r.Context(), c.by, r.PathValue("name"), g, gen, true); err != nil {
			writeError(w, err)
			return
		}
	}
	s.recordAs(r, c.by, "project.skill.computer", pid, in.SHA256)
	writeJSON(w, 200, api.ProjectSkillConsentResult{Allowed: in.Allow})
}
func (s *Server) skillTask(w http.ResponseWriter, r *http.Request, c projectCall, task string) bool {
	if c.by.Agent == nil {
		writeError(w, skillHTTPDenied())
		return false
	}
	m, e := s.messages.Get(r.Context(), c.by.Agent, task)
	if e != nil {
		writeError(w, e)
		return false
	}
	if m.To != c.by.Agent.Name || m.Project != r.PathValue("name") || m.Status != domain.StatusAcked {
		writeError(w, skillHTTPDenied())
		return false
	}
	return true
}
func skillHTTPDenied() error {
	return domain.Errf(domain.CodePermissionDenied, "project skill distribution requires this agent's active project task")
}
func (s *Server) skillManifest(w http.ResponseWriter, r *http.Request, c projectCall) {
	if !s.skillsEnabled(w) || !s.skillTask(w, r, c, r.URL.Query().Get("task")) {
		return
	}
	skills, grants, e := s.projectSkills.Manifest(r.Context(), c.by.Agent, r.PathValue("name"))
	if e != nil {
		writeError(w, e)
		return
	}
	for i := range skills {
		skills[i].Content.Files = nil
	}
	for i := range grants {
		grants[i].Nonce = ""
		grants[i].PublicKey = ""
	}
	writeJSON(w, 200, api.ProjectSkillManifest{Skills: skills, Grants: grants})
}
func (s *Server) skillReceipt(w http.ResponseWriter, r *http.Request, c projectCall) {
	if !s.skillsEnabled(w) {
		return
	}
	var in domain.ProjectSkillReceipt
	if !decode(w, r, &in) {
		return
	}
	if !s.skillTask(w, r, c, in.Task) {
		return
	}
	if e := s.projectSkills.Receipt(r.Context(), c.by.Agent, r.PathValue("name"), in); e != nil {
		writeError(w, e)
		return
	}
	writeJSON(w, 200, map[string]bool{"ok": true})
}

func (s *Server) getProjectSkill(w http.ResponseWriter, r *http.Request, c projectCall) {
	if !s.skillsEnabled(w) {
		return
	}
	st, e := s.projectSkills.List(r.Context(), c.by, r.PathValue("name"))
	if e != nil {
		writeError(w, e)
		return
	}
	for _, sk := range st.Skills {
		if sk.ID == r.PathValue("skill") {
			writeJSON(w, 200, sk)
			return
		}
	}
	writeError(w, domain.Errf(domain.CodeNotFound, "project skill not found"))
}

func (s *Server) skillBundle(w http.ResponseWriter, r *http.Request, c projectCall) {
	if !s.skillsEnabled(w) {
		return
	}
	var in api.ProjectSkillBundleRequest
	if !decode(w, r, &in) {
		return
	}
	if !s.skillTask(w, r, c, in.Task) {
		return
	}
	skills, grants, e := s.projectSkills.Manifest(r.Context(), c.by.Agent, r.PathValue("name"))
	if e != nil {
		writeError(w, e)
		return
	}
	for i, sk := range skills {
		if sk.ID == r.PathValue("skill") && sk.SHA256 == in.SHA256 && in.Nonce != "" && grants[i].Nonce == in.Nonce && domain.VerifyProjectSkillProof(grants[i], sk.Project, in.Task, string(c.by.Agent.Name), "bundle", in.Signature) {
			writeJSON(w, 200, sk)
			return
		}
	}
	writeError(w, skillHTTPDenied())
}
