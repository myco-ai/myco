package oscap

import (
	"context"
	"encoding/binary"
	"encoding/json"
	"math"
	"os"
	"strings"
	"sync"
	"sync/atomic"
	"testing"
	"time"
)

// fakeAudio delivers explicit 20ms packets; elapsed host time cannot drop packets.
type fakeAudio struct {
	rates    map[string]int
	mu       sync.Mutex
	captures map[string]func([]float32, int)
}

func (f *fakeAudio) Sources(context.Context) ([]AudioSource, error) {
	return []AudioSource{{ID: "mic", Kind: "mic", Name: "mic", Default: true}, {ID: "system", Kind: "system", Name: "system"}}, nil
}
func (f *fakeAudio) Capture(_ context.Context, id string, cb func([]float32, int)) (func(), error) {
	if _, ok := f.rates[id]; !ok {
		return nil, errf(CodeInvalid, "no such source: %s", id)
	}
	f.mu.Lock()
	if f.captures == nil {
		f.captures = map[string]func([]float32, int){}
	}
	f.captures[id] = cb
	f.mu.Unlock()
	return func() { f.mu.Lock(); delete(f.captures, id); f.mu.Unlock() }, nil
}
func (f *fakeAudio) packet() {
	f.mu.Lock()
	defer f.mu.Unlock()
	for id, cb := range f.captures {
		rate := f.rates[id]
		samples := make([]float32, rate/50)
		for i := range samples {
			samples[i] = .5 * float32(math.Sin(2*math.Pi*440*float64(i)/float64(rate)))
		}
		cb(samples, rate)
	}
}

func TestRecord(t *testing.T) {
	env := testEnv(t)
	backend := &fakeAudio{rates: map[string]int{"mic": 48000, "system": 16000}}
	SetAudio(backend)
	defer SetAudio(osAudio())
	if v := call(t, env, "audio.sources", nil); !strings.Contains(mustJSON(v), `"system"`) {
		t.Fatalf("sources: %v", mustJSON(v))
	}
	ctx, cancel := context.WithTimeout(t.Context(), 20*time.Second)
	defer cancel()
	input := make(chan []byte, 8)
	events := make(chan Event, 64)
	type result struct {
		value any
		err   error
	}
	finished := make(chan result, 1)
	done := make(chan struct{})
	defer func() { cancel(); <-done }()
	var elapsed atomic.Int64
	now := func() time.Time { return time.Unix(0, elapsed.Load()) }
	go func() {
		defer close(done)
		v, err := recordAudio(withInput(ctx, input), env, json.RawMessage(`{"dir":"~/rec","tracks":[{"id":"me","source":"mic"},{"id":"them","source":"system"}]}`), func(kind string, data any) {
			select {
			case events <- Event{Type: kind, Data: data}:
			case <-ctx.Done():
			}
		}, now)
		finished <- result{v, err}
	}()
	kinds := map[string]int{}
	await := func(kind string, n int) {
		t.Helper()
		for kinds[kind] < n {
			select {
			case e := <-events:
				kinds[e.Type]++
			case r := <-finished:
				t.Fatalf("recording ended before %s: %v", kind, r.err)
			case <-ctx.Done():
				t.Fatalf("recording did not emit %s: %v", kind, ctx.Err())
			}
		}
	}
	advance := func(packets int) {
		for i := 0; i < packets; i++ {
			elapsed.Add(int64(20 * time.Millisecond))
			backend.packet()
		}
	}
	await("started", 1)
	advance(15)
	input <- []byte("pause")
	await("paused", 1)
	advance(10) // 0.2s of actual supplied audio must be discarded while paused.
	input <- []byte("resume")
	await("resumed", 1)
	advance(15)
	await("level", 3) // The real level timer remains covered; it does not drive samples.
	input <- []byte("stop")
	var got result
	select {
	case got = <-finished:
	case <-ctx.Done():
		t.Fatal(ctx.Err())
	}
	if got.err != nil {
		t.Fatal(got.err)
	}
	if kinds["started"] != 1 || kinds["paused"] != 1 || kinds["resumed"] != 1 {
		t.Fatalf("events: %v", kinds)
	}
	var v struct {
		Seconds float64 `json:"seconds"`
		Tracks  []struct {
			ID      string  `json:"id"`
			Path    string  `json:"path"`
			Seconds float64 `json:"seconds"`
		} `json:"tracks"`
	}
	if err := json.Unmarshal([]byte(mustJSON(got.value)), &v); err != nil {
		t.Fatal(err)
	}
	const recorded = .6 // exactly 30 unpaused packets, each 20ms.
	if math.Abs(v.Seconds-recorded) > .0005 || len(v.Tracks) != 2 {
		t.Fatalf("result: %s", mustJSON(got.value))
	}
	for _, tr := range v.Tracks {
		rate, ch, off, n, err := readWAV(tr.Path)
		if err != nil || rate != RecordRate || ch != 1 || off != 44 {
			t.Fatalf("%s: %d %d %d %v", tr.ID, rate, ch, off, err)
		}
		sec := float64(n) / 2 / RecordRate
		// Two boundary samples cover resampling's endpoint; reports round to 1ms.
		if math.Abs(sec-recorded) > 2.0/RecordRate || math.Abs(sec-tr.Seconds) > .0005+1.0/RecordRate {
			t.Fatalf("%s: %.6f s in the file, %.3f said", tr.ID, sec, tr.Seconds)
		}
		raw, _ := os.ReadFile(tr.Path)
		peak := 0
		for i := 44; i+1 < len(raw); i += 2 {
			if s := int(int16(binary.LittleEndian.Uint16(raw[i:]))); s > peak {
				peak = s
			}
		}
		if peak < 14000 || peak > 18000 {
			t.Fatalf("%s: peak %d", tr.ID, peak)
		}
	}
}

func TestRecordBadSource(t *testing.T) {
	env := testEnv(t)
	SetAudio(&fakeAudio{rates: map[string]int{"mic": 16000}})
	defer SetAudio(osAudio())
	js := &Jobs{Env: env}
	j, _ := js.Start("audio.record", json.RawMessage(`{"dir":"~/rec2","tracks":[{"id":"me","source":"mic"},{"id":"them","source":"app:nope"}]}`))
	b := wait(t, js, j.ID)
	if b.Error == nil || b.Error.Code != CodeInvalid || !strings.Contains(b.Error.Message, "them") {
		t.Fatalf("want invalid_argument about track them: %+v", b.Error)
	}
	if _, err := os.Stat(env.Home + "/rec2/me.wav"); err == nil {
		t.Fatal("the files of a recording that did not start are left")
	}
}

func TestResampler(t *testing.T) {
	for _, rate := range []int{48000, 44100, 8000, 16000} {
		r := resampler{to: 16000}
		n := 0
		for i := 0; i < 100; i++ {
			n += len(r.push(make([]float32, rate/100), rate))
		}
		if math.Abs(float64(n-16000)) > 2 {
			t.Fatalf("%d Hz: one second gave %d samples", rate, n)
		}
	}
	// down: a constant stays constant
	r := resampler{to: 16000}
	in := make([]float32, 4800)
	for i := range in {
		in[i] = 0.25
	}
	for _, v := range r.push(in, 48000) {
		if math.Abs(float64(v-0.25)) > 1e-6 {
			t.Fatal(v)
		}
	}
}

func mustJSON(v any) string { b, _ := json.Marshal(v); return string(b) }
