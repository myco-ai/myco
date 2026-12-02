package app_test

import (
	"context"
	"crypto/ed25519"
	"crypto/rand"
	"encoding/base64"
	"strings"
	"testing"
	"time"

	"github.com/myco-ai/myco/internal/api"
	"github.com/myco-ai/myco/internal/app"
	"github.com/myco-ai/myco/internal/domain"
	"github.com/myco-ai/myco/internal/infra/sqlite"
	"github.com/myco-ai/myco/internal/testutil"
)

func connectInput(t *testing.T) api.ConnectRegister {
	t.Helper()
	pub, _, err := ed25519.GenerateKey(rand.Reader)
	if err != nil {
		t.Fatal(err)
	}
	return api.ConnectRegister{PublicKey: base64.StdEncoding.EncodeToString(pub), Label: "demo-mac", Port: 7777}
}
func connectRig(t *testing.T) (*app.ConnectService, *sqlite.ConnectRepo, *testutil.ConnectCloudflare, *fakeClock, app.Actor) {
	t.Helper()
	db, err := sqlite.Open(":memory:")
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { db.Close() })
	members := sqlite.NewMemberRepo(db)
	m := &domain.Member{ID: "member-demo", Name: "demo", Role: domain.RoleMember, CreatedAt: time.Now()}
	if err = members.Create(context.Background(), m); err != nil {
		t.Fatal(err)
	}
	cf := testutil.NewConnectCloudflare(t)
	clock := &fakeClock{t: time.Unix(1800000000, 0)}
	repo := sqlite.NewConnectRepo(db)
	svc, err := app.NewConnectService(repo, cf.Provider(t), members, clock, app.ConnectOptions{Domain: "example.com"})
	if err != nil {
		t.Fatal(err)
	}
	return svc, repo, cf, clock, app.Actor{Member: m}
}
func TestConnectOwnerQuotaCapacityAndDryRun(t *testing.T) {
	ctx := context.Background()
	t.Run("two hosts", func(t *testing.T) {
		s, _, cf, _, by := connectRig(t)
		for i := 0; i < 3; i++ {
			_, err := s.Register(ctx, by, connectInput(t), "192.0.2.1", false)
			if i < 2 && err != nil {
				t.Fatal(err)
			}
			if i == 2 && !domain.IsCode(err, domain.CodeRateLimited) {
				t.Fatal(err)
			}
		}
		if a, b := cf.Counts(); a != 2 || b != 2 {
			t.Fatal(a, b)
		}
	})
	for _, c := range []struct {
		name                  string
		quota, usage, tunnels int
		code                  domain.ErrorCode
	}{{"DNS headroom", 200, 190, 0, domain.CodeRateLimited}, {"unknown DNS quota", 0, 0, 0, domain.CodeInternal}, {"tunnel headroom", 200, 0, 980, domain.CodeRateLimited}} {
		t.Run(c.name, func(t *testing.T) {
			s, _, cf, _, by := connectRig(t)
			cf.Quota = c.quota
			cf.Usage = c.usage
			cf.BaseTunnels = c.tunnels
			_, err := s.Register(ctx, by, connectInput(t), "192.0.2.1", false)
			if !domain.IsCode(err, c.code) {
				t.Fatal(err)
			}
			if a, b := cf.Counts(); a != 0 || b != 0 {
				t.Fatal(a, b)
			}
		})
	}
	t.Run("dry run", func(t *testing.T) {
		s, r, cf, _, by := connectRig(t)
		v, err := s.Register(ctx, by, connectInput(t), "192.0.2.1", true)
		if err != nil || v.State != "planned" {
			t.Fatal(v, err)
		}
		hs, err := r.List(ctx, "")
		if err != nil || len(hs) != 0 {
			t.Fatal(hs, err)
		}
		if n, _ := cf.Snapshot(); n != 0 {
			t.Fatal("dry-run reached Cloudflare")
		}
	})
}
func TestConnectConflictOwnershipAndNoArbitraryOrigin(t *testing.T) {
	ctx := context.Background()
	s, _, cf, _, by := connectRig(t)
	cf.NameConflicts = 1
	in := connectInput(t)
	v, err := s.Register(ctx, by, in, "192.0.2.1", false)
	if err != nil {
		t.Fatal(err)
	}
	if a, b := cf.Counts(); a != 1 || b != 2 {
		t.Fatal("collision did not preserve unrelated DNS", a, b)
	}
	if _, err = s.Delete(ctx, v.ID, false); err != nil {
		t.Fatal(err)
	}
	if a, b := cf.Counts(); a != 0 || b != 1 {
		t.Fatal("cleanup deleted unrelated DNS", a, b)
	}
	if !strings.HasPrefix(v.URL, "https://c-demo-demo-mac-") || strings.Count(v.URL, ".") != 2 {
		t.Fatal(v.URL)
	}
	other := app.Actor{Member: &domain.Member{ID: "other-member", Name: "other", Role: domain.RoleAdmin}}
	if _, err = s.Register(ctx, other, in, "192.0.2.2", false); !domain.IsCode(err, domain.CodePermissionDenied) {
		t.Fatal("key rebound", err)
	}
	in.Port = 0
	if _, err = s.Register(ctx, by, in, "192.0.2.1", false); !domain.IsCode(err, domain.CodeInvalidArgument) {
		t.Fatal(err)
	}
	if _, err = s.Register(ctx, app.Actor{Admin: true}, connectInput(t), "192.0.2.1", false); !domain.IsCode(err, domain.CodePermissionDenied) {
		t.Fatal("master admin impersonated member", err)
	}
}
func TestConnectPartialFailuresKeepJournalAndCanBeCleaned(t *testing.T) {
	for _, stage := range []string{"configure", "dns", "tunnel-response", "dns-response"} {
		t.Run(stage, func(t *testing.T) {
			ctx := context.Background()
			s, r, cf, _, by := connectRig(t)
			cf.SetFailure(stage)
			_, err := s.Register(ctx, by, connectInput(t), "192.0.2.1", false)
			if err == nil || strings.Contains(err.Error(), testutil.ConnectAccountSecret) {
				t.Fatal("provider error not redacted", err)
			}
			hs, err := r.List(ctx, by.Member.ID)
			if err != nil || len(hs) != 1 || hs[0].State != "provisioning" {
				t.Fatal(hs, err)
			}
			cf.SetFailure("")
			if _, err = s.Delete(ctx, hs[0].ID, false); err != nil {
				t.Fatal(err)
			}
			if a, b := cf.Counts(); a != 0 || b != 0 {
				t.Fatal("partial resource leak", a, b)
			}
		})
	}
	for _, stage := range []string{"delete-dns", "delete-tunnel"} {
		t.Run(stage, func(t *testing.T) {
			ctx := context.Background()
			s, _, cf, _, by := connectRig(t)
			h, err := s.Register(ctx, by, connectInput(t), "192.0.2.1", false)
			if err != nil {
				t.Fatal(err)
			}
			cf.SetFailure(stage)
			if _, err = s.Delete(ctx, h.ID, false); err == nil {
				t.Fatal("failed delete claimed success")
			}
			if _, err = s.Token(ctx, h.ID); !domain.IsCode(err, domain.CodeInvalidState) {
				t.Fatal("deleting host received token", err)
			}
			cf.SetFailure("")
			if _, err = s.Delete(ctx, h.ID, false); err != nil {
				t.Fatal(err)
			}
			if a, b := cf.Counts(); a != 0 || b != 0 {
				t.Fatal(a, b)
			}
		})
	}
}
func TestConnectHeartbeatReclamationAndPersistentRateLimit(t *testing.T) {
	ctx := context.Background()
	s, r, cf, clock, by := connectRig(t)
	in := connectInput(t)
	h, err := s.Register(ctx, by, in, "192.0.2.1", false)
	if err != nil {
		t.Fatal(err)
	}
	for i := 0; i < 11; i++ {
		if _, err = s.Register(ctx, by, in, "192.0.2.1", false); err != nil {
			t.Fatal(err)
		}
	}
	if _, err = s.Register(ctx, by, in, "192.0.2.1", false); !domain.IsCode(err, domain.CodeRateLimited) {
		t.Fatal(err)
	}
	clock.t = clock.t.Add(29 * 24 * time.Hour)
	if _, err = s.Heartbeat(ctx, h.ID); err != nil {
		t.Fatal(err)
	}
	clock.t = clock.t.Add(2 * 24 * time.Hour)
	if err = s.Sweep(ctx); err != nil {
		t.Fatal(err)
	}
	if a, b := cf.Counts(); a != 1 || b != 1 {
		t.Fatal("live heartbeat reclaimed", a, b)
	}
	clock.t = clock.t.Add(31 * 24 * time.Hour)
	if err = s.Sweep(ctx); err != nil {
		t.Fatal(err)
	}
	if a, b := cf.Counts(); a != 0 || b != 0 {
		t.Fatal("stale host leaked", a, b)
	}
	got, err := r.Get(ctx, h.ID)
	if err != nil || got.State != "inactive" || got.Hostname == "" || got.PublicKey != in.PublicKey {
		t.Fatal(got, err)
	}
}

type unavailableConnectMembers struct{ domain.MemberRepository }

func (unavailableConnectMembers) Get(context.Context, string) (*domain.Member, error) {
	return nil, domain.Errf(domain.CodeInternal, "fixture unavailable")
}
func TestConnectDoesNotReclaimOnAccountReadFailure(t *testing.T) {
	s, repo, cf, clock, by := connectRig(t)
	ctx := context.Background()
	if _, err := s.Register(ctx, by, connectInput(t), "192.0.2.1", false); err != nil {
		t.Fatal(err)
	}
	s, err := app.NewConnectService(repo, cf.Provider(t), unavailableConnectMembers{}, clock, app.ConnectOptions{Domain: "example.com"})
	if err != nil {
		t.Fatal(err)
	}
	if err = s.Sweep(ctx); !domain.IsCode(err, domain.CodeInternal) {
		t.Fatal(err)
	}
	if a, b := cf.Counts(); a != 1 || b != 1 {
		t.Fatal("account read failure removed resources", a, b)
	}
}
