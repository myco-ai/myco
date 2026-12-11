package console

import (
	"net/http"
	"time"

	"github.com/myco-ai/myco/internal/api"
	"github.com/myco-ai/myco/internal/client"
)

func (b *Backend) registerProjectSkills(m *http.ServeMux) {
	m.HandleFunc("GET /app/hubs/{id}/projects/{name}/skills/{skill}", b.withHub(func(w http.ResponseWriter, r *http.Request, c *client.Client) {
		out, e := c.GetProjectSkill(r.Context(), r.PathValue("name"), r.PathValue("skill"))
		if e != nil {
			writeErr(w, e)
			return
		}
		writeJSON(w, 200, out)
	}))
	m.HandleFunc("GET /app/hubs/{id}/projects/{name}/skills", b.withHub(func(w http.ResponseWriter, r *http.Request, c *client.Client) {
		out, e := c.ProjectSkills(r.Context(), r.PathValue("name"))
		if e != nil {
			writeErr(w, e)
			return
		}
		writeJSON(w, 200, out)
	}))
	m.HandleFunc("POST /app/hubs/{id}/projects/{name}/skills", b.withHub(func(w http.ResponseWriter, r *http.Request, c *client.Client) {
		var in api.ProjectSkillContent
		if !decode(w, r, &in) {
			return
		}
		out, e := c.ProposeProjectSkill(r.Context(), r.PathValue("name"), in, false)
		if e != nil {
			writeErr(w, e)
			return
		}
		writeJSON(w, 201, out)
	}))
	m.HandleFunc("POST /app/hubs/{id}/projects/{name}/skills/{skill}/actions", b.withHub(func(w http.ResponseWriter, r *http.Request, c *client.Client) {
		var in api.ProjectSkillAction
		if !decode(w, r, &in) {
			return
		}
		out, e := c.ActProjectSkill(r.Context(), r.PathValue("name"), r.PathValue("skill"), in, false)
		if e != nil {
			writeErr(w, e)
			return
		}
		writeJSON(w, 200, out)
	}))
	m.HandleFunc("PUT /app/hubs/{id}/projects/{name}/skill-maintainers", b.withHub(func(w http.ResponseWriter, r *http.Request, c *client.Client) {
		var in api.ProjectSkillMaintainers
		if !decode(w, r, &in) {
			return
		}
		if e := c.SetProjectSkillMaintainers(r.Context(), r.PathValue("name"), in.Members, false); e != nil {
			writeErr(w, e)
			return
		}
		writeJSON(w, 200, map[string]bool{"ok": true})
	}))
	m.HandleFunc("POST /app/hubs/{id}/projects/{name}/skill-computers/{machine}", b.withHubTimeout(time.Minute, func(w http.ResponseWriter, r *http.Request, c *client.Client) {
		var in api.ProjectSkillConsentRequest
		if !decode(w, r, &in) {
			return
		}
		if e := c.ConsentProjectSkill(r.Context(), r.PathValue("name"), r.PathValue("machine"), in, false); e != nil {
			writeErr(w, e)
			return
		}
		writeJSON(w, 200, map[string]bool{"allowed": in.Allow})
	}))
}
