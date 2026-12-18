package httpapi

import (
	"net/http"
	"strings"
	"unicode"

	"github.com/myco-ai/myco/internal/api"
	"github.com/myco-ai/myco/internal/domain"
)

// setSessionAsking: PUT /v1/me/session-asking. A session's hook says it
// waits on a question to its person in the session (or no longer does);
// the App then says to answer there. Kept in memory, like inbox wait.
func (s *Server) setSessionAsking(w http.ResponseWriter, r *http.Request, a *domain.Agent) {
	var in api.SessionAskingRequest
	if !decode(w, r, &in) {
		return
	}
	tool := strings.TrimSpace(in.Tool)
	if len(tool) > 40 || strings.IndexFunc(tool, func(c rune) bool { return !unicode.IsLetter(c) && !unicode.IsDigit(c) && c != '_' }) >= 0 {
		writeError(w, domain.Errf(domain.CodeInvalidArgument, "tool must be a tool name (letters, digits, _)"))
		return
	}
	s.messages.Presence().SetAsking(a.Name, tool)
	w.WriteHeader(http.StatusNoContent)
}
