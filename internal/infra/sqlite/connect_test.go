package sqlite_test

import (
	"context"
	"fmt"
	"github.com/myco-ai/myco/internal/domain"
	"github.com/myco-ai/myco/internal/infra/sqlite"
	"path/filepath"
	"sync"
	"testing"
	"time"
)

func TestConnectMigrationReservationAndReplaySurviveReopen(t *testing.T) {
	ctx := context.Background()
	path := filepath.Join(t.TempDir(), "legacy.db")
	db, err := sqlite.Open(path)
	mustNoErr(t, err)
	_, err = db.Exec(`DROP TABLE connect_hosts; DROP TABLE connect_nonces; DROP TABLE connect_limits`)
	mustNoErr(t, err)
	mustNoErr(t, db.Close())
	db, err = sqlite.Open(path)
	mustNoErr(t, err)
	repo := sqlite.NewConnectRepo(db)
	now := time.Unix(1800000000, 0)
	var wg sync.WaitGroup
	var mu sync.Mutex
	successes := 0
	for i := 0; i < 8; i++ {
		wg.Add(1)
		go func(i int) {
			defer wg.Done()
			h := &domain.ConnectHost{ID: fmt.Sprint("host-", i), Owner: "demo", PublicKey: fmt.Sprint("pub-", i), Hostname: fmt.Sprintf("c-%d.example.com", i), Port: 7777, State: "provisioning", CreatedAt: now, LastSeenAt: now}
			_, e := repo.Reserve(ctx, h, 2)
			if e == nil {
				mu.Lock()
				successes++
				mu.Unlock()
			} else if !domain.IsCode(e, domain.CodeRateLimited) {
				t.Error(e)
			}
		}(i)
	}
	wg.Wait()
	if successes != 2 {
		t.Fatalf("reserved %d hosts", successes)
	}
	mustNoErr(t, repo.UseNonce(ctx, "host", "nonce", now))
	mustNoErr(t, repo.Limit(ctx, "owner", 1, now))
	mustNoErr(t, db.Close())
	db, err = sqlite.Open(path)
	mustNoErr(t, err)
	defer db.Close()
	repo = sqlite.NewConnectRepo(db)
	if err = repo.UseNonce(ctx, "host", "nonce", now); !domain.IsCode(err, domain.CodeUnauthenticated) {
		t.Fatal(err)
	}
	if err = repo.Limit(ctx, "owner", 1, now); !domain.IsCode(err, domain.CodeRateLimited) {
		t.Fatal(err)
	}
	mustNoErr(t, repo.Limit(ctx, "owner", 1, now.Add(time.Hour)))
	rows, err := repo.List(ctx, "demo")
	mustNoErr(t, err)
	if len(rows) != 2 {
		t.Fatal(rows)
	}
	foreign := *rows[0]
	foreign.Owner = "other"
	if _, err = repo.Reserve(ctx, &foreign, 2); !domain.IsCode(err, domain.CodePermissionDenied) {
		t.Fatal(err)
	}
}
