package httpapi

import (
	"encoding/base64"
	"encoding/json"
	"net/http"
	"slices"
	"strconv"
	"strings"
	"time"

	"github.com/myco-ai/myco/internal/api"
	"github.com/myco-ai/myco/internal/app"
	"github.com/myco-ai/myco/internal/domain"
)

func (s *Server) SetForkHistory(repo domain.ForkHistoryRepository) { s.forkHistory = repo }

type forkHistoryPlan struct {
	provenance            domain.ForkHistory
	existing              map[string]bool
	machineID, owner, cli string
}

func (s *Server) prepareForkHistory(r *http.Request, in api.SpawnRequest) (*forkHistoryPlan, error) {
	if in.ForkFrom == "" {
		if in.ForkSourceID != "" {
			return nil, domain.Errf(domain.CodeInvalidArgument, "fork_source_id requires fork_from")
		}
		return nil, nil
	}
	if s.forkHistory == nil {
		return nil, domain.Errf(domain.CodeInvalidState, "this Hub cannot record copy provenance")
	}
	agents, err := s.agents.List(r.Context(), app.AgentFilter{})
	if err != nil {
		return nil, err
	}
	machine, err := s.machines.Get(r.Context(), r.PathValue("id"))
	// Legacy environment-only computers can still import a local session.
	// They cannot establish an explicit source-agent history relationship.
	if domain.IsCode(err, domain.CodeNotFound) && in.ForkSourceID == "" {
		views, _, listErr := s.machines.List(r.Context())
		if listErr != nil {
			return nil, listErr
		}
		for _, v := range views {
			if v.Legacy && v.ID == r.PathValue("id") {
				m := v.Machine
				machine, err = &m, nil
				break
			}
		}
	}
	if err != nil {
		return nil, err
	}
	p := &forkHistoryPlan{provenance: domain.ForkHistory{CopiedAt: time.Now().UTC().Truncate(time.Millisecond)}, existing: map[string]bool{}, machineID: machine.ID, owner: machine.Owner, cli: strings.TrimSpace(in.CLI)}
	if p.cli == "" {
		// Keep the existing machine spawn default when checking provenance.
		p.cli = "claude"
	}
	var source *domain.Agent
	for _, a := range agents {
		p.existing[a.ID] = true
		if a.ID == in.ForkSourceID {
			source = a
		}
	}
	if in.ForkSourceID == "" {
		return p, nil
	}
	if source == nil || !s.viewerOf(r).Sees(source) {
		return nil, domain.Errf(domain.CodeNotFound, "copy source is unavailable")
	}
	if source.MachineID != machine.ID || source.Binding.Harness != p.cli || source.Binding.SessionID != in.ForkFrom {
		return nil, domain.Errf(domain.CodeInvalidArgument, "copy source does not match the requested machine, CLI and session")
	}
	p.provenance.SourceID = source.ID
	p.provenance.SourceName = source.Name
	p.provenance.SourceDisplayName = source.DisplayName
	return p, nil
}

func (s *Server) recordForkHistory(r *http.Request, in api.SpawnRequest, res api.SpawnResult, p *forkHistoryPlan) error {
	if p == nil {
		return nil
	}
	a, err := s.agents.Get(r.Context(), res.Agent)
	if err != nil {
		return domain.Errf(domain.CodeInvalidState, "session started but its copy identity could not be confirmed")
	}
	if p.existing[a.ID] || (a.MachineID != "" && a.MachineID != p.machineID) || a.Binding.Harness != p.cli || res.CLI != p.cli || !spawnedHere(a, res, p.provenance.CopiedAt, p.owner) {
		return domain.Errf(domain.CodeInvalidState, "session started but its new copy identity and machine could not be confirmed")
	}
	p.provenance.TargetID = a.ID
	p.provenance.MachineID = p.machineID
	if err := s.forkHistory.Create(r.Context(), p.provenance); err != nil {
		return domain.Errf(domain.CodeInvalidState, "session started but copy provenance was not recorded").WithSuggestion("inspect the session list before retrying the spawn request")
	}
	return nil
}

type forkHistoryCursor struct {
	Target string `json:"target"`
	Viewer string `json:"viewer"`
	Before int64  `json:"before"`
	ID     string `json:"id"`
}

func (s *Server) consoleForkHistory(w http.ResponseWriter, r *http.Request) {
	w.Header().Set("Cache-Control", "no-store")
	if s.forkHistory == nil {
		writeError(w, domain.Errf(domain.CodeNotFound, "this Hub does not support copy history"))
		return
	}
	a, err := s.agents.Get(r.Context(), r.PathValue("name"))
	if err != nil && !domain.IsCode(err, domain.CodeNotFound) {
		writeError(w, err)
		return
	}
	if err != nil || !s.viewerOf(r).Sees(a) {
		writeError(w, domain.Errf(domain.CodeNotFound, "agent not found"))
		return
	}
	f, err := s.forkHistory.Get(r.Context(), a.ID)
	if err != nil {
		writeError(w, err)
		return
	}
	out := api.ForkHistory{Messages: []api.Message{}}
	if f == nil {
		writeJSON(w, http.StatusOK, out)
		return
	}
	out.IsCopy = true
	if f.SourceID == "" || a.MachineID != f.MachineID {
		writeJSON(w, http.StatusOK, out)
		return
	}
	source, err := s.agents.Get(r.Context(), string(f.SourceName))
	if domain.IsCode(err, domain.CodeInternal) {
		// Resolver/storage errors must not include a recorded source identity.
		writeError(w, domain.Errf(domain.CodeInternal, "copy source could not be checked"))
		return
	}
	if err != nil || source.ID != f.SourceID || source.Name != f.SourceName || !s.viewerOf(r).Sees(source) {
		writeJSON(w, http.StatusOK, out)
		return
	}
	name, _ := s.consoleIdentity(r)
	viewer := app.ConsoleSender(name)
	limit, _ := strconv.Atoi(r.URL.Query().Get("limit"))
	if limit <= 0 || limit > 200 {
		limit = 50
	}
	var c forkHistoryCursor
	if raw := r.URL.Query().Get("cursor"); raw != "" {
		b, e := base64.RawURLEncoding.DecodeString(raw)
		if len(raw) > 2048 || e != nil || json.Unmarshal(b, &c) != nil || c.Target != a.ID || c.Viewer != string(viewer) || c.ID == "" || c.Before <= source.CreatedAt.UnixMilli() || c.Before >= f.CopiedAt.UnixMilli() {
			writeError(w, domain.Errf(domain.CodeInvalidArgument, "invalid copy history cursor"))
			return
		}
	}
	var hidden []string
	if s.hidden != nil {
		hidden, err = s.hidden.Hidden(r.Context(), s.hiddenViewer(r))
		if err != nil {
			writeError(w, err)
			return
		}
	}
	ms, err := s.forkHistory.Messages(r.Context(), source.Name, viewer, source.CreatedAt.UnixMilli(), f.CopiedAt.UnixMilli(), c.Before, c.ID, hidden, limit+1)
	if err != nil {
		writeError(w, err)
		return
	}
	if len(ms) > limit {
		ms = ms[:limit]
		out.More = true
		last := ms[len(ms)-1]
		b, _ := json.Marshal(forkHistoryCursor{Target: a.ID, Viewer: string(viewer), Before: last.CreatedAt.UnixMilli(), ID: last.ID})
		out.NextCursor = base64.RawURLEncoding.EncodeToString(b)
	}
	slices.Reverse(ms)
	for _, m := range ms {
		out.Messages = append(out.Messages, s.messageDTO(m))
	}
	out.Source = &api.ForkHistorySource{Name: string(f.SourceName), DisplayName: f.SourceDisplayName}
	out.CopiedAt = &f.CopiedAt
	writeJSON(w, http.StatusOK, out)
}

// machineSpawnBody keeps Hub-only provenance input off older machines' strict
// decoders. The original request remains available for Hub verification.
func machineSpawnBody(in api.SpawnRequest) []byte {
	in.ForkSourceID = ""
	body, _ := json.Marshal(in)
	return body
}
