package sqlite

import (
	"context"
	"database/sql"
	"encoding/json"
	"errors"
	"time"

	"github.com/myco-ai/myco/internal/domain"
)

type persistedCall struct {
	Public          domain.Call `json:"public"`
	AgentID, Device string
	LeaseUntil      time.Time
	HumanApproved   bool
	InitialTerminal bool
	OutcomePending  bool
}
type persistedCalls struct {
	Policy  domain.CallPolicy
	Calls   []persistedCall
	Devices []domain.CallDevice
}

const callsSchema = `CREATE TABLE IF NOT EXISTS call_queues(owner TEXT PRIMARY KEY REFERENCES members(id) ON DELETE CASCADE,generation INTEGER NOT NULL,document TEXT NOT NULL);`

type CallRepo struct{ db *sql.DB }

func NewCallRepo(db *sql.DB) *CallRepo { return &CallRepo{db} }
func (r *CallRepo) Get(ctx context.Context, owner string) (*domain.CallStore, error) {
	out := &domain.CallStore{Policy: domain.DefaultCallPolicy(), Calls: []domain.Call{}}
	var raw string
	var gen int64
	err := r.db.QueryRowContext(ctx, `SELECT generation,document FROM call_queues WHERE owner=?`, owner).Scan(&gen, &raw)
	if errors.Is(err, sql.ErrNoRows) {
		return out, nil
	}
	if err != nil {
		return nil, internal(err)
	}
	var saved persistedCalls
	if err = json.Unmarshal([]byte(raw), &saved); err != nil {
		return nil, internal(err)
	}
	out.Generation = gen
	out.Policy = saved.Policy
	out.Devices = saved.Devices
	for _, v := range saved.Calls {
		c := v.Public
		c.Owner = owner
		c.AgentID = v.AgentID
		c.Device = v.Device
		c.LeaseUntil = v.LeaseUntil
		c.InitialTerminal = v.InitialTerminal
		c.HumanApproved = v.HumanApproved
		c.OutcomePending = v.OutcomePending
		out.Calls = append(out.Calls, c)
	}
	return out, nil
}
func (r *CallRepo) Save(ctx context.Context, owner string, v *domain.CallStore, expected int64) error {
	saved := persistedCalls{Policy: v.Policy, Devices: v.Devices}
	for _, c := range v.Calls {
		saved.Calls = append(saved.Calls, persistedCall{Public: c, AgentID: c.AgentID, Device: c.Device, LeaseUntil: c.LeaseUntil, HumanApproved: c.HumanApproved, InitialTerminal: c.InitialTerminal, OutcomePending: c.OutcomePending})
	}
	raw, err := json.Marshal(saved)
	if err != nil {
		return internal(err)
	}
	var res sql.Result
	if expected == 0 {
		res, err = r.db.ExecContext(ctx, `INSERT INTO call_queues(owner,generation,document) VALUES(?,1,?) ON CONFLICT(owner) DO NOTHING`, owner, string(raw))
	} else {
		res, err = r.db.ExecContext(ctx, `UPDATE call_queues SET generation=generation+1,document=? WHERE owner=? AND generation=?`, string(raw), owner, expected)
	}
	if err != nil {
		return internal(err)
	}
	n, err := res.RowsAffected()
	if err != nil {
		return internal(err)
	}
	if n != 1 {
		return domain.Errf(domain.CodeConflict, "call queue changed; reload before retrying")
	}
	v.Generation = expected + 1
	return nil
}
func (r *CallRepo) Owners(ctx context.Context) ([]string, error) {
	rows, err := r.db.QueryContext(ctx, `SELECT owner FROM call_queues`)
	if err != nil {
		return nil, internal(err)
	}
	defer rows.Close()
	out := []string{}
	for rows.Next() {
		var s string
		if err = rows.Scan(&s); err != nil {
			return nil, internal(err)
		}
		out = append(out, s)
	}
	return out, rows.Err()
}
