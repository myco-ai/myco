package console

import (
	"github.com/myco-ai/myco/internal/client"
	"github.com/myco-ai/myco/internal/sessionimport"
	"net/http"
)

func (b *Backend) listImportSources(w http.ResponseWriter, r *http.Request) {
	writeJSON(w, 200, map[string]any{"sources": sessionimport.Discover(b.Local.Home)})
}
func (b *Backend) listImportSessions(w http.ResponseWriter, r *http.Request) {
	from := r.URL.Query().Get("from")
	out := []sessionimport.Conversation{}
	found := false
	for _, s := range sessionimport.Discover(b.Local.Home) {
		if s.Source != from {
			continue
		}
		found = true
		rows, err := sessionimport.Read(r.Context(), from, s.Path)
		if err != nil {
			writeErr(w, &client.Error{Status: 400, Code: "source_unavailable", Message: err.Error(), Suggestion: "Close the source app and retry."})
			return
		}
		for i := range rows {
			sessionimport.CheckLocal(&rows[i], b.Local.Home, b.Local.userGetenv)
		}
		out = append(out, rows...)
	}
	if !found {
		writeErr(w, &client.Error{Status: 404, Code: "not_found", Message: "This app's data was not found on this computer."})
		return
	}
	writeJSON(w, 200, map[string]any{"conversations": out})
}
