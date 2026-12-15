package sqlite_test

import (
	"context"
	"fmt"
	"testing"
	"time"

	"github.com/myco-ai/myco/internal/domain"
	"github.com/myco-ai/myco/internal/infra/sqlite"
)

func TestPushDevicesRevokeRotateAndOwnerIsolation(t *testing.T) {
	db := openMem(t)
	ctx := context.Background()
	r := sqlite.NewPushRepo(db)
	for _, owner := range []string{"alice", "bob"} {
		mustNoErr(t, sqlite.NewMemberRepo(db).Create(ctx, &domain.Member{ID: owner, Name: owner, Role: domain.RoleMember, CreatedAt: t0}))
		mustNoErr(t, sqlite.NewConsoleTokenRepo(db).Create(ctx, &domain.ConsoleToken{ID: owner + "-phone", Name: owner, MemberID: owner, TokenHash: owner, CreatedAt: t0}))
	}
	d := domain.PushDevice{ID: "alice-phone", Owner: "alice", Environment: "sandbox", Generation: "v1", AlertToken: "abcd", VoIPToken: "aabb", UpdatedAt: t0}
	mustNoErr(t, r.PutDevice(ctx, d))
	bad := d
	bad.Owner = "bob"
	wantCode(t, r.PutDevice(ctx, bad), domain.CodePermissionDenied)
	d.Generation = "unchanged"
	mustNoErr(t, r.PutDevice(ctx, d))
	ds, e := r.Devices(ctx, "alice")
	mustNoErr(t, e)
	if len(ds) != 1 || ds[0].Generation != "v1" {
		t.Fatal("same tokens changed generation")
	}
	old := ds[0]
	d.AlertToken = "eeff"
	d.Generation = "v2"
	mustNoErr(t, r.PutDevice(ctx, d))
	mustNoErr(t, r.Invalidate(ctx, old, "alert"))
	ds, e = r.Devices(ctx, "alice")
	mustNoErr(t, e)
	if ds[0].AlertToken != "eeff" {
		t.Fatal("stale provider response revoked rotated token")
	}
	mustNoErr(t, r.DeleteDevice(ctx, "bob", "alice-phone"))
	ds, e = r.Devices(ctx, "alice")
	mustNoErr(t, e)
	if len(ds) != 1 {
		t.Fatal("another owner revoked registration")
	}
	tok, e := sqlite.NewConsoleTokenRepo(db).Get(ctx, "alice-phone")
	mustNoErr(t, e)
	tok.RevokedAt = t0
	mustNoErr(t, sqlite.NewConsoleTokenRepo(db).Save(ctx, tok))
	ds, e = r.Devices(ctx, "alice")
	mustNoErr(t, e)
	if len(ds) != 0 {
		t.Fatal("revoked credential still receives pushes")
	}
}

func TestPushQueueRateLimitsDoNotBlockAnotherOwner(t *testing.T) {
	r := sqlite.NewPushRepo(openMem(t))
	ctx := context.Background()
	for i := 0; i < 40; i++ {
		mustNoErr(t, r.Enqueue(ctx, domain.PushJob{ID: fmt.Sprint(i), Owner: "alice", Agent: "a", Kind: "alert", CreatedAt: t0, DueAt: t0, ExpiresAt: t0.Add(time.Minute), Payload: []byte(`{}`)}))
	}
	wantCode(t, r.Enqueue(ctx, domain.PushJob{ID: "limited", Owner: "alice", Agent: "a", CreatedAt: t0}), domain.CodeRateLimited)
	mustNoErr(t, r.Enqueue(ctx, domain.PushJob{ID: "bob", Owner: "bob", Agent: "a", Kind: "alert", CreatedAt: t0, DueAt: t0, ExpiresAt: t0.Add(time.Minute), Payload: []byte(`{}`)}))
	j, e := r.Claim(ctx, t0)
	mustNoErr(t, e)
	if j == nil || j.Attempts != 1 {
		t.Fatal("queue not claimed")
	}
	mustNoErr(t, r.Finish(ctx, *j, "accepted", t0))
}

func TestPushVoIPAmbiguousAttemptIsNotReplayed(t *testing.T) {
	r := sqlite.NewPushRepo(openMem(t))
	ctx := context.Background()
	mustNoErr(t, r.Enqueue(ctx, domain.PushJob{ID: "call", Owner: "alice", Kind: "voip", CreatedAt: t0, DueAt: t0, ExpiresAt: t0.Add(time.Hour), Payload: []byte(`{}`)}))
	j, e := r.Claim(ctx, t0)
	mustNoErr(t, e)
	if j == nil {
		t.Fatal("not claimed")
	}
	j, e = r.Claim(ctx, t0.Add(2*time.Minute))
	mustNoErr(t, e)
	if j != nil {
		t.Fatal("ambiguous VoIP request replayed after lease")
	}
}
