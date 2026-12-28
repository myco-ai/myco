package httpapi

import (
	"errors"
	"fmt"
	"io"
	"mime"
	"net/http"
	"strconv"

	"github.com/myco-ai/myco/internal/api"
	"github.com/myco-ai/myco/internal/app"
	"github.com/myco-ai/myco/internal/domain"
)

// Projects: a project groups nodes around a goal with a shared brief,
// documents and links. People (console or admin token) and agents (their
// own token) both use these endpoints; ProjectService decides who may do
// what.

func (s *Server) routeProjects(m *http.ServeMux) {
	m.HandleFunc("GET /v1/projects", s.projectCaller(s.listProjects))
	m.HandleFunc("POST /v1/projects", s.projectCaller(s.createProject))
	m.HandleFunc("GET /v1/projects/{name}/storage", s.projectCaller(s.getProjectStorage))
	m.HandleFunc("PUT /v1/projects/{name}/storage", s.projectCaller(s.setProjectStorage))
	m.HandleFunc("GET /v1/projects/{name}", s.projectCaller(s.getProject))
	m.HandleFunc("PATCH /v1/projects/{name}", s.projectCaller(s.updateProject))
	m.HandleFunc("DELETE /v1/projects/{name}", s.projectCaller(s.deleteProject))
	m.HandleFunc("PUT /v1/projects/{name}/members/{agent}", s.projectCaller(s.putProjectMember))
	m.HandleFunc("DELETE /v1/projects/{name}/members/{agent}", s.projectCaller(s.removeProjectMember))
	m.HandleFunc("GET /v1/projects/{name}/docs/{doc}", s.projectCaller(s.getProjectDoc))
	m.HandleFunc("PUT /v1/projects/{name}/docs/{doc}", s.projectCaller(s.putProjectDoc))
	m.HandleFunc("DELETE /v1/projects/{name}/docs/{doc}", s.projectCaller(s.deleteProjectDoc))
	m.HandleFunc("POST /v1/projects/{name}/memory", s.projectCaller(s.addProjectMemory))
	m.HandleFunc("PUT /v1/projects/{name}/files/{file}", s.projectCaller(s.putProjectFile))
	m.HandleFunc("GET /v1/projects/{name}/files/{file}", s.projectCaller(s.getProjectFile))
	m.HandleFunc("DELETE /v1/projects/{name}/files/{file}", s.projectCaller(s.deleteProjectDoc))
	s.projectSkillRoutes(m)
	s.projectMachineRoutes(m)
	s.projectInvitationRoutes(m)
	s.projectAutomationRoutes(m)
	s.coordinatorUnlockRoutes(m)
}

// projectCall is who calls: a person (console/admin token) or an agent.
type projectCall struct {
	by     app.Actor
	viewer domain.Viewer
}

func (s *Server) projectCaller(h func(w http.ResponseWriter, r *http.Request, c projectCall)) http.HandlerFunc {
	return func(w http.ResponseWriter, r *http.Request) {
		if s.projects == nil {
			writeError(w, domain.Errf(domain.CodeNotFound, "this hub has no projects"))
			return
		}
		if s.isAdmin(r) {
			h(w, r, projectCall{by: s.actorOf(r), viewer: s.viewerOf(r)})
			return
		}
		s.agent(func(w http.ResponseWriter, r *http.Request, a *domain.Agent) {
			h(w, r, projectCall{by: app.Actor{Agent: a}, viewer: domain.Viewer{Agent: a}})
		})(w, r)
	}
}

// seesProject checks that the person calling (from the app) can see a project.
func (s *Server) seesProject(r *http.Request, name string) error {
	if s.projects == nil {
		return domain.Errf(domain.CodeInvalidArgument, "this hub has no projects")
	}
	_, err := s.projects.Get(r.Context(), s.actorOf(r), name)
	return err
}

func (s *Server) recordAs(r *http.Request, by app.Actor, action, target, detail string) {
	if s.audit != nil {
		s.audit.Record(r.Context(), by, action, target, detail)
	}
}

func (s *Server) projectDTO(r *http.Request, c projectCall, v *app.ProjectView, bodies bool) api.Project {
	return s.projectDTOs(r, c, []*app.ProjectView{v}, bodies)[0]
}

// projectDTOs maps projects, their members' agents enriched in one go:
// enrich reads every agent's state, so once per member (23 members, a few
// projects) made a project read take over 20 seconds on a busy hub, past
// the App's 12-second limit for a call.
func (s *Server) projectDTOs(r *http.Request, c projectCall, views []*app.ProjectView, bodies bool) []api.Project {
	r = s.withQuotaReader(r)
	out := make([]api.Project, 0, len(views))
	var agents []*api.Agent
	// Members' agents are read once for the whole list, not one by one
	// (the App reads every project every few seconds). A name that is not
	// an agent's (an alias) is still resolved on its own.
	members := 0
	for _, v := range views {
		members += len(v.Members)
	}
	get := func(name string) (*domain.Agent, error) { return s.agents.Get(r.Context(), name) }
	if members > 1 {
		if all, err := s.agents.List(r.Context(), app.AgentFilter{}); err == nil {
			byName := make(map[string]*domain.Agent, len(all))
			for _, a := range all {
				byName[string(a.Name)] = a
			}
			get = func(name string) (*domain.Agent, error) {
				if a, ok := byName[name]; ok {
					return a, nil
				}
				return s.agents.Get(r.Context(), name)
			}
		}
	}
	for _, v := range views {
		p, a := s.projectDTOBare(r, c, v, bodies, get)
		out = append(out, p)
		agents = append(agents, a...)
	}
	if len(agents) > 0 {
		s.enrich(r.Context(), agents...)
	}
	return out
}

// projectDTOBare maps a project, leaving its members' agents for the
// caller to enrich (returned).
func (s *Server) projectDTOBare(r *http.Request, c projectCall, v *app.ProjectView, bodies bool, get func(string) (*domain.Agent, error)) (api.Project, []*api.Agent) {
	var agents []*api.Agent
	p := v.Project
	out := api.Project{CoordinatorInvites: p.CoordinatorInvites, CoordinatorAutomations: p.CoordinatorAutomations, Name: p.Name, Title: p.Title, Goal: p.Goal, Brief: p.Brief, Visibility: string(p.Visibility),
		OwnerID: p.Owner, Archived: p.Archived, CreatedAt: p.CreatedAt, UpdatedAt: p.UpdatedAt, Machines: append([]string{}, p.Machines...),
		Groups: append([]string{}, p.Groups...),
		Links:  make([]api.ProjectLink, 0, len(p.Links)), Members: make([]api.ProjectMember, 0, len(v.Members)), Docs: make([]api.ProjectDoc, 0, len(v.Docs))}
	if p.Owner != "" && s.members != nil {
		if m, err := s.members.Get(r.Context(), p.Owner); err == nil {
			out.Owner = m.Name
		}
	}
	for _, l := range p.Links {
		out.Links = append(out.Links, api.ProjectLink{Title: l.Title, URL: l.URL})
	}
	for _, m := range v.Members {
		pm := api.ProjectMember{Name: string(m.Agent), Role: string(m.Role), Note: m.Note, Group: m.Group, AddedBy: m.AddedBy, AddedAt: m.AddedAt}
		if a, err := get(string(m.Agent)); err == nil && c.viewer.Sees(a) {
			dto := s.agentDTO(r, a)
			pm.Agent = &dto
			agents = append(agents, &dto)
		}
		out.Members = append(out.Members, pm)
	}
	for _, d := range v.Docs {
		doc := docDTO(d)
		if bodies && !d.IsBlob() {
			doc.Body = d.Body
		}
		out.Docs = append(out.Docs, doc)
	}
	if s.projectSkills != nil {
		out.SkillsProtocol = 1
	}
	out.ProjectStorage = s.projectStorageDTO(c, v)
	out.CanEdit, out.CanManage = s.projects.Rights(c.by, v)
	return out, agents
}

func (s *Server) listProjects(w http.ResponseWriter, r *http.Request, c projectCall) {
	list, err := s.projects.List(r.Context(), c.by, r.URL.Query().Get("mine") == "true" || r.URL.Query().Get("mine") == "1")
	if err != nil {
		writeError(w, err)
		return
	}
	writeJSON(w, http.StatusOK, api.ProjectList{Projects: s.projectDTOs(r, c, list, false)})
}

func (s *Server) createProject(w http.ResponseWriter, r *http.Request, c projectCall) {
	var req api.CreateProjectRequest
	if !decode(w, r, &req) {
		return
	}
	v, err := s.projects.Create(r.Context(), c.by, s.ownerIDFor(r.Context(), c.by), req.Name, req.Title, req.Goal, req.Visibility)
	if err != nil {
		writeError(w, err)
		return
	}
	s.recordAs(r, c.by, "project.create", v.Project.Name, v.Project.Title)
	writeJSON(w, http.StatusCreated, s.projectDTO(r, c, v, false))
}

func (s *Server) getProject(w http.ResponseWriter, r *http.Request, c projectCall) {
	v, err := s.projects.Get(r.Context(), c.by, r.PathValue("name"))
	if err != nil {
		writeError(w, err)
		return
	}
	out := s.projectDTO(r, c, v, r.URL.Query().Get("docs") == "body")
	out.Memory = &api.ProjectDoc{Name: domain.ProjectMemoryDoc}
	for _, d := range v.Docs {
		if d.Name == domain.ProjectMemoryDoc && !d.IsBlob() {
			m := docDTO(d)
			m.Body = d.Body
			out.Memory = &m
		}
	}
	writeJSON(w, http.StatusOK, out)
}

func (s *Server) updateProject(w http.ResponseWriter, r *http.Request, c projectCall) {
	var req api.UpdateProjectRequest
	if !decode(w, r, &req) {
		return
	}
	name := r.PathValue("name")
	var (
		v   *app.ProjectView
		err error
	)
	if req.Visibility != nil || req.Archived != nil {
		if v, err = s.projects.Settle(r.Context(), c.by, name, req.Visibility, req.Archived); err != nil {
			writeError(w, err)
			return
		}
		s.recordAs(r, c.by, "project.settle", v.Project.Name, string(v.Project.Visibility)+map[bool]string{true: ", archived", false: ""}[v.Project.Archived])
	}
	if req.Title != nil || req.Goal != nil || req.Brief != nil || req.Links != nil {
		e := domain.ProjectEdit{Title: req.Title, Goal: req.Goal, Brief: req.Brief}
		if req.Links != nil {
			links := make([]domain.ProjectLink, 0, len(*req.Links))
			for _, l := range *req.Links {
				links = append(links, domain.ProjectLink{Title: l.Title, URL: l.URL})
			}
			e.Links = &links
		}
		if v, err = s.projects.Edit(r.Context(), c.by, name, e); err != nil {
			writeError(w, err)
			return
		}
		var what []string
		for _, f := range []struct {
			set  bool
			name string
		}{{req.Title != nil, "title"}, {req.Goal != nil, "goal"}, {req.Brief != nil, "brief"}, {req.Links != nil, "links"}} {
			if f.set {
				what = append(what, f.name)
			}
		}
		s.recordAs(r, c.by, "project.edit", v.Project.Name, joinComma(what))
	}
	if req.Groups != nil || req.MemberGroups != nil {
		if v, err = s.projects.SetGroups(r.Context(), c.by, name, req.Groups, req.MemberGroups); err != nil {
			writeError(w, err)
			return
		}
		detail := joinComma(v.Project.Groups)
		if len(req.MemberGroups) > 0 {
			detail += fmt.Sprintf(" (%d members moved)", len(req.MemberGroups))
		}
		s.recordAs(r, c.by, "project.groups", v.Project.Name, detail)
	}
	if v == nil {
		if v, err = s.projects.Get(r.Context(), c.by, name); err != nil {
			writeError(w, err)
			return
		}
	}
	writeJSON(w, http.StatusOK, s.projectDTO(r, c, v, false))
}

func joinComma(xs []string) string {
	out := ""
	for i, x := range xs {
		if i > 0 {
			out += ", "
		}
		out += x
	}
	return out
}

func (s *Server) deleteProject(w http.ResponseWriter, r *http.Request, c projectCall) {
	v, err := s.projects.Delete(r.Context(), c.by, r.PathValue("name"))
	if err != nil {
		writeError(w, err)
		return
	}
	s.recordAs(r, c.by, "project.delete", v.Project.Name, "")
	writeJSON(w, http.StatusOK, map[string]any{"project": v.Project.Name, "deleted": true})
}

func (s *Server) putProjectMember(w http.ResponseWriter, r *http.Request, c projectCall) {
	var req api.ProjectMemberRequest
	if !decode(w, r, &req) {
		return
	}
	agent := r.PathValue("agent")
	v, m, err := s.projects.PutMember(r.Context(), c.by, r.PathValue("name"), agent, app.MemberEdit{Role: req.Role, Note: req.Note, Group: req.Group}, c.by.Name())
	if err != nil {
		writeError(w, err)
		return
	}
	detail := string(m.Agent) + " " + string(m.Role)
	if req.Group != nil {
		detail += ", group " + strconv.Quote(m.Group)
	}
	s.recordAs(r, c.by, "project.member", v.Project.Name, detail)
	writeJSON(w, http.StatusOK, s.projectDTO(r, c, v, false))
}

func (s *Server) removeProjectMember(w http.ResponseWriter, r *http.Request, c projectCall) {
	v, err := s.projects.RemoveMember(r.Context(), c.by, r.PathValue("name"), r.PathValue("agent"))
	if err != nil {
		writeError(w, err)
		return
	}
	s.recordAs(r, c.by, "project.member_remove", v.Project.Name, r.PathValue("agent"))
	writeJSON(w, http.StatusOK, s.projectDTO(r, c, v, false))
}

func (s *Server) getProjectDoc(w http.ResponseWriter, r *http.Request, c projectCall) {
	v, err := s.projects.Get(r.Context(), c.by, r.PathValue("name"))
	if err != nil {
		writeError(w, err)
		return
	}
	want := r.PathValue("doc")
	n, _ := domain.ParseDocName(want)
	for _, d := range v.Docs {
		if d.Name == want || d.Name == n {
			out := docDTO(d)
			if !d.IsBlob() {
				out.Body = d.Body
			}
			writeJSON(w, http.StatusOK, out)
			return
		}
	}
	writeError(w, domain.Errf(domain.CodeNotFound, "document %s not found in project %s", want, v.Project.Name))
}

func docDTO(d *domain.ProjectDoc) api.ProjectDoc {
	size := int(d.Size)
	if !d.IsBlob() {
		size = len(d.Body)
	}
	return api.ProjectDoc{Name: d.Name, Size: size, UpdatedBy: d.UpdatedBy, UpdatedAt: d.UpdatedAt, ContentType: d.ContentType, Binary: d.IsBlob()}
}

// putProjectFile uploads a file: the request body is its content.
func (s *Server) putProjectFile(w http.ResponseWriter, r *http.Request, c projectCall) {
	d, err := s.projects.PutFile(r.Context(), c.by, r.PathValue("name"), r.PathValue("file"), r.Header.Get("Content-Type"), c.by.Name(), r.Body)
	if err != nil {
		var mbe *http.MaxBytesError
		if errors.As(err, &mbe) {
			err = domain.Errf(domain.CodeInvalidArgument, "the file is larger than %d MB", domain.MaxProjectFile>>20)
		}
		writeError(w, err)
		return
	}
	s.recordAs(r, c.by, "project.file", r.PathValue("name"), d.Name)
	writeJSON(w, http.StatusOK, docDTO(d))
}

// getProjectFile serves a file's content.
func (s *Server) getProjectFile(w http.ResponseWriter, r *http.Request, c projectCall) {
	d, rc, err := s.projects.OpenFile(r.Context(), c.by, r.PathValue("name"), r.PathValue("file"))
	if domain.IsCode(err, domain.CodeNotFound) && s.pageAttachments != nil {
		a, reader, e := s.pageAttachments.LegacyOpen(r.Context(), c.by, r.PathValue("name"), r.PathValue("file"))
		if e == nil {
			defer reader.Close()
			w.Header().Set("Content-Type", a.ContentType)
			w.Header().Set("Content-Disposition", mime.FormatMediaType("attachment", map[string]string{"filename": a.Name}))
			w.Header().Set("X-Content-Type-Options", "nosniff")
			w.Header().Set("Cache-Control", "private, no-store")
			io.Copy(w, reader)
			return
		}
		if !domain.IsCode(e, domain.CodeNotFound) {
			writeError(w, e)
			return
		}
	}
	if err != nil {
		writeError(w, err)
		return
	}
	defer rc.Close()
	ct := d.ContentType
	if ct == "" {
		ct = "text/markdown; charset=utf-8"
	}
	w.Header().Set("Content-Type", ct)
	w.Header().Set("Content-Disposition", mime.FormatMediaType("attachment", map[string]string{"filename": d.Name}))
	w.Header().Set("X-Content-Type-Options", "nosniff")
	io.Copy(w, rc)
}

func (s *Server) putProjectDoc(w http.ResponseWriter, r *http.Request, c projectCall) {
	var req api.ProjectDocRequest
	if !decode(w, r, &req) {
		return
	}
	d, err := s.projects.PutDoc(r.Context(), c.by, r.PathValue("name"), r.PathValue("doc"), req.Body, c.by.Name())
	if err != nil {
		writeError(w, err)
		return
	}
	s.recordAs(r, c.by, "project.doc", r.PathValue("name"), d.Name)
	writeJSON(w, http.StatusOK, api.ProjectDoc{Name: d.Name, Size: len(d.Body), UpdatedBy: d.UpdatedBy, UpdatedAt: d.UpdatedAt})
}

func (s *Server) addProjectMemory(w http.ResponseWriter, r *http.Request, c projectCall) {
	var req api.ProjectMemoryRequest
	if !decode(w, r, &req) {
		return
	}
	d, err := s.projects.AddMemory(r.Context(), c.by, r.PathValue("name"), req.Text, c.by.Name())
	if err != nil {
		writeError(w, err)
		return
	}
	s.recordAs(r, c.by, "project.memory", r.PathValue("name"), "")
	out := docDTO(d)
	out.Body = d.Body
	writeJSON(w, http.StatusOK, out)
}

func (s *Server) deleteProjectDoc(w http.ResponseWriter, r *http.Request, c projectCall) {
	doc := r.PathValue("doc")
	if doc == "" {
		doc = r.PathValue("file")
	}
	if err := s.projects.DeleteDoc(r.Context(), c.by, r.PathValue("name"), doc, c.by.Name()); err != nil {
		writeError(w, err)
		return
	}
	s.recordAs(r, c.by, "project.doc_remove", r.PathValue("name"), doc)
	writeJSON(w, http.StatusOK, map[string]any{"deleted": true})
}

func (s *Server) projectStorageDTO(c projectCall, v *app.ProjectView) api.ProjectStorage {
	u := s.projects.Storage(v)
	return api.ProjectStorage{FilesUsed: u.FilesUsed, FilesMax: u.FilesMax, BytesUsed: u.BytesUsed, BytesMax: u.BytesMax, DocsUsed: u.DocsUsed, DocsMax: domain.MaxProjectDocs, FilesMaxOverride: v.Project.FilesMax, BytesMaxOverride: v.Project.BytesMax, CanManageStorage: c.by.Manages() && c.by.Agent == nil && c.by.Via == nil}
}
func (s *Server) getProjectStorage(w http.ResponseWriter, r *http.Request, c projectCall) {
	v, err := s.projects.Get(r.Context(), c.by, r.PathValue("name"))
	if err != nil {
		writeError(w, err)
		return
	}
	writeJSON(w, http.StatusOK, s.projectStorageDTO(c, v))
}
func (s *Server) setProjectStorage(w http.ResponseWriter, r *http.Request, c projectCall) {
	var in api.ProjectStorageRequest
	if !decode(w, r, &in) {
		return
	}
	v, err := s.projects.SetStorageLimits(r.Context(), c.by, r.PathValue("name"), in.FilesMax, in.BytesMax)
	if err != nil {
		writeError(w, err)
		return
	}
	s.recordAs(r, c.by, "project.storage", v.Project.Name, fmt.Sprintf("files=%d bytes=%d", in.FilesMax, in.BytesMax))
	writeJSON(w, http.StatusOK, s.projectStorageDTO(c, v))
}
