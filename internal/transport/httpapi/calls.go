package httpapi

import (
	"github.com/myco-ai/myco/internal/api"
	"github.com/myco-ai/myco/internal/app"
	"github.com/myco-ai/myco/internal/domain"
	"net/http"
	"strings"
)

func (s *Server) SetCalls(c *app.CallService) { s.calls = c }
func (s *Server) callRoutes(m *http.ServeMux) {
	m.HandleFunc("GET /v1/notify/calls/{id}", s.agent(func(w http.ResponseWriter, r *http.Request, a *domain.Agent) {
		if s.calls == nil {
			writeError(w, domain.Errf(domain.CodeUnsupported, "upgrade the Hub to query call status"))
			return
		}
		out, err := s.calls.Status(r.Context(), a, r.PathValue("id"))
		if err != nil {
			writeError(w, err)
			return
		}
		writeJSON(w, 200, out)
	}))
	m.HandleFunc("POST /v1/notify/call", s.agent(func(w http.ResponseWriter, r *http.Request, a *domain.Agent) {
		if s.calls == nil {
			writeError(w, domain.Errf(domain.CodeUnsupported, "upgrade the Hub to use App calls"))
			return
		}
		var in api.CallRequest
		if !decode(w, r, &in) {
			return
		}
		out, e := s.calls.Request(r.Context(), a, in, dryRun(r))
		if e != nil {
			writeError(w, e)
			return
		}
		writeJSON(w, 200, out)
	}))
	for _, route := range []string{"GET /v1/notify/call-policy/quiet-hours", "PUT /v1/notify/call-policy/quiet-hours"} {
		m.HandleFunc(route, s.agent(func(w http.ResponseWriter, r *http.Request, a *domain.Agent) {
			if s.calls == nil {
				writeError(w, domain.Errf(domain.CodeUnsupported, "upgrade the Hub to manage call quiet hours"))
				return
			}
			var in *api.SetCallQuietHours
			if r.Method == http.MethodPut {
				in = &api.SetCallQuietHours{}
				if !decode(w, r, in) {
					return
				}
			}
			out, err := s.calls.QuietPolicy(r.Context(), a, in, dryRun(r))
			if err != nil {
				writeError(w, err)
				return
			}
			writeJSON(w, 200, out)
		}))
	}
	for _, p := range []string{"GET /v1/console/calls", "PUT /v1/console/calls/presence", "GET /v1/console/call-policy", "PUT /v1/console/call-policy", "POST /v1/console/calls/{id}/action", "GET /v1/console/calls/{id}/connected", "GET /v1/console/calls/{id}/context", "POST /v1/console/calls/{id}/transcript"} {
		m.HandleFunc(p, s.admin(s.callConsole))
	}
}
func (s *Server) callConsole(w http.ResponseWriter, r *http.Request) {
	if s.calls == nil {
		writeError(w, domain.Errf(domain.CodeUnsupported, "upgrade the Hub to use App calls"))
		return
	}
	// Delegated superagents and agent credentials cannot manage human consent.
	if superOf(r) != nil {
		writeError(w, domain.Errf(domain.CodePermissionDenied, "call consent requires the person"))
		return
	}
	actor := s.actorOf(r)
	if !actor.Admin && actor.Member == nil {
		writeError(w, domain.Errf(domain.CodePermissionDenied, "an active human identity is required"))
		return
	}
	name, owner := s.consoleIdentity(r)
	if owner == "" {
		writeError(w, domain.Errf(domain.CodePermissionDenied, "a human identity is required"))
		return
	}
	device := "admin"
	if t, ok := s.consoleToken(r); ok {
		device = t.ID
	}
	if device == "admin" && (r.URL.Path == "/v1/console/calls/presence" || r.PathValue("id") != "" && (r.Method == http.MethodGet || strings.HasSuffix(r.URL.Path, "/transcript"))) {
		writeError(w, domain.Errf(domain.CodePermissionDenied, "pair this desktop with a personal console credential to receive calls"))
		return
	}
	ctx := r.Context()
	var out any
	var err error
	switch {
	case strings.HasSuffix(r.URL.Path, "/context"):
		var conversation *app.CallConversation
		conversation, err = s.calls.Conversation(ctx, owner, device, r.PathValue("id"))
		if err == nil {
			response := api.CallConversation{Call: *conversation.Call, AgentName: string(conversation.Agent.Name), AgentDisplayName: conversation.Agent.DisplayName, AgentDescription: conversation.Agent.Description, Task: s.messageDTO(conversation.Task), Messages: []api.Message{}}
			for _, message := range conversation.Messages {
				response.Messages = append(response.Messages, s.messageDTO(message))
			}
			out = response
		}
	case strings.HasSuffix(r.URL.Path, "/transcript"):
		var in api.CallTranscriptRequest
		if !decode(w, r, &in) {
			return
		}
		var message *domain.Message
		message, err = s.calls.RecordTranscript(ctx, owner, device, name, r.PathValue("id"), in)
		if err == nil {
			out = s.messageDTO(message)
		}
	case r.URL.Path == "/v1/console/call-policy":
		var in *api.CallPolicy
		if r.Method == http.MethodPut {
			in = &api.CallPolicy{}
			if !decode(w, r, in) {
				return
			}
		}
		out, err = s.calls.PolicyAs(ctx, actor, owner, in)
	case r.URL.Path == "/v1/console/calls/presence":
		var in api.CallPresence
		if !decode(w, r, &in) {
			return
		}
		out, err = s.calls.Presence(ctx, owner, device, in.Available)
	case r.PathValue("id") != "":
		if r.Method == http.MethodGet {
			out, err = s.calls.Connected(ctx, owner, device, r.PathValue("id"))
		} else {
			var in api.CallAction
			if !decode(w, r, &in) {
				return
			}
			if device == "admin" && (in.Action == "ring" || in.Action == "accept") {
				writeError(w, domain.Errf(domain.CodePermissionDenied, "receiving calls requires a personal console credential"))
				return
			}
			out, err = s.calls.Action(ctx, owner, device, r.PathValue("id"), in)
		}
	default:
		out, err = s.calls.List(ctx, owner)
	}
	if err != nil {
		writeError(w, err)
		return
	}
	writeJSON(w, 200, out)
}
