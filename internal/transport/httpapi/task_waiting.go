package httpapi

import (
	"github.com/myco-ai/myco/internal/app"
	"github.com/myco-ai/myco/internal/domain"
	"net/http"
	"strconv"
)

func (s *Server) SetTaskWaiting(v *app.TaskWaitingService) { s.taskWaiting = v }
func (s *Server) taskWaitingRequest(w http.ResponseWriter, r *http.Request, by app.Actor) {
	if s.taskWaiting == nil {
		writeError(w, domain.Errf(domain.CodeUnsupported, "waiting tasks are unavailable; upgrade the workspace Hub"))
		return
	}
	limit := 0
	if raw := r.URL.Query().Get("limit"); raw != "" {
		n, err := strconv.Atoi(raw)
		if err != nil || n < 1 || n > 500 {
			writeError(w, domain.Errf(domain.CodeInvalidArgument, "limit must be between 1 and 500"))
			return
		}
		limit = n
	}
	out, err := s.taskWaiting.List(r.Context(), by, r.URL.Query().Get("project"), r.URL.Query().Get("for"), limit)
	if err != nil {
		writeError(w, err)
		return
	}
	writeJSON(w, http.StatusOK, out)
}
