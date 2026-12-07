package sqlite

import (
	"context"
	"fmt"
	"testing"

	"github.com/myco-ai/myco/internal/domain"
)

// Stress fixture: 60,000 open tasks spread over 100 recipients. It exposes
// global work on a single-recipient read, not production capacity.
func conversationHistory(b *testing.B) *MessageRepo {
	b.Helper()
	db, err := Open(":memory:")
	if err != nil {
		b.Fatal(err)
	}
	b.Cleanup(func() { db.Close() })
	tx, err := db.Begin()
	if err != nil {
		b.Fatal(err)
	}
	stmt, err := tx.Prepare(`INSERT INTO messages(id,from_agent,to_agent,type,body,thread_id,status,created_at,updated_at) VALUES(?,?,?,'task',?,?,'acked',?,?)`)
	if err != nil {
		b.Fatal(err)
	}
	for i := 0; i < 60000; i++ {
		from, to := fmt.Sprintf("agent-%d", i%100), fmt.Sprintf("agent-%d", (i+1)%100)
		if i%20 == 0 {
			from = "shell"
		}
		if i%3 == 0 {
			from = "@console:owner"
		}
		id := fmt.Sprintf("m%d", i)
		if _, err := stmt.Exec(id, from, to, "synthetic history", id, i, i); err != nil {
			b.Fatal(err)
		}
	}
	stmt.Close()
	if err := tx.Commit(); err != nil {
		b.Fatal(err)
	}
	return NewMessageRepo(db)
}

func BenchmarkConversationHotReads(b *testing.B) {
	r := conversationHistory(b)
	ctx := context.Background()
	b.Run("all-agent-state", func(b *testing.B) {
		b.ReportAllocs()
		for i := 0; i < b.N; i++ {
			if _, e := r.OpenCounts(ctx); e != nil {
				b.Fatal(e)
			}
			if _, e := r.AckedActivity(ctx); e != nil {
				b.Fatal(e)
			}
		}
	})
	b.Run("one-agent-state", func(b *testing.B) {
		b.ReportAllocs()
		for i := 0; i < b.N; i++ {
			if _, _, err := r.OpenStateFor(ctx, "agent-42"); err != nil {
				b.Fatal(err)
			}
		}
	})
	b.Run("node-pairs", func(b *testing.B) {
		b.ReportAllocs()
		for i := 0; i < b.N; i++ {
			if _, e := r.ListRecentPairs(ctx, domain.RecentFilter{Nodes: []domain.AgentName{"shell"}, Limit: 30}); e != nil {
				b.Fatal(e)
			}
		}
	})
	b.Run("console-threads", func(b *testing.B) {
		b.ReportAllocs()
		for i := 0; i < b.N; i++ {
			if _, e := r.ListRecentThreads(ctx, domain.RecentFilter{SenderPrefix: "@console:", Nodes: []domain.AgentName{"shell"}, Limit: 30}); e != nil {
				b.Fatal(e)
			}
		}
	})
}
