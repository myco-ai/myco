package console

import (
	"net/http"
	"strconv"
	"strings"

	"github.com/myco-ai/myco/internal/api"
	"github.com/myco-ai/myco/internal/client"
)

func (b *Backend) wakeRoutes(m *http.ServeMux) {
	for _, p := range []string{"GET /app/hubs/{id}/wakes", "POST /app/hubs/{id}/wakes", "GET /app/hubs/{id}/wakes/{wid}", "PATCH /app/hubs/{id}/wakes/{wid}", "PUT /app/hubs/{id}/wakes/{wid}", "GET /app/hubs/{id}/wakes/{wid}/runs", "DELETE /app/hubs/{id}/wakes/{wid}", "POST /app/hubs/{id}/wakes/{wid}/run", "GET /app/hubs/{id}/wakes/policy", "PATCH /app/hubs/{id}/wakes/policy"} {
		m.HandleFunc(p, b.withHub(func(w http.ResponseWriter, r *http.Request, c *client.Client) {
			agent := r.URL.Query().Get("agent")
			id := r.PathValue("wid")
			var out any
			var err error
			switch {
			case strings.HasSuffix(r.URL.Path, "/policy"):
				var v *string
				if r.Method == http.MethodPatch {
					var in api.WakePolicy
					if !decode(w, r, &in) {
						return
					}
					v = &in.Policy
				}
				out, err = c.WakePolicy(r.Context(), agent, v, false)
			case r.Method == http.MethodGet && strings.HasSuffix(r.URL.Path, "/runs"):
				limit, _ := strconv.Atoi(r.URL.Query().Get("limit"))
				out, err = c.WakeRuns(r.Context(), id, limit)
			case r.Method == http.MethodPut:
				var in api.WakeInput
				if !decode(w, r, &in) {
					return
				}
				out, err = c.EditWake(r.Context(), id, in, false)
			case r.Method == http.MethodGet:
				if id == "" {
					out, err = c.Wakes(r.Context(), agent)
				} else {
					out, err = c.Wake(r.Context(), id)
				}
			case id == "":
				var in api.WakeInput
				if !decode(w, r, &in) {
					return
				}
				out, err = c.AddWake(r.Context(), agent, in, false)
			default:
				action := "run"
				if r.Method == http.MethodDelete {
					action = "remove"
				}
				if r.Method == http.MethodPatch {
					var in api.WakePatch
					if !decode(w, r, &in) {
						return
					}
					if in.Enabled == nil {
						http.Error(w, "enabled required", 400)
						return
					}
					action = "pause"
					if *in.Enabled {
						action = "resume"
					}
				}
				out, err = c.ChangeWake(r.Context(), id, action, false)
			}
			if err != nil {
				writeErr(w, err)
				return
			}
			writeJSON(w, 200, out)
		}))
	}
}
