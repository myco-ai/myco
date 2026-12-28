package console

import (
	"net/http"

	"github.com/myco-ai/myco/internal/api"
	"github.com/myco-ai/myco/internal/client"
)

// trackRoutes: what an agent is pushing forward (推进中的事), on its hub.
// Hubs before tracks answer 404 and the App shows nothing.
func (b *Backend) trackRoutes(m *http.ServeMux) {
	m.HandleFunc("GET /app/hubs/{id}/tracks", b.withHub(func(w http.ResponseWriter, r *http.Request, c *client.Client) {
		q := r.URL.Query()
		ts, err := c.Tracks(r.Context(), q.Get("agent"), q.Get("project"), q.Get("state"))
		if err != nil {
			writeErr(w, err)
			return
		}
		if ts == nil {
			ts = []*api.Track{}
		}
		writeJSON(w, http.StatusOK, api.TrackList{Tracks: ts})
	}))
	m.HandleFunc("POST /app/hubs/{id}/tracks/{track}/decide", b.withHub(func(w http.ResponseWriter, r *http.Request, c *client.Client) {
		var in api.TrackDecide
		if !decode(w, r, &in) {
			return
		}
		t, err := c.DecideTrack(r.Context(), r.PathValue("track"), in)
		if err != nil {
			writeErr(w, err)
			return
		}
		writeJSON(w, http.StatusOK, t)
	}))
	m.HandleFunc("POST /app/hubs/{id}/tracks/{track}/drop", b.withHub(func(w http.ResponseWriter, r *http.Request, c *client.Client) {
		var in api.TrackDrop
		if !decode(w, r, &in) {
			return
		}
		t, err := c.DropTrack(r.Context(), r.PathValue("track"), in)
		if err != nil {
			writeErr(w, err)
			return
		}
		writeJSON(w, http.StatusOK, t)
	}))
}
