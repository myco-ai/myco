package sqlite

import (
	"context"
	"crypto/hmac"
	"crypto/sha256"
	"database/sql"
	"encoding/hex"
	"encoding/json"
	"time"

	"github.com/myco-ai/myco/internal/domain"
)

type quotaRow struct {
	snapshot, by string
	reported     int64
}

type quotaAliasRow struct {
	stable    string
	ambiguous bool
}

// quotaBook holds one owner's rows of account_quotas,
// quota_account_aliases and quota_account_snapshots. Each answer decodes
// its own copy, as GetQuota and GetAccountQuota do.
type quotaBook struct {
	owner     string
	secret    []byte
	profiles  map[[3]string]quotaRow // machine, provider, profile
	aliases   map[[3]string]quotaAliasRow
	snapshots map[[3]string]quotaRow // provider, plan, account key
}

var _ domain.QuotaBookRepository = (*AgentRepo)(nil)

// QuotaBook reads an owner's quota snapshots in four statements, whatever
// the number of agents that will be resolved from it.
func (r *AgentRepo) QuotaBook(ctx context.Context, owner string) (domain.QuotaBook, error) {
	b := &quotaBook{owner: owner, profiles: map[[3]string]quotaRow{}, aliases: map[[3]string]quotaAliasRow{}, snapshots: map[[3]string]quotaRow{}}
	if owner == "" {
		return b, nil
	}
	secret, err := quotaSecret(ctx, r.db)
	if err != nil {
		return nil, internal(err)
	}
	b.secret = secret
	read := func(query string, scan func(*sql.Rows) error) error {
		rows, err := r.db.QueryContext(ctx, query, owner)
		if err != nil {
			return internal(err)
		}
		defer rows.Close()
		for rows.Next() {
			if err := scan(rows); err != nil {
				return internal(err)
			}
		}
		return internal(rows.Err())
	}
	if err := read(`SELECT machine,provider,profile,snapshot,reported_by,reported_at_ns FROM account_quotas WHERE owner=?`, func(rows *sql.Rows) error {
		var k [3]string
		var v quotaRow
		if err := rows.Scan(&k[0], &k[1], &k[2], &v.snapshot, &v.by, &v.reported); err != nil {
			return err
		}
		b.profiles[k] = v
		return nil
	}); err != nil {
		return nil, err
	}
	if err := read(`SELECT provider,plan,email_key,stable_key,ambiguous FROM quota_account_aliases WHERE owner=?`, func(rows *sql.Rows) error {
		var k [3]string
		var v quotaAliasRow
		var ambiguous int
		if err := rows.Scan(&k[0], &k[1], &k[2], &v.stable, &ambiguous); err != nil {
			return err
		}
		v.ambiguous = ambiguous != 0
		b.aliases[k] = v
		return nil
	}); err != nil {
		return nil, err
	}
	if err := read(`SELECT provider,plan,account_key,snapshot,reported_by,reported_at_ns FROM quota_account_snapshots WHERE owner=?`, func(rows *sql.Rows) error {
		var k [3]string
		var v quotaRow
		if err := rows.Scan(&k[0], &k[1], &k[2], &v.snapshot, &v.by, &v.reported); err != nil {
			return err
		}
		b.snapshots[k] = v
		return nil
	}); err != nil {
		return nil, err
	}
	return b, nil
}

// Quota answers as GetQuota(owner, machine, provider, profile).
func (b *quotaBook) Quota(machine, provider, profile string) *domain.Quota {
	row, ok := b.profiles[[3]string{machine, provider, profile}]
	if !ok {
		return nil
	}
	var q domain.Quota
	if json.Unmarshal([]byte(row.snapshot), &q) != nil {
		return nil
	}
	q.ReportedBy = row.by
	if row.reported > 0 {
		q.ReportedAt = time.Unix(0, row.reported).UTC()
	}
	return &q
}

// AccountQuota answers as GetAccountQuota(owner, a).
func (b *quotaBook) AccountQuota(a *domain.Agent) *domain.Quota {
	if b.secret == nil || !accountQuotaWanted(b.owner, a) {
		return nil
	}
	provider, plan, key, err := quotaLookupKey(b.secret, b.owner, a, func(provider, plan, emailKey string) (string, bool, bool, error) {
		v, ok := b.aliases[[3]string{provider, plan, emailKey}]
		return v.stable, v.ambiguous, ok, nil
	})
	if err != nil || key == "" {
		return nil
	}
	row, ok := b.snapshots[[3]string{provider, plan, key}]
	if !ok {
		return nil
	}
	var q domain.Quota
	if json.Unmarshal([]byte(row.snapshot), &q) != nil {
		return nil
	}
	q.ReportedBy, q.ReportedAt = row.by, time.Unix(0, row.reported).UTC()
	return &q
}

var _ domain.QuotaPoolBook = (*quotaBook)(nil)

// AccountPool names the quota pool a draws on: agents of one owner on one
// subscription account (by its stable-ID hash or email, as AccountQuota
// finds it), or on one provider profile of one machine, get the same id.
// "" when it cannot be told. The id is keyed with the Hub's private key:
// it says nothing about the account, and differs between Hubs.
func (b *quotaBook) AccountPool(a *domain.Agent) string {
	if b.secret == nil || b.owner == "" {
		return ""
	}
	if accountQuotaWanted(b.owner, a) {
		provider, plan, key, err := quotaLookupKey(b.secret, b.owner, a, func(provider, plan, emailKey string) (string, bool, bool, error) {
			v, ok := b.aliases[[3]string{provider, plan, emailKey}]
			return v.stable, v.ambiguous, ok, nil
		})
		if err == nil && key != "" {
			return quotaPoolID(b.secret, b.owner, "account", provider, plan, key)
		}
	}
	if q := a.Runtime.Quota; q != nil && q.ProfileRef != "" && a.MachineID != "" {
		return quotaPoolID(b.secret, b.owner, "profile", a.MachineID, q.Provider, q.ProfileRef)
	}
	return ""
}

func quotaPoolID(secret []byte, parts ...string) string {
	mac := hmac.New(sha256.New, secret)
	mac.Write([]byte("quota-pool-v1"))
	for _, v := range parts {
		mac.Write([]byte{0})
		mac.Write([]byte(v))
	}
	return "pool_" + hex.EncodeToString(mac.Sum(nil))[:16]
}
