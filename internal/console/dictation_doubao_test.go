package console

import (
	"context"
	"encoding/binary"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"strings"
	"sync/atomic"
	"testing"
	"time"

	"github.com/coder/websocket"
)

func dbTestError(code uint32, msg string) []byte {
	b := dbHeader(dbError, 0, dbJSON)
	b = binary.BigEndian.AppendUint32(b, code)
	b = binary.BigEndian.AppendUint32(b, uint32(len(msg)))
	return append(b, msg...)
}

func TestDictationDoubao(t *testing.T) {
	for _, mode := range []string{"final", "silence", "disabled", "disabled-after-upgrade", "connection-failed", "mid-error"} {
		t.Run(mode, func(t *testing.T) {
			var captured, stopped, native atomic.Int32
			requestSeen := make(chan string, 1)
			srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
				if r.Header.Get("X-Api-Key") != testDoubaoKey {
					t.Error("stream must use the separate recognition key")
				}
				if mode == "connection-failed" {
					http.Error(w, "unavailable", 503)
					return
				}
				if mode == "disabled" {
					http.Error(w, "requested resource not granted", 403)
					return
				}
				c, err := websocket.Accept(w, r, nil)
				if err != nil {
					return
				}
				// The close handshake drains queued probe/audio frames; an abrupt
				// close with unread data can reset the socket and lose our reply.
				defer c.Close(websocket.StatusNormalClosure, "test service finished")
				ctx := r.Context()
				_, first, err := c.Read(ctx)
				if err != nil {
					return
				}
				requestSeen <- string(first[8:])
				if mode == "disabled-after-upgrade" {
					_ = c.Write(ctx, websocket.MessageBinary, dbTestError(45000030, "requested resource not granted "+testDoubaoKey))
					return
				}
				if _, _, err = c.Read(ctx); err != nil {
					return
				} // silent startup probe
				if mode == "silence" {
					_ = c.Write(ctx, websocket.MessageBinary, dbTestError(doubaoSilence, "silence"))
					return
				}
				answer := func(text string, last bool) {
					flags := byte(0)
					if last {
						flags = dbFlagLast
					}
					payload, _ := json.Marshal(map[string]any{"result": map[string]string{"text": text}})
					_ = c.Write(ctx, websocket.MessageBinary, dbFrame(dbFullResponse, flags, dbJSON, payload))
				}
				answer("", false) // initial service acceptance
				if _, _, err = c.Read(ctx); err != nil {
					return
				} // actual microphone frame
				answer("让 Claude 看 PR", false)
				if mode == "mid-error" {
					_ = c.Write(ctx, websocket.MessageBinary, dbTestError(55000001, "server failed "+testDoubaoKey))
					return
				}
				for {
					_, frame, err := c.Read(ctx)
					if err != nil {
						return
					}
					if frame[1]&dbFlagLast != 0 {
						answer("让 Claude 看一下 PR。", true)
						return
					}
				}
			}))
			defer srv.Close()
			withDoubaoURLs(t, "", "ws"+strings.TrimPrefix(srv.URL, "http"))
			b := &Backend{Secrets: &memKeys{m: map[string]string{ttsSecret("doubao"): "synthesis-test-key", voiceASRSecret: testDoubaoKey}}}
			_ = b.voiceState().save(VoiceConfig{InputRecognition: "doubao"})
			b.CaptureSpeech = func(_ context.Context, emit func([]byte)) (func(), error) {
				captured.Add(1)
				emit(make([]byte, 6400))
				return func() { stopped.Add(1) }, nil
			}
			b.Listen = func(_ string, h *Hearing) (func(), error) {
				native.Add(1)
				h.Heard("系统的文字", true)
				h.End("")
				return func() {}, nil
			}
			h := newHearing()
			h.Hints = []string{"Claude", "myco"}
			stop, err := b.listenDictation(context.Background(), "zh-CN", h)
			if err != nil {
				t.Fatal(err)
			}
			defer stop()
			ctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
			defer cancel()
			seq := 0
			var st HearingState
			for {
				st = h.wait(ctx, seq, time.Second)
				seq = st.Seq
				if mode == "final" && st.Text != "" {
					stop()
				}
				if st.Done {
					break
				}
				if ctx.Err() != nil {
					t.Fatal("listening did not end")
				}
			}
			if strings.Contains(st.Error+st.Notice, testDoubaoKey) {
				t.Fatal("key leaked")
			}
			switch mode {
			case "disabled", "disabled-after-upgrade", "connection-failed":
				wantNotice := "doubao-service-disabled"
				if mode == "connection-failed" {
					wantNotice = "doubao-start-failed"
				}
				if native.Load() != 1 || captured.Load() != 0 || st.Notice != wantNotice || st.Text != "系统的文字" {
					t.Fatalf("fallback: %+v", st)
				}
			case "silence":
				if st.Text != "" || st.Error != "" || native.Load() != 0 {
					t.Fatalf("silence: %+v", st)
				}
			case "mid-error":
				if st.Text != "让 Claude 看 PR" || st.Error != "doubao-disconnected" || native.Load() != 0 {
					t.Fatalf("mid-stream: %+v", st)
				}
			case "final":
				if st.Text != "让 Claude 看一下 PR。" || !st.Final || st.Error != "" || native.Load() != 0 {
					t.Fatalf("final: %+v", st)
				}
			}
			if captured.Load() > 0 {
				deadline := time.Now().Add(time.Second)
				for stopped.Load() == 0 && time.Now().Before(deadline) {
					time.Sleep(time.Millisecond)
				}
				if stopped.Load() != 1 {
					t.Fatalf("capture not released: %d", stopped.Load())
				}
			}
			if mode != "disabled" && mode != "connection-failed" {
				if req := <-requestSeen; !strings.Contains(req, "Claude") || !strings.Contains(req, "16000") {
					t.Fatalf("hotwords or PCM missing: %s", req)
				}
			}
		})
	}
}

func TestDictationRecognitionSettingIsLocalAndPreserved(t *testing.T) {
	b := &Backend{Store: NewStore(t.TempDir() + "/hubs.json"), Secrets: &memKeys{m: map[string]string{}}}
	srv := httptestServer(t, b)
	if code, body := srv("PUT", "/app/voice/config", `{"input_recognition":"unknown"}`); code != 400 {
		t.Fatalf("invalid choice: %d %s", code, body)
	}
	if code, body := srv("PUT", "/app/voice/config", `{"input_recognition":"system"}`); code != 200 || !strings.Contains(body, `"input_recognition":"system"`) {
		t.Fatalf("save: %d %s", code, body)
	}
	if code, body := srv("PUT", "/app/voice/config", `{"words":["myco"]}`); code != 200 || !strings.Contains(body, `"input_recognition":"system"`) {
		t.Fatalf("older client: %d %s", code, body)
	}
	for _, choice := range []string{"", "auto"} {
		if code, _ := srv("PUT", "/app/voice/config", `{"input_recognition":"doubao"}`); code != 200 {
			t.Fatal("select doubao")
		}
		body, _ := json.Marshal(map[string]string{"input_recognition": choice})
		if code, response := srv("PUT", "/app/voice/config", string(body)); code != 200 || !strings.Contains(response, `"input_recognition":"system"`) {
			t.Fatalf("legacy or empty choice: %d %s", code, response)
		}
	}

	doc := b.voiceDoc()
	raw, _ := json.Marshal(doc)
	if strings.Contains(string(raw), "input_recognition") {
		t.Fatal("hardware-local choice leaked into hub sync")
	}
	if err := b.adoptVoice(doc); err != nil {
		t.Fatal(err)
	}
	if b.voiceState().config().InputRecognition != "system" {
		t.Fatal("sync replaced the local recognizer")
	}
}

func TestDictationRecognitionChoice(t *testing.T) {
	for _, choice := range []string{"", "auto", "doubao", "system"} {
		t.Run(choice, func(t *testing.T) {
			keys := &memKeys{m: map[string]string{}}
			if choice != "doubao" {
				keys.m[ttsSecret("doubao")] = testDoubaoKey
			}
			b := &Backend{Secrets: keys}
			_ = b.voiceState().save(VoiceConfig{InputRecognition: choice})
			b.CaptureSpeech = func(context.Context, func([]byte)) (func(), error) {
				t.Fatal("no key: must not capture")
				return nil, nil
			}
			b.Listen = func(_ string, h *Hearing) (func(), error) { h.End(""); return func() {}, nil }
			h := newHearing()
			if _, err := b.listenDictation(context.Background(), "zh-CN", h); err != nil {
				t.Fatal(err)
			}
			want := "doubao-no-key"
			if choice != "doubao" {
				want = ""
			}
			if st := h.wait(context.Background(), 0, 0); st.Notice != want {
				t.Fatalf("notice: %+v", st)
			}
		})
	}
}

func TestDictationCancelledDuringServiceStartupDoesNotOpenMicrophone(t *testing.T) {
	started := make(chan struct{})
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		c, err := websocket.Accept(w, r, nil)
		if err != nil {
			return
		}
		defer c.CloseNow()
		if _, _, err := c.Read(r.Context()); err != nil {
			return
		}
		if _, _, err := c.Read(r.Context()); err != nil {
			return
		}
		close(started)
		_, _, _ = c.Read(r.Context())
	}))
	defer srv.Close()
	withDoubaoURLs(t, "", "ws"+strings.TrimPrefix(srv.URL, "http"))
	b := &Backend{Secrets: &memKeys{m: map[string]string{ttsSecret("doubao"): "synthesis-test-key", voiceASRSecret: testDoubaoKey}}}
	_ = b.voiceState().save(VoiceConfig{InputRecognition: "doubao"})
	b.CaptureSpeech = func(context.Context, func([]byte)) (func(), error) {
		t.Error("cancelled startup opened the microphone")
		return func() {}, nil
	}
	b.Listen = func(string, *Hearing) (func(), error) {
		t.Error("cancelled startup fell back to Apple")
		return func() {}, nil
	}
	ctx, cancel := context.WithTimeout(context.Background(), 3*time.Second)
	defer cancel()
	result := make(chan error, 1)
	go func() { _, err := b.listenDictation(ctx, "zh-CN", newHearing()); result <- err }()
	select {
	case <-started:
	case <-ctx.Done():
		t.Fatal("service startup did not arrive")
	}
	cancel()
	select {
	case err := <-result:
		if err == nil {
			t.Fatal("cancelled startup succeeded")
		}
	case <-time.After(time.Second):
		t.Fatal("cancelled startup did not release the stream")
	}
}
