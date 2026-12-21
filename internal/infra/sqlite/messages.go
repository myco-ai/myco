package sqlite

import (
	"context"
	"database/sql"
	"encoding/json"
	"errors"
	"strings"
	"time"

	"github.com/myco-ai/myco/internal/domain"
)

// MessageRepo implements domain.MessageRepository.
type MessageRepo struct{ db *sql.DB }

// NewMessageRepo returns a SQLite-backed message repository.
func NewMessageRepo(db *sql.DB) *MessageRepo { return &MessageRepo{db: db} }

var _ domain.MessageRepository = (*MessageRepo)(nil)

const msgCols = `id, from_agent, to_agent, thread_id, reply_to, after, type, body, status, attempts, lease_until, error, idempotency_key, created_at, updated_at, broadcast_id, attachments, from_owner, project, ask, asking, answers, suggest, automation, workflow, result, granted_by, hold_until, hold_wake, hold_recovered, parent_id, reassign_note, ever_delivered`

type execer interface {
	ExecContext(ctx context.Context, q string, args ...any) (sql.Result, error)
}

func insertMessage(ctx context.Context, x execer, m *domain.Message) error {
	var idem any
	if m.IdempotencyKey != "" {
		idem = m.IdempotencyKey
	}
	att, _ := json.Marshal(nonNil(m.Attachments))
	_, err := x.ExecContext(ctx, `INSERT INTO messages (`+msgCols+`,first_acked_at) VALUES (?,?,?,?,?,?,?,?,?,?,?,?,?,?,?,?,?,?,?,?,?,?,?,?,?,?,?,?,?,?,?,?,?,0)`,
		m.ID, m.From, m.To, m.ThreadID, m.ReplyTo, m.After, m.Type, m.Body, m.Status, m.Attempts,
		ms(m.LeaseUntil), m.Error, idem, ms(m.CreatedAt), ms(m.UpdatedAt), m.BroadcastID, string(att), m.FromOwner, m.Project, m.Ask, m.Asking, m.Answers, m.Suggest, m.Automation, m.Workflow, m.Result, m.GrantedBy, m.HoldUntil, m.HoldWake, m.HoldRecovered, m.ParentID, m.ReassignNote, m.EverDelivered)
	if isUniqueViolation(err) {
		return domain.Errf(domain.CodeConflict, "duplicate message (id or idempotency key)")
	}
	return internal(err)
}

func updateMessage(ctx context.Context, x execer, m *domain.Message) error {
	_, err := x.ExecContext(ctx, `UPDATE messages SET first_acked_at=CASE WHEN first_acked_at=0 AND status!='acked' AND ?='acked' THEN ? ELSE first_acked_at END, status=?, attempts=?, lease_until=?, error=?, updated_at=?, asking=?, suggest=?, hold_until=?, hold_wake=?, hold_recovered=?, ever_delivered=ever_delivered OR ? WHERE id=?`,
		m.Status, ms(m.UpdatedAt), m.Status, m.Attempts, ms(m.LeaseUntil), m.Error, ms(m.UpdatedAt), m.Asking, m.Suggest, m.HoldUntil, m.HoldWake, m.HoldRecovered, m.EverDelivered || m.Status == domain.StatusDelivered || m.Status == domain.StatusAcked || m.Status == domain.StatusHeld, m.ID)
	return internal(err)
}

// Preserve the global state rules while constraining the outer recipient.
var recipientCountsSQL = strings.Replace(openCountsSQL, "WHERE ", "WHERE to_agent=? AND ", 1)

// One agent's acked messages, found by (to_agent, status) in
// idx_messages_open. SQLite would otherwise prefer the covering
// idx_messages_open_state and read every open entry of the agent: a
// recipient can have thousands queued and only a few acked.
const recipientActivitySQL = `SELECT to_agent, id, MAX(active_at, updated_at) FROM messages INDEXED BY idx_messages_open WHERE ` + openStatus + ` AND status='acked' AND to_agent=?`

func (r *MessageRepo) Create(ctx context.Context, m *domain.Message) error {
	return insertMessage(ctx, r.db, m)
}

func (r *MessageRepo) OpenCounts(ctx context.Context) (map[domain.AgentName]map[domain.Status]int, error) {
	return readOpenCounts(ctx, r.db, openCountsSQL)
}

func readOpenCounts(ctx context.Context, db *sql.DB, query string, args ...any) (map[domain.AgentName]map[domain.Status]int, error) {
	rows, err := db.QueryContext(ctx, query, args...)
	if err != nil {
		return nil, internal(err)
	}
	defer rows.Close()
	out := map[domain.AgentName]map[domain.Status]int{}
	for rows.Next() {
		var (
			a domain.AgentName
			s domain.Status
			n int
		)
		if err := rows.Scan(&a, &s, &n); err != nil {
			return nil, internal(err)
		}
		if out[a] == nil {
			out[a] = map[domain.Status]int{}
		}
		out[a][s] = n
	}
	return out, internal(rows.Err())
}

// OpenStateFor avoids scanning every agent's backlog for GET /me. Counts
// stay aggregated in SQL, even when one recipient has a large queued backlog.
func (r *MessageRepo) OpenStateFor(ctx context.Context, agent domain.AgentName) (map[domain.Status]int, []domain.Activity, error) {
	if agent == "" {
		return nil, nil, nil
	}
	counts, err := readOpenCounts(ctx, r.db, recipientCountsSQL, agent)
	if err != nil {
		return nil, nil, err
	}
	// The first helper has closed its rows before acquiring the sole connection.
	activity, err := readAckedActivity(ctx, r.db, recipientActivitySQL, agent)
	return counts[agent], activity[agent], err
}

func (r *MessageRepo) TouchActive(ctx context.Context, id string, at time.Time) error {
	_, err := r.db.ExecContext(ctx, `UPDATE messages SET active_at=? WHERE id=? AND active_at<?`, ms(at), id, ms(at))
	return internal(err)
}

func (r *MessageRepo) AckedActivity(ctx context.Context) (map[domain.AgentName][]domain.Activity, error) {
	return readAckedActivity(ctx, r.db, ackedActivitySQL)
}

func readAckedActivity(ctx context.Context, db *sql.DB, query string, args ...any) (map[domain.AgentName][]domain.Activity, error) {
	rows, err := db.QueryContext(ctx, query, args...)
	if err != nil {
		return nil, internal(err)
	}
	defer rows.Close()
	out := map[domain.AgentName][]domain.Activity{}
	for rows.Next() {
		var (
			a  domain.AgentName
			id string
			at int64
		)
		if err := rows.Scan(&a, &id, &at); err != nil {
			return nil, internal(err)
		}
		out[a] = append(out[a], domain.Activity{ID: id, At: fromMS(at)})
	}
	return out, internal(rows.Err())
}

func (r *MessageRepo) ListOpen(ctx context.Context, recipient domain.AgentName, limit int) ([]*domain.Message, error) {
	return r.many(ctx, r.db, listOpenWhere, recipient, limit)
}

func (r *MessageRepo) ListRecent(ctx context.Context, agent domain.AgentName, limit int) ([]*domain.Message, error) {
	if agent == "" {
		return r.many(ctx, r.db, listRecentAllWhere, limit)
	}
	// Either side can supply the whole page. UNION removes a self-message's
	// duplicate rowid; only the bounded union is sorted and its bodies read.
	return r.many(ctx, r.db, recentAgentWhere, agent, limit, agent, limit, limit)
}

func (r *MessageRepo) CreateMany(ctx context.Context, msgs []*domain.Message) error {
	tx, err := r.db.BeginTx(ctx, nil)
	if err != nil {
		return internal(err)
	}
	defer tx.Rollback()
	for _, m := range msgs {
		if err := insertMessage(ctx, tx, m); err != nil {
			return err
		}
	}
	return internal(tx.Commit())
}

func (r *MessageRepo) ListBroadcast(ctx context.Context, broadcastID string) ([]*domain.Message, error) {
	return r.many(ctx, r.db, `WHERE broadcast_id=? ORDER BY created_at, id`, broadcastID)
}

func (r *MessageRepo) Get(ctx context.Context, id string) (*domain.Message, error) {
	return r.one(ctx, r.db, `WHERE id=?`, id)
}

func (r *MessageRepo) FindByIdempotencyKey(ctx context.Context, from domain.AgentName, key string) (*domain.Message, error) {
	return r.one(ctx, r.db, `WHERE from_agent=? AND idempotency_key=?`, from, key)
}

func (r *MessageRepo) FindReply(ctx context.Context, messageID string) (*domain.Message, error) {
	return r.one(ctx, r.db, `WHERE reply_to=? AND type IN ('reply','event') ORDER BY created_at LIMIT 1`, messageID)
}

func (r *MessageRepo) AfterRecipients(ctx context.Context, id string) ([]domain.AgentName, error) {
	rows, err := r.db.QueryContext(ctx, afterRecipientsSQL, id)
	if err != nil {
		return nil, internal(err)
	}
	defer rows.Close()
	var out []domain.AgentName
	for rows.Next() {
		var name domain.AgentName
		if err := rows.Scan(&name); err != nil {
			return nil, internal(err)
		}
		out = append(out, name)
	}
	return out, internal(rows.Err())
}

func (r *MessageRepo) ListOpenSteers(ctx context.Context, id string, consume bool, now time.Time) ([]*domain.Message, error) {
	where := `WHERE reply_to=? AND type='steer' AND status IN ('queued','delivered','acked','held') ORDER BY created_at, id`
	if !consume {
		return r.many(ctx, r.db, where, id)
	}
	tx, err := r.db.BeginTx(ctx, nil)
	if err != nil {
		return nil, internal(err)
	}
	defer tx.Rollback()
	steers, err := r.many(ctx, tx, where, id)
	if err != nil {
		return nil, err
	}
	for _, steer := range steers {
		if err := steer.Complete(steer.To, now); err != nil {
			return nil, err
		}
		if err := updateMessage(ctx, tx, steer); err != nil {
			return nil, err
		}
	}
	return steers, internal(tx.Commit())
}

func (r *MessageRepo) ListThread(ctx context.Context, threadID string) ([]*domain.Message, error) {
	return r.many(ctx, r.db, `WHERE thread_id=? ORDER BY created_at, rowid`, threadID)
}

// ListThreads reads several threads at once (the recent list shows a page
// of them on every App refresh), in chunks within SQLite's argument limit.
func (r *MessageRepo) ListThreads(ctx context.Context, threadIDs []string) (map[string][]*domain.Message, error) {
	out := make(map[string][]*domain.Message, len(threadIDs))
	for len(threadIDs) > 0 {
		chunk := threadIDs[:min(len(threadIDs), 500)]
		threadIDs = threadIDs[len(chunk):]
		args := make([]any, len(chunk))
		for i, id := range chunk {
			args[i] = id
		}
		msgs, err := r.many(ctx, r.db, `WHERE thread_id IN (?`+strings.Repeat(",?", len(chunk)-1)+`) ORDER BY thread_id, created_at, rowid`, args...)
		if err != nil {
			return nil, err
		}
		for _, m := range msgs {
			out[m.ThreadID] = append(out[m.ThreadID], m)
		}
	}
	return out, nil
}

// The hub's hot queries only ever look at open messages (the few that are
// queued, delivered, acked or held), never at the history. They name
// openStatus word for word as idx_messages_open does, so SQLite reads that
// small partial index instead of every message ever stored: their cost
// follows the backlog, not the size of the table (plans_test.go pins this).
const openStatus = `status IN ('queued','delivered','acked','held')`

// ackedActivitySQL runs on every overview and agent listing. Without
// openStatus it scanned every message ever sent (about 200 ms on a hub with
// 36,000 messages, about one CPU core with a few apps open).
const ackedActivitySQL = `SELECT to_agent, id, MAX(active_at, updated_at) FROM messages WHERE ` + openStatus + ` AND status='acked'`

const afterReady = `(after='' OR NOT EXISTS (SELECT 1 FROM messages parent WHERE parent.id=messages.after AND parent.status NOT IN ('done','failed')))`
const dueWhere = `(` + openStatus + ` AND ((status='queued' AND ` + afterReady + `) OR (status='delivered' AND lease_until<=?)))`

const (
	// A held task waiting on its question is counted under CountAsking.
	openCountsSQL = `SELECT to_agent, CASE WHEN status='held' AND asking!='' THEN '` + string(domain.CountAsking) + `' ELSE status END AS st, COUNT(*) FROM messages
		WHERE ` + openStatus + ` AND (status!='queued' OR ` + afterReady + `)
		GROUP BY to_agent, st`
	// In progress first (delivered, acked, held), then what waits (queued).
	listOpenWhere = `WHERE to_agent=? AND ` + openStatus + `
		ORDER BY ` + listOpenOrder + ` LIMIT ?`
	listOpenOrder      = `(status='queued'), updated_at DESC`
	listRecentAllWhere = `ORDER BY updated_at DESC, id LIMIT ?`
	recentAgentWhere   = `WHERE rowid IN (
   SELECT rowid FROM (SELECT rowid FROM messages WHERE from_agent=? ORDER BY updated_at DESC, id LIMIT ?)
   UNION
   SELECT rowid FROM (SELECT rowid FROM messages WHERE to_agent=? ORDER BY updated_at DESC, id LIMIT ?)
 ) ORDER BY updated_at DESC, id LIMIT ?`

	// after!='' lets SQLite use idx_messages_after (a partial index: it
	// cannot tell that the argument is never empty).
	afterRecipientsSQL = `SELECT DISTINCT to_agent FROM messages WHERE after=? AND after!='' AND status='queued'`
	dueRecipientsSQL   = `SELECT DISTINCT to_agent FROM messages WHERE ` + dueWhere
	dueForWhere        = `WHERE to_agent=? AND ` + dueWhere
)

func (r *MessageRepo) ListDue(ctx context.Context, recipient domain.AgentName, now time.Time, limit int) ([]*domain.Message, error) {
	return r.many(ctx, r.db, dueForWhere+` ORDER BY created_at, id LIMIT ?`, recipient, ms(now), limit)
}

func (r *MessageRepo) DueRecipients(ctx context.Context, now time.Time) ([]domain.AgentName, error) {
	rows, err := r.db.QueryContext(ctx, dueRecipientsSQL, ms(now))
	if err != nil {
		return nil, internal(err)
	}
	defer rows.Close()
	var out []domain.AgentName
	for rows.Next() {
		var n domain.AgentName
		if err := rows.Scan(&n); err != nil {
			return nil, internal(err)
		}
		out = append(out, n)
	}
	return out, internal(rows.Err())
}

func (r *MessageRepo) Mutate(ctx context.Context, id string, fn domain.MutateFunc) (*domain.Message, error) {
	tx, err := r.db.BeginTx(ctx, nil)
	if err != nil {
		return nil, internal(err)
	}
	defer tx.Rollback()
	m, err := r.one(ctx, tx, `WHERE id=?`, id)
	if err != nil {
		return nil, err
	}
	created, err := fn(m)
	if err != nil {
		return nil, err
	}
	if err := updateMessage(ctx, tx, m); err != nil {
		return nil, err
	}
	for _, c := range created {
		if err := insertMessage(ctx, tx, c); err != nil {
			return nil, err
		}
	}
	return m, internal(tx.Commit())
}

func (r *MessageRepo) ClaimDue(ctx context.Context, recipient domain.AgentName, now time.Time, limit int, types []domain.MessageType, claim func(*domain.Message) bool) ([]*domain.Message, error) {
	tx, err := r.db.BeginTx(ctx, nil)
	if err != nil {
		return nil, internal(err)
	}
	defer tx.Rollback()
	// Over-fetch: some candidates may be failed out instead of claimed.
	where, args := dueForWhere, []any{recipient, ms(now)}
	// Retirement is a barrier in the same database transaction as claiming.
	where += ` AND NOT EXISTS (SELECT 1 FROM agent_forks f WHERE f.copy_name=messages.to_agent AND f.copy_id=(SELECT id FROM agents WHERE name=messages.to_agent) AND (f.state='retired' OR (f.state='retiring' AND (COALESCE(json_extract(f.data,'$.now'),0)=1 OR messages.id NOT IN (SELECT value FROM json_each(f.data,'$.finishing'))))))`
	if len(types) > 0 {
		where += ` AND type IN (?` + strings.Repeat(",?", len(types)-1) + `)`
		for _, t := range types {
			args = append(args, string(t))
		}
	}
	cands, err := r.many(ctx, tx, where+` ORDER BY created_at, id LIMIT ?`, append(args, limit*2)...)
	if err != nil {
		return nil, err
	}
	var out []*domain.Message
	for _, m := range cands {
		if len(out) >= limit {
			break
		}
		if !m.IsDue(now) {
			continue
		}
		ok := claim(m)
		if err := updateMessage(ctx, tx, m); err != nil {
			return nil, err
		}
		if ok {
			out = append(out, m)
		}
	}
	return out, internal(tx.Commit())
}

type querier interface {
	QueryContext(ctx context.Context, q string, args ...any) (*sql.Rows, error)
	QueryRowContext(ctx context.Context, q string, args ...any) *sql.Row
}

func (r *MessageRepo) one(ctx context.Context, q querier, where string, args ...any) (*domain.Message, error) {
	m, err := scanMessage(q.QueryRowContext(ctx, `SELECT `+msgCols+`, active_at FROM messages `+where, args...))
	if errors.Is(err, sql.ErrNoRows) {
		return nil, domain.Errf(domain.CodeNotFound, "message not found")
	}
	return m, internal(err)
}

func (r *MessageRepo) many(ctx context.Context, q querier, where string, args ...any) ([]*domain.Message, error) {
	rows, err := q.QueryContext(ctx, `SELECT `+msgCols+`, active_at FROM messages `+where, args...)
	if err != nil {
		return nil, internal(err)
	}
	defer rows.Close()
	var out []*domain.Message
	for rows.Next() {
		m, err := scanMessage(rows)
		if err != nil {
			return nil, internal(err)
		}
		out = append(out, m)
	}
	return out, internal(rows.Err())
}

func scanMessage(s scanner) (*domain.Message, error) {
	var (
		m                       domain.Message
		lease, created, updated int64
		active                  int64
		idem                    sql.NullString
		att                     string
	)
	err := s.Scan(&m.ID, &m.From, &m.To, &m.ThreadID, &m.ReplyTo, &m.After, &m.Type, &m.Body, &m.Status,
		&m.Attempts, &lease, &m.Error, &idem, &created, &updated, &m.BroadcastID, &att, &m.FromOwner, &m.Project, &m.Ask, &m.Asking, &m.Answers, &m.Suggest, &m.Automation, &m.Workflow, &m.Result, &m.GrantedBy, &m.HoldUntil, &m.HoldWake, &m.HoldRecovered, &m.ParentID, &m.ReassignNote, &m.EverDelivered, &active)
	if err != nil {
		return nil, err
	}
	if active > 0 {
		m.ActiveAt = fromMS(active)
	}
	_ = json.Unmarshal([]byte(att), &m.Attachments)
	m.IdempotencyKey = idem.String
	m.LeaseUntil, m.CreatedAt, m.UpdatedAt = fromMS(lease), fromMS(created), fromMS(updated)
	return &m, nil
}

// inNames is " IN (?,?,…)" for names, with its arguments.
func inNames(names []domain.AgentName) (string, []any) {
	args := make([]any, len(names))
	for i, n := range names {
		args[i] = string(n)
	}
	return " IN (?" + strings.Repeat(",?", len(names)-1) + ")", args
}

// excludes reports whether a name list that must match rules everything out.
func excludes(names []domain.AgentName) bool { return names != nil && len(names) == 0 }

// ListRecentThreads lists threads by their newest message, newest first.
//
// Walk a covering index newest first, stopping when the page is full.
// Thread-wide filters collect only covering index metadata, never message
// bodies. Membership sets also avoid rechecking a long thread for each row.
func (r *MessageRepo) ListRecentThreads(ctx context.Context, f domain.RecentFilter) ([]domain.ThreadRef, error) {
	if excludes(f.Involve) || excludes(f.Match) {
		return nil, nil
	}
	var conds string
	var args []any
	inThreads := func(not bool, predicate string, a []any) {
		op := " IN "
		if not {
			op = " NOT IN "
		}
		// A covering prefix index answers membership without reading the rest
		// of the history, including large invisible/nonmatching threads.
		conds += ` AND thread_id` + op + `(SELECT thread_id FROM messages INDEXED BY idx_messages_from_recent WHERE from_agent` + predicate + ` UNION ALL SELECT thread_id FROM messages INDEXED BY idx_messages_to_recent WHERE to_agent` + predicate + `)`
		args = append(args, a...)
		args = append(args, a...)
	}
	if f.SenderPrefix != "" {
		lo, hi := f.SenderPrefix, prefixEnd(f.SenderPrefix)
		conds += ` AND thread_id IN (SELECT thread_id FROM messages INDEXED BY idx_messages_from_recent WHERE from_agent>=? AND from_agent<? UNION ALL SELECT thread_id FROM messages INDEXED BY idx_messages_to_recent WHERE to_agent>=? AND to_agent<?)`
		args = append(args, lo, hi, lo, hi)
	}
	if skip := append(append([]domain.AgentName{}, f.Nodes...), f.Skip...); len(skip) > 0 {
		in, a := inNames(skip)
		inThreads(true, in, a)
	}
	for _, names := range [][]domain.AgentName{f.Involve, f.Match} {
		if names != nil {
			in, a := inNames(names)
			inThreads(false, in, a)
		}
	}
	if f.Project != "" {
		conds += ` AND thread_id IN (SELECT thread_id FROM messages INDEXED BY idx_messages_thread_parties WHERE project=?)`
		args = append(args, f.Project)
	}
	if f.Query != "" {
		like := "%" + escapeLike(f.Query) + "%"
		conds += ` AND thread_id IN (SELECT thread_id FROM messages WHERE body LIKE ? ESCAPE '\' OR from_agent LIKE ? ESCAPE '\' OR to_agent LIKE ? ESCAPE '\')`
		args = append(args, like, like, like)
	}
	return r.recentThreadsByUpdate(ctx, conds, args, f.Before, recentLimit(f.Limit))
}

// recentThreadsByUpdate reads messages newest first; a thread's first row is
// its newest. Paging back (before) keeps threads whose newest message is
// older than before: a thread updated since is left for the newer page.
func (r *MessageRepo) recentThreadsByUpdate(ctx context.Context, conds string, args []any, before int64, limit int) ([]domain.ThreadRef, error) {
	q := `SELECT thread_id, updated_at FROM messages INDEXED BY idx_messages_recent WHERE 1=1`
	var a []any
	if before > 0 {
		q += ` AND updated_at < ? AND NOT EXISTS (SELECT 1 FROM messages newer WHERE newer.thread_id=messages.thread_id AND newer.updated_at >= ?)`
		a = append(a, before, before)
	}
	q += conds + ` ORDER BY updated_at DESC, id`
	rows, err := r.db.QueryContext(ctx, q, append(a, args...)...)
	if err != nil {
		return nil, internal(err)
	}
	defer rows.Close()
	seen := map[string]bool{}
	var out []domain.ThreadRef
	for len(out) < limit && rows.Next() {
		var id string
		var u int64
		if err := rows.Scan(&id, &u); err != nil {
			return nil, internal(err)
		}
		if !seen[id] {
			seen[id] = true
			out = append(out, domain.ThreadRef{ID: id, UpdatedAt: fromMS(u)})
		}
	}
	return out, internal(rows.Err())
}

// prefixEnd is the smallest string greater than every string starting
// with prefix (for a range in place of LIKE 'prefix%').
func prefixEnd(prefix string) string {
	b := []byte(prefix)
	for i := len(b) - 1; i >= 0; i-- {
		if b[i] < 0xff {
			b[i]++
			return string(b[:i+1])
		}
	}
	return "\xff\xff\xff\xff"
}

func (r *MessageRepo) ListRecentPairs(ctx context.Context, f domain.RecentFilter) ([]domain.PairRef, error) {
	if f.AllPairs {
		return r.listAllPairs(ctx, f)
	}
	if len(f.Nodes) == 0 || excludes(f.Involve) || excludes(f.Match) {
		return nil, nil
	}
	nodes, na := inNames(f.Nodes)
	columns := "from_agent, to_agent, updated_at, project"
	fromIndex, toIndex := " INDEXED BY idx_messages_from_recent", " INDEXED BY idx_messages_to_recent"
	if f.Query != "" {
		columns += ", body"
		fromIndex, toIndex = "", ""
	}
	candidates := `SELECT ` + columns + ` FROM messages` + toIndex + ` WHERE to_agent` + nodes + ` UNION ALL SELECT ` + columns + ` FROM messages` + fromIndex + ` WHERE from_agent` + nodes + ` AND to_agent NOT` + nodes
	q := `SELECT CASE WHEN to_agent` + nodes + ` THEN from_agent ELSE to_agent END AS other,
		CASE WHEN to_agent` + nodes + ` THEN to_agent ELSE from_agent END AS node,
		COUNT(*), MAX(updated_at) AS u
		FROM (` + candidates + `) WHERE from_agent != to_agent`
	args := []any{}
	// Two CASE clauses, then the three membership ranges in candidates.
	for i := 0; i < 5; i++ {
		args = append(args, na...)
	}
	for _, names := range [][]domain.AgentName{f.Involve, f.Match} {
		if names != nil {
			in, a := inNames(names)
			q += ` AND (from_agent` + in + ` OR to_agent` + in + `)`
			args = append(args, append(a, a...)...)
		}
	}
	if f.Project != "" {
		q += ` AND project=?`
		args = append(args, f.Project)
	}
	if f.Query != "" {
		like := "%" + escapeLike(f.Query) + "%"
		q += ` AND (body LIKE ? ESCAPE '\' OR from_agent LIKE ? ESCAPE '\' OR to_agent LIKE ? ESCAPE '\')`
		args = append(args, like, like, like)
	}
	q += ` GROUP BY other, node`
	if f.Before > 0 {
		q += ` HAVING u < ?`
		args = append(args, f.Before)
	}
	q += ` ORDER BY u DESC LIMIT ?`
	args = append(args, recentLimit(f.Limit))
	rows, err := r.db.QueryContext(ctx, q, args...)
	if err != nil {
		return nil, internal(err)
	}
	defer rows.Close()
	var out []domain.PairRef
	for rows.Next() {
		var p domain.PairRef
		var u int64
		if err := rows.Scan(&p.Other, &p.Node, &p.Messages, &u); err != nil {
			return nil, internal(err)
		}
		p.UpdatedAt = fromMS(u)
		out = append(out, p)
	}
	return out, internal(rows.Err())
}

// listAllPairs lists every pair of names that exchanged messages, newest
// first: A is the alphabetically first name, B the other. Messages are
// read newest first from idx_messages_recent until the page is full (a
// pair's first message met is its newest; paging back, pairs met at or
// after before were on a newer page), then each pair is counted from
// idx_messages_from. A GROUP BY of the pairs would read every message.
func (r *MessageRepo) listAllPairs(ctx context.Context, f domain.RecentFilter) ([]domain.PairRef, error) {
	if excludes(f.Involve) || excludes(f.Match) {
		return nil, nil
	}
	var conds string
	var args []any
	if len(f.Skip) > 0 {
		in, a := inNames(f.Skip)
		conds += ` AND from_agent NOT` + in + ` AND to_agent NOT` + in
		args = append(args, append(a, a...)...)
	}
	for _, names := range [][]domain.AgentName{f.Involve, f.Match} {
		if names != nil {
			in, a := inNames(names)
			conds += ` AND (from_agent` + in + ` OR to_agent` + in + `)`
			args = append(args, append(a, a...)...)
		}
	}
	if f.Party != "" {
		if f.WithoutParty {
			conds += ` AND from_agent != ? AND to_agent != ?`
		} else {
			conds += ` AND (from_agent = ? OR to_agent = ?)`
		}
		args = append(args, f.Party, f.Party)
	}
	if f.Project != "" {
		conds += ` AND project=?`
		args = append(args, f.Project)
	}
	if f.Query != "" {
		like := "%" + escapeLike(f.Query) + "%"
		conds += ` AND (body LIKE ? ESCAPE '\' OR from_agent LIKE ? ESCAPE '\' OR to_agent LIKE ? ESCAPE '\')`
		args = append(args, like, like, like)
	}
	out, err := r.newestPairs(ctx, conds, args, f.Before, recentLimit(f.Limit))
	if err != nil {
		return nil, err
	}
	// (after the walk is closed: the hub has one connection)
	for i := range out {
		p := &out[i]
		err := r.db.QueryRowContext(ctx, `SELECT COUNT(*) FROM messages WHERE ((from_agent=? AND to_agent=?) OR (from_agent=? AND to_agent=?))`+conds,
			append([]any{p.Other, p.Node, p.Node, p.Other}, args...)...).Scan(&p.Messages)
		if err != nil {
			return nil, internal(err)
		}
	}
	return out, nil
}

func (r *MessageRepo) newestPairs(ctx context.Context, conds string, args []any, before int64, limit int) ([]domain.PairRef, error) {
	rows, err := r.db.QueryContext(ctx, `SELECT from_agent, to_agent, updated_at FROM messages INDEXED BY idx_messages_recent
		WHERE from_agent != to_agent`+conds+` ORDER BY updated_at DESC, id`, args...)
	if err != nil {
		return nil, internal(err)
	}
	defer rows.Close()
	seen := map[[2]domain.AgentName]bool{}
	var out []domain.PairRef
	for len(out) < limit && rows.Next() {
		var from, to domain.AgentName
		var u int64
		if err := rows.Scan(&from, &to, &u); err != nil {
			return nil, internal(err)
		}
		k := [2]domain.AgentName{min(from, to), max(from, to)}
		if seen[k] {
			continue
		}
		seen[k] = true
		if before > 0 && u >= before {
			continue // (on a newer page)
		}
		out = append(out, domain.PairRef{Other: k[0], Node: k[1], UpdatedAt: fromMS(u)})
	}
	return out, internal(rows.Err())
}

func recentLimit(n int) int {
	if n <= 0 || n > 200 {
		return 50
	}
	return n
}

func escapeLike(s string) string {
	return strings.NewReplacer(`\`, `\\`, "%", `\%`, "_", `\_`).Replace(s)
}

func (r *MessageRepo) ListPeers(ctx context.Context, agent domain.AgentName, limit int) ([]domain.PeerRef, error) {
	rows, err := r.db.QueryContext(ctx, `SELECT CASE WHEN from_agent=? THEN to_agent ELSE from_agent END AS peer, COUNT(*), MAX(created_at)
		FROM messages WHERE (from_agent=? OR to_agent=?) AND from_agent NOT LIKE '@%' AND to_agent NOT LIKE '@%' AND from_agent != to_agent
		GROUP BY peer ORDER BY MAX(created_at) DESC LIMIT ?`, agent, agent, agent, limit)
	if err != nil {
		return nil, internal(err)
	}
	var out []domain.PeerRef
	for rows.Next() {
		var (
			p    domain.PeerRef
			last int64
		)
		if err := rows.Scan(&p.Agent, &p.Messages, &last); err != nil {
			rows.Close()
			return nil, internal(err)
		}
		out = append(out, p)
	}
	rows.Close()
	if err := rows.Err(); err != nil {
		return nil, internal(err)
	}
	for i := range out {
		ms, err := r.ListBetween(ctx, agent, out[i].Agent, 0, 1)
		if err != nil {
			return nil, err
		}
		if len(ms) > 0 {
			out[i].Last = ms[0]
		}
	}
	return out, nil
}

func (r *MessageRepo) ListBetweenSince(ctx context.Context, a, b domain.AgentName, since int64, limit int) ([]*domain.Message, error) {
	// An open task its worker touched since (active_at) counts as changed:
	// the App learns the work goes on during a long, quiet command.
	return r.many(ctx, r.db, `WHERE ((from_agent=? AND to_agent=?) OR (from_agent=? AND to_agent=?))
		AND (updated_at > ? OR (status IN ('acked','held') AND active_at > ?))
		ORDER BY updated_at ASC, id ASC LIMIT ?`, a, b, b, a, since, since, limit)
}

// wakeTasks are the messages an agent sent itself from one of its wakes
// (automation ids "wak_..."), read from idx_messages_from.
const wakeTasks = `from_agent=? AND to_agent=? AND automation LIKE 'wak!_%' ESCAPE '!'`

// isWake is a wake's own task ("wak_..."), on the messages row or the
// alias w.
const isWake = `automation LIKE 'wak!_%' ESCAPE '!'`

// wakeOrAnswer keeps, among what an agent sent itself, a wake's task and
// what it said to that task (its reply, its progress: they answer its own
// task, so they are self-addressed too, with no automation of their own),
// the task found by its id for each such row only.
func wakeOrAnswer(wakes []string, args []any) (string, []any) {
	only, args := onlyWakes(wakes, args)
	onlyW, args := onlyWakesOn("w.", wakes, args)
	return `(` + isWake + only + ` OR (reply_to != '' AND EXISTS (SELECT 1 FROM messages w WHERE w.id = messages.reply_to AND w.` + isWake + onlyW + `)))`, args
}

// onlyWakes narrows wakeTasks to the tasks of the given wakes (nil: all).
func onlyWakes(wakes []string, args []any) (string, []any) {
	return onlyWakesOn("", wakes, args)
}

func onlyWakesOn(on string, wakes []string, args []any) (string, []any) {
	if wakes == nil {
		return "", args
	}
	if len(wakes) == 0 {
		return ` AND 0`, args
	}
	for _, w := range wakes {
		args = append(args, w)
	}
	return ` AND ` + on + `automation IN (?` + strings.Repeat(`,?`, len(wakes)-1) + `)`, args
}

func (r *MessageRepo) ListWakes(ctx context.Context, agent domain.AgentName, wakes []string, before int64, limit int) ([]*domain.Message, error) {
	which, args := wakeOrAnswer(wakes, []any{agent, agent})
	q := `WHERE from_agent=? AND to_agent=? AND ` + which
	if before > 0 {
		q += ` AND created_at < ?`
		args = append(args, before)
	}
	return r.many(ctx, r.db, q+` ORDER BY created_at DESC, id DESC LIMIT ?`, append(args, limit)...)
}

// ListWakesSince reads what agent sent since (idx_messages_from_updated)
// and its open tasks, not every message to agent nor every wake it ever
// had: an agent with a long history would be read whole on every poll of
// its chat. (The unary + keeps the planner off idx_messages_from, which
// would read every message the agent sent itself.)
func (r *MessageRepo) ListWakesSince(ctx context.Context, agent domain.AgentName, wakes []string, since int64, limit int) ([]*domain.Message, error) {
	const wake = ` AND automation LIKE 'wak!_%' ESCAPE '!'`
	sent, args := wakeOrAnswer(wakes, []any{agent, since, agent})
	open, args := onlyWakes(wakes, append(args, agent, since, agent))
	return r.many(ctx, r.db, `WHERE rowid IN (
			SELECT rowid FROM messages WHERE from_agent=? AND updated_at > ? AND +to_agent=? AND `+sent+`
			UNION SELECT rowid FROM messages WHERE to_agent=? AND status IN ('acked','held') AND active_at > ? AND +from_agent=?`+wake+open+`)
		ORDER BY updated_at ASC, id ASC LIMIT ?`, append(args, limit)...)
}

// ListWakesOf: ListWakes for each agent (newest limit each, from
// idx_messages_from), in one statement.
func (r *MessageRepo) ListWakesOf(ctx context.Context, agents []domain.AgentName, limit int) (map[domain.AgentName][]*domain.Message, error) {
	out := map[domain.AgentName][]*domain.Message{}
	// (SQLite allows at most 500 terms in a compound SELECT)
	for start := 0; start < len(agents); start += 100 {
		part := agents[start:min(start+100, len(agents))]
		sides := make([]string, len(part))
		var args []any
		for i, a := range part {
			which, _ := wakeOrAnswer(nil, nil)
			sides[i] = `SELECT rowid FROM (SELECT rowid FROM messages WHERE from_agent=? AND to_agent=? AND ` + which + ` ORDER BY created_at DESC, id DESC LIMIT ?)`
			args = append(args, a, a, limit)
		}
		ms, err := r.many(ctx, r.db, `WHERE rowid IN (`+strings.Join(sides, ` UNION ALL `)+`) ORDER BY created_at DESC, id DESC`, args...)
		if err != nil {
			return nil, err
		}
		for _, m := range ms {
			out[m.From] = append(out[m.From], m)
		}
	}
	return out, nil
}

// ListBetween: the newest messages between a and b. Each direction is read
// newest first from idx_messages_from, at most limit each, then merged: an
// OR of the two would read and sort every message the pair ever sent.
func (r *MessageRepo) NewestMatchBetween(ctx context.Context, a, b domain.AgentName, query string) (*domain.Message, error) {
	if strings.TrimSpace(query) == "" {
		return nil, nil
	}
	ms, err := r.many(ctx, r.db, `WHERE ((from_agent=? AND to_agent=?) OR (from_agent=? AND to_agent=?))
		AND body LIKE ? ESCAPE '\' ORDER BY created_at DESC, id DESC LIMIT 1`, a, b, b, a, "%"+escapeLike(query)+"%")
	if err != nil || len(ms) == 0 {
		return nil, err
	}
	return ms[0], nil
}

func (r *MessageRepo) ListBetween(ctx context.Context, a, b domain.AgentName, before int64, limit int) ([]*domain.Message, error) {
	side := `SELECT rowid FROM (SELECT rowid FROM messages WHERE from_agent=? AND to_agent=?`
	if before > 0 {
		side += ` AND created_at < ?`
	}
	side += ` ORDER BY created_at DESC, id DESC LIMIT ?)`
	var args []any
	for _, dir := range [][2]domain.AgentName{{a, b}, {b, a}} {
		args = append(args, dir[0], dir[1])
		if before > 0 {
			args = append(args, before)
		}
		args = append(args, limit)
	}
	return r.many(ctx, r.db, `WHERE rowid IN (`+side+` UNION ALL `+side+`) ORDER BY created_at DESC, id DESC LIMIT ?`, append(args, limit)...)
}

// ListExchangeChanges merges the pair and its visible self-wake messages in
// one query, before applying the page limit (also deduplicating self-pairs).
func (r *MessageRepo) ListExchangeChanges(ctx context.Context, a, b, wakeAgent domain.AgentName, wakes []string, page domain.ExchangeChangesPage, limit int) ([]*domain.Message, error) {
	which := `((from_agent=? AND to_agent=?) OR (from_agent=? AND to_agent=?))`
	args := []any{a, b, b, a}
	if wakeAgent != "" {
		wake, more := wakeOrAnswer(wakes, []any{wakeAgent, wakeAgent})
		which = `(` + which + ` OR (from_agent=? AND to_agent=? AND ` + wake + `))`
		args = append(args, more...)
	}
	const changed = `CASE WHEN status IN ('acked','held') THEN MAX(updated_at,active_at) ELSE updated_at END`
	q := `WHERE ` + which + ` AND (updated_at > ? OR (status IN ('acked','held') AND active_at > ?)) AND ` + changed + ` <= ?`
	args = append(args, page.Since, page.Since, page.Until)
	if page.AfterID != "" {
		q += ` AND (` + changed + ` > ? OR (` + changed + ` = ? AND id > ?))`
		args = append(args, page.AfterTime, page.AfterTime, page.AfterID)
	}
	return r.many(ctx, r.db, q+` ORDER BY `+changed+` ASC, id ASC LIMIT ?`, append(args, limit)...)
}
