package client

import (
	"context"
	"encoding/json"
	"fmt"
	"net/http"
	"net/http/httptest"
	"testing"

	"github.com/myco-ai/myco/internal/api"
)

func TestExchangeCursorClientOldHub(t *testing.T) {
	for _, since := range []int64{0, 1000} {
		t.Run(fmt.Sprint(since), func(t *testing.T) {
			calls := 0
			srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
				calls++
				if r.URL.Query().Get("cursor") != "opaque-position" || r.URL.Query().Get("updated_since") != "1000" {
					t.Error("cursor query lost")
				}
				json.NewEncoder(w).Encode(api.Exchange{Messages: []api.Message{}, Since: since})
			}))
			defer srv.Close()
			c, _ := New(srv.URL, "fixture")
			ex, err := c.ExchangesSince(context.Background(), "a", "b", 1000, "opaque-position")
			ce, ok := AsError(err)
			if ex != nil || !ok || ce.Code != "upgrade_required" || calls != 1 {
				t.Fatalf("old hub continuation: %+v %v calls=%d", ex, err, calls)
			}
		})
	}
}
