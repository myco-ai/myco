package console

import (
	"net/http"

	"github.com/myco-ai/myco/internal/oscap"
	"github.com/myco-ai/myco/internal/readlater"
)

// readLaterSuggestion is what "Save to read later" offers to save: the
// front tab of each browser running on this computer (macOS) and a link on
// the clipboard. Only links leave this computer's App, never the rest of
// the clipboard.
type readLaterSuggestion struct {
	Tabs      []oscap.BrowserTab `json:"tabs"`
	Clipboard string             `json:"clipboard,omitempty"`
}

func (b *Backend) readLaterRoutes(m *http.ServeMux) {
	m.HandleFunc("GET /app/read-later/suggest", func(w http.ResponseWriter, r *http.Request) {
		env, _ := b.osInit()
		out := readLaterSuggestion{Tabs: []oscap.BrowserTab{}}
		if r.URL.Query().Get("browsers") != "0" {
			for _, t := range oscap.FrontTabs(r.Context(), env) {
				if _, err := readlater.Normalize(t.URL); err == nil {
					out.Tabs = append(out.Tabs, t)
				}
			}
		}
		if text, err := oscap.ClipboardText(r.Context(), env); err == nil {
			if u, ok := readlater.FindURL(text); ok {
				out.Clipboard = u
			}
		}
		writeJSON(w, http.StatusOK, out)
	})
}
