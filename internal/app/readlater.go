package app

import (
	"context"
	"encoding/json"
	"strings"

	"github.com/myco-ai/myco/internal/domain"
	"github.com/myco-ai/myco/internal/readlater"
)

// PageApp is the id of the app (template) a page was made from, as its
// manifest names it ("myco/read-later"), or "" for a page made from none.
func PageApp(p *domain.Page) string {
	if p.Manifest == "" {
		return ""
	}
	m, err := domain.ParseManifest([]byte(p.Manifest))
	if err != nil {
		return ""
	}
	return m.ID
}

// MadeFrom reports whether a page was made from a template, named by its
// id (tp_…) or its app id ("myco/read-later"), ignoring case.
func MadeFrom(p *domain.Page, template string) bool {
	template = strings.TrimSpace(template)
	if template == "" || p.Template == "" {
		return false
	}
	return strings.EqualFold(p.Template, template) || strings.EqualFold(PageApp(p), template)
}

// ReadLaterService saves links to a person's read-later page (a page made
// from the read-later app), making the page when they have none. Every
// entry point (phone share sheet, the App, the desktop, agents, the CLI)
// goes through it, so that a link is one record whoever saves it.
type ReadLaterService struct {
	pages     *PageService
	templates *TemplateService
	data      *PageDataService
	clock     Clock
}

// NewReadLaterService wires saving links for later.
func NewReadLaterService(pages *PageService, templates *TemplateService, data *PageDataService, clock Clock) *ReadLaterService {
	return &ReadLaterService{pages: pages, templates: templates, data: data, clock: clock}
}

// ReadLaterInput is a link to save. Page names the page ("" for the
// person's own read-later page, made when they have none).
type ReadLaterInput struct {
	URL    string
	Title  string
	Note   string
	Tags   []string
	Source string
	Page   string
	By     string // who saves it, for display
}

// What saving did.
const (
	ReadLaterSaved    = "saved"    // a new record
	ReadLaterRestored = "restored" // it was archived: back in the inbox
	ReadLaterAlready  = "already"  // already waiting: left alone
)

// ReadLaterResult is the page the link went to and what happened.
type ReadLaterResult struct {
	Page        *PageView
	PageCreated bool
	Record      *domain.PageRecord
	Result      string
}

func (s *ReadLaterService) owner(by Actor) string {
	if by.Agent != nil {
		return by.Agent.Owner
	}
	return by.MemberID()
}

// Find returns the read-later page saves go to by default: the most
// recently changed one of the actor's own (or, for an agent, its owner's)
// that the actor may change. Someone else's page, even one the actor sees
// (a project's, or as an admin), is used only when named. Nil when there is
// none.
func (s *ReadLaterService) Find(ctx context.Context, by Actor) (*PageView, error) {
	all, err := s.pages.List(ctx, by, "")
	if err != nil {
		return nil, err
	}
	owner := s.owner(by)
	for _, v := range all {
		p := v.Page
		if p.Live || !MadeFrom(p, readlater.Template) || !s.pages.CanEdit(by, p, readlater.Collection) {
			continue
		}
		if p.Owner == owner {
			return v, nil
		}
	}
	return nil, nil
}

// Save writes the link's record: new links go to the inbox to be processed
// ("queued"); an archived one goes back to the inbox; one already waiting
// is left alone.
func (s *ReadLaterService) Save(ctx context.Context, by Actor, in ReadLaterInput) (*ReadLaterResult, error) {
	link := strings.TrimSpace(in.URL)
	id, err := readlater.ArticleID(link)
	if err != nil {
		return nil, domain.Errf(domain.CodeInvalidArgument, "%q is not a web link", in.URL).
			WithSuggestion("give an http(s) address, such as https://example.com/article")
	}
	source := in.Source
	if source == "" {
		source = readlater.SourceApp
	}
	out := &ReadLaterResult{}
	if in.Page != "" {
		pv, err := s.pages.Get(ctx, by, in.Page)
		if err != nil {
			return nil, err
		}
		if !MadeFrom(pv.Page, readlater.Template) {
			return nil, domain.Errf(domain.CodeInvalidArgument, "page %s is not a read-later page", in.Page).
				WithSuggestion("find yours with: myco page list --template " + readlater.Template)
		}
		out.Page = pv
	} else if out.Page, err = s.Find(ctx, by); err != nil {
		return nil, err
	}
	if out.Page == nil {
		if s.templates == nil {
			return nil, domain.Errf(domain.CodeNotFound, "this hub has no apps")
		}
		pv, _, err := s.templates.Use(ctx, by, readlater.Template, UseInput{By: in.By})
		if err != nil {
			if domain.IsCode(err, domain.CodeNotFound) {
				return nil, domain.Errf(domain.CodeNotFound, "this hub does not have the read-later app yet").
					WithSuggestion("update the hub's apps (Apps → check for updates), then save again")
			}
			return nil, err
		}
		out.Page, out.PageCreated = pv, true
	}
	page := out.Page.Page.ID
	rec := readlater.NewRecord(readlater.Save{URL: link, Title: in.Title, Note: in.Note, Tags: in.Tags, Source: source, AddedBy: in.By, Now: s.clock.Now()})
	for attempt := 0; attempt < 3; attempt++ {
		cur, err := s.data.Record(ctx, by, page, readlater.Collection, id)
		if err != nil && !domain.IsCode(err, domain.CodeNotFound) {
			return nil, err
		}
		write, version, result := rec, 0, ReadLaterSaved
		if cur != nil {
			var existing map[string]any
			if json.Unmarshal([]byte(cur.Data), &existing) != nil {
				existing = map[string]any{}
			}
			write = readlater.Resave(existing)
			if write == nil {
				out.Record, out.Result = cur, ReadLaterAlready
				return out, nil
			}
			version, result = cur.Version, ReadLaterRestored
		}
		raw, _ := json.Marshal(write)
		saved, err := s.data.Put(ctx, by, page, PutInput{Collection: readlater.Collection, ID: id, Data: string(raw), IfVersion: version, By: in.By})
		if domain.IsCode(err, domain.CodeConflict) {
			continue // someone changed it meanwhile: read it again
		}
		if err != nil {
			return nil, err
		}
		out.Record, out.Result = saved, result
		return out, nil
	}
	return nil, domain.Errf(domain.CodeConflict, "the link changed while saving it").WithSuggestion("save it again")
}

// HandlerTask is the task sent to a page's handler when a link was saved
// to it from elsewhere, so the agent processes it while nobody has the page
// open.
func HandlerTask(p *domain.Page, recordID, link string) string {
	return "Read later: a link was saved to page " + p.ID + " (" + p.Name + ") and is waiting to be processed.\n" +
		"Record " + readlater.Collection + "/" + recordID + ": " + link + "\n" +
		"Fill it in (title, site, text, summary) and set process to \"done\", as the read-later app's guide says " +
		"(myco template get --template " + readlater.Template + "). Other records with process \"queued\" are waiting too."
}
