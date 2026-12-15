package app

import (
	"context"
	"encoding/json"
	"log/slog"
	"strconv"
	"strings"
	"sync"
	"time"

	"github.com/myco-ai/myco/internal/domain"
)

// NoticeService keeps what each person should hear about (domain.Notice).
//
// It is built from three kinds of parts, wired at the composition root:
//
//   - sources (NoticeSource) turn the hub's events into notices: one per
//     feature (messages, workflows, approvals). A new feature that has
//     something to tell people adds a source; nothing else changes.
//   - the person's preferences (domain.NoticePrefs) decide, once, whether
//     a notice is announced; every device and channel follows that.
//   - sinks (NoticeSink) take notices to people outside the App's own feed:
//     a push relay for phones, later chat apps or mail. A channel is a
//     sink; adding one changes nothing else.
//
// The App's feed is the service's own: List and Wait read what is stored,
// and every change wakes the person's waiters.
type NoticeService struct {
	repo     domain.NoticeRepository
	settings domain.SettingRepository
	ids      IDGenerator
	clock    Clock
	log      *slog.Logger
	wake     Notifier
	agents   domain.AgentRepository

	mu      sync.Mutex
	sources []NoticeSource
	sinks   []NoticeSink

	queue   chan queued
	pending sync.WaitGroup
	once    sync.Once
	pruned  time.Time
	queueMu sync.Mutex // serializes accepting an event with shutdown
	closed  bool
	done    chan struct{}
}

// SetAgents supplies node types before Listen starts. Execution-node messages
// remain ordinary messages, but are not human notifications.
func (s *NoticeService) SetAgents(agents domain.AgentRepository) { s.agents = agents }

func (s *NoticeService) executionMessage(ctx context.Context, n *domain.Notice) bool {
	if s.agents == nil || n == nil || !strings.HasPrefix(n.Key, "msg:") || n.Actor == "" {
		return false
	}
	a, err := s.agents.Get(ctx, domain.AgentName(n.Actor))
	return err == nil && a.Kind() == domain.KindShell
}

// NoticeSource turns one of the hub's events into what changes for people.
// It must be quick and must not fail the event: what it cannot work out is
// left out.
type NoticeSource interface {
	Name() string
	Notices(ctx context.Context, e domain.Event) NoticeChange
}

// NoticeChange is what a source found in an event: notices to add (their
// Recipient, Key, Kind and where they lead; the service fills in the
// rest), and matters now settled.
type NoticeChange struct {
	Add     []*domain.Notice
	Resolve []NoticeSettled
}

// NoticeSettled names notices to settle by key, by ref, or both.
type NoticeSettled struct{ Key, Ref string }

// NoticeSink takes notices to people by some channel (a push relay, a chat
// app). Deliver gets each new notice once it is stored, with its verdict
// (Announce, Quiet) decided: a sink that only announces skips quiet ones.
// Changed tells that a person's notices were read or settled (to update a
// badge, or withdraw a banner). Both run in the service's own goroutine,
// one at a time: a slow channel queues its own work.
type NoticeSink interface {
	Name() string
	Deliver(ctx context.Context, n *domain.Notice)
	Changed(ctx context.Context, recipient string)
}

type queued struct {
	ctx context.Context
	e   domain.Event
}

// NoticeRetention is how long notices are kept.
const NoticeRetention = 30 * 24 * time.Hour

// NewNoticeService returns a service with no sources or sinks.
func NewNoticeService(repo domain.NoticeRepository, settings domain.SettingRepository, wake Notifier, ids IDGenerator, clock Clock, log *slog.Logger) *NoticeService {
	if log == nil {
		log = slog.New(slog.DiscardHandler)
	}
	return &NoticeService{repo: repo, settings: settings, wake: wake, ids: ids, clock: clock, log: log, queue: make(chan queued, 4096), done: make(chan struct{})}
}

// AddSource adds a source of notices.
func (s *NoticeService) AddSource(src NoticeSource) {
	s.mu.Lock()
	s.sources = append(s.sources, src)
	s.mu.Unlock()
}

// AddSink adds a channel.
func (s *NoticeService) AddSink(k NoticeSink) {
	s.mu.Lock()
	s.sinks = append(s.sinks, k)
	s.mu.Unlock()
}

// Listen subscribes the service to the hub's events. They are handled in
// order, in one goroutine of the service's own, so the hub's writes never
// wait on notices.
func (s *NoticeService) Listen(bus *EventBus) {
	bus.Subscribe(func(ctx context.Context, e domain.Event) {
		s.queueMu.Lock()
		defer s.queueMu.Unlock()
		if s.closed {
			return
		}
		s.once.Do(func() { go s.loop() })
		s.pending.Add(1)
		select {
		case s.queue <- queued{context.WithoutCancel(ctx), e}:
		default:
			s.pending.Done()
			s.log.Warn("notices: queue full, an event was dropped", "event", e.EventName())
		}
	})
}

// Drain waits until every event published so far is handled (tests).
func (s *NoticeService) Drain() { s.pending.Wait() }

// Close stops accepting events and waits for accepted work to release its
// repository handles. It is safe to call concurrently or before the first event.
func (s *NoticeService) Close() {
	s.queueMu.Lock()
	if !s.closed {
		s.closed = true
		s.once.Do(func() { go s.loop() })
		close(s.queue)
	}
	s.queueMu.Unlock()
	<-s.done
}

func (s *NoticeService) loop() {
	defer close(s.done)
	for q := range s.queue {
		s.Handle(q.ctx, q.e)
		s.pending.Done()
	}
}

// Handle works one event through every source (Listen calls it; tests may
// call it directly).
func (s *NoticeService) Handle(ctx context.Context, e domain.Event) {
	s.mu.Lock()
	sources, sinks := s.sources, s.sinks
	s.mu.Unlock()
	changed := map[string]bool{}
	for _, src := range sources {
		ch := s.safe(src.Name(), func() NoticeChange { return src.Notices(ctx, e) })
		// Settle first: an answer that comes with a new notice (a reply)
		// settles the question it answers before the reply is told.
		for _, r := range ch.Resolve {
			who, err := s.repo.Resolve(ctx, r.Key, r.Ref, s.clock.Now())
			if err != nil {
				s.log.Warn("notices: resolve", "source", src.Name(), "err", err)
			}
			for _, w := range who {
				changed[w] = true
			}
		}
		for _, n := range ch.Add {
			if s.add(ctx, n) {
				changed[n.Recipient] = true
				for _, k := range sinks {
					s.safe(k.Name(), func() NoticeChange { k.Deliver(ctx, n); return NoticeChange{} })
				}
			}
		}
	}
	for who := range changed {
		s.wake.Publish(noticeTopic(who))
		for _, k := range sinks {
			s.safe(k.Name(), func() NoticeChange { k.Changed(ctx, who); return NoticeChange{} })
		}
	}
	s.prune(ctx)
}

// safe runs a part of the pipeline so that one broken source or sink does
// not stop the others.
func (s *NoticeService) safe(part string, fn func() NoticeChange) (out NoticeChange) {
	defer func() {
		if r := recover(); r != nil {
			s.log.Error("notices: a part failed", "part", part, "panic", r)
			out = NoticeChange{}
		}
	}()
	return fn()
}

func (s *NoticeService) add(ctx context.Context, n *domain.Notice) bool {
	if n == nil || n.Recipient == "" || n.Key == "" || n.Kind == "" {
		return false
	}
	if s.executionMessage(ctx, n) {
		return false
	}
	now := s.clock.Now()
	n.ID, n.CreatedAt = s.ids.New("ntc"), now
	p, err := s.Prefs(ctx, n.Recipient)
	if err != nil {
		s.log.Warn("notices: prefs", "err", err)
	}
	n.Announce, n.Quiet = p.Verdict(n, now)
	ok, err := s.repo.Add(ctx, n)
	if err != nil {
		s.log.Warn("notices: store", "err", err)
		return false
	}
	return ok
}

func (s *NoticeService) prune(ctx context.Context) {
	now := s.clock.Now()
	if now.Sub(s.pruned) < 24*time.Hour {
		return
	}
	s.pruned = now
	if err := s.repo.Prune(ctx, now.Add(-NoticeRetention)); err != nil {
		s.log.Warn("notices: prune", "err", err)
	}
}

func noticeTopic(recipient string) string { return "notices:" + recipient }

// --- the feed: what devices read ---

// NoticeFeed is a page of a person's notices.
type NoticeFeed struct {
	Notices []*domain.Notice
	// Last is the Seq to read after next time (the newest stored, even
	// when this page is empty).
	Last int64
	// Badge counts what still needs the person.
	Badge int
}

// MaxNoticeWait is the longest a device waits for news in one request.
const MaxNoticeWait = 55 * time.Second

// Feed returns a person's notices after after. With wait > 0 and nothing
// new, it waits up to wait for the next one (or a change: read, settled).
func (s *NoticeService) Feed(ctx context.Context, recipient string, after int64, limit int, wait time.Duration) (*NoticeFeed, error) {
	if recipient == "" {
		return nil, domain.Errf(domain.CodePermissionDenied, "notices are a person's: sign in as a member")
	}
	if limit <= 0 || limit > 200 {
		limit = 200
	}
	wait = min(wait, MaxNoticeWait)
	// Subscribed before reading, so nothing stored in between is missed.
	woke, cancel := s.wake.Subscribe(noticeTopic(recipient))
	defer cancel()
	f, err := s.page(ctx, recipient, after, limit)
	if err != nil || len(f.Notices) > 0 || wait <= 0 {
		return f, err
	}
	t := time.NewTimer(wait)
	defer t.Stop()
	select {
	case <-woke:
		// Something changed (maybe only the badge): read once more.
		return s.page(ctx, recipient, after, limit)
	case <-t.C:
	case <-ctx.Done():
	}
	return f, nil
}

func (s *NoticeService) page(ctx context.Context, recipient string, after int64, limit int) (*NoticeFeed, error) {
	ns, err := s.repo.List(ctx, domain.NoticeFilter{Recipient: recipient, After: after, Limit: limit})
	if err != nil {
		return nil, err
	}
	last, err := s.repo.Last(ctx, recipient)
	if err != nil {
		return nil, err
	}
	badge, err := s.repo.OpenCount(ctx, recipient, domain.TierNeedsYou)
	if err != nil {
		return nil, err
	}
	for _, n := range ns {
		// A device catching up after a Hub upgrade must not announce an old
		// shell message that was stored before node-type filtering existed.
		if s.executionMessage(ctx, n) {
			n.Announce, n.Quiet = false, "node_type"
		}
	}
	return &NoticeFeed{Notices: ns, Last: last, Badge: badge}, nil
}

// Read marks a person's notices as seen: those leading to target ("": all)
// up to through (0: all). Seen elsewhere, they are not told again there.
func (s *NoticeService) Read(ctx context.Context, recipient, target string, through int64) (int, error) {
	if recipient == "" {
		return 0, domain.Errf(domain.CodePermissionDenied, "notices are a person's: sign in as a member")
	}
	n, err := s.repo.Read(ctx, recipient, target, through, s.clock.Now())
	if err != nil || n == 0 {
		return n, err
	}
	s.wake.Publish(noticeTopic(recipient))
	s.mu.Lock()
	sinks := s.sinks
	s.mu.Unlock()
	for _, k := range sinks {
		s.safe(k.Name(), func() NoticeChange { k.Changed(ctx, recipient); return NoticeChange{} })
	}
	return n, nil
}

// --- preferences ---

func noticePrefsKey(recipient string) string { return "notice-prefs/" + recipient }

// MayPush rechecks a queued alert against current read/settled state and
// preferences. A delayed retry must not resurrect a notification the person
// has already handled or muted.
func (s *NoticeService) MayPush(ctx context.Context, owner, ref string, progressToo bool) bool {
	seq, err := strconv.ParseInt(ref, 10, 64)
	if err != nil || seq <= 0 {
		return false
	}
	ns, err := s.repo.List(ctx, domain.NoticeFilter{Recipient: owner, After: seq - 1, Limit: 1})
	if err != nil || len(ns) != 1 || ns[0].Seq != seq {
		return false
	}
	n := ns[0]
	if s.executionMessage(ctx, n) {
		return false
	}
	if !n.ReadAt.IsZero() || !n.ResolvedAt.IsZero() {
		return false
	}
	if n.Kind == domain.NoticeProgress && !progressToo {
		return false
	}
	p, err := s.Prefs(ctx, owner)
	if err != nil {
		return false
	}
	// The device's explicit notification opt-in enables implicit tier defaults;
	// explicit Hub tier choices, off, quiet hours and mutes remain authoritative.
	next := *p
	next.Tiers = make(map[domain.NoticeTier]bool, len(p.Tiers)+1)
	for k, v := range p.Tiers {
		next.Tiers[k] = v
	}
	if _, explicit := next.Tiers[n.Tier()]; !explicit {
		next.Tiers[n.Tier()] = true
	}
	announce, _ := next.Verdict(n, s.clock.Now())
	return announce
}

// Prefs returns what a person chose (the defaults when nothing).
func (s *NoticeService) Prefs(ctx context.Context, recipient string) (*domain.NoticePrefs, error) {
	p := &domain.NoticePrefs{}
	if recipient == "" {
		return p, nil
	}
	raw, err := s.settings.Get(ctx, noticePrefsKey(recipient))
	if err != nil || raw == "" {
		return p, err
	}
	if err := json.Unmarshal([]byte(raw), p); err != nil {
		s.log.Warn("notices: prefs unreadable, using the defaults", "err", err)
		return &domain.NoticePrefs{}, nil
	}
	return p, nil
}

// SetPrefs stores what a person chose.
func (s *NoticeService) SetPrefs(ctx context.Context, recipient string, p *domain.NoticePrefs) (*domain.NoticePrefs, error) {
	if recipient == "" {
		return nil, domain.Errf(domain.CodePermissionDenied, "notices are a person's: sign in as a member")
	}
	if p == nil {
		p = &domain.NoticePrefs{}
	}
	if q := p.Quiet; q != nil {
		if q.From < 0 || q.From >= 24*60 || q.To < 0 || q.To >= 24*60 {
			return nil, domain.Errf(domain.CodeInvalidArgument, "quiet hours are minutes from midnight (0-1439)")
		}
		if q.Zone != "" {
			if _, err := time.LoadLocation(q.Zone); err != nil {
				return nil, domain.Errf(domain.CodeInvalidArgument, "unknown time zone %q", q.Zone).WithSuggestion("use an IANA zone, like Asia/Shanghai")
			}
		}
	}
	for t := range p.Tiers {
		if !validTier(t) {
			return nil, domain.Errf(domain.CodeInvalidArgument, "unknown tier %q", t)
		}
	}
	if len(p.Mutes) > 500 {
		return nil, domain.Errf(domain.CodeInvalidArgument, "too many mutes (500 at most)")
	}
	now := s.clock.Now()
	p.Tidy(now)
	p.UpdatedAt = now
	raw, _ := json.Marshal(p)
	if err := s.settings.Set(ctx, noticePrefsKey(recipient), string(raw)); err != nil {
		return nil, err
	}
	return p, nil
}

func validTier(t domain.NoticeTier) bool {
	for _, x := range domain.NoticeTiers {
		if x == t {
			return true
		}
	}
	return false
}
