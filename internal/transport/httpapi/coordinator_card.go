package httpapi

import (
	"context"
	"net/http"
	"net/url"
	"time"

	"github.com/myco-ai/myco/internal/api"
	"github.com/myco-ai/myco/internal/app"
	"github.com/myco-ai/myco/internal/domain"
)

// coordinatorCard is GET /v1/coordinator/card[?project=<name>]: the state
// card of the asked project, or of every project the calling agent
// coordinates (docs/coordinator-card.md).
func (s *Server) coordinatorCard(w http.ResponseWriter, r *http.Request, a *domain.Agent) {
	if s.taskMonitor == nil || s.projects == nil {
		writeError(w, domain.Errf(domain.CodeUnsupported, "coordinator state cards are not enabled on this Hub").WithSuggestion("upgrade the workspace Hub"))
		return
	}
	ctx := r.Context()
	coordinates, err := s.taskMonitor.Coordinated(ctx, a)
	if err != nil {
		writeError(w, err)
		return
	}
	out := api.CoordinatorCards{GeneratedAt: time.Now().UTC(), Coordinates: coordinates, Cards: []api.CoordinatorCard{}}
	if out.Coordinates == nil {
		out.Coordinates = []string{}
	}
	want := coordinates
	if p := r.URL.Query().Get("project"); p != "" {
		v, ok, err := s.projects.Coordinates(ctx, a, p)
		if err != nil {
			writeError(w, err)
			return
		}
		if !ok {
			// A member that does not coordinate it has no card; say so in
			// the (empty) answer rather than fail every runner wake.
			writeJSON(w, http.StatusOK, out)
			return
		}
		want = []string{v.Project.Name}
	}
	for _, p := range want {
		in, err := s.taskMonitor.CardInput(ctx, a, p)
		if err != nil {
			writeError(w, err)
			return
		}
		in.Members = s.cardMembers(r, p)
		out.Cards = append(out.Cards, app.BuildCoordinatorCard(in))
	}
	writeJSON(w, http.StatusOK, out)
}

// cardMembers is the project's roster as the caller reads it (none when it
// cannot be read).
func (s *Server) cardMembers(r *http.Request, project string) []api.RosterMember {
	rr := r.Clone(r.Context())
	u := *r.URL
	u.RawQuery = url.Values{"project": {project}}.Encode()
	rr.URL = &u
	roster, err := s.buildRoster(rr)
	if err != nil {
		s.log.Info("state card without members", "project", project, "err", err)
		return nil
	}
	return roster.Members
}

// coordinatorHeartbeat is GET/PUT /v1/projects/{name}/coordinator-heartbeat.
func (s *Server) coordinatorHeartbeat(w http.ResponseWriter, r *http.Request, by app.Actor) {
	var set *time.Duration
	if r.Method == http.MethodPut {
		var req api.CoordinatorHeartbeatRequest
		if !decode(w, r, &req) {
			return
		}
		d := time.Duration(req.EverySec) * time.Second
		set = &d
	}
	out, err := s.taskMonitor.HeartbeatPolicy(r.Context(), by, r.PathValue("name"), set, dryRun(r))
	if err != nil {
		writeError(w, err)
		return
	}
	if set != nil && !dryRun(r) {
		s.recordAs(r, by, "project.coordinator-heartbeat", out.Project, "updated heartbeat interval")
	}
	writeJSON(w, http.StatusOK, out)
}

// recordExpectation keeps when a sent task is expected finished; failing
// to keep it does not undo the send (the answer then has no expect_at).
func (s *Server) recordExpectation(ctx context.Context, m *domain.Message, sec int, dry bool) *time.Time {
	if s.taskMonitor == nil {
		return nil
	}
	at, err := s.taskMonitor.SetExpectation(ctx, m, time.Duration(sec)*time.Second, dry)
	if err != nil {
		s.log.Warn("record task expectation", "message_id", m.ID, "err", err)
		return nil
	}
	return &at
}
