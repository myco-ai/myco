package console

import (
	"github.com/myco-ai/myco/internal/client"
	"net/http"
	"strconv"
)

func (b *Backend) taskWaitingRoutes(m *http.ServeMux) {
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
