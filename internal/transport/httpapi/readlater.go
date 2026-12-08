package httpapi

import (
	"net/http"
	"strconv"
	"strings"

	"github.com/myco-ai/myco/internal/api"
	"github.com/myco-ai/myco/internal/app"
	"github.com/myco-ai/myco/internal/domain"
	"github.com/myco-ai/myco/internal/readlater"
)

// SetReadLater enables POST /v1/read-later (save a link for later).
func (s *Server) SetReadLater(r *app.ReadLaterService) { s.readLater = r }

// saveReadLater: POST /v1/read-later saves a link to the caller's
// read-later page (made when they have none). People (console tokens:
// the phone's share sheet, the App) and agents use it. When the page has a
// handler, the handler is asked to process the link.
func (s *Server) saveReadLater(w http.ResponseWriter, r *http.Request, c pageCall) {
	if s.readLater == nil {
		writeError(w, domain.Errf(domain.CodeNotFound, "saving for later is not enabled on this hub").
			WithSuggestion("upgrade the hub to v0.24.19 or later"))
		return
	}
	var req api.ReadLaterSave
	if !decode(w, r, &req) {
		return
	}
	source := req.Source
	if source == "" {
		source = readlater.SourceApp
		if c.by.Agent != nil {
			source = readlater.SourceAgent
		}
	}
	in := app.ReadLaterInput{URL: req.URL, Title: req.Title, Note: req.Note, Tags: req.Tags, Source: source, Page: req.Page, By: c.name}
	if req.DryRun {
		s.dryRunReadLater(w, r, c, in)
		return
	}
	res, err := s.readLater.Save(r.Context(), c.by, in)
	if err != nil {
		writeError(w, err)
		return
	}
	p := res.Page.Page
	out := api.ReadLaterSaved{Page: s.pageDTO(r, c.by, res.Page), PageCreated: res.PageCreated, ID: res.Record.ID,
		Collection: readlater.Collection, Version: res.Record.Version, Result: res.Result}
	if res.Result != app.ReadLaterAlready {
		if h := s.pages.HandlerOf(r.Context(), p); h != nil && (c.by.Agent == nil || c.by.Agent.Name != h.Name) && s.mayHandOver(r, c, h, req.URL) {
			if s.handToHandler(r, c, p, string(h.Name), res.Record.ID, strings.TrimSpace(req.URL), res.Record.Version) {
				out.HandedTo = string(h.Name)
			}
		}
	}
	s.record(r, "page.read_later", p.ID, res.Record.ID)
	status := http.StatusOK
	if res.Result == app.ReadLaterSaved {
		status = http.StatusCreated
	}
	writeJSON(w, status, out)
}

// handToHandler sends the page's handler a task to process a saved link,
// as whoever saved it. A failure does not undo the save: the record stays
// queued, and the page hands it over when it is next opened.
func (s *Server) handToHandler(r *http.Request, c pageCall, p *domain.Page, handler, id, link string, version int) bool {
	if s.messages == nil {
		return false
	}
	in := app.SendInput{To: handler, Type: string(domain.TypeTask), Body: app.HandlerTask(p, id, link), Project: p.Project,
		IdempotencyKey: "read-later:" + p.ID + ":" + id + ":" + strconv.Itoa(version)}
	var err error
	if c.by.Agent != nil {
		_, err = s.messages.Send(r.Context(), c.by.Agent, in)
	} else {
		name, member := s.consoleIdentity(r)
		_, err = s.messages.SendFromMember(r.Context(), name, member, in)
	}
	if err != nil {
		s.log.Warn("read later: could not hand the link to the page's handler", "page", p.ID, "handler", p.Handler, "err", err)
		return false
	}
	return true
}

// mayHandOver reports whether a saved link may be handed to the handler on
// the saver's behalf. A link to this computer or a private network
// (localhost, 10.x, 169.254.169.254, ...) is handed over only when the saver
// owns the handler: otherwise anyone who may add to a shared read-later page
// would have its owner's agent fetch addresses on the owner's network. The
// record is saved either way.
func (s *Server) mayHandOver(r *http.Request, c pageCall, h *domain.Agent, link string) bool {
	if !readlater.PrivateHost(link) {
		return true
	}
	if c.by.Agent != nil {
		return h.Owner != "" && c.by.Agent.Owner == h.Owner
	}
	if c.by.Via != nil {
		return false
	}
	_, member := s.consoleIdentity(r)
	return member != "" && member == h.Owner
}

func (s *Server) dryRunReadLater(w http.ResponseWriter, r *http.Request, c pageCall, in app.ReadLaterInput) {
	id, err := readlater.ArticleID(in.URL)
	if err != nil {
		writeError(w, domain.Errf(domain.CodeInvalidArgument, "%q is not a web link", in.URL))
		return
	}
	out := api.ReadLaterSaved{ID: id, Collection: readlater.Collection, Result: app.ReadLaterSaved, DryRun: true}
	var pv *app.PageView
	if in.Page != "" {
		pv, err = s.pages.Get(r.Context(), c.by, in.Page)
	} else {
		pv, err = s.readLater.Find(r.Context(), c.by)
	}
	if err != nil {
		writeError(w, err)
		return
	}
	if pv == nil {
		out.PageCreated = true
	} else {
		out.Page = s.pageDTO(r, c.by, pv)
		if h := s.pages.HandlerOf(r.Context(), pv.Page); h != nil && s.mayHandOver(r, c, h, in.URL) {
			out.HandedTo = string(h.Name)
		}
	}
	writeJSON(w, http.StatusOK, out)
}
