package console

import (
	"context"
	"encoding/binary"
	"encoding/json"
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
}

func (f *callPCMFixture) Start(string, VoiceEvents) error {
	f.mu.Lock()
	defer f.mu.Unlock()
	f.system++
	return nil
}
func (f *callPCMFixture) StartPCM(_ string, _ VoiceEvents, emit func([]byte)) error {
	f.mu.Lock()
	defer f.mu.Unlock()
	f.pcm++
	f.emit = emit
	return nil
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
	for _, choice := range []string{"", "auto", "system"} {
		if b.callAudio(VoiceConfig{InputRecognition: choice}) != native {
			t.Fatal("implicit cloud upload")
		}
	}
	a := b.callAudio(VoiceConfig{InputRecognition: "doubao"}).(*doubaoCallAudio)
	if a.key != "asr-key" {
		t.Fatal("wrong recognition key")
	}
	delete(b.Secrets.(*memKeys).m, voiceASRSecret)
	if b.callAudio(VoiceConfig{InputRecognition: "doubao"}).(*doubaoCallAudio).key != "tts-key" {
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

func TestCallASRStopsOnMidstreamErrorWithoutSystemReplay(t *testing.T) {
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
	native.send(make([]byte, 6400))
	if got := waitCallASR(t, ev.ended); got != "doubao-disconnected" {
		t.Fatal(got)
	}
	if native.system != 0 {
		t.Fatal("replayed speech through system recognizer")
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
