package console

import (
	"context"
	"encoding/binary"
	"encoding/json"
	"errors"
	"github.com/coder/websocket"
	"net/http"
	"net/http/httptest"
	"strings"
	"sync"
	"sync/atomic"
	"testing"
	"time"
)

type callPCMFixture struct {
	mu                 sync.Mutex
	emit               func([]byte)
	system, pcm, stops int
	started            chan struct{}
	pcmStart           func(context.Context) error
}

func (f *callPCMFixture) Start(string, VoiceEvents) error {
	f.mu.Lock()
	defer f.mu.Unlock()
	f.system++
	if f.started == nil {
		f.started = make(chan struct{})
	}
	if f.system == 1 {
		close(f.started)
	}
	return nil
}
func (f *callPCMFixture) StartPCM(ctx context.Context, _ string, _ VoiceEvents, emit func([]byte)) error {
	f.mu.Lock()
	f.pcm++
	f.emit = emit
	start := f.pcmStart
	f.mu.Unlock()
	if start != nil {
		return start(ctx)
	}
	return nil
}
func (f *callPCMFixture) systemSignal() <-chan struct{} {
	f.mu.Lock()
	defer f.mu.Unlock()
	if f.started == nil {
		f.started = make(chan struct{})
	}
	return f.started
}
func waitASRCapture(t *testing.T, a *doubaoCallAudio) {
	t.Helper()
	due := time.Now().Add(3 * time.Second)
	for !a.capture.Load() {
		if time.Now().After(due) {
			t.Fatal("capture did not resume")
		}
		time.Sleep(5 * time.Millisecond)
	}
}
func (f *callPCMFixture) Play([]byte, int) {}
func (f *callPCMFixture) Flush()           {}
func (f *callPCMFixture) Stop()            { f.mu.Lock(); defer f.mu.Unlock(); f.stops++ }
func (f *callPCMFixture) send(b []byte) {
	f.mu.Lock()
	emit := f.emit
	f.mu.Unlock()
	if emit != nil {
		emit(b)
	}
}

type callASREvents struct {
	heard   chan string
	ended   chan string
	notices chan string
}

func (e *callASREvents) Heard(s string, final bool) {
	if final {
		s += "!"
	}
	e.heard <- s
}
func (e *callASREvents) Ended(s string)             { e.ended <- s }
func (e *callASREvents) Played()                    {}
func (e *callASREvents) Hints() []string            { return []string{"myco"} }
func (e *callASREvents) RecognitionNotice(s string) { e.notices <- s }
func newCallASREvents() *callASREvents {
	return &callASREvents{make(chan string, 16), make(chan string, 4), make(chan string, 4)}
}
func waitCallASR(t *testing.T, ch <-chan string) string {
	t.Helper()
	select {
	case s := <-ch:
		return s
	case <-time.After(3 * time.Second):
		t.Fatal("no recognition event")
		return ""
	}
}

func TestCallASRRequiresExplicitChoiceAndKeepsKeyPriority(t *testing.T) {
	native := &callPCMFixture{}
	b := &Backend{Voice: native, Secrets: &memKeys{m: map[string]string{ttsSecret("doubao"): "tts-key", voiceASRSecret: "asr-key"}}}
	for _, choice := range []string{"", "auto", "system", "doubao"} {
		if b.callAudio(VoiceConfig{InputRecognition: choice}) != native {
			t.Fatal("implicit cloud upload")
		}
	}
	a := b.callAudio(VoiceConfig{CallRecognition: "doubao"}).(*doubaoCallAudio)
	if a.key != "asr-key" {
		t.Fatal("wrong recognition key")
	}
	delete(b.Secrets.(*memKeys).m, voiceASRSecret)
	if b.callAudio(VoiceConfig{CallRecognition: "doubao"}).(*doubaoCallAudio).key != "tts-key" {
		t.Fatal("synthesis key fallback missing")
	}
}
func TestCallASRFallsBackBeforeMicrophoneOnStartupFailure(t *testing.T) {
	for _, key := range []string{"", "test-key"} {
		t.Run(key, func(t *testing.T) {
			native := &callPCMFixture{}
			ev := newCallASREvents()
			a := &doubaoCallAudio{native: native, key: key, dial: func(context.Context, string, []string, func(*doubaoResult, bool)) (*doubaoStream, error) {
				return nil, context.DeadlineExceeded
			}}
			if e := a.Start("zh-CN", ev); e != nil {
				t.Fatal(e)
			}
			defer a.Stop()
			if native.system != 1 || native.pcm != 0 {
				t.Fatal("two microphones or no fallback")
			}
			if !strings.HasPrefix(waitCallASR(t, ev.notices), "doubao-") {
				t.Fatal("no fallback notice")
			}
		})
	}
}

func TestCallASRUsesCallPCMAndMuteDiscardsOldGeneration(t *testing.T) {
	var audio atomic.Int64
	connections := make(chan struct{}, 8)
	closed := make(chan struct{}, 8)
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.Header.Get("X-Api-Key") != "call-test-key" {
			t.Error("wrong key")
		}
		c, e := websocket.Accept(w, r, nil)
		if e != nil {
			return
		}
		defer c.CloseNow()
		defer func() { closed <- struct{}{} }()
		first := true
		for {
			_, f, e := c.Read(r.Context())
			if e != nil {
				return
			}
			if len(f) < 8 {
				t.Error("short audio frame")
				return
			}
			if f[1]>>4 == dbFullRequest {
				var req struct {
					Audio   struct{ Rate int }
					Request struct{ Corpus struct{ Context string } }
				}
				_ = json.Unmarshal(f[8:], &req)
				if req.Audio.Rate != 16000 || !strings.Contains(req.Request.Corpus.Context, "myco") {
					t.Error("format/hints missing")
				}
				continue
			}
			if f[1]>>4 != dbAudioOnly {
				continue
			}
			n := int(binary.BigEndian.Uint32(f[4:]))
			if n != len(f)-8 || n > 6400 {
				t.Error("bad framing")
			}
			text := ""
			if !first {
				audio.Add(int64(n))
				text = "current words"
			}
			payload, _ := json.Marshal(map[string]any{"result": map[string]any{"text": text, "utterances": []any{map[string]any{"text": text, "start_time": 10, "end_time": 100, "definite": true}}}})
			_ = c.Write(r.Context(), websocket.MessageBinary, dbFrame(dbFullResponse, 0, dbJSON, payload))
			if first {
				first = false
				connections <- struct{}{}
			}
		}
	}))
	defer srv.Close()
	withDoubaoURLs(t, "", "ws"+strings.TrimPrefix(srv.URL, "http"))
	native := &callPCMFixture{}
	ev := newCallASREvents()
	a := &doubaoCallAudio{native: native, key: "call-test-key"}
	if e := a.Start("en", ev); e != nil {
		t.Fatal(e)
	}
	defer a.Stop()
	<-connections
	if native.pcm != 1 || native.system != 0 {
		t.Fatal("did not use the existing call microphone")
	}
	waitASRCapture(t, a)
	native.send(make([]byte, 6400))
	if got := waitCallASR(t, ev.heard); got != "current words!" {
		t.Fatal(got)
	}
	a.SetMuted(true)
	select {
	case <-closed:
	case <-time.After(time.Second):
		t.Fatal("mute left recognition open")
	}
	before := audio.Load()
	native.send(make([]byte, 6400))
	// Reopening proves silence while muted was discarded, not held for upload.
	a.SetMuted(false)
	select {
	case <-connections:
	case <-time.After(3 * time.Second):
		t.Fatal("unmute did not reopen")
	}
	if audio.Load() != before {
		t.Fatal("muted audio uploaded")
	}
	waitASRCapture(t, a)
	native.send(make([]byte, 6400))
	if got := waitCallASR(t, ev.heard); got != "current words!" {
		t.Fatal(got)
	}
	a.Stop()
	select {
	case <-closed:
	case <-time.After(time.Second):
		t.Fatal("hangup left a socket open")
	}
	select {
	case err := <-ev.ended:
		t.Fatal("mute/hangup became failure", err)
	default:
	}
}

func TestCallASRUtteranceBoundariesDoNotReplayHistory(t *testing.T) {
	var u callUtterances
	var got []string
	hear := func(s string, f bool) {
		if f {
			s += "!"
		}
		got = append(got, s)
	}
	parse := func(raw string, last bool) {
		var r doubaoResult
		if e := json.Unmarshal([]byte(raw), &r); e != nil {
			t.Fatal(e)
		}
		u.update(&r, last, hear)
	}
	parse(`{"text":"first","utterances":[{"text":"first","start_time":0,"end_time":100,"definite":false}]}`, false)
	parse(`{"text":"first","utterances":[{"text":"first","start_time":0,"end_time":100,"definite":true}]}`, false)
	parse(`{"text":"first second","utterances":[{"text":"first","start_time":0,"end_time":100,"definite":true},{"text":"second","start_time":200,"end_time":300,"definite":true}]}`, false)
	parse(`{"text":"first second"}`, true)
	u.update(nil, true, hear)
	if strings.Join(got, "|") != "first|first!|second!" {
		t.Fatal(got)
	}
}

func TestCallASRQueuedResultCannotCrossMuteGeneration(t *testing.T) {
	c := &voiceCall{in: make(chan func(), 1), ctx: context.Background()}
	var current atomic.Bool
	current.Store(true)
	c.HeardWhen("old transcript", true, current.Load)
	current.Store(false)
	// If the stale callback runs heard it dereferences the absent voice state.
	(<-c.in)()
}

func TestCallASRFallsBackOnMidstreamErrorWithoutSystemReplay(t *testing.T) {
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		c, e := websocket.Accept(w, r, nil)
		if e != nil {
			return
		}
		defer c.CloseNow()
		ctx := r.Context()
		_, _, e = c.Read(ctx)
		if e != nil {
			return
		}
		_, _, e = c.Read(ctx)
		if e != nil {
			return
		}
		payload := []byte(`{"result":{"text":""}}`)
		if c.Write(ctx, websocket.MessageBinary, dbFrame(dbFullResponse, 0, dbJSON, payload)) != nil {
			return
		}
		_, _, e = c.Read(ctx)
		if e != nil {
			return
		}
		msg := []byte("service failed")
		frame := dbHeader(dbError, 0, dbJSON)
		frame = binary.BigEndian.AppendUint32(frame, 55000031)
		frame = binary.BigEndian.AppendUint32(frame, uint32(len(msg)))
		_ = c.Write(ctx, websocket.MessageBinary, append(frame, msg...))
		_ = c.Close(websocket.StatusNormalClosure, "")
	}))
	defer srv.Close()
	withDoubaoURLs(t, "", "ws"+strings.TrimPrefix(srv.URL, "http"))
	native := &callPCMFixture{}
	ev := newCallASREvents()
	a := &doubaoCallAudio{native: native, key: "call-test-key"}
	if e := a.Start("en", ev); e != nil {
		t.Fatal(e)
	}
	defer a.Stop()
	waitASRCapture(t, a)
	ready := native.systemSignal()
	native.send(make([]byte, 6400))
	if got := waitCallASR(t, ev.notices); got != "doubao-unavailable" {
		t.Fatal(got)
	}
	select {
	case <-ready:
	case <-time.After(time.Second):
		t.Fatal("fallback did not start")
	}
	native.mu.Lock()
	started := native.system
	native.mu.Unlock()
	if started != 1 {
		t.Fatal("system fallback did not start")
	}
}

type heldASREvent struct {
	text    string
	current func() bool
}
type heldASREvents struct {
	*callASREvents
	pending chan heldASREvent
}

func (e *heldASREvents) HeardWhen(text string, final bool, current func() bool) {
	if final {
		e.pending <- heldASREvent{text, current}
	}
}
func TestCallASRNormalReconnectKeepsFinalResult(t *testing.T) {
	var connections atomic.Int64
	reopened := make(chan struct{}, 1)
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		c, e := websocket.Accept(w, r, nil)
		if e != nil {
			return
		}
		defer c.CloseNow()
		index := connections.Add(1)
		ctx := r.Context()
		_, _, e = c.Read(ctx)
		if e != nil {
			return
		}
		_, _, e = c.Read(ctx)
		if e != nil {
			return
		}
		_ = c.Write(ctx, websocket.MessageBinary, dbFrame(dbFullResponse, 0, dbJSON, []byte(`{"result":{"text":""}}`)))
		if index > 1 {
			reopened <- struct{}{}
			_, _, _ = c.Read(ctx)
			return
		}
		_, _, e = c.Read(ctx)
		if e != nil {
			return
		}
		_ = c.Write(ctx, websocket.MessageBinary, dbFrame(dbFullResponse, dbFlagLast, dbJSON, []byte(`{"result":{"text":"final words","utterances":[{"text":"final words","start_time":1,"end_time":100,"definite":true}]}}`)))
		_ = c.Close(websocket.StatusNormalClosure, "")
	}))
	defer srv.Close()
	withDoubaoURLs(t, "", "ws"+strings.TrimPrefix(srv.URL, "http"))
	native := &callPCMFixture{}
	ev := &heldASREvents{newCallASREvents(), make(chan heldASREvent, 4)}
	a := &doubaoCallAudio{native: native, key: "call-test-key"}
	if e := a.Start("en", ev); e != nil {
		t.Fatal(e)
	}
	defer a.Stop()
	native.send(make([]byte, 6400))
	select {
	case <-reopened:
	case <-time.After(3 * time.Second):
		t.Fatal("normal idle end did not reconnect")
	}
	select {
	case result := <-ev.pending:
		if result.text != "final words" || !result.current() {
			t.Fatal("reconnect discarded final result")
		}
	case <-time.After(time.Second):
		t.Fatal("final result lost")
	}
	if native.pcm != 1 {
		t.Fatal("reconnect reopened microphone")
	}
}
func TestCallASRWithoutBoundariesWaitsForFinal(t *testing.T) {
	var u callUtterances
	var got []string
	hear := func(s string, _ bool) { got = append(got, s) }
	u.update(&doubaoResult{Text: "one"}, false, hear)
	u.update(&doubaoResult{Text: "one two"}, false, hear)
	if len(got) != 0 {
		t.Fatal("invented utterance boundary")
	}
	u.update(nil, true, hear)
	u.update(nil, true, hear)
	if strings.Join(got, "|") != "one two" {
		t.Fatal(got)
	}
}

func (f *callPCMFixture) UseSystemRecognition(_ context.Context, lang string, ev VoiceEvents) error {
	return f.Start(lang, ev)
}
func TestCallASRPCMStartupFailureIsConfirmedBeforeFallback(t *testing.T) {
	began := make(chan struct{})
	ready := make(chan error, 1)
	native := &callPCMFixture{pcmStart: func(ctx context.Context) error {
		close(began)
		select {
		case e := <-ready:
			return e
		case <-ctx.Done():
			return ctx.Err()
		}
	}}
	ev := newCallASREvents()
	a := &doubaoCallAudio{native: native, key: "call-test-key"}
	srv := callASRIdleServer(t)
	defer srv.Close()
	withDoubaoURLs(t, "", "ws"+strings.TrimPrefix(srv.URL, "http"))
	done := make(chan error, 1)
	go func() { done <- a.Start("en", ev) }()
	<-began
	select {
	case <-done:
		t.Fatal("PCM startup returned before native confirmation")
	default:
	}
	ready <- errors.New("echo cancellation unavailable")
	if e := <-done; e != nil {
		t.Fatal(e)
	}
	defer a.Stop()
	if waitCallASR(t, ev.notices) != "doubao-unavailable" {
		t.Fatal("fallback missing")
	}
	native.mu.Lock()
	system, pcm := native.system, native.pcm
	native.mu.Unlock()
	if system != 1 || pcm != 1 {
		t.Fatal("native failure did not switch recognizer")
	}
	select {
	case <-ev.ended:
		t.Fatal("startup failure ended the call before fallback")
	default:
	}
}
func callASRIdleServer(t *testing.T) *httptest.Server {
	t.Helper()
	var connections atomic.Int32
	return httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		c, e := websocket.Accept(w, r, nil)
		if e != nil {
			return
		}
		defer c.CloseNow()
		id := connections.Add(1)
		ctx := r.Context()
		_, _, e = c.Read(ctx)
		if e != nil {
			return
		}
		_, _, e = c.Read(ctx)
		if e != nil {
			return
		}
		_ = c.Write(ctx, websocket.MessageBinary, dbFrame(dbFullResponse, 0, dbJSON, []byte(`{"result":{"text":""}}`)))
		_, _, e = c.Read(ctx)
		if e != nil {
			return
		}
		flags := byte(0)
		text := "fresh"
		if id == 1 {
			flags = dbFlagLast
			text = "done"
		}
		payload, _ := json.Marshal(map[string]any{"result": map[string]any{"text": text, "utterances": []any{map[string]any{"text": text, "start_time": 1, "end_time": 100, "definite": true}}}})
		_ = c.Write(ctx, websocket.MessageBinary, dbFrame(dbFullResponse, flags, dbJSON, payload))
		if flags != 0 {
			_ = c.Close(websocket.StatusNormalClosure, "")
			return
		}
		_, _, _ = c.Read(ctx)
	}))
}
func TestCallASRSlowReconnectDropsAudioInsteadOfOverflow(t *testing.T) {
	srv := callASRIdleServer(t)
	defer srv.Close()
	withDoubaoURLs(t, "", "ws"+strings.TrimPrefix(srv.URL, "http"))
	opening := make(chan struct{})
	release := make(chan struct{})
	var calls atomic.Int32
	native := &callPCMFixture{}
	ev := newCallASREvents()
	a := &doubaoCallAudio{native: native, key: "call-test-key"}
	a.dial = func(ctx context.Context, key string, h []string, result func(*doubaoResult, bool)) (*doubaoStream, error) {
		if calls.Add(1) == 2 {
			close(opening)
			select {
			case <-release:
			case <-ctx.Done():
				return nil, ctx.Err()
			}
		}
		return dialDoubaoStreamResults(ctx, key, h, nil, result)
	}
	if e := a.Start("en", ev); e != nil {
		t.Fatal(e)
	}
	defer a.Stop()
	native.send(make([]byte, 6400))
	if waitCallASR(t, ev.heard) != "done!" {
		t.Fatal("first result missing")
	}
	select {
	case <-opening:
	case <-time.After(3 * time.Second):
		t.Fatal("reconnect missing")
	}
	// More than twelve seconds of PCM during a blocked dial must not queue.
	for i := 0; i < 64; i++ {
		native.send(make([]byte, 6400))
	}
	if len(a.chunks) != 0 || len(a.overflow) != 0 {
		t.Fatal("reconnect retained microphone backlog")
	}
	close(release)
	waitASRCapture(t, a)
	native.send(make([]byte, 6400))
	if waitCallASR(t, ev.heard) != "fresh!" {
		t.Fatal("recognition did not recover")
	}
	select {
	case e := <-ev.ended:
		t.Fatal("reconnect ended call", e)
	case n := <-ev.notices:
		t.Fatal("successful reconnect fell back", n)
	default:
	}
}
func TestCallASRFailedReconnectSwitchesWithoutRestartingAudio(t *testing.T) {
	srv := callASRIdleServer(t)
	defer srv.Close()
	withDoubaoURLs(t, "", "ws"+strings.TrimPrefix(srv.URL, "http"))
	var calls atomic.Int32
	native := &callPCMFixture{}
	ready := native.systemSignal()
	ev := newCallASREvents()
	a := &doubaoCallAudio{native: native, key: "call-test-key"}
	a.dial = func(ctx context.Context, key string, h []string, result func(*doubaoResult, bool)) (*doubaoStream, error) {
		if calls.Add(1) == 2 {
			return nil, context.DeadlineExceeded
		}
		return dialDoubaoStreamResults(ctx, key, h, nil, result)
	}
	if e := a.Start("en", ev); e != nil {
		t.Fatal(e)
	}
	defer a.Stop()
	native.send(make([]byte, 6400))
	if waitCallASR(t, ev.notices) != "doubao-unavailable" {
		t.Fatal("no fallback notice")
	}
	select {
	case <-ready:
	case <-time.After(time.Second):
		t.Fatal("system recognition not started")
	}
	native.mu.Lock()
	stops, pcm := native.stops, native.pcm
	native.mu.Unlock()
	if stops != 0 || pcm != 1 {
		t.Fatal("fallback restarted microphone/player")
	}
	select {
	case <-ev.ended:
		t.Fatal("reconnect failure ended call")
	default:
	}
}

func TestCallRecognitionChoiceIsLocalAndPreservedWhenOmitted(t *testing.T) {
	native := &callPCMFixture{}
	b := &Backend{Voice: native, Secrets: &memKeys{m: map[string]string{}}}
	if e := b.voiceState().save(VoiceConfig{InputRecognition: "doubao"}); e != nil {
		t.Fatal(e)
	}
	if b.voiceState().config().CallRecognition != "system" || b.callAudio(b.voiceState().config()) != native {
		t.Fatal("upgrade silently enabled call upload")
	}
	if e := b.voiceState().save(VoiceConfig{InputRecognition: "system", CallRecognition: "doubao"}); e != nil {
		t.Fatal(e)
	}
	r := httptest.NewRequest(http.MethodPut, "/app/voice/config", strings.NewReader(`{"tts_provider":"doubao","share":false}`))
	w := httptest.NewRecorder()
	b.putVoiceConfig(w, r)
	if w.Code != 200 || b.voiceState().stored().CallRecognition != "doubao" {
		t.Fatal("older settings writer changed call consent", w.Code)
	}
}
