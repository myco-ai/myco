package console

import (
	"bytes"
	"context"
	"encoding/hex"
	"encoding/json"
	"fmt"
	"io"
	"net/http"
	"net/http/httptest"
	"strings"
	"sync"
	"testing"
	"time"
)

func TestHTTPSpeechProviders(t *testing.T) {
	for _, provider := range []string{"openai", "minimax"} {
		t.Run(provider, func(t *testing.T) {
			pcm := []byte{0, 0, 1, 0, 255, 127}
			srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
				if r.Method != "POST" || r.Header.Get("Authorization") != "Bearer private-test-key" || r.Header.Get("Content-Type") != "application/json" {
					t.Error("invalid request method/auth/content type")
				}
				var in map[string]any
				if json.NewDecoder(r.Body).Decode(&in) != nil {
					t.Error("invalid body")
					return
				}
				if provider == "openai" {
					if in["input"] != "Hello" || in["voice"] != "alloy" || in["model"] != "tts-1" || in["response_format"] != "pcm" || in["speed"] != 1.25 {
						t.Errorf("request: %#v", in)
					}
					w.Header().Set("Content-Type", "audio/pcm")
					w.Write(pcm)
				} else {
					if in["text"] != "Hello" || in["model"] != "speech-02-hd" || in["stream"] != false {
						t.Errorf("request: %#v", in)
					}
					voice := in["voice_setting"].(map[string]any)
					audio := in["audio_setting"].(map[string]any)
					if voice["voice_id"] != "alloy" || voice["speed"] != 1.25 || audio["format"] != "wav" || audio["sample_rate"] != float64(24000) || audio["channel"] != float64(1) {
						t.Errorf("settings: %#v", in)
					}
					json.NewEncoder(w).Encode(map[string]any{"data": map[string]string{"audio": hex.EncodeToString(wavPCM16(pcm, 24000))}, "base_resp": map[string]int{"status_code": 0}})
				}
			}))
			defer srv.Close()
			model := "tts-1"
			if provider == "minimax" {
				model = "speech-02-hd"
			}
			s := &httpTTS{provider: provider, key: "private-test-key", speaker: "alloy", model: model, rate: 25, endpoint: srv.URL, http: srv.Client()}
			called := false
			if err := s.Speak(context.Background(), "Hello", func(b []byte, rate int) {
				called = true
				if !bytes.Equal(b, pcm) || rate != 24000 {
					t.Error("decoded audio differs")
				}
			}); err != nil {
				t.Fatal(err)
			}
			if !called {
				t.Fatal("no audio")
			}
		})
	}
}

func TestHTTPSpeechErrorsAreSanitized(t *testing.T) {
	cases := []struct {
		provider      string
		code          int
		body, content string
	}{
		{"openai", 401, `private-test-key rejected`, "text/plain"},
		{"minimax", 429, `private-test-key quota`, "text/plain"},
		{"minimax", 200, `{"base_resp":{"status_code":1004,"status_msg":"private-test-key"}}`, "application/json"},
		{"minimax", 200, `{"base_resp":{"status_code":0},"data":{"audio":"private-test-key"}}`, "application/json"},
		{"minimax", 200, `{"base_resp":{"status_code":0},"data":{"audio":"0000"}}`, "application/json"},
		{"minimax", 200, `{}`, "application/json"},
		{"openai", 200, `{"error":"private-test-key"}`, "application/json"},
		{"openai", 200, `{"error":"private-test-key"}`, "Application/JSON"},
		{"openai", 200, "a", "audio/pcm"},
		{"openai", 200, "", "audio/pcm"},
	}
	for i, c := range cases {
		t.Run(fmt.Sprint(i), func(t *testing.T) {
			srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
				w.Header().Set("Content-Type", c.content)
				w.WriteHeader(c.code)
				fmt.Fprint(w, c.body)
			}))
			defer srv.Close()
			s := &httpTTS{provider: c.provider, key: "private-test-key", endpoint: srv.URL, http: srv.Client()}
			err := s.Speak(context.Background(), "hi", func([]byte, int) { t.Error("invalid audio played") })
			if err == nil || strings.Contains(err.Error(), "private-test-key") {
				t.Fatalf("unsafe or missing error: %v", err)
			}
		})
	}
	ctx, cancel := context.WithCancel(context.Background())
	cancel()
	err := (&httpTTS{provider: "openai", endpoint: "http://127.0.0.1:1"}).Speak(ctx, "hi", func([]byte, int) {})
	if err != context.Canceled {
		t.Fatalf("cancel: %v", err)
	}
}

func TestSpeechWAVChunks(t *testing.T) {
	pcm := []byte{1, 0, 2, 0}
	wav := wavPCM16(pcm, 24000)
	// Insert an ancillary chunk and update the RIFF length.
	with := append(append(append([]byte{}, wav[:12]...), []byte("JUNK\x02\x00\x00\x00xx")...), wav[12:]...)
	with[4] += 10
	b, rate, err := speechWAV(with)
	if err != nil || rate != 24000 || !bytes.Equal(b, pcm) {
		t.Fatalf("ancillary chunk: %v", err)
	}
	for _, bad := range [][]byte{wav[:20], wavPCM16(pcm, 16000), wavPCM16([]byte{1}, 24000)} {
		if _, _, err := speechWAV(bad); err == nil {
			t.Fatal("accepted invalid WAV")
		}
	}
}

func TestSpeechRegistryAndSettings(t *testing.T) {
	if len(ttsProviders) != 3 {
		t.Fatal("missing providers")
	}
	for _, p := range ttsProviders {
		if p.DefaultSpeaker == "" || len(p.Voices) == 0 || p.Help == "" || p.HelpEn == "" {
			t.Fatalf("incomplete provider %s", p.ID)
		}
		c := VoiceConfig{TTSProvider: p.ID, TTSSpeaker: p.DefaultSpeaker, TTSRegion: "international"}
		if p.ID != "doubao" {
			s := p.speech("test", c).(*httpTTS)
			if s.speaker != p.DefaultSpeaker || s.region != c.TTSRegion && p.ID == "minimax" {
				t.Fatal("factory lost config")
			}
		}
	}
	if ttsSecret("openai") == ttsSecret("minimax") || ttsSecret("doubao") == ttsSecret("minimax") {
		t.Fatal("keys not isolated")
	}
	for _, c := range []VoiceConfig{{TTSProvider: "openai", TTSModel: "oops"}, {TTSProvider: "minimax", TTSRegion: "oops"}, {TTSProvider: "minimax", TTSModel: "oops"}} {
		if validateSpeechConfig(c) == nil {
			t.Fatal("invalid config accepted")
		}
	}
}

func TestSpeechPreviewUsesSelectedProviderAndKeychain(t *testing.T) {
	keys := &memKeys{m: map[string]string{}}
	b := &Backend{Store: NewStore(t.TempDir() + "/hubs.json"), Secrets: keys}
	request := httptestServer(t, b)
	for _, id := range []string{"minimax", "openai"} {
		p := ttsProviderOf(id)
		factory := p.speech
		t.Cleanup(func() { p.speech = factory })
		upstream := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
			if r.Header.Get("Authorization") != "Bearer "+id+"-test-key" {
				t.Error("wrong provider key")
			}
			if id == "minimax" {
				fmt.Fprintf(w, `{"base_resp":{"status_code":0},"data":{"audio":%q}}`, hex.EncodeToString(wavPCM16([]byte{1, 0, 2, 0}, 24000)))
			} else {
				w.Header().Set("Content-Type", "audio/pcm")
				w.Write([]byte{1, 0, 2, 0})
			}
		}))
		defer upstream.Close()
		p.speech = func(key string, c VoiceConfig) voiceSpeech {
			s := factory(key, c).(*httpTTS)
			s.endpoint = upstream.URL
			s.http = upstream.Client()
			return s
		}
		model := "tts-1"
		if id == "minimax" {
			model = "speech-02-hd"
		}
		code, body := request("PUT", "/app/voice/config", fmt.Sprintf(`{"tts_provider":%q,"tts_model":%q,"tts_region":"international","tts_key":%q,"share":false}`, id, model, id+"-test-key"))
		if code != 200 || strings.Contains(body, id+"-test-key") {
			t.Fatalf("save: %d %s", code, body)
		}
		c := b.voiceState().config()
		if c.TTSModel != model || c.TTSRegion != "international" {
			t.Fatal("model/region lost")
		}
		doc := b.voiceDoc()
		if doc.TTSModel != model || doc.TTSRegion != "international" {
			t.Fatal("sync lost choices")
		}
		code, body = request("POST", "/app/voice/preview", fmt.Sprintf(`{"tts_provider":%q,"tts_model":%q,"tts_region":"international"}`, id, model))
		if code != 200 || !strings.HasPrefix(body, "RIFF") {
			t.Fatalf("preview: %d %s", code, body)
		}
	}
	if keys.m[ttsSecret("minimax")] != "minimax-test-key" || keys.m[ttsSecret("openai")] != "openai-test-key" {
		t.Fatal("provider key overwritten")
	}
}

type speechTransport func(*http.Request) (*http.Response, error)

func (f speechTransport) RoundTrip(r *http.Request) (*http.Response, error) { return f(r) }
func TestSpeechProviderRoutesAndDefaults(t *testing.T) {
	for _, c := range []struct{ id, region, host, path, model string }{{"minimax", "mainland", "api.minimax.cn", "/v1/t2a_v2", "speech-02-turbo"}, {"minimax", "international", "api.minimax.io", "/v1/t2a_v2", "speech-02-turbo"}, {"openai", "", "api.openai.com", "/v1/audio/speech", "gpt-4o-mini-tts"}} {
		t.Run(c.id+c.region, func(t *testing.T) {
			s := ttsProviderOf(c.id).speech("test-key", VoiceConfig{TTSSpeaker: "test-voice", TTSRegion: c.region}).(*httpTTS)
			s.http = &http.Client{Transport: speechTransport(func(r *http.Request) (*http.Response, error) {
				if r.URL.Scheme != "https" || r.URL.Host != c.host || r.URL.Path != c.path || r.URL.RawQuery != "" {
					t.Errorf("wrong endpoint %s", r.URL)
				}
				var in map[string]any
				json.NewDecoder(r.Body).Decode(&in)
				if in["model"] != c.model {
					t.Error("wrong default model")
				}
				return &http.Response{StatusCode: 401, Body: io.NopCloser(strings.NewReader("test-key")), Header: http.Header{}}, nil
			})}
			if err := s.Speak(context.Background(), "hi", func([]byte, int) {}); err == nil || strings.Contains(err.Error(), "test-key") {
				t.Fatal("HTTP auth failure not sanitized")
			}
		})
	}
}

func TestOpenAISpeechStreamsBeforeResponseCompletes(t *testing.T) {
	played := make(chan struct{})
	var once sync.Once
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Content-Type", "audio/pcm")
		_, _ = w.Write(make([]byte, 481))
		w.(http.Flusher).Flush()
		select {
		case <-played:
		case <-r.Context().Done():
			return
		case <-time.After(2 * time.Second):
			t.Error("waited for the whole audio response")
			return
		}
		_, _ = w.Write([]byte{0})
	}))
	defer srv.Close()
	s := &httpTTS{provider: "openai", key: "test-key", speaker: "alloy", endpoint: srv.URL}
	total := 0
	err := s.Speak(context.Background(), "stream this", func(pcm []byte, rate int) {
		if len(pcm)%2 != 0 || rate != 24000 {
			t.Error("incomplete PCM sample")
		}
		total += len(pcm)
		once.Do(func() { close(played) })
	})
	if err != nil || total != 482 {
		t.Fatalf("total=%d err=%v", total, err)
	}
}
