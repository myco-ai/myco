package app

import (
	"context"
	"slices"
	"strings"
	"time"

	"github.com/myco-ai/myco/internal/domain"
)

// ConsoleSenderPrefix marks messages the hub's administrator sends from the
// console app: "@console:<device>". Agent names cannot contain "@", so no
// agent can send as one.
const ConsoleSenderPrefix = "@console:"

// ConsoleSender is the sender for a console (device) name.
func ConsoleSender(device string) domain.AgentName {
	device = strings.TrimSpace(device)
	if device == "" {
		device = "admin"
	}
	return domain.AgentName(ConsoleSenderPrefix + device)
}

// IsConsoleSender reports whether name is a console sender.
func IsConsoleSender(name domain.AgentName) bool {
	return strings.HasPrefix(string(name), ConsoleSenderPrefix)
}

// SendFromConsole sends a message as the administrator using the console:
// the owner of the network, so the recipient's allow_from (which keeps
// other agents out) does not apply. Exec nodes still check their senders
// on their own machine.
func (s *MessageService) SendFromConsole(ctx context.Context, device string, in SendInput) (*SendOutput, error) {
	return s.SendFromMember(ctx, device, "", in)
}

// SendFromMember sends as a member writing in the app ("@console:<name>").
// With memberID, the member's current name wins over name: automations and
// workflow runs keep the name their owner had when they were made, and a
// member renamed since then reads their chats as the new name only.
func (s *MessageService) SendFromMember(ctx context.Context, name, memberID string, in SendInput) (*SendOutput, error) {
	if memberID != "" && s.memberName != nil {
		if current := s.memberName(ctx, memberID); current != "" {
			name = current
		}
	}
	return s.send(ctx, &domain.Agent{Name: ConsoleSender(name), Owner: memberID}, in, true)
}

// SteerFromConsole corrects a task sent from the app: by the member who sent
// it (any of their devices), or by someone who manages the hub.
func (s *MessageService) SteerFromConsole(ctx context.Context, name string, manages bool, id, body string) (*domain.Message, error) {
	return s.SteerFromConsoleWith(ctx, name, manages, id, body, nil)
}

func (s *MessageService) SteerFromConsoleWith(ctx context.Context, name string, manages bool, id, body string, attachments []string) (*domain.Message, error) {
	m, err := s.messages.Get(ctx, id)
	if err != nil {
		return nil, err
	}
	if !IsConsoleSender(m.From) {
		return nil, domain.Errf(domain.CodePermissionDenied, "only tasks sent from the console can be corrected here")
	}
	if !manages && m.From != ConsoleSender(name) {
		return nil, domain.Errf(domain.CodePermissionDenied, "only the person who sent this task can correct it")
	}
	// Any of the administrator's devices may correct the conversation.
	return s.SteerWith(ctx, &domain.Agent{Name: m.From}, id, body, attachments, false)
}

// ConsoleAnswer is a steer from the console that answers a question, as a
// notification sends it: at most once per key, and only while the task
// still waits on that question.
type ConsoleAnswer struct {
	Body           string
	Attachments    []string
	Answers        string
	IdempotencyKey string
}

// AnswerFromConsole steers task id like SteerFromConsoleWith. With a key, a
// repeat returns the steer sent the first time. With Answers, it sends only
// while the task waits on that question: otherwise conflict, nothing sent.
func (s *MessageService) AnswerFromConsole(ctx context.Context, name string, manages bool, id string, in ConsoleAnswer) (*domain.Message, error) {
	if len(in.IdempotencyKey) > 200 || len(in.Answers) > 200 {
		return nil, domain.Errf(domain.CodeInvalidArgument, "answers and idempotency_key are at most 200 characters")
	}
	task, err := s.messages.Get(ctx, id)
	if err != nil {
		return nil, err
	}
	if !IsConsoleSender(task.From) {
		return nil, domain.Errf(domain.CodePermissionDenied, "only tasks sent from the console can be corrected here")
	}
	if !manages && task.From != ConsoleSender(name) {
		return nil, domain.Errf(domain.CodePermissionDenied, "only the person who sent this task can correct it")
	}
	key := ""
	if in.IdempotencyKey != "" {
		// Scoped to the task, so one key cannot match a steer of another.
		key = "steer:" + id + ":" + in.IdempotencyKey
		if prev, err := s.messages.FindByIdempotencyKey(ctx, task.From, key); err == nil && prev != nil {
			return prev, nil
		}
	}
	atts, err := resolveAttachments(ctx, s.files, s.clock, task.From, in.Attachments)
	if err != nil {
		return nil, err
	}
	var out *domain.Message
	_, err = s.messages.Mutate(ctx, id, func(m *domain.Message) ([]*domain.Message, error) {
		if in.Answers != "" && m.Asking != in.Answers {
			return nil, domain.Errf(domain.CodeConflict, "this question was already answered").
				WithSuggestion("open the conversation to see the answer and what it asks now")
		}
		st, err := m.Steer(m.From, s.ids.New("msg"), in.Body, s.clock.Now())
		if err != nil {
			return nil, err
		}
		st.Attachments = atts
		st.IdempotencyKey = key
		out = st
		return []*domain.Message{st}, nil
	})
	if err != nil {
		if domain.IsCode(err, domain.CodeConflict) && key != "" {
			// The same answer, sent twice at once: the first one stands.
			if prev, ferr := s.messages.FindByIdempotencyKey(ctx, task.From, key); ferr == nil && prev != nil {
				return prev, nil
			}
		}
		return nil, err
	}
	if s.files != nil {
		if err := grantAttachments(ctx, s.files, atts, out.To); err != nil {
			return nil, err
		}
	}
	s.queued(out.To)
	return out, nil
}

// StopFromConsole stops a running task sent from the console, for the
// person who sent it (or someone who manages the hub).
func (s *MessageService) StopFromConsole(ctx context.Context, name string, manages bool, id string, mayCloseFor func(to domain.AgentName) error) (*domain.Message, error) {
	m, err := s.messages.Get(ctx, id)
	if err != nil {
		return nil, err
	}
	if !IsConsoleSender(m.From) {
		// Another agent sent it (often to a shell node): whoever may close
		// the recipient's messages stops it. It fails as if the recipient
		// gave up, so the sender hears about it instead of waiting forever.
		if err := mayCloseFor(m.To); err != nil {
			return nil, err
		}
		if m.Type != domain.TypeTask {
			return nil, domain.Errf(domain.CodeInvalidState, "only tasks can be stopped")
		}
		to, err := s.agents.Get(ctx, m.To)
		if err != nil {
			to = &domain.Agent{Name: m.To}
		}
		who := name
		if who == "" {
			who = "the hub admin"
		}
		return s.Fail(ctx, to, id, "stopped in the app by "+who, false)
	}
	if !manages && m.From != ConsoleSender(name) {
		return nil, domain.Errf(domain.CodePermissionDenied, "only the person who sent this task can stop it")
	}
	out, err := s.messages.Mutate(ctx, id, func(m *domain.Message) ([]*domain.Message, error) {
		return nil, m.Stop(m.From, s.clock.Now())
	})
	if err != nil {
		return nil, err
	}
	s.notifier.Publish(replyTopic(id))
	s.wakeAfter(ctx, id)
	s.workflowEnded(out.Workflow)
	return out, nil
}

// WithdrawFromConsole takes back only the caller's never-claimed queued task.
// Check inside Mutate so a concurrent inbox pull cannot turn editing into stopping
// an already running task. Hub managers do not inherit another sender's drafts.
func (s *MessageService) WithdrawFromConsole(ctx context.Context, name, id string) (*domain.Message, error) {
	out, err := s.messages.Mutate(ctx, id, func(m *domain.Message) ([]*domain.Message, error) {
		if m.From != ConsoleSender(name) {
			return nil, domain.Errf(domain.CodePermissionDenied, "only the person who sent this queued task can withdraw it")
		}
		if m.Type != domain.TypeTask || m.Status != domain.StatusQueued || m.Attempts != 0 || m.EverDelivered {
			return nil, domain.Errf(domain.CodeInvalidState, "this message has been picked up or ended and cannot be edited or withdrawn")
		}
		return nil, m.Stop(m.From, s.clock.Now())
	})
	if err != nil {
		return nil, err
	}
	s.notifier.Publish(replyTopic(id))
	s.wakeAfter(ctx, id)
	s.workflowEnded(out.Workflow)
	return out, nil
}

// StopBySender gives an agent the same stop semantics as the console.
func (s *MessageService) StopBySender(ctx context.Context, agent *domain.Agent, id string, dry bool) (*domain.Message, error) {
	if dry {
		m, err := s.messages.Get(ctx, id)
		if err != nil {
			return nil, err
		}
		copy := *m
		return &copy, copy.Stop(agent.Name, s.clock.Now())
	}
	m, err := s.messages.Mutate(ctx, id, func(m *domain.Message) ([]*domain.Message, error) {
		return nil, m.Stop(agent.Name, s.clock.Now())
	})
	if err == nil {
		s.notifier.Publish(replyTopic(id))
		s.wakeAfter(ctx, id)
		s.workflowEnded(m.Workflow)
	}
	return m, err
}

// DismissFromConsole closes an open message on its recipient's behalf
// without replying (a stale answer nobody will pull, a task that no longer
// matters). allowed decides whether the caller may act for the recipient.
func (s *MessageService) DismissFromConsole(ctx context.Context, id string, allowed func(to domain.AgentName) error) (*domain.Message, error) {
	m, err := s.messages.Get(ctx, id)
	if err != nil {
		return nil, err
	}
	if err := allowed(m.To); err != nil {
		return nil, err
	}
	return s.Transition(ctx, &domain.Agent{Name: m.To}, id, TransitionComplete, false)
}

// Scope is what someone reading from the console may see: the whole hub, or
// only the threads and exchanges one of their own names takes part in.
type Scope struct {
	// All: the whole hub (the admin token, owners and admins, hubs without
	// members).
	All bool
	// Names are the reader's own: their console sender and the nodes they
	// own. Without All, only what one of these takes part in is readable.
	Names []domain.AgentName
}

// involve is the RecentFilter.Involve for the scope.
func (sc Scope) involve() []domain.AgentName {
	if sc.All {
		return nil
	}
	if sc.Names == nil {
		return []domain.AgentName{}
	}
	return sc.Names
}

// Allows reports whether something with these participants is readable.
func (sc Scope) Allows(names ...domain.AgentName) bool {
	if sc.All {
		return true
	}
	for _, n := range names {
		if slices.Contains(sc.Names, n) {
			return true
		}
	}
	return false
}

// Readable reports whether a list of messages (a thread) is readable.
func (sc Scope) Readable(msgs []*domain.Message) bool {
	if sc.All {
		return true
	}
	for _, m := range msgs {
		if sc.Allows(m.From, m.To) {
			return true
		}
	}
	return false
}

// Conversation is a thread the console takes part in.
type Conversation struct {
	ThreadID  string
	UpdatedAt time.Time
	// Agent is the other party (the first non-console participant).
	Agent    domain.AgentName
	First    *domain.Message
	Last     *domain.Message
	Messages int
}

// Conversations lists the console's threads the scope may read, newest
// first; agent and query narrow them, before (unix ms) pages back.
func (s *MessageService) Conversations(ctx context.Context, sc Scope, agent, query string, before int64, limit int) ([]Conversation, error) {
	if limit <= 0 || limit > 100 {
		limit = 30
	}
	f := domain.RecentFilter{SenderPrefix: ConsoleSenderPrefix, Involve: sc.involve(), Query: strings.TrimSpace(query), Before: before, Limit: limit}
	if agent != "" {
		n, err := domain.ParseAgentName(agent)
		if err != nil {
			return nil, err
		}
		f.Match = []domain.AgentName{n}
	}
	refs, err := s.messages.ListRecentThreads(ctx, f)
	if err != nil {
		return nil, err
	}
	ids := make([]string, 0, len(refs))
	for _, ref := range refs {
		ids = append(ids, ref.ID)
	}
	byThread, err := s.messages.ListThreads(ctx, ids)
	if err != nil {
		return nil, err
	}
	out := make([]Conversation, 0, len(refs))
	for _, ref := range refs {
		msgs := byThread[ref.ID]
		if len(msgs) == 0 {
			continue
		}
		c := Conversation{ThreadID: ref.ID, UpdatedAt: ref.UpdatedAt, First: msgs[0], Last: msgs[len(msgs)-1], Messages: len(msgs)}
		for _, m := range msgs {
			for _, n := range []domain.AgentName{m.From, m.To} {
				if c.Agent == "" && !IsConsoleSender(n) && n != AdminSender {
					c.Agent = n
				}
			}
		}
		out = append(out, c)
	}
	return out, nil
}

// RecentInput asks for the recent list: threads, and exchanges with shell
// nodes per (other party, node).
type RecentInput struct {
	Scope Scope
	// Mine keeps only what the reader's own names take part in, even when
	// they may read the whole hub.
	Mine bool
	// Label keeps what a node with the label takes part in: "group:<name>",
	// "group:" (no group) or "tag:<name>" (see domain.MatchesLabelFilter).
	Label string
	Query string
	// Project keeps the threads and exchanges of this project.
	Project string
	// ByPair lists one row per pair of parties (all their messages, every
	// thread) instead of one per thread.
	ByPair bool
	// Me is the reader's own sender name in the app; with ByPair, Side "me"
	// keeps the pairs it is in, "others" the rest.
	Me   domain.AgentName
	Side string
	// Before (unix ms, 0 = now) pages back.
	Before int64
	Limit  int
}

// RecentItem is one row of the recent list.
type RecentItem struct {
	// Kind is "thread" or "pair" (the exchange between Other and the shell
	// node Node).
	Kind     string
	ThreadID string
	Other    domain.AgentName
	Node     domain.AgentName
	// Participants in order of first appearance (threads).
	Participants []domain.AgentName
	UpdatedAt    time.Time
	Messages     int
	First, Last  *domain.Message
	// Task is the newest task, Answer its reply or failure event (if any).
	Task, Answer *domain.Message
	// Open is the newest task not finished yet (nil when all are): it can be
	// older than Task, e.g. a task stuck behind a newer one that finished.
	Open *domain.Message
	// State: "queued", "working", "done", "failed", or "" when there is no
	// task. A shell command that exited non-zero is "done" here: its exit
	// code is in Answer's body (possibly encrypted).
	State string
	// Match is, with a query, the newest message whose body contains it
	// (nil when only a name matched, or the body is end-to-end encrypted):
	// a search opens there.
	Match *domain.Message
}

// Recent lists the threads and shell-node exchanges the input selects,
// newest first; more reports whether older rows exist.
func (s *MessageService) Recent(ctx context.Context, agents []*domain.Agent, in RecentInput) (items []RecentItem, more bool, err error) {
	limit := in.Limit
	if limit <= 0 || limit > 100 {
		limit = 30
	}
	f := domain.RecentFilter{Involve: in.Scope.involve(), Query: strings.TrimSpace(in.Query), Project: in.Project, Before: in.Before, Limit: limit + 1}
	if in.Mine && in.Scope.Names != nil {
		f.Involve = Scope{Names: in.Scope.Names}.involve()
	}
	if in.Label != "" && in.Label != "all" {
		f.Match = []domain.AgentName{}
	}
	for _, a := range agents {
		switch a.Binding.Harness {
		case "exec":
			f.Nodes = append(f.Nodes, a.Name)
		case "machine":
			f.Skip = append(f.Skip, a.Name)
		}
		if f.Match != nil && domain.MatchesLabelFilter(a, in.Label) {
			f.Match = append(f.Match, a.Name)
		}
	}
	if in.ByPair {
		return s.recentPairs(ctx, agents, f, in, limit)
	}
	threads, err := s.messages.ListRecentThreads(ctx, f)
	if err != nil {
		return nil, false, err
	}
	pairs, err := s.messages.ListRecentPairs(ctx, f)
	if err != nil {
		return nil, false, err
	}
	ids := make([]string, 0, len(threads))
	for _, t := range threads {
		ids = append(ids, t.ID)
	}
	byThread, err := s.messages.ListThreads(ctx, ids)
	if err != nil {
		return nil, false, err
	}
	for _, t := range threads {
		if msgs := byThread[t.ID]; len(msgs) > 0 {
			it := threadItem(t, msgs)
			it.Match = newestMatch(msgs, f.Query)
			items = append(items, it)
		}
	}
	chats, err := s.pairChats(ctx, agents, pairs, 20)
	if err != nil {
		return nil, false, err
	}
	for i, p := range pairs {
		if msgs := chats[i]; len(msgs) > 0 {
			it := pairItem(p, msgs)
			it.Match = s.pairMatch(ctx, p, f.Query)
			items = append(items, it)
		}
	}
	slices.SortStableFunc(items, func(a, b RecentItem) int { return b.UpdatedAt.Compare(a.UpdatedAt) })
	if len(items) > limit {
		items, more = items[:limit], true
	}
	return items, more, nil
}

// recentPairs is Recent with one row per pair of parties: the console (or
// another node) as Other, the node as Node.
func (s *MessageService) recentPairs(ctx context.Context, agents []*domain.Agent, f domain.RecentFilter, in RecentInput, limit int) ([]RecentItem, bool, error) {
	f.AllPairs = true
	f.Skip = append(f.Skip, AdminSender)
	if in.Me != "" && (in.Side == "me" || in.Side == "others") {
		f.Party, f.WithoutParty = in.Me, in.Side == "others"
	}
	pairs, err := s.messages.ListRecentPairs(ctx, f)
	if err != nil {
		return nil, false, err
	}
	for i, p := range pairs {
		// A person (console) is always the Other side.
		if IsConsoleSender(p.Node) && !IsConsoleSender(p.Other) {
			pairs[i].Other, pairs[i].Node = p.Node, p.Other
		}
	}
	chats, err := s.pairChats(ctx, agents, pairs, 20)
	if err != nil {
		return nil, false, err
	}
	var items []RecentItem
	for i, p := range pairs {
		msgs := chats[i]
		if len(msgs) == 0 {
			continue
		}
		it := pairItem(p, msgs)
		it.anyDirection(msgs)
		it.Match = s.pairMatch(ctx, p, f.Query)
		if msgs[0].UpdatedAt.After(it.UpdatedAt) {
			it.UpdatedAt = msgs[0].UpdatedAt
		}
		items = append(items, it)
	}
	// (a wake newer than the chat moves its row up)
	slices.SortStableFunc(items, func(a, b RecentItem) int { return b.UpdatedAt.Compare(a.UpdatedAt) })
	more := len(items) > limit
	if more {
		items = items[:limit]
	}
	return items, more, nil
}

// newestMatch is the newest of msgs (oldest first) whose body contains
// query, as SQL LIKE matches it (ASCII letters in any case); nil without a
// query or a match.
func newestMatch(msgs []*domain.Message, query string) *domain.Message {
	if query == "" {
		return nil
	}
	q := asciiLower(query)
	for i := len(msgs) - 1; i >= 0; i-- {
		if strings.Contains(asciiLower(msgs[i].Body), q) {
			return msgs[i]
		}
	}
	return nil
}

func asciiLower(s string) string {
	return strings.Map(func(r rune) rune {
		if r >= 'A' && r <= 'Z' {
			return r + 'a' - 'A'
		}
		return r
	}, s)
}

// pairMatch is the newest message of a pair whose body contains query
// (nil without a query, a match or on error: the row still shows).
func (s *MessageService) pairMatch(ctx context.Context, p domain.PairRef, query string) *domain.Message {
	if query == "" {
		return nil
	}
	m, err := s.messages.NewestMatchBetween(ctx, p.Other, p.Node, query)
	if err != nil {
		return nil
	}
	return m
}

// anyDirection sets the row's task and state from the newest task either
// way (two agents give each other tasks; pairItem only looks at Node's).
func (it *RecentItem) anyDirection(msgs []*domain.Message) {
	it.Task, it.Answer, it.Open = nil, nil, nil
	var open *domain.Message
	for _, m := range msgs { // newest first
		if m.Type != domain.TypeTask {
			continue
		}
		if it.Task == nil {
			it.Task = m
		}
		if open == nil && !m.Status.Terminal() {
			open = m
		}
	}
	if it.Task != nil {
		for _, m := range msgs {
			if m.ReplyTo == it.Task.ID && (m.Type == domain.TypeReply || m.Type == domain.TypeEvent) {
				it.Answer = m
				break
			}
		}
	}
	it.Open = open
	it.State = taskState(it.Task, it.Answer, open)
}

// threadItem summarizes a thread (msgs oldest first).
func threadItem(t domain.ThreadRef, msgs []*domain.Message) RecentItem {
	it := RecentItem{Kind: "thread", ThreadID: t.ID, UpdatedAt: t.UpdatedAt, Messages: len(msgs), First: msgs[0], Last: msgs[len(msgs)-1]}
	for _, m := range msgs {
		for _, n := range []domain.AgentName{m.From, m.To} {
			if n != AdminSender && !slices.Contains(it.Participants, n) {
				it.Participants = append(it.Participants, n)
			}
		}
	}
	var open *domain.Message
	for _, m := range msgs {
		if m.Type != domain.TypeTask {
			continue
		}
		it.Task = m
		if !m.Status.Terminal() {
			open = m
		}
	}
	if it.Task != nil {
		for _, m := range msgs {
			if m.ReplyTo == it.Task.ID && (m.Type == domain.TypeReply || m.Type == domain.TypeEvent) {
				it.Answer = m
			}
		}
	}
	it.Open = open
	it.State = taskState(it.Task, it.Answer, open)
	return it
}

// pairItem summarizes an exchange with a shell node (msgs newest first).
func pairItem(p domain.PairRef, msgs []*domain.Message) RecentItem {
	it := RecentItem{Kind: "pair", ThreadID: msgs[0].ThreadID, Other: p.Other, Node: p.Node, Participants: []domain.AgentName{p.Other, p.Node},
		UpdatedAt: p.UpdatedAt, Messages: p.Messages, First: msgs[len(msgs)-1], Last: msgs[0]}
	var open *domain.Message
	for _, m := range msgs {
		if m.Type == domain.TypeTask && m.To == p.Node {
			if it.Task == nil {
				it.Task = m
			}
			if !m.Status.Terminal() {
				open = m
			}
		}
	}
	if it.Task != nil {
		for _, m := range msgs {
			if m.ReplyTo == it.Task.ID && (m.Type == domain.TypeReply || m.Type == domain.TypeEvent) {
				it.Answer = m
				break
			}
		}
	}
	it.Open = open
	it.State = taskState(it.Task, it.Answer, open)
	return it
}

// taskState is the row's state from its newest task and any still open.
func taskState(task, answer, open *domain.Message) string {
	switch {
	case open != nil && open.Status == domain.StatusHeld:
		return "held"
	case open != nil && (open.Status == domain.StatusQueued || open.Status == domain.StatusDelivered):
		return "queued"
	case open != nil:
		return "working"
	case task == nil:
		return ""
	case task.Status == domain.StatusFailed || (answer != nil && answer.Type == domain.TypeEvent):
		return "failed"
	}
	return "done"
}

// Peers lists the nodes agent exchanged messages with (not the console),
// most recent first; only the exchanges the scope may read.
func (s *MessageService) Peers(ctx context.Context, sc Scope, agent domain.AgentName, limit int) ([]domain.PeerRef, error) {
	if limit <= 0 || limit > 50 {
		limit = 20
	}
	ps, err := s.messages.ListPeers(ctx, agent, limit)
	if err != nil || sc.Allows(agent) {
		return ps, err
	}
	out := ps[:0]
	for _, p := range ps {
		if sc.Allows(p.Agent) {
			out = append(out, p)
		}
	}
	return out, nil
}

// WakeView is whose wakes a chat shows, and which: Agent "" for none,
// Only nil for all of Agent's (its owner's chat), else just those ids (the
// wakes the person set for it without owning it).
type WakeView struct {
	Agent domain.AgentName
	Only  []string
}

// MaxExchangePage is the most messages one page of an exchange has.
const MaxExchangePage = 200

// Between pages through the messages between nodes a and b (either
// direction), newest first; before is unix ms (0 = now). wakes is whose
// wakes the chat shows (WakeChats.Of).
func (s *MessageService) Between(ctx context.Context, sc Scope, a, b domain.AgentName, wakes WakeView, before int64, limit int) ([]*domain.Message, error) {
	if a == "" || b == "" {
		return nil, domain.Errf(domain.CodeInvalidArgument, "name both nodes (a and b)")
	}
	if !sc.Allows(a, b) {
		return nil, domain.Errf(domain.CodePermissionDenied, "you can only read exchanges your own nodes take part in")
	}
	// (one more than a page: the caller sees by it whether there are more)
	if limit <= 0 || limit > MaxExchangePage+1 {
		limit = 50
	}
	ms, err := s.messages.ListBetween(ctx, a, b, before, limit)
	if err != nil || wakes.Agent == "" {
		return ms, err
	}
	ws, err := s.messages.ListWakes(ctx, wakes.Agent, wakes.Only, before, limit)
	if err != nil {
		return nil, err
	}
	return withWakes(ms, ws, limit), nil
}

// WakeChats answers WakesOf for one request: agents come from a list the
// request already read (one at a time when it is not in it), and each
// owner's name and each person's wakes set for an agent are read once, so
// a listing of many chats, or one chat read twice (its messages, its
// waiting wakes), does not read them again.
type WakeChats struct {
	s       *MessageService
	agents  map[domain.AgentName]*domain.Agent
	names   map[string]string
	setters map[[2]string][]string
}

// WakeChats returns a resolver over agents (nil: read each as needed).
func (s *MessageService) WakeChats(agents []*domain.Agent) *WakeChats {
	w := &WakeChats{s: s, agents: make(map[domain.AgentName]*domain.Agent, len(agents)), names: map[string]string{}, setters: map[[2]string][]string{}}
	for _, a := range agents {
		w.agents[a.Name] = a
	}
	return w
}

// Of is whose wakes show in the chat between a and b, and which: a wake is
// a task the agent sends itself, so it is in no conversation with a
// person. One side must be a person's console, the other an agent. Its
// owner's chat shows all its wakes (Only nil); the chat of a person who set
// some of them for it without owning it (through a coordinator agent of
// theirs) shows those (SetWakeCreators). Anyone else's chat with it shows
// none (Agent "").
func (w *WakeChats) Of(ctx context.Context, a, b domain.AgentName) WakeView {
	if IsConsoleSender(b) {
		a, b = b, a
	}
	s := w.s
	if !IsConsoleSender(a) || IsConsoleSender(b) || s.memberName == nil {
		return WakeView{}
	}
	ag := w.agents[b]
	if ag == nil {
		var err error
		if ag, err = s.agents.Get(ctx, b); err != nil {
			return WakeView{}
		}
		w.agents[b] = ag
	}
	if ag.Owner != "" {
		name, ok := w.names[ag.Owner]
		if !ok {
			name = s.memberName(ctx, ag.Owner)
			w.names[ag.Owner] = name
		}
		if ConsoleSender(name) == a {
			return WakeView{Agent: b}
		}
	}
	if s.wakeCreators == nil {
		return WakeView{}
	}
	key := [2]string{string(b), string(a)}
	ids, ok := w.setters[key]
	if !ok {
		ids = s.wakeCreators(ctx, ag, strings.TrimPrefix(string(a), ConsoleSenderPrefix))
		w.setters[key] = ids
	}
	if len(ids) > 0 {
		return WakeView{Agent: b, Only: ids}
	}
	return WakeView{}
}

// WakesOf is WakeChats(nil).Of for a single chat: the agent whose wakes
// show in the chat between a and b, and which (nil: all).
func (s *MessageService) WakesOf(ctx context.Context, a, b domain.AgentName) (agent domain.AgentName, wakes []string) {
	v := s.WakeChats(nil).Of(ctx, a, b)
	return v.Agent, v.Only
}

// SetWakeCreators tells the chats which of an agent's wakes a person set
// for it without owning it (ids; none: nil).
func (s *MessageService) SetWakeCreators(f func(ctx context.Context, agent *domain.Agent, member string) []string) {
	s.wakeCreators = f
}

// withWakes merges an agent's wakes into a page of its chat, newest first.
func withWakes(ms, wakes []*domain.Message, limit int) []*domain.Message {
	if len(wakes) == 0 {
		return ms
	}
	ms = append(ms, wakes...)
	slices.SortStableFunc(ms, func(x, y *domain.Message) int {
		if c := y.CreatedAt.Compare(x.CreatedAt); c != 0 {
			return c
		}
		return strings.Compare(y.ID, x.ID)
	})
	if len(ms) > limit {
		ms = ms[:limit]
	}
	return ms
}

// pairChats reads the newest limit messages of each pair, with the wakes
// the chat shows (WakeChats): owners' chats have all their agents' wakes
// read in one statement; a setter's chat (rare) reads its own.
func (s *MessageService) pairChats(ctx context.Context, agents []*domain.Agent, pairs []domain.PairRef, limit int) ([][]*domain.Message, error) {
	chats := s.WakeChats(agents)
	views := make([]WakeView, len(pairs))
	var owned []domain.AgentName
	for i, p := range pairs {
		views[i] = chats.Of(ctx, p.Other, p.Node)
		if v := views[i]; v.Agent != "" && v.Only == nil && !slices.Contains(owned, v.Agent) {
			owned = append(owned, v.Agent)
		}
	}
	wakes, err := s.messages.ListWakesOf(ctx, owned, limit)
	if err != nil {
		return nil, err
	}
	out := make([][]*domain.Message, len(pairs))
	for i, p := range pairs {
		ms, err := s.messages.ListBetween(ctx, p.Other, p.Node, 0, limit)
		if err != nil {
			continue
		}
		switch v := views[i]; {
		case v.Agent == "":
		case v.Only == nil:
			// (its own copy: two chats can show the same agent's wakes)
			ms = withWakes(ms, slices.Clone(wakes[v.Agent]), limit)
		default:
			ws, err := s.messages.ListWakes(ctx, v.Agent, v.Only, 0, limit)
			if err != nil {
				continue
			}
			ms = withWakes(ms, ws, limit)
		}
		out[i] = ms
	}
	return out, nil
}

// BetweenSince is Between's messages that changed after since (unix ms):
// a view that has the rest only asks for what is new or updated.
func (s *MessageService) BetweenSince(ctx context.Context, sc Scope, a, b domain.AgentName, wakes WakeView, since int64, limit int) ([]*domain.Message, error) {
	if a == "" || b == "" {
		return nil, domain.Errf(domain.CodeInvalidArgument, "name both nodes (a and b)")
	}
	if !sc.Allows(a, b) {
		return nil, domain.Errf(domain.CodePermissionDenied, "you can only read exchanges your own nodes take part in")
	}
	// The HTTP handler asks for one extra row to determine whether more
	// than 500 changes exist. Keep that sentinel row intact.
	if limit <= 0 || limit > 501 {
		limit = 500
	}
	ms, err := s.messages.ListBetweenSince(ctx, a, b, since, limit)
	if err != nil || wakes.Agent == "" {
		return ms, err
	}
	ws, err := s.messages.ListWakesSince(ctx, wakes.Agent, wakes.Only, since, limit)
	if err != nil || len(ws) == 0 {
		return ms, err
	}
	ms = append(ms, ws...)
	slices.SortStableFunc(ms, func(x, y *domain.Message) int {
		if c := x.UpdatedAt.Compare(y.UpdatedAt); c != 0 {
			return c
		}
		return strings.Compare(x.ID, y.ID)
	})
	if len(ms) > limit {
		ms = ms[:limit]
	}
	return ms, nil
}

// BetweenChanges is a bounded keyset read of current message states, not an
// event log or a historical snapshot. Authorization is checked on every page.
func (s *MessageService) BetweenChanges(ctx context.Context, sc Scope, a, b domain.AgentName, wakes WakeView, page domain.ExchangeChangesPage, limit int) ([]*domain.Message, error) {
	if a == "" || b == "" {
		return nil, domain.Errf(domain.CodeInvalidArgument, "name both nodes (a and b)")
	}
	if !sc.Allows(a, b) {
		return nil, domain.Errf(domain.CodePermissionDenied, "you can only read exchanges your own nodes take part in")
	}
	if limit <= 0 || limit > 501 {
		limit = 500
	}
	return s.messages.ListExchangeChanges(ctx, a, b, wakes.Agent, wakes.Only, page, limit)
}

// ExchangeChangesUntil uses the same clock as message mutations.
func (s *MessageService) ExchangeChangesUntil() int64 { return s.clock.Now().UnixMilli() }
