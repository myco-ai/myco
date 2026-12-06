package console

import (
	"encoding/json"
	"net/http/httptest"
	"strings"
	"testing"
)

type levelAudio struct {
	fakeAudio
	in, out float64
}

func (a *levelAudio) Levels() (float64, float64) { return a.in, a.out }

func TestLoudness(t *testing.T) {
	for _, c := range []struct{ rms, want float64 }{
		{0, 0}, {-1, 0}, {0.001, 0}, {0.00316, 0}, {0.0316, 0.5}, {0.316, 1}, {1, 1},
	} {
		if got := loudness(c.rms); got < c.want-0.01 || got > c.want+0.01 {
			t.Errorf("loudness(%v) = %v, want %v", c.rms, got, c.want)
		}
	}
}

// The levels follow the platform during a call, are zero without one, and
// say "in" is silent while muted.
func TestVoiceLevelsRoute(t *testing.T) {
	audio := &levelAudio{in: 0.0316, out: 0.316}
	b := &Backend{Voice: audio}
	get := func() (out struct {
		Available bool    `json:"available"`
		In        float64 `json:"in"`
		Out       float64 `json:"out"`
	}) {
		rec := httptest.NewRecorder()
		b.voiceLevels(rec, httptest.NewRequest("GET", "/app/voice/levels", nil))
		if err := json.Unmarshal(rec.Body.Bytes(), &out); err != nil {
			t.Fatal(err)
		}
		return
	}
	if l := get(); !l.Available || l.In != 0 || l.Out != 0 {
		t.Fatalf("without a call: %+v", l)
	}
	v := b.voiceState()
	v.mu.Lock()
	v.call = &voiceCall{}
	v.mu.Unlock()
	if l := get(); l.In < 0.49 || l.In > 0.51 || l.Out != 1 {
		t.Fatalf("during a call: %+v", l)
	}
	v.mu.Lock()
	v.call.muted = true
	v.mu.Unlock()
	if l := get(); l.In != 0 || l.Out != 1 {
		t.Fatalf("muted: %+v", l)
	}
	// A platform that cannot say: available false, and the App animates by state.
	rec := httptest.NewRecorder()
	(&Backend{Voice: &fakeAudio{}}).voiceLevels(rec, httptest.NewRequest("GET", "/app/voice/levels", nil))
	if body := rec.Body.String(); !json.Valid([]byte(body)) || !strings.Contains(body, `"available":false`) {
		t.Fatalf("without levels: %s", body)
	}
}
