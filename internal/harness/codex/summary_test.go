package codex

import (
	"encoding/json"
	"github.com/myco-ai/myco/internal/harness"
	"testing"
)

func TestSummaryDefaultsAndExplicitConfig(t *testing.T) {
	for _, configured := range []string{"", "none", "concise", "detailed", "auto"} {
		t.Run("summary_"+configured, func(t *testing.T) {
			c, req, path := fakeCodex(t, "")
			var firstVisible string
			req.OnEvent = func(e harness.Event) {
				if firstVisible == "" && e.Kind == "delta" && e.Text != "" {
					firstVisible = e.Stream
				}
			}
			if configured != "" {
				req.Env = append(req.Env, "TEST_CODEX_SUMMARY="+configured)
			}
			if _, err := c.Run(t.Context(), req); err != nil {
				t.Fatal(err)
			}
			want := configured
			if want == "" {
				want = "auto"
			}
			read, thread, turn := false, false, false
			for _, ev := range readFakeLog(t, path) {
				var p map[string]any
				_ = json.Unmarshal(ev.Params, &p)
				switch ev.Method {
				case "config/read":
					read = true
				case "thread/start":
					cfg, _ := p["config"].(map[string]any)
					thread = cfg["features.concurrent_reasoning_summaries"] == true
				case "turn/start":
					turn = p["summary"] == want
				}
			}
			if firstVisible != "thinking" {
				t.Fatal("summary delta did not precede text")
			}
			if !read || !thread || !turn {
				t.Fatalf("read=%v concurrent=%v summary=%v", read, thread, turn)
			}
		})
	}
}
