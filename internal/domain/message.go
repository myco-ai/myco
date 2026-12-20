package domain

import (
	"strings"
	"time"
)

// MessageType classifies a message.
type MessageType string

const (
	// TypeTask expects exactly one reply (or a failure).
	TypeTask MessageType = "task"
	// TypeNote is informational; no reply expected.
	TypeNote MessageType = "note"
	// TypeReply answers a task. Created only via Message.Reply.
	TypeReply MessageType = "reply"
	// TypeEvent is emitted by the hub (e.g. a task failed).
	TypeEvent MessageType = "event"
	// TypeProgress is an interim update on a task from its recipient. It is
	// stored closed: it never wakes the sender, who sees it while waiting
	// for the reply (myco message wait) or in the thread.
	TypeProgress MessageType = "progress"
	// TypeSteer is a correction from a task's sender while the task is
	// open. Runners interrupt the task's run and resume it with the steer.
	TypeSteer MessageType = "steer"
)

// ParseSendableType validates a type an agent may send directly.
func ParseSendableType(s string) (MessageType, error) {
	switch MessageType(s) {
	case "", TypeTask:
		return TypeTask, nil
	case TypeNote:
		return TypeNote, nil
	}
	return "", Errf(CodeInvalidArgument, "invalid message type %q", s).
		WithSuggestion("use task or note; replies are sent with `myco message reply`")
}

// ExpectsReply reports whether the recipient owes the sender an answer.
func (t MessageType) ExpectsReply() bool { return t == TypeTask }

// Status is the delivery/processing state of a message.
//
//	queued ──pull──▶ delivered ──ack──▶ acked ──reply/done──▶ done
//	   ▲                 │  ▲              ├──hold──▶ held ──reply/done──▶ done
//	   └──lease expires──┘  └───release────┘   any open state ──fail──▶ failed
//	queued ──done──▶ done   (dismiss without pulling)
type Status string

const (
	StatusQueued    Status = "queued"
	StatusDelivered Status = "delivered"
	StatusAcked     Status = "acked"
	StatusHeld      Status = "held"
	StatusDone      Status = "done"
	StatusFailed    Status = "failed"
)

// CountAsking is not a status: it is where open counts put held tasks that
// wait on a question to their sender (see Message.AskSender).
const CountAsking Status = "asking"

// Terminal reports whether no further transitions are possible.
func (s Status) Terminal() bool { return s == StatusDone || s == StatusFailed }

// MaxBodyBytes bounds a message body.
const MaxBodyBytes = 256 * 1024

// Message is the aggregate root for a single unit of communication.
const ManualHold = "manual"
const RecoveredHold = "recovered"

type Message struct {
	ID             string
	From           AgentName
	To             AgentName
	ThreadID       string
	ReplyTo        string
	After          string // task that must finish before this message is deliverable
	ParentID       string // message being handled when this task was delegated
	ReassignNote   string // context supplied when an unclaimed task changes recipient
	EverDelivered  bool   // survives lease retries, holds and runner recovery
	Type           MessageType
	Body           string
	Status         Status
	Attempts       int
	LeaseUntil     time.Time
	Error          string
	IdempotencyKey string
	// BroadcastID groups the per-recipient messages of one broadcast.
	BroadcastID string
	// Project is the name of the project the thread belongs to ("" for none):
	// set by its first message, carried by every later message in it.
	Project string
	// Attachments reference uploaded files.
	Attachments []Attachment
	// FromOwner is the person behind the sender when it was sent: the
	// member who wrote it in the app, or the sending agent's owner.
	FromOwner string
	// Ask marks a progress update that asks the task's sender to decide
	// (its body: the question, then the choices as a numbered list).
	Ask bool
	// Asking, on a task, is the id of its question still waiting for an
	// answer ("" when none).
	Asking string
	// HoldUntil is the task whose completion can resume this one, or ManualHold.
	HoldUntil string
	// HoldWake is the message that resumed this task, or RecoveredHold.
	HoldWake      string
	HoldRecovered bool
	// Answers, on a steer, is the id of the question it answers.
	Answers string
	// Suggest, on a task, is what its recipient thinks the sender may want
	// to say next ("" for none): the app offers it in the input, Tab takes
	// it. Sealed like a body when end-to-end encryption is on.
	Suggest string
	// Automation is the automation that sent it ("" for none).
	Automation string
	// Workflow, on a task a workflow sent, is its run's id ("" for none).
	Workflow string
	// Result, on a reply, is the structured result its sender handed back
	// with it (JSON; "" for none): what a workflow step reads.
	Result string
	// GrantedBy says why the hub let a sender its recipient does not list
	// send it: "project:<name>" when a project lets its agents start
	// sessions on a computer it has a terminal on ("" otherwise).
	GrantedBy string
	CreatedAt time.Time
	UpdatedAt time.Time
	// ActiveAt is when its recipient last showed it is working on it (read
	// it, reported progress, uploaded its trace); zero when never. Kept
	// apart from UpdatedAt, which orders conversations.
	ActiveAt time.Time
}

// LastActive is when the task last showed life: its last activity, or its
// last change of state.
func (m *Message) LastActive() time.Time {
	if m.ActiveAt.After(m.UpdatedAt) {
		return m.ActiveAt
	}
	return m.UpdatedAt
}

// NewMessage builds a queued message. An empty threadID starts a new thread.
func NewMessage(id string, from, to AgentName, typ MessageType, body, threadID, replyTo, idemKey string, now time.Time) (*Message, error) {
	if strings.TrimSpace(body) == "" {
		return nil, Errf(CodeInvalidArgument, "message body is empty")
	}
	if len(body) > MaxBodyBytes {
		return nil, Errf(CodeInvalidArgument, "message body is %d bytes, limit is %d", len(body), MaxBodyBytes).
			WithSuggestion("put large content in a shared location and send a reference")
	}
	if len(idemKey) > 128 {
		return nil, Errf(CodeInvalidArgument, "idempotency key longer than 128 bytes")
	}
	if threadID == "" {
		threadID = id
	}
	return &Message{
		ID: id, From: from, To: to, ThreadID: threadID, ReplyTo: replyTo,
		Type: typ, Body: body, Status: StatusQueued, IdempotencyKey: idemKey,
		CreatedAt: now, UpdatedAt: now,
	}, nil
}

// Involves reports whether agent is the sender or recipient.
func (m *Message) Involves(agent AgentName) bool { return m.From == agent || m.To == agent }

// IsDue reports whether the message can be handed to its recipient now.
func (m *Message) IsDue(now time.Time) bool {
	return m.Status == StatusQueued || (m.Status == StatusDelivered && !now.Before(m.LeaseUntil))
}

// Claim leases the message to its recipient. It returns false (and marks the
// message failed) when delivery attempts are exhausted.
func (m *Message) Claim(now time.Time, lease time.Duration, maxAttempts int) bool {
	if maxAttempts > 0 && m.Attempts >= maxAttempts {
		m.Status = StatusFailed
		m.Error = "delivery attempts exhausted: recipient pulled but never acknowledged"
		m.UpdatedAt = now
		return false
	}
	m.Status = StatusDelivered
	m.EverDelivered = true
	m.Attempts++
	m.LeaseUntil = now.Add(lease)
	m.UpdatedAt = now
	return true
}

func (m *Message) requireRecipient(by AgentName) error {
	if m.To != by {
		return Errf(CodePermissionDenied, "message %s is addressed to %s, not %s", m.ID, m.To, by)
	}
	return nil
}

func (m *Message) requireOpen(op string, allowed ...Status) error {
	for _, s := range allowed {
		if m.Status == s {
			return nil
		}
	}
	e := Errf(CodeInvalidState, "cannot %s message %s in status %s", op, m.ID, m.Status)
	switch {
	case m.Status == StatusQueued:
		return e.WithSuggestion("pull it first: myco inbox pull")
	case m.Status.Terminal():
		return e.WithSuggestion("the message is closed; start a follow-up with: myco message send --thread %s", m.ThreadID)
	}
	return e
}

// Ack confirms the recipient has taken ownership (stops lease redelivery).
func (m *Message) Ack(by AgentName, now time.Time) error {
	if err := m.requireRecipient(by); err != nil {
		return err
	}
	if m.Status == StatusAcked || (m.Status == StatusDone && !m.Type.ExpectsReply()) {
		return nil // idempotent
	}
	if err := m.requireOpen("ack", StatusDelivered); err != nil {
		return err
	}
	m.Status, m.UpdatedAt = StatusAcked, now
	return nil
}

// Hold marks the message as accepted but answered later (e.g. while waiting
// on delegated sub-tasks). Runners do not auto-reply to held messages.
func (m *Message) Hold(by AgentName, now time.Time) error {
	if err := m.requireRecipient(by); err != nil {
		return err
	}
	if m.Status == StatusHeld {
		return nil
	}
	if err := m.requireOpen("hold", StatusDelivered, StatusAcked); err != nil {
		return err
	}
	m.Status, m.UpdatedAt = StatusHeld, now
	m.HoldUntil, m.HoldWake = "", ""
	return nil
}

// MaxReleaseDelay bounds how long a released message can be deferred.
const MaxReleaseDelay = time.Hour

// Release hands a message back for later redelivery without counting it as a
// failed delivery, e.g. when the recipient's session is busy (a human is
// using it). It becomes due again after delay.
func (m *Message) Release(by AgentName, delay time.Duration, now time.Time) error {
	if err := m.requireRecipient(by); err != nil {
		return err
	}
	if err := m.requireOpen("release", StatusDelivered, StatusAcked); err != nil {
		return err
	}
	if delay < 0 || delay > MaxReleaseDelay {
		return Errf(CodeInvalidArgument, "release delay must be between 0 and %s", MaxReleaseDelay)
	}
	m.Status, m.LeaseUntil, m.UpdatedAt = StatusDelivered, now.Add(delay), now
	if m.Attempts > 0 {
		m.Attempts-- // the next claim re-increments it: busy retries are free
	}
	return nil
}

// Complete closes the message without a reply.
func (m *Message) Complete(by AgentName, now time.Time) error {
	if err := m.requireRecipient(by); err != nil {
		return err
	}
	if m.Status == StatusDone {
		return nil
	}
	// Queued too: the recipient may close a message it never pulled (e.g. a
	// late answer nobody waits for any more) without pulling it first.
	if err := m.requireOpen("complete", StatusQueued, StatusDelivered, StatusAcked, StatusHeld); err != nil {
		return err
	}
	m.Status, m.UpdatedAt = StatusDone, now
	return nil
}

// Reply closes the message and returns the reply addressed to the sender.
func (m *Message) Reply(by AgentName, replyID, body string, now time.Time) (*Message, error) {
	if err := m.requireRecipient(by); err != nil {
		return nil, err
	}
	if err := m.requireOpen("reply to", StatusDelivered, StatusAcked, StatusHeld); err != nil {
		return nil, err
	}
	r, err := NewMessage(replyID, m.To, m.From, TypeReply, body, m.ThreadID, m.ID, "", now)
	if err != nil {
		return nil, err
	}
	r.Project = m.Project
	m.Status, m.UpdatedAt = StatusDone, now
	return r, nil
}

// maxSuggest bounds a suggested next input (sealed, it is longer).
const maxSuggest = 8 << 10

// SuggestNext sets what task m's recipient thinks its sender may want to
// say next; "" clears it. Only the recipient sets it, open or answered.
func (m *Message) SuggestNext(by AgentName, text string, now time.Time) error {
	if err := m.requireRecipient(by); err != nil {
		return err
	}
	if m.Type != TypeTask {
		return Errf(CodeInvalidArgument, "a suggestion goes on a task; %s is a %s", m.ID, m.Type)
	}
	text = strings.TrimSpace(text)
	if len(text) > maxSuggest {
		return Errf(CodeInvalidArgument, "suggestion too long (%d bytes, at most %d)", len(text), maxSuggest)
	}
	m.Suggest, m.UpdatedAt = text, now
	return nil
}

// Progress returns an interim update on task m from its recipient. The task
// itself does not change.
func (m *Message) Progress(by AgentName, id, body string, now time.Time) (*Message, error) {
	if err := m.requireRecipient(by); err != nil {
		return nil, err
	}
	if m.Type != TypeTask {
		return nil, Errf(CodeInvalidArgument, "progress applies to tasks; %s is a %s", m.ID, m.Type)
	}
	if err := m.requireOpen("report progress on", StatusDelivered, StatusAcked, StatusHeld); err != nil {
		return nil, err
	}
	p, err := NewMessage(id, m.To, m.From, TypeProgress, body, m.ThreadID, m.ID, "", now)
	if err != nil {
		return nil, err
	}
	p.Status = StatusDone
	p.Project = m.Project
	return p, nil
}

// AskSender returns a question for task m's sender (a progress update that
// asks them to decide) and holds m until it is answered: the recipient
// ends its turn, and the answer comes back as a steer that resumes it.
func (m *Message) AskSender(by AgentName, id, body string, now time.Time) (*Message, error) {
	p, err := m.Progress(by, id, body, now)
	if err != nil {
		return nil, err
	}
	p.Ask = true
	// An agent that sent the task (not a person in the app, "@console:…")
	// gets the question in its inbox, so a session waiting there or its
	// runner wakes to answer it; a progress update alone wakes no one.
	if !strings.HasPrefix(string(m.From), "@") {
		p.Status = StatusQueued
	}
	if m.Status != StatusHeld {
		if err := m.Hold(by, now); err != nil {
			return nil, err
		}
	}
	m.Asking, m.UpdatedAt = p.ID, now
	m.HoldUntil, m.HoldWake = "", ""
	return p, nil
}

// AskSenderRunning creates a native approval question without releasing the
// running invocation. It must never replace another unanswered question.
func (m *Message) AskSenderRunning(by AgentName, id, body string, now time.Time) (*Message, error) {
	if m.Status != StatusAcked || m.Asking != "" {
		return nil, Errf(CodeInvalidState, "a live question requires a running task without another question")
	}
	p, err := m.AskSender(by, id, body, now)
	if err == nil {
		m.Status = StatusAcked
	}
	return p, err
}

// CancelRunningQuestion only clears the exact question this invocation owns.
func (m *Message) CancelRunningQuestion(by AgentName, question string, now time.Time) error {
	if err := m.requireRecipient(by); err != nil {
		return err
	}
	if question == "" {
		return Errf(CodeInvalidArgument, "question id is required")
	}
	if m.Asking == question {
		m.Asking = ""
		m.UpdatedAt = now
	}
	return nil
}

// Steer returns a correction to open task m from its sender, delivered to
// the recipient like any message. While m waits on a question, whatever its
// sender says is the answer to it.
func (m *Message) Steer(by AgentName, id, body string, now time.Time) (*Message, error) {
	st, err := m.steer(by, id, body, now)
	if err == nil && m.Asking != "" {
		st.Answers = m.Asking
		m.Asking, m.UpdatedAt = "", now
		m.HoldWake = st.ID
	}
	return st, err
}

// SelfSteer returns a note the recipient of open task m sends itself into
// it, as a steer: its own wake arriving while it works on m. It answers no
// question m waits on.
func (m *Message) SelfSteer(recipient AgentName, id, body string, now time.Time) (*Message, error) {
	if m.To != recipient {
		return nil, Errf(CodePermissionDenied, "only the recipient of %s (%s) can steer itself into it", m.ID, m.To)
	}
	if m.Type != TypeTask {
		return nil, Errf(CodeInvalidArgument, "only tasks can be steered; %s is a %s", m.ID, m.Type)
	}
	if m.Status.Terminal() {
		return nil, Errf(CodeInvalidState, "task %s is already %s", m.ID, m.Status)
	}
	return m.follow(NewMessage(id, recipient, recipient, TypeSteer, body, m.ThreadID, m.ID, "", now))
}

func (m *Message) steer(by AgentName, id, body string, now time.Time) (*Message, error) {
	if m.From != by {
		return nil, Errf(CodePermissionDenied, "only the sender of %s (%s) can steer it", m.ID, m.From)
	}
	if m.Type != TypeTask {
		return nil, Errf(CodeInvalidArgument, "only tasks can be steered; %s is a %s", m.ID, m.Type)
	}
	if m.Status.Terminal() {
		return nil, Errf(CodeInvalidState, "task %s is already %s", m.ID, m.Status).
			WithSuggestion("send a follow-up instead: myco message send --to %s --thread %s --body ...", m.To, m.ThreadID)
	}
	return m.follow(NewMessage(id, m.From, m.To, TypeSteer, body, m.ThreadID, m.ID, "", now))
}

// follow gives a message derived from m m's project.
func (m *Message) follow(d *Message, err error) (*Message, error) {
	if d != nil {
		d.Project = m.Project
	}
	return d, err
}

// StoppedBySender is the error of a task its sender stopped.
const StoppedBySender = "stopped by the sender"

// Stop closes an open task as failed on its sender's behalf: they no longer
// want it. The recipient's runner sees the status and ends the run.
func (m *Message) Stop(by AgentName, now time.Time) error {
	if m.From != by {
		return Errf(CodePermissionDenied, "only the sender of %s (%s) can stop it", m.ID, m.From)
	}
	if m.Type != TypeTask {
		return Errf(CodeInvalidArgument, "only tasks can be stopped; %s is a %s", m.ID, m.Type)
	}
	if m.Status.Terminal() {
		return Errf(CodeInvalidState, "task %s is already %s", m.ID, m.Status)
	}
	m.Status, m.Error, m.UpdatedAt = StatusFailed, StoppedBySender, now
	return nil
}

// Fail closes the message as failed. If the sender expects a reply, an event
// message notifying the sender is returned.
func (m *Message) Fail(by AgentName, eventID, reason string, now time.Time) (*Message, error) {
	if err := m.requireRecipient(by); err != nil {
		return nil, err
	}
	if err := m.requireOpen("fail", StatusDelivered, StatusAcked, StatusHeld); err != nil {
		return nil, err
	}
	reason = strings.TrimSpace(reason)
	if reason == "" {
		reason = "no reason given"
	}
	m.Status, m.Error, m.UpdatedAt = StatusFailed, reason, now
	body := "task failed: " + reason
	if IsSealed(reason) {
		// Encrypted by the recipient for the sender: relayed as it is.
		m.Error, body = "(encrypted)", reason
	}
	if !m.Type.ExpectsReply() {
		return nil, nil
	}
	return m.follow(NewMessage(eventID, m.To, m.From, TypeEvent, body, m.ThreadID, m.ID, "", now))
}
