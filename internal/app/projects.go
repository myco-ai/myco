package app

import (
	"bytes"
	"context"
	"io"
	"mime"
	"net/http"
	"path/filepath"
	"slices"
	"strings"
	"sync"
	"unicode/utf8"

	"github.com/myco-ai/myco/internal/domain"
)

// ProjectService: projects, their members (nodes) and shared documents, and
// who may see or change them.
//
// People see a project they own, one with a node of theirs in it, or one
// open to the team; the hub's owner and admins see every one. An agent sees
// projects it is in, those of its owner, and team ones. A project's owner
// and the hub's managers edit it; so do its coordinator agents (its
// content, its members' cards, and adding nodes of their own owner). Only
// people change who coordinates, the visibility, or archive it.
type ProjectService struct {
	projects domain.ProjectRepository
	agents   domain.AgentRepository
	ids      IDGenerator
	clock    Clock
	blobs    domain.BlobStore // nil: text files only
	// superagent tells whether an agent is someone's superagent (nil:
	// none are): a superagent works for its owner across the workspace and
	// is in no project.
	superagent    func(ctx context.Context, agent domain.AgentName) bool
	storagePolicy ProjectStoragePolicy
	checkDisk     func(int64) error
	storageMu     sync.Mutex // serialize quota checks and file metadata mutations
	memMu         sync.Mutex // one memory entry added at a time
}

// SetSuperagents tells projects which agents are superagents.
func (s *ProjectService) SetSuperagents(f func(ctx context.Context, agent domain.AgentName) bool) {
	s.superagent = f
}

// SetBlobs lets projects keep uploaded files of any kind.
func (s *ProjectService) SetBlobs(b domain.BlobStore) { s.blobs = b }

// NewProjectService wires the project use cases.
func NewProjectService(projects domain.ProjectRepository, agents domain.AgentRepository, ids IDGenerator, clock Clock) *ProjectService {
	return &ProjectService{projects: projects, agents: agents, ids: ids, clock: clock, storagePolicy: DefaultProjectStoragePolicy()}
}

// ProjectView is a project with its members and documents.
type ProjectView struct {
	Project *domain.Project
	Members []*domain.ProjectMember
	Docs    []*domain.ProjectDoc
}

func (s *ProjectService) load(ctx context.Context, name string) (*ProjectView, error) {
	p, err := s.projects.Get(ctx, name)
	if err != nil {
		return nil, err
	}
	ms, err := s.projects.Members(ctx, p.ID)
	if err != nil {
		return nil, err
	}
	docs, err := s.projects.Docs(ctx, p.ID)
	if err != nil {
		return nil, err
	}
	return &ProjectView{Project: p, Members: ms, Docs: docs}, nil
}

func (v *ProjectView) member(name domain.AgentName) *domain.ProjectMember {
	for _, m := range v.Members {
		if m.Agent == name {
			return m
		}
	}
	return nil
}

// sees reports whether by may see the project.
func (s *ProjectService) sees(ctx context.Context, by Actor, v *ProjectView) bool {
	p := v.Project
	switch {
	case by.Manages(), p.Visibility == domain.ProjectTeam:
		return true
	case by.Agent != nil:
		return v.member(by.Agent.Name) != nil || (p.Owner != "" && by.Agent.Owner == p.Owner)
	case by.Member != nil:
		if p.Owner == by.Member.ID {
			return true
		}
		for _, m := range v.Members {
			if a, err := s.agents.Get(ctx, m.Agent); err == nil && a.Owner == by.Member.ID {
				return true
			}
		}
	}
	return false
}

// coordinates reports whether agent coordinates the project.
func (v *ProjectView) coordinates(a *domain.Agent) bool {
	m := v.member(a.Name)
	return m != nil && m.Role == domain.ProjectRoleCoordinator
}

// edits reports whether by may change the project's content.
func (s *ProjectService) edits(by Actor, v *ProjectView) bool {
	if v.Project.Archived {
		return s.manages(by, v)
	}
	if by.Agent != nil {
		return v.coordinates(by.Agent)
	}
	return s.manages(by, v)
}

// manages reports whether by may change roles, visibility, or archive it:
// people only.
func (s *ProjectService) manages(by Actor, v *ProjectView) bool {
	if by.Agent != nil {
		return false
	}
	return by.Manages() || (by.Member != nil && v.Project.Owner == by.Member.ID)
}

func denied(what string) error {
	return domain.Errf(domain.CodePermissionDenied, "you may not %s", what).
		WithSuggestion("ask the project's owner, a coordinator of it, or the hub's admin")
}

func hidden(name string) error {
	return domain.Errf(domain.CodeNotFound, "project %s not found", name).
		WithSuggestion("list projects with: myco project list")
}

// Create starts a project owned by the person creating it.
func (s *ProjectService) Create(ctx context.Context, by Actor, ownerID, name, title, goal, visibility string) (*ProjectView, error) {
	if by.Agent != nil {
		return nil, denied("create projects (people create them in the app or with their own credentials)")
	}
	n, err := domain.ParseProjectName(name)
	if err != nil {
		return nil, err
	}
	vis, err := domain.ParseProjectVisibility(visibility)
	if err != nil {
		return nil, err
	}
	now := s.clock.Now()
	p := &domain.Project{ID: s.ids.New("prj"), Name: n, Visibility: vis, Owner: ownerID, CreatedAt: now, UpdatedAt: now}
	if title == "" {
		title = n
	}
	if err := p.Apply(domain.ProjectEdit{Title: &title, Goal: &goal}, now); err != nil {
		return nil, err
	}
	if err := s.projects.Create(ctx, p); err != nil {
		return nil, err
	}
	return &ProjectView{Project: p}, nil
}

// List returns the projects by may see; mine keeps those it takes part in
// (an agent: is a member; a person: owns, or has a node in).
func (s *ProjectService) List(ctx context.Context, by Actor, mine bool) ([]*ProjectView, error) {
	all, err := s.projects.List(ctx)
	if err != nil {
		return nil, err
	}
	var out []*ProjectView
	for _, p := range all {
		v, err := s.load(ctx, p.ID)
		if err != nil {
			return nil, err
		}
		if !s.sees(ctx, by, v) {
			continue
		}
		if mine && !s.involved(ctx, by, v) {
			continue
		}
		out = append(out, v)
	}
	return out, nil
}

func (s *ProjectService) involved(ctx context.Context, by Actor, v *ProjectView) bool {
	switch {
	case by.Agent != nil:
		return v.member(by.Agent.Name) != nil
	case by.Member != nil:
		if v.Project.Owner == by.Member.ID {
			return true
		}
		for _, m := range v.Members {
			if a, err := s.agents.Get(ctx, m.Agent); err == nil && a.Owner == by.Member.ID {
				return true
			}
		}
		return false
	}
	return true
}

// Get returns a project by may see.
func (s *ProjectService) Get(ctx context.Context, by Actor, name string) (*ProjectView, error) {
	v, err := s.load(ctx, name)
	if err != nil {
		return nil, err
	}
	if !s.sees(ctx, by, v) {
		return nil, hidden(name)
	}
	return v, nil
}

// Edit changes a project's title, goal, brief or links.
func (s *ProjectService) Edit(ctx context.Context, by Actor, name string, e domain.ProjectEdit) (*ProjectView, error) {
	v, err := s.Get(ctx, by, name)
	if err != nil {
		return nil, err
	}
	if !s.edits(by, v) {
		return nil, denied("edit project " + v.Project.Name)
	}
	if err := v.Project.Apply(e, s.clock.Now()); err != nil {
		return nil, err
	}
	return v, s.projects.Save(ctx, v.Project)
}

// SetGroups replaces the project's groups (groups non-nil: the full,
// ordered list) and moves members between them (assign: agent → group, ""
// = ungrouped), in one transaction. Members of a group no longer listed
// become ungrouped. Whoever edits the project may.
func (s *ProjectService) SetGroups(ctx context.Context, by Actor, name string, groups *[]string, assign map[string]string) (*ProjectView, error) {
	v, err := s.Get(ctx, by, name)
	if err != nil {
		return nil, err
	}
	if !s.edits(by, v) {
		return nil, denied("change the groups of project " + v.Project.Name)
	}
	a := make(map[domain.AgentName]string, len(assign))
	for k, g := range assign {
		a[domain.AgentName(k)] = g
	}
	changed, err := v.Project.ApplyGroups(v.Members, groups, a, s.clock.Now())
	if err != nil {
		return nil, err
	}
	return v, s.projects.SaveGroups(ctx, v.Project, changed)
}

// Settle changes what only people decide: visibility and archiving.
func (s *ProjectService) Settle(ctx context.Context, by Actor, name string, visibility *string, archived *bool) (*ProjectView, error) {
	v, err := s.Get(ctx, by, name)
	if err != nil {
		return nil, err
	}
	if !s.manages(by, v) {
		return nil, denied("change the visibility of project " + v.Project.Name + " or archive it")
	}
	if visibility != nil {
		vis, err := domain.ParseProjectVisibility(*visibility)
		if err != nil {
			return nil, err
		}
		v.Project.Visibility = vis
	}
	if archived != nil {
		v.Project.Archived = *archived
	}
	v.Project.UpdatedAt = s.clock.Now()
	return v, s.projects.Save(ctx, v.Project)
}

// Delete removes a project with its members and documents.
func (s *ProjectService) Delete(ctx context.Context, by Actor, name string) (*ProjectView, error) {
	s.storageMu.Lock()
	defer s.storageMu.Unlock()
	v, err := s.Get(ctx, by, name)
	if err != nil {
		return nil, err
	}
	if !s.manages(by, v) {
		return nil, denied("delete project " + v.Project.Name)
	}
	if err := s.projects.Delete(ctx, v.Project.ID); err != nil {
		return nil, err
	}
	for _, d := range v.Docs {
		if d.IsBlob() && s.blobs != nil {
			_ = s.blobs.Delete(ctx, d.Blob)
		}
	}
	return v, nil
}

// MemberEdit adds a node to a project or changes its role, note or group;
// nil fields stay as they are (a new member defaults to member, no note,
// ungrouped).
type MemberEdit struct {
	Role *string
	Note *string
	// Group is one of the project's groups; "" takes it out of its group.
	Group *string
}

// PutMember adds agent to the project, or changes its role or note.
//
// Adding a node takes owning it (a person who owns it, the hub's managers),
// or being it (an agent joining a project it can see), or coordinating the
// project with the same owner as the node. Making a coordinator is for
// people who manage the project. A note can be changed by those who edit
// the project and by the node's owner.
func (s *ProjectService) PutMember(ctx context.Context, by Actor, name string, agent string, e MemberEdit, byName string) (*ProjectView, *domain.ProjectMember, error) {
	v, err := s.Get(ctx, by, name)
	if err != nil {
		return nil, nil, err
	}
	a, err := s.agents.Get(ctx, domain.AgentName(agent))
	if err != nil {
		return nil, nil, err
	}
	if v.Project.Archived {
		return nil, nil, domain.Errf(domain.CodeInvalidState, "project %s is archived", v.Project.Name)
	}
	m := v.member(a.Name)
	if m == nil {
		if s.superagent != nil && s.superagent(ctx, a.Name) {
			return nil, nil, domain.Errf(domain.CodeInvalidArgument, "%s is a superagent: it works for its owner across the workspace and joins no project", a.Name).
				WithSuggestion("add another agent, or make a different agent the superagent first")
		}
		if !s.mayAdd(by, v, a) {
			return nil, nil, denied("add " + string(a.Name) + " to project " + v.Project.Name + " (a node joins through its owner)")
		}
		m = &domain.ProjectMember{Project: v.Project.ID, Agent: a.Name, Role: domain.ProjectRoleMember, AddedBy: byName, AddedAt: s.clock.Now()}
		v.Members = append(v.Members, m)
	}
	if e.Role != nil {
		role, err := domain.ParseProjectRole(*e.Role)
		if err != nil {
			return nil, nil, err
		}
		if role != m.Role && !s.manages(by, v) {
			return nil, nil, denied("change who coordinates project " + v.Project.Name)
		}
		m.Role = role
	}
	if e.Note != nil {
		note, err := domain.CheckNote(*e.Note)
		if err != nil {
			return nil, nil, err
		}
		if note != m.Note && !s.edits(by, v) && !owns(by, a) {
			return nil, nil, denied("change what " + string(a.Name) + " does in project " + v.Project.Name)
		}
		m.Note = note
	}
	if e.Group != nil {
		g, err := domain.CheckMemberGroup(v.Project.Groups, *e.Group)
		if err != nil {
			return nil, nil, err
		}
		if g != m.Group && !s.edits(by, v) {
			return nil, nil, denied("change the group of " + string(a.Name) + " in project " + v.Project.Name)
		}
		m.Group = g
	}
	return v, m, s.projects.PutMember(ctx, m)
}

func owns(by Actor, a *domain.Agent) bool {
	if by.Agent != nil {
		return by.Agent.Name == a.Name
	}
	return by.Owns(a.Owner)
}

func (s *ProjectService) mayAdd(by Actor, v *ProjectView, a *domain.Agent) bool {
	if by.Agent != nil {
		if by.Agent.Name == a.Name {
			return true // joining a project it can see
		}
		return v.coordinates(by.Agent) && by.Agent.Owner != "" && by.Agent.Owner == a.Owner
	}
	return by.Owns(a.Owner)
}

// RemoveMember takes a node out of a project: its owner, the node itself,
// or someone who edits the project.
func (s *ProjectService) RemoveMember(ctx context.Context, by Actor, name, agent string) (*ProjectView, error) {
	v, err := s.Get(ctx, by, name)
	if err != nil {
		return nil, err
	}
	m := v.member(domain.AgentName(agent))
	if m == nil {
		return nil, domain.Errf(domain.CodeNotFound, "%s is not in project %s", agent, v.Project.Name)
	}
	a, _ := s.agents.Get(ctx, domain.AgentName(agent))
	allowed := s.edits(by, v) || (a != nil && owns(by, a))
	// A coordinator does not remove another coordinator: people decide that.
	if by.Agent != nil && m.Role == domain.ProjectRoleCoordinator && by.Agent.Name != m.Agent {
		allowed = false
	}
	if !allowed {
		return nil, denied("remove " + agent + " from project " + v.Project.Name)
	}
	if err := s.projects.DeleteMember(ctx, v.Project.ID, m.Agent); err != nil {
		return nil, err
	}
	v.Members = slices.DeleteFunc(v.Members, func(x *domain.ProjectMember) bool { return x.Agent == m.Agent })
	return v, nil
}

// PutDoc writes a shared document.
func (s *ProjectService) PutDoc(ctx context.Context, by Actor, name, doc, body, byName string) (*domain.ProjectDoc, error) {
	s.storageMu.Lock()
	defer s.storageMu.Unlock()
	v, err := s.Get(ctx, by, name)
	if err != nil {
		return nil, err
	}
	if !s.edits(by, v) {
		return nil, denied("change the documents of project " + v.Project.Name)
	}
	n, err := domain.ParseDocName(doc)
	if err != nil {
		return nil, err
	}
	if err := domain.CheckDocBody(body); err != nil {
		return nil, err
	}
	d := &domain.ProjectDoc{Project: v.Project.ID, Name: n, Body: body, UpdatedBy: byName, UpdatedAt: s.clock.Now()}
	d.Size = int64(len(d.Body))
	if err := s.checkStorage(v, d); err != nil {
		return nil, err
	}
	return d, s.saveContextDoc(ctx, v, d)
}

// AddMemory appends an entry to the project's memory: any member node may,
// besides those who edit the project, and the people who see it.
func (s *ProjectService) AddMemory(ctx context.Context, by Actor, name, text, byName string) (*domain.ProjectDoc, error) {
	s.storageMu.Lock()
	defer s.storageMu.Unlock()
	v, err := s.Get(ctx, by, name)
	if err != nil {
		return nil, err
	}
	may := s.edits(by, v)
	if !may && !v.Project.Archived {
		may = by.Agent == nil || v.member(by.Agent.Name) != nil
	}
	if !may {
		return nil, denied("add to the memory of project " + v.Project.Name)
	}
	s.memMu.Lock()
	defer s.memMu.Unlock()
	body := ""
	if d, err := s.projects.GetDoc(ctx, v.Project.ID, domain.ProjectMemoryDoc); err == nil {
		body = d.Body
	} else if !domain.IsCode(err, domain.CodeNotFound) {
		return nil, err
	}
	now := s.clock.Now()
	body, err = domain.AppendMemory(body, text, byName, now)
	if err != nil {
		return nil, err
	}
	d := &domain.ProjectDoc{Project: v.Project.ID, Name: domain.ProjectMemoryDoc, Body: body, UpdatedBy: byName, UpdatedAt: now}
	d.Size = int64(len(d.Body))
	if err := s.checkStorage(v, d); err != nil {
		return nil, err
	}
	return d, s.saveContextDoc(ctx, v, d)
}

// DeleteDoc removes a shared document or file: its editors, or whoever
// uploaded it.
func (s *ProjectService) DeleteDoc(ctx context.Context, by Actor, name, doc, byName string) error {
	s.storageMu.Lock()
	defer s.storageMu.Unlock()
	v, err := s.Get(ctx, by, name)
	if err != nil {
		return err
	}
	d := v.doc(doc)
	if d == nil {
		if n, err := domain.ParseDocName(doc); err == nil {
			d = v.doc(n)
		}
	}
	if d == nil {
		return domain.Errf(domain.CodeNotFound, "no file %s in project %s", doc, v.Project.Name)
	}
	if !s.edits(by, v) && (byName == "" || d.UpdatedBy != byName) {
		return denied("remove " + d.Name + " (only its uploader and the project's editors can)")
	}
	if err := s.projects.DeleteDoc(ctx, v.Project.ID, d.Name); err != nil {
		return err
	}
	if d.IsBlob() && s.blobs != nil {
		_ = s.blobs.Delete(ctx, d.Blob)
	}
	return nil
}

func (v *ProjectView) doc(name string) *domain.ProjectDoc {
	for _, d := range v.Docs {
		if d.Name == name {
			return d
		}
	}
	return nil
}

// textTypes are file types kept inline when small: agents read them with
// the project.
var textExts = []string{".md", ".markdown", ".txt", ".json", ".yaml", ".yml", ".toml", ".csv", ".html", ".xml", ".sh", ".go", ".ts", ".tsx", ".js", ".py", ".sql"}

func isText(name, contentType string, data []byte) bool {
	if !utf8.Valid(data) || bytes.IndexByte(data, 0) >= 0 {
		return false
	}
	if strings.HasPrefix(contentType, "text/") {
		return true
	}
	lower := strings.ToLower(name)
	for _, e := range textExts {
		if strings.HasSuffix(lower, e) {
			return true
		}
	}
	return false
}

// PutFile uploads (or replaces) a file in a project: anyone involved in it
// may add one (its member agents, the people whose nodes are in it, its
// editors); replacing someone else's is for editors.
func (s *ProjectService) PutFile(ctx context.Context, by Actor, name, file, contentType, byName string, r io.Reader) (*domain.ProjectDoc, error) {
	v, err := s.Get(ctx, by, name)
	if err != nil {
		return nil, err
	}
	if !s.edits(by, v) && !s.involved(ctx, by, v) {
		return nil, denied("add files to project " + v.Project.Name + " (its members and editors can)")
	}
	if v.Project.Archived {
		return nil, domain.Errf(domain.CodeInvalidState, "project %s is archived", v.Project.Name)
	}
	n, err := domain.ParseFileName(file)
	if err != nil {
		return nil, err
	}
	if err := s.mayWriteFile(ctx, by, v, n, byName); err != nil {
		return nil, err
	}
	if s.checkDisk != nil {
		if err := s.checkDisk(0); err != nil {
			return nil, err
		}
	}
	data, err := io.ReadAll(io.LimitReader(r, domain.MaxProjectFile+1))
	if err != nil {
		return nil, err
	}
	if len(data) > domain.MaxProjectFile {
		return nil, domain.Errf(domain.CodeInvalidArgument, "%s is larger than %d MB", n, domain.MaxProjectFile>>20).
			WithSuggestion("keep large files elsewhere and add a link to the project")
	}
	if contentType == "" || contentType == "application/octet-stream" {
		if t := mime.TypeByExtension(strings.ToLower(filepath.Ext(n))); t != "" {
			contentType = t
		} else if contentType == "" {
			contentType = http.DetectContentType(data)
		}
	}
	// Do not hold admission while a client streams its request body. Reload
	// after acquiring it so simultaneous uploads cannot oversubscribe quotas.
	s.storageMu.Lock()
	defer s.storageMu.Unlock()
	v, err = s.Get(ctx, by, name)
	if err != nil {
		return nil, err
	}
	if err = s.mayWriteFile(ctx, by, v, n, byName); err != nil {
		return nil, err
	}
	prev := v.doc(n)
	d := &domain.ProjectDoc{Project: v.Project.ID, Name: n, ContentType: contentType, Size: int64(len(data)), UpdatedBy: byName, UpdatedAt: s.clock.Now()}
	if len(data) <= domain.MaxProjectText && isText(n, contentType, data) {
		d.Body = string(data)
	} else {
		if s.blobs == nil {
			return nil, domain.Errf(domain.CodeInvalidArgument, "this hub keeps text files only (up to 64 KB)")
		}
		d.Blob = s.ids.New("pfile")
	}
	if err := s.checkStorage(v, d); err != nil {
		return nil, err
	}
	if d.IsBlob() {
		if _, _, err := s.blobs.Put(ctx, d.Blob, bytes.NewReader(data), domain.MaxProjectFile); err != nil {
			return nil, err
		}
	}
	if err := s.projects.PutDoc(ctx, d); err != nil {
		if d.IsBlob() {
			_ = s.blobs.Delete(ctx, d.Blob)
		}
		return nil, err
	}
	if prev != nil && prev.IsBlob() && s.blobs != nil {
		_ = s.blobs.Delete(ctx, prev.Blob)
	}
	return d, nil
}

// OpenFile returns a project file and its content, for whoever may see the
// project.
func (s *ProjectService) OpenFile(ctx context.Context, by Actor, name, file string) (*domain.ProjectDoc, io.ReadCloser, error) {
	v, err := s.Get(ctx, by, name)
	if err != nil {
		return nil, nil, err
	}
	d := v.doc(file)
	if d == nil {
		if n, err := domain.ParseDocName(file); err == nil {
			d = v.doc(n)
		}
	}
	if d == nil {
		return nil, nil, domain.Errf(domain.CodeNotFound, "no file %s in project %s", file, v.Project.Name)
	}
	if !d.IsBlob() {
		return d, io.NopCloser(strings.NewReader(d.Body)), nil
	}
	if s.blobs == nil {
		return nil, nil, domain.Errf(domain.CodeNotFound, "file %s is not available on this hub", d.Name)
	}
	rc, err := s.blobs.Open(ctx, d.Blob)
	return d, rc, err
}

// MayEditCard reports whether editor (an agent) may change target's card:
// it coordinates an active project target is in.
func (s *ProjectService) MayEditCard(ctx context.Context, editor, target *domain.Agent) (bool, error) {
	if editor.Name == target.Name {
		return false, nil
	}
	mine, err := s.projects.MembershipsOf(ctx, editor.Name)
	if err != nil {
		return false, err
	}
	for _, m := range mine {
		if m.Role != domain.ProjectRoleCoordinator {
			continue
		}
		v, err := s.load(ctx, m.Project)
		if err != nil || v.Project.Archived {
			continue
		}
		if v.member(target.Name) != nil {
			return true, nil
		}
	}
	return false, nil
}

// Of lists the projects an agent is in (for its card).
func (s *ProjectService) Of(ctx context.Context, agent domain.AgentName) ([]*domain.ProjectMember, map[string]*domain.Project, error) {
	ms, err := s.projects.MembershipsOf(ctx, agent)
	if err != nil {
		return nil, nil, err
	}
	byID := map[string]*domain.Project{}
	for _, m := range ms {
		if p, err := s.projects.Get(ctx, m.Project); err == nil {
			byID[m.Project] = p
		}
	}
	return ms, byID, nil
}

// NamesOf lists the projects an agent is in by title (or name), archived
// ones too.
func (s *ProjectService) NamesOf(ctx context.Context, agent domain.AgentName) ([]string, error) {
	ms, byID, err := s.Of(ctx, agent)
	if err != nil {
		return nil, err
	}
	out := make([]string, 0, len(ms))
	for _, m := range ms {
		p := byID[m.Project]
		if p == nil {
			continue
		}
		if p.Title != "" && p.Title != p.Name {
			out = append(out, p.Title+" ("+p.Name+")")
		} else {
			out = append(out, p.Name)
		}
	}
	return out, nil
}

// ForgetAgent takes a removed agent out of every project.
func (s *ProjectService) ForgetAgent(ctx context.Context, agent domain.AgentName) error {
	return s.projects.DeleteAgent(ctx, agent)
}

// Rights says what by may do with a project it sees: edit its content,
// manage it (roles, visibility, archive, delete).
func (s *ProjectService) Rights(by Actor, v *ProjectView) (edit, manage bool) {
	return s.edits(by, v), s.manages(by, v)
}

// MayAddFiles checks that by may add material (files, pages) to a project,
// as PutFile does, and returns the project's name.
func (s *ProjectService) MayAddFiles(ctx context.Context, by Actor, name string) (string, error) {
	v, err := s.Get(ctx, by, name)
	if err != nil {
		return "", err
	}
	if !s.edits(by, v) && !s.involved(ctx, by, v) {
		return "", denied("add to project " + v.Project.Name + " (its members and editors can)")
	}
	if v.Project.Archived {
		return "", domain.Errf(domain.CodeInvalidState, "project %s is archived", v.Project.Name)
	}
	return v.Project.Name, nil
}

// Sees reports whether by may see the project.
func (s *ProjectService) Sees(ctx context.Context, by Actor, name string) bool {
	_, err := s.Get(ctx, by, name)
	return err == nil
}

// SetMachine lets the project's coordinators start agents on a computer
// (allow), or no longer (people who manage the project only; a superagent
// for its owner, or an approved request).
func (s *ProjectService) SetMachine(ctx context.Context, by Actor, name, machine string, allow bool) (*ProjectView, error) {
	v, err := s.Get(ctx, by, name)
	if err != nil {
		return nil, err
	}
	if !s.manages(by, v) {
		return nil, denied("choose the computers project " + v.Project.Name + " may start agents on")
	}
	machine = strings.TrimSpace(machine)
	if machine == "" {
		return nil, domain.Errf(domain.CodeInvalidArgument, "machine is required")
	}
	has := slices.Contains(v.Project.Machines, machine)
	switch {
	case allow && !has:
		v.Project.Machines = append(v.Project.Machines, machine)
	case !allow && has:
		v.Project.Machines = slices.DeleteFunc(slices.Clone(v.Project.Machines), func(m string) bool { return m == machine })
	default:
		return v, nil
	}
	v.Project.UpdatedAt = s.clock.Now()
	return v, s.projects.Save(ctx, v.Project)
}

// Coordinates reports whether agent coordinates the (active) project, and
// returns it.
func (s *ProjectService) Coordinates(ctx context.Context, agent *domain.Agent, name string) (*ProjectView, bool, error) {
	v, err := s.load(ctx, name)
	if err != nil {
		return nil, false, err
	}
	return v, !v.Project.Archived && v.coordinates(agent), nil
}

func (s *ProjectService) mayWriteFile(ctx context.Context, by Actor, v *ProjectView, n, byName string) error {
	if !s.edits(by, v) && !s.involved(ctx, by, v) {
		return denied("add files to project " + v.Project.Name)
	}
	if v.Project.Archived {
		return domain.Errf(domain.CodeInvalidState, "project %s is archived", v.Project.Name)
	}
	if prev := v.doc(n); prev != nil && !s.edits(by, v) && prev.UpdatedBy != byName {
		return denied("replace " + n + " (uploaded by " + prev.UpdatedBy + "); upload it under another name")
	}
	return nil
}
func (s *ProjectService) saveContextDoc(ctx context.Context, v *ProjectView, d *domain.ProjectDoc) error {
	if err := s.projects.PutDoc(ctx, d); err != nil {
		return err
	}
	if old := v.doc(d.Name); old != nil && old.IsBlob() && s.blobs != nil {
		_ = s.blobs.Delete(ctx, old.Blob)
	}
	return nil
}
