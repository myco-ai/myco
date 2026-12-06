package console

import (
	"github.com/myco-ai/myco/internal/api"
	"os"
	"strings"
	"testing"
	"time"
)

func TestVoiceContextBudgetPrefersLatest(t *testing.T) {
	for _, kv := range os.Environ() {
		k, _, _ := strings.Cut(kv, "=")
		if strings.HasPrefix(k, "MYCO_") || strings.HasPrefix(k, "CLAUDE") {
			t.Setenv(k, "")
		}
	}
	var ms []api.Message
	for i := 0; i < 80; i++ {
		ms = append(ms, api.Message{ID: string(rune(i)), Body: strings.Repeat("长", 2000), CreatedAt: time.Unix(int64(i), 0)})
	}
	shown := voiceContextMessages(ms)
	if len(shown) == 0 || len(shown) > 40 || shown[len(shown)-1].ID != ms[79].ID {
		t.Fatal("newest missing")
	}
	n := 0
	for _, m := range shown {
		n += len([]rune(clipRunes(m.Body, 400))) + 100
	}
	if n > 8000 {
		t.Fatalf("budget %d", n)
	}
}
