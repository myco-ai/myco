package app

import (
	"context"
	"github.com/myco-ai/myco/internal/domain"
	"sort"
	"sync"
)

// MCPService stores public definitions; credentials never pass through this service.
type MCPService struct {
	repo     domain.MCPRepository
	projects *ProjectService
	mu       sync.Mutex
}

func NewMCPService(r domain.MCPRepository, p *ProjectService) *MCPService {
	return &MCPService{repo: r, projects: p}
}
func (s *MCPService) scope(ctx context.Context, by Actor, project string, write bool) (string, error) {
	if project == "" {
		if write && !by.Manages() {
			return "", denied("manage workspace MCP definitions")
		}
		return "", nil
	}
	v, e := s.projects.Get(ctx, by, project)
	if e != nil {
		return "", e
	}
	edit, _ := s.projects.Rights(by, v)
	if write && (!edit || v.Project.Archived) {
		return "", denied("edit project MCP definitions")
	}
	return v.Project.ID, nil
}
func (s *MCPService) List(ctx context.Context, by Actor, project string) (map[string]domain.MCPDefinition, error) {
	scope, e := s.scope(ctx, by, project, false)
	if e != nil {
		return nil, e
	}
	return s.repo.Get(ctx, scope)
}
func (s *MCPService) Set(ctx context.Context, by Actor, project string, defs map[string]domain.MCPDefinition, dry bool) error {
	scope, e := s.scope(ctx, by, project, true)
	if e != nil {
		return e
	}
	if len(defs) > 100 {
		return domain.Errf(domain.CodeInvalidArgument, "at most 100 MCP servers per scope")
	}
	for name, d := range defs {
		if d.Name == "" {
			d.Name = name
		}
		if d.Name != name {
			return domain.Errf(domain.CodeInvalidArgument, "MCP name must match its map key")
		}
		if e = d.Validate(project != ""); e != nil {
			return e
		}
		if d.Transport == "stdio" && !by.Manages() {
			return denied("add stdio MCP (workspace owner/admin only)")
		}
		defs[name] = d
	}
	if dry {
		return nil
	}
	return s.repo.Put(ctx, scope, defs)
}

// UpdateWorkspace serializes read/modify/write so simultaneous additions are retained.
func (s *MCPService) UpdateWorkspace(ctx context.Context, by Actor, d domain.MCPDefinition, remove, dry bool) ([]domain.MCPDefinition, error) {
	s.mu.Lock()
	defer s.mu.Unlock()
	defs, e := s.List(ctx, by, "")
	if e != nil {
		return nil, e
	}
	if !domain.ValidMCPName(d.Name) {
		return nil, domain.Errf(domain.CodeInvalidArgument, "invalid MCP server name")
	}
	if remove {
		delete(defs, d.Name)
	} else {
		defs[d.Name] = d
	}
	if e = s.Set(ctx, by, "", defs, dry); e != nil {
		return nil, e
	}
	return SortedMCP(defs), nil
}
func SortedMCP(defs map[string]domain.MCPDefinition) []domain.MCPDefinition {
	out := make([]domain.MCPDefinition, 0, len(defs))
	for _, d := range defs {
		out = append(out, d)
	}
	sort.Slice(out, func(i, j int) bool { return out[i].Name < out[j].Name })
	return out
}
