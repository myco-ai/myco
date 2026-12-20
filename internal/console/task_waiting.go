package console

import (
	"github.com/myco-ai/myco/internal/api"
	"github.com/myco-ai/myco/internal/client"
	"net/http"
	"strconv"
)

func (b *Backend) taskWaitingRoutes(m *http.ServeMux) {
	m.HandleFunc("POST /app/hubs/{id}/messages/{mid}/answer", b.withHub(func(w http.ResponseWriter, r *http.Request, c *client.Client) {
		var in api.QuestionAnswerRequest
		if !decode(w, r, &in) {
			return
		}
		out, err := c.AnswerQuestion(r.Context(), r.PathValue("mid"), in)
		if err != nil {
			writeErr(w, err)
			return
		}
		writeJSON(w, http.StatusCreated, out)
	}))
	m.HandleFunc("GET /app/hubs/{id}/approvals/{aid}", b.withHub(func(w http.ResponseWriter, r *http.Request, c *client.Client) {
		out, err := c.Approval(r.Context(), r.PathValue("aid"))
		if err != nil {
			writeErr(w, err)
			return
		}
		writeJSON(w, http.StatusOK, out)
	}))
	m.HandleFunc("GET /app/hubs/{id}/tasks/waiting", b.withHub(func(w http.ResponseWriter, r *http.Request, c *client.Client) {
		limit := 0
		if raw := r.URL.Query().Get("limit"); raw != "" {
			n, err := strconv.Atoi(raw)
			if err != nil || n < 1 || n > 500 {
				writeErr(w, &client.Error{Status: 400, Code: "invalid_argument", Message: "limit must be between 1 and 500"})
				return
			}
			limit = n
		}
		out, err := c.TaskWaiting(r.Context(), r.URL.Query().Get("project"), r.URL.Query().Get("for"), limit)
		if err != nil {
			writeErr(w, err)
			return
		}
		writeJSON(w, http.StatusOK, out)
	}))
}
