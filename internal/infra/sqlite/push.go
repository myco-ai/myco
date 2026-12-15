package sqlite

import (
	"context"
	"database/sql"
	"encoding/json"
	"errors"
	"fmt"
	"time"

	"github.com/myco-ai/myco/internal/domain"
)

const pushSchema = `
CREATE TABLE IF NOT EXISTS push_devices (
 device_id TEXT PRIMARY KEY REFERENCES console_tokens(id) ON DELETE CASCADE,
 owner TEXT NOT NULL REFERENCES members(id) ON DELETE CASCADE,
 environment TEXT NOT NULL, generation TEXT NOT NULL,
 alert_token TEXT NOT NULL, voip_token TEXT NOT NULL, updated_at INTEGER NOT NULL,
 workspace_id TEXT NOT NULL, call_mode TEXT NOT NULL, preferences TEXT NOT NULL, expires_at INTEGER NOT NULL
);
CREATE INDEX IF NOT EXISTS idx_push_devices_owner ON push_devices(owner);
CREATE TABLE IF NOT EXISTS push_jobs (
 id TEXT PRIMARY KEY, owner TEXT NOT NULL, device_id TEXT NOT NULL,
 generation TEXT NOT NULL, kind TEXT NOT NULL, ref TEXT NOT NULL, agent TEXT NOT NULL,
 payload TEXT NOT NULL, created_at INTEGER NOT NULL, expires_at INTEGER NOT NULL,
 due_at INTEGER NOT NULL, attempts INTEGER NOT NULL DEFAULT 0, result TEXT NOT NULL DEFAULT ''
);
CREATE INDEX IF NOT EXISTS idx_push_jobs_due ON push_jobs(result,due_at);
CREATE INDEX IF NOT EXISTS idx_push_jobs_owner ON push_jobs(owner,created_at);
`

type PushRepo struct{ db *sql.DB }

// Additive preferences JSON stays readable by older Hubs without a table migration.
type pushStoredPreferences struct {
	domain.PushPreferences
	Locale string `json:"locale,omitempty"`
}

func NewPushRepo(db *sql.DB) *PushRepo { return &PushRepo{db} }

func (r *PushRepo) PutDevice(ctx context.Context, d domain.PushDevice) error {
	// The same credential is stable across token rotations. Bound registrations
	// per person; stale/revoked devices are not counted as active registrations.
	prefs, err := json.Marshal(pushStoredPreferences{d.Preferences, d.Locale})
	if err != nil {
		return internal(err)
	}
	res, err := r.db.ExecContext(ctx, `INSERT INTO push_devices(device_id,owner,environment,generation,alert_token,voip_token,updated_at,workspace_id,call_mode,preferences,expires_at)
 SELECT ?,?,?,?,?,?,?,?,?,?,? WHERE EXISTS(SELECT 1 FROM console_tokens c JOIN members m ON m.id=c.member_id WHERE c.id=? AND c.member_id=? AND c.revoked_at=0 AND m.removed_at=0)
 AND (EXISTS(SELECT 1 FROM push_devices WHERE device_id=?) OR (SELECT count(*) FROM push_devices p JOIN console_tokens c ON c.id=p.device_id WHERE p.owner=? AND c.revoked_at=0 AND p.expires_at>?)<32)
 ON CONFLICT(device_id) DO UPDATE SET owner=excluded.owner,environment=excluded.environment,generation=CASE WHEN push_devices.workspace_id=excluded.workspace_id AND push_devices.environment=excluded.environment AND push_devices.alert_token=excluded.alert_token AND push_devices.voip_token=excluded.voip_token THEN push_devices.generation ELSE excluded.generation END,alert_token=excluded.alert_token,voip_token=excluded.voip_token,updated_at=excluded.updated_at,workspace_id=excluded.workspace_id,call_mode=excluded.call_mode,preferences=excluded.preferences,expires_at=excluded.expires_at`, d.ID, d.Owner, d.Environment, d.Generation, d.AlertToken, d.VoIPToken, ms(d.UpdatedAt), d.WorkspaceID, d.CallMode, string(prefs), ms(d.ExpiresAt), d.ID, d.Owner, d.ID, d.Owner, ms(d.UpdatedAt))
	if err != nil {
		return internal(err)
	}
	if n, _ := res.RowsAffected(); n == 0 {
		return domain.Errf(domain.CodePermissionDenied, "device registration unavailable or device limit reached")
	}
	return nil
}
func (r *PushRepo) DeleteDevice(ctx context.Context, owner, id string) error {
	_, err := r.db.ExecContext(ctx, `DELETE FROM push_devices WHERE owner=? AND device_id=?`, owner, id)
	return internal(err)
}
func (r *PushRepo) Devices(ctx context.Context, owner string) ([]domain.PushDevice, error) {
	rows, err := r.db.QueryContext(ctx, `SELECT p.owner,p.device_id,p.environment,p.generation,p.alert_token,p.voip_token,p.updated_at,p.workspace_id,p.call_mode,p.preferences,p.expires_at FROM push_devices p JOIN console_tokens c ON c.id=p.device_id JOIN members m ON m.id=p.owner WHERE p.owner=? AND c.member_id=p.owner AND c.revoked_at=0 AND m.removed_at=0 ORDER BY p.updated_at DESC,p.device_id`, owner)
	if err != nil {
		return nil, internal(err)
	}
	defer rows.Close()
	out := []domain.PushDevice{}
	for rows.Next() {
		var d domain.PushDevice
		var at, expires int64
		var prefs string
		if err = rows.Scan(&d.Owner, &d.ID, &d.Environment, &d.Generation, &d.AlertToken, &d.VoIPToken, &at, &d.WorkspaceID, &d.CallMode, &prefs, &expires); err != nil {
			return nil, internal(err)
		}
		d.UpdatedAt = fromMS(at)
		d.ExpiresAt = fromMS(expires)
		var stored pushStoredPreferences
		if err = json.Unmarshal([]byte(prefs), &stored); err != nil {
			return nil, internal(err)
		}
		d.Preferences, d.Locale = stored.PushPreferences, stored.Locale
		out = append(out, d)
	}
	return out, internal(rows.Err())
}
func (r *PushRepo) Invalidate(ctx context.Context, d domain.PushDevice, kind string) error {
	col := "alert_token"
	if kind == "voip" {
		col = "voip_token"
	}
	_, err := r.db.ExecContext(ctx, `UPDATE push_devices SET `+col+`='' WHERE device_id=? AND owner=? AND generation=?`, d.ID, d.Owner, d.Generation)
	return internal(err)
}
func (r *PushRepo) Enqueue(ctx context.Context, j domain.PushJob) error {
	// Counts include completed intents so a fast provider cannot bypass limits.
	res, err := r.db.ExecContext(ctx, `INSERT INTO push_jobs(id,owner,device_id,generation,kind,ref,agent,payload,created_at,expires_at,due_at)
 SELECT ?,?,?,?,?,?,?,?,?,?,? WHERE
 (SELECT count(*) FROM push_jobs WHERE owner=? AND created_at>=?)<120 AND
 (SELECT count(*) FROM push_jobs WHERE owner=? AND agent=? AND created_at>=?)<40
 ON CONFLICT(id) DO NOTHING`, j.ID, j.Owner, j.DeviceID, j.Generation, j.Kind, j.Ref, j.Agent, string(j.Payload), ms(j.CreatedAt), ms(j.ExpiresAt), ms(j.DueAt), j.Owner, ms(j.CreatedAt.Add(-time.Minute)), j.Owner, j.Agent, ms(j.CreatedAt.Add(-time.Minute)))
	if err != nil {
		return internal(err)
	}
	if n, _ := res.RowsAffected(); n == 0 {
		var exists int
		if err = r.db.QueryRowContext(ctx, `SELECT count(*) FROM push_jobs WHERE id=?`, j.ID).Scan(&exists); err != nil {
			return internal(err)
		}
		if exists > 0 {
			return nil
		}
		// One durable suppression marker per owner/minute bounds audit volume,
		// even if a noisy agent keeps trying after exhausting its allowance.
		marker := fmt.Sprintf("rate:%s:%d", j.Owner, j.CreatedAt.Unix()/60)
		res, err = r.db.ExecContext(ctx, `INSERT INTO push_jobs(id,owner,device_id,generation,kind,ref,agent,payload,created_at,expires_at,due_at,result) VALUES(?,?,'','','rate_limit','','','{}',?,?,?,'rate_limited') ON CONFLICT(id) DO NOTHING`, marker, j.Owner, ms(j.CreatedAt), ms(j.CreatedAt), ms(j.CreatedAt))
		if err != nil {
			return internal(err)
		}
		if n, _ := res.RowsAffected(); n > 0 {
			return domain.Errf(domain.CodeRateLimited, "push delivery rate limited")
		}
		return nil
	}
	return nil
}
func (r *PushRepo) Claim(ctx context.Context, now time.Time) (*domain.PushJob, error) {
	if _, err := r.db.ExecContext(ctx, `DELETE FROM push_jobs WHERE created_at<?`, ms(now.Add(-7*24*time.Hour))); err != nil {
		return nil, internal(err)
	}
	// Lease alert work for restart recovery. A VoIP intent is attempted once:
	// retrying an ambiguous POST could ring the same call twice.
	row := r.db.QueryRowContext(ctx, `UPDATE push_jobs SET attempts=attempts+1,due_at=?,result=CASE WHEN kind IN ('voip','call_alert') THEN 'attempting' ELSE '' END
 WHERE id=(SELECT id FROM push_jobs WHERE result='' AND due_at<=? ORDER BY CASE WHEN kind IN ('voip','call_alert') THEN 0 ELSE 1 END,due_at,id LIMIT 1)
 RETURNING id,owner,device_id,generation,kind,ref,agent,payload,created_at,expires_at,due_at,attempts`, ms(now.Add(time.Minute)), ms(now))
	var j domain.PushJob
	var payload string
	var created, expires, due int64
	err := row.Scan(&j.ID, &j.Owner, &j.DeviceID, &j.Generation, &j.Kind, &j.Ref, &j.Agent, &payload, &created, &expires, &due, &j.Attempts)
	if errors.Is(err, sql.ErrNoRows) {
		return nil, nil
	}
	if err != nil {
		return nil, internal(err)
	}
	j.Payload = []byte(payload)
	j.CreatedAt = fromMS(created)
	j.ExpiresAt = fromMS(expires)
	j.DueAt = fromMS(due)
	return &j, nil
}
func (r *PushRepo) Finish(ctx context.Context, j domain.PushJob, result string, next time.Time) error {
	_, err := r.db.ExecContext(ctx, `UPDATE push_jobs SET result=?,due_at=? WHERE id=? AND attempts=?`, result, ms(next), j.ID, j.Attempts)
	if err != nil {
		return internal(err)
	}
	// Retain only bounded, metadata-only delivery history; no device tokens or
	// provider authorization are ever copied into the queue/audit records.
	_, err = r.db.ExecContext(ctx, `DELETE FROM push_jobs WHERE created_at<?`, ms(next.Add(-7*24*time.Hour)))
	return internal(err)
}
