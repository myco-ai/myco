package console

import (
	"context"
	"encoding/json"
	"errors"
	"math"
	"net/http"
	"os"
	"path/filepath"
	"strconv"
	"strings"
	"sync"
	"time"
	"unicode/utf8"

	"github.com/myco-ai/myco/internal/api"
	"github.com/myco-ai/myco/internal/client"
)

// Talking with an agent by voice, in the person's
// chat with it: the App hears the person (speech recognition), a fast text
// model reads the chat and talks with them as the agent itself (in the
// first person: the voice and the agent are one), taking on what they want
// done as they would type it (a new task, or an addition to the one at
// work), and answers out loud (Doubao speech synthesis), all streaming. It
// stops talking as soon as the person speaks, and tells them, in a pause,
// when the agent has answered or is asking something.
//
// The microphone and the speaker are the platform's (VoiceAudio, the Mac
// app's: one audio engine with the system's voice processing, so its own
// voice is not heard as the person's and background noise is held down).
//
//	GET  /app/voice                 {available, ready, config, has_llm_key, has_tts_key, tts_providers, share, sync, session}
//	PUT  /app/voice/config          {llm_base_url, llm_model, llm_key?, tts_provider, tts_speaker, words?, tts_key?, share?, clear_*}
//	POST /app/voice/preview         {tts_provider, tts_speaker, tts_rate, tts_key?, lang?}  a line in that voice (audio/wav)
//	POST /app/voice/sync            looks at the hubs for newer settings, then answers as GET
//	POST /app/voice/start           {hub_id, agent, peer?, lang}  starts a call with one agent
//	POST /app/voice/stop            hangs up
//	POST /app/voice/mute            {muted}
//	GET  /app/voice/events?after=N  long-poll: {state, events, seq}
//	GET  /app/voice/levels          {available, in, out}: how loud you and the voice are now (0..1)

// VoiceAudio is the platform's microphone and speaker for a voice call.
type VoiceAudio interface {
	// Start opens the microphone (with echo cancellation and noise
	// suppression) and recognises speech in lang (a BCP 47 tag); what it
	// hears goes to ev. One call at a time.
	Start(lang string, ev VoiceEvents) error
	// Play queues 16-bit little-endian mono PCM at rate Hz.
	Play(pcm []byte, rate int)
	// Flush stops what is playing and drops what is queued.
	Flush()
	// Stop closes the microphone and the speaker.
	Stop()
}

// VoiceLevels is a VoiceAudio that can say how loud the microphone and the
// speaker are right now: the root mean square of their latest samples
// (0..1). The call's picture in the App moves with them.
type VoiceLevels interface {
	Levels() (in, out float64)
}

// VoiceEvents is what the platform tells the call.
type VoiceEvents interface {
	// Heard is the person's words so far in this utterance; final when
	// the recognizer has settled it.
	Heard(text string, final bool)
	// Played says the speaker has played everything queued.
	Played()
	// Ended: the microphone stopped (err says why, "" when asked to).
	Ended(err string)
}

// VoicePCM uses the call's existing echo-cancelled microphone and speaker.
// It sends 16 kHz mono signed little-endian PCM without starting a second input.
// The callback must not block the audio thread.
type VoicePCM interface {
	StartPCM(ctx context.Context, lang string, ev VoiceEvents, pcm func([]byte)) error
}

// VoiceSystemRecognition switches the recognizer while preserving the call's
// microphone, speaker and queued playback. It confirms permission/startup.
type VoiceSystemRecognition interface {
	UseSystemRecognition(context.Context, string, VoiceEvents) error
}

// VoiceHints is what a call (VoiceEvents) also says when the platform asks:
// the words its recognizer should listen for (names, terms; Apple's
// contextualStrings).
type VoiceHints interface {
	Hints() []string
}

// VoiceConfig is what the person chose for voice (no keys).
type VoiceConfig struct {
	// InputRecognition is this computer's dictation recognizer: system or
	// doubao. Legacy auto and empty mean system.
	InputRecognition string `json:"input_recognition,omitempty"`
	// CallRecognition requires a separate explicit choice before calls upload audio.
	CallRecognition string `json:"call_recognition,omitempty"`
	LLMBaseURL      string `json:"llm_base_url,omitempty"`
	LLMModel        string `json:"llm_model,omitempty"`
	// TTSProvider: the speech service the voice speaks with (voice_sync.go
	// lists them); "" is the default one.
	TTSProvider string `json:"tts_provider,omitempty"`
	TTSSpeaker  string `json:"tts_speaker,omitempty"`
	// TTSRate: how fast it talks, -50..100 (0 = normal).
	TTSRate   int    `json:"tts_rate,omitempty"`
	TTSModel  string `json:"tts_model,omitempty"`
	TTSRegion string `json:"tts_region,omitempty"`
	// Words: what speech recognition should listen for (voice calls and
	// dictation), one per line, optionally with how it is misheard:
	// "Claude = 克劳德, cloud" (speech_words.go).
	Words []string `json:"words,omitempty"`
	// Polish: correct names in what was heard with the model, in the
	// background (speech_polish.go). On unless turned off.
	Polish *bool `json:"polish,omitempty"`
	// Share: keep these settings (keys too) on the hubs this App is signed
	// in to, so the person's other devices have them. On unless turned off.
	Share *bool `json:"share,omitempty"`
	// UpdatedAt: when the person last changed them (on any device).
	UpdatedAt time.Time `json:"updated_at"`
}

// polishes says whether names in what was heard are corrected by the model.
func (c VoiceConfig) polishes() bool { return c.Polish == nil || *c.Polish }

// shares says whether the settings are kept on the hubs.
func (c VoiceConfig) shares() bool { return c.Share == nil || *c.Share }

const (
	defaultVoiceSpeaker = "zh_male_wennuanahu_uranus_bigtts"
	voiceLLMSecret      = "voice:llm"
	voiceTTSSecret      = "voice:tts"
)

// Voice event kinds.
const (
	vUser      = "user"      // the person said (final)
	vHearing   = "hearing"   // the person is saying (partial; not kept)
	vAssistant = "assistant" // the assistant said
	vAction    = "action"    // it did something in myco
	vNotice    = "notice"    // something to know (an error, a hint)
)

// VoiceEvent is one line of the call, as the page shows it.
type VoiceEvent struct {
	Private bool `json:"-"`
	// Seq orders changes (a line said bit by bit gets a new one each
	// time); ID stays the line's own, so the page replaces it.
	Seq  int    `json:"seq"`
	ID   int    `json:"id"`
	Kind string `json:"kind"`
	Text string `json:"text"`
	// Interrupted: the assistant was cut off; Text is what it got to say.
	Interrupted bool `json:"interrupted,omitempty"`
	// Corrected: what was heard before names in it were corrected
	// (speech_polish.go); Text is the corrected line.
	Corrected string `json:"corrected,omitempty"`
	// Task links an action to the task it made or touched.
	Task *VoiceTaskRef `json:"task,omitempty"`
	At   time.Time     `json:"at"`
}

// VoiceTaskRef names a task in a workspace.
type VoiceTaskRef struct {
	HubID  string `json:"hub_id"`
	ID     string `json:"id"`
	Agent  string `json:"agent,omitempty"`
	Thread string `json:"thread_id,omitempty"`
}

// voiceWith: the chat a call belongs to.
type voiceWith struct {
	CallID string `json:"call_id,omitempty"`
	HubID  string `json:"hub_id"`
	Agent  string `json:"agent"`
}

// Voice call states.
const (
	stIdle      = "idle"      // no call
	stListening = "listening" // waiting for the person
	stThinking  = "thinking"  // the model is working on an answer
	stSpeaking  = "speaking"  // the answer is being said
)

// voice is the App's voice assistant: settings and at most one call.
type voice struct {
	mu      sync.Mutex
	path    string // settings file
	logPath string // what was said, kept on this computer
	// The last call with each agent, for the next one (voice_memo.go).
	memoPath string
	memoMu   sync.Mutex
	call     *voiceCall
	with     voiceWith // whom the call is with (while on)
	events   []VoiceEvent
	seq      int
	state    string
	changed  chan struct{}
	// The settings, when there is no file to keep them in (tests).
	mem VoiceConfig
	// How the hubs stood with the settings at the last look.
	sync voiceSync
}

func (b *Backend) voiceState() *voice {
	b.voiceOnce.Do(func() {
		v := &voice{state: stIdle, changed: make(chan struct{})}
		if b.Store != nil {
			dir := filepath.Dir(b.Store.path)
			v.path = filepath.Join(dir, "console-voice.json")
			v.logPath = filepath.Join(dir, "voice-log.json")
			v.memoPath = filepath.Join(dir, "voice-memo.json")
			v.loadLog()
		}
		b.voice = v
	})
	return b.voice
}

// stored is what the settings file says, as it is.
func (v *voice) stored() VoiceConfig {
	var c VoiceConfig
	if v.path != "" {
		if b, err := os.ReadFile(v.path); err == nil {
			_ = json.Unmarshal(b, &c)
		}
	} else {
		v.mu.Lock()
		c = v.mem
		v.mu.Unlock()
	}
	return c
}

// config is the settings in use: the default speech service and its
// default voice where none is chosen.
func (v *voice) config() VoiceConfig {
	c := v.stored()
	if c.CallRecognition != "doubao" {
		c.CallRecognition = "system"
	}
	if c.InputRecognition == "" || c.InputRecognition == "auto" {
		c.InputRecognition = "system"
	}
	if ttsProviderOf(c.TTSProvider) == nil || c.TTSProvider == "" {
		c.TTSProvider = defaultTTSProvider
	}
	if c.TTSSpeaker == "" {
		c.TTSSpeaker = ttsProviderOf(c.TTSProvider).DefaultSpeaker
	}
	return c
}

func (v *voice) save(c VoiceConfig) error {
	if v.path == "" {
		// No settings file (tests): kept in memory.
		v.mu.Lock()
		v.mem = c
		v.mu.Unlock()
		return nil
	}
	b, _ := json.MarshalIndent(c, "", "  ")
	return writeFileAtomic(v.path, b)
}

// The transcript kept on this computer: what the person and the assistant
// said and did (not the partial hearing), the last maxVoiceLog lines.
const maxVoiceLog = 400

func (v *voice) loadLog() {
	b, err := os.ReadFile(v.logPath)
	if err != nil {
		return
	}
	var evs []VoiceEvent
	if json.Unmarshal(b, &evs) == nil {
		v.events = evs
		if n := len(evs); n > 0 {
			v.seq = evs[n-1].Seq
		}
	}
}

func (v *voice) saveLog() {
	if v.logPath == "" {
		return
	}
	keep := make([]VoiceEvent, 0, len(v.events))
	for _, e := range v.events {
		if e.Kind != vHearing && !e.Private {
			keep = append(keep, e)
		}
	}
	if len(keep) > maxVoiceLog {
		keep = keep[len(keep)-maxVoiceLog:]
	}
	b, _ := json.Marshal(keep)
	_ = writeFileAtomic(v.logPath, b)
}

// add records an event (a partial hearing replaces the one before it).
// Holds v.mu.
func (v *voice) add(e VoiceEvent) VoiceEvent {
	if v.call != nil && v.call.privateAside.Load() {
		e.Private = true
	}
	if n := len(v.events); e.Kind == vHearing && n > 0 && v.events[n-1].Kind == vHearing {
		v.events = v.events[:n-1]
	}
	if n := len(v.events); e.Kind == vUser && n > 0 && v.events[n-1].Kind == vHearing {
		v.events = v.events[:n-1]
	}
	v.seq++
	e.Seq, e.ID = v.seq, v.seq
	if e.At.IsZero() {
		e.At = time.Now()
	}
	v.events = append(v.events, e)
	if len(v.events) > maxVoiceLog+50 {
		v.events = v.events[len(v.events)-maxVoiceLog:]
	}
	if e.Kind != vHearing {
		v.saveLog()
	}
	v.wakeLocked()
	return e
}

// update changes the text of line id (an answer still being said).
// Holds v.mu.
func (v *voice) update(id int, text string, interrupted bool) {
	for i := len(v.events) - 1; i >= 0; i-- {
		if v.events[i].ID == id {
			v.seq++
			e := v.events[i]
			e.Text, e.Interrupted = text, interrupted
			if v.call != nil && v.call.privateAside.Load() {
				e.Private = true
			}
			// Moved to the end with a new seq, so pollers see it change.
			v.events = append(v.events[:i], v.events[i+1:]...)
			e.Seq = v.seq
			v.events = append(v.events, e)
			v.saveLog()
			v.wakeLocked()
			return
		}
	}
}

// revise changes what the person said in line id, as they go on saying it
// (a correction of the shorter line no longer applies). Holds v.mu.
func (v *voice) revise(id int, text string) {
	for i := len(v.events) - 1; i >= 0; i-- {
		if v.events[i].ID == id {
			v.seq++
			e := v.events[i]
			e.Text, e.Corrected, e.Seq = text, "", v.seq
			v.events = append(v.events[:i], v.events[i+1:]...)
			v.events = append(v.events, e)
			v.wakeLocked()
			return
		}
	}
}

// correct puts a line's corrected text in place, keeping what was heard;
// not when the line has changed since (revise). Holds v.mu.
func (v *voice) correct(id int, text, heard string) {
	for i := len(v.events) - 1; i >= 0; i-- {
		if v.events[i].ID == id {
			if v.events[i].Text != heard {
				return
			}
			v.seq++
			e := v.events[i]
			e.Text, e.Corrected, e.Seq = text, heard, v.seq
			v.events = append(v.events[:i], v.events[i+1:]...)
			v.events = append(v.events, e)
			v.saveLog()
			v.wakeLocked()
			return
		}
	}
}

func (v *voice) setState(s string) {
	v.mu.Lock()
	defer v.mu.Unlock()
	if v.state != s {
		v.state = s
		v.wakeLocked()
	}
}

func (v *voice) wakeLocked() {
	close(v.changed)
	v.changed = make(chan struct{})
}

func (b *Backend) voiceRoutes(m *http.ServeMux) {
	m.HandleFunc("GET /app/voice", b.getVoice)
	m.HandleFunc("PUT /app/voice/config", b.putVoiceConfig)
	m.HandleFunc("POST /app/voice/sync", b.syncVoiceRoute)
	m.HandleFunc("POST /app/voice/preview", b.previewVoice)
	m.HandleFunc("POST /app/voice/start", b.startVoice)
	m.HandleFunc("POST /app/voice/stop", b.stopVoice)
	m.HandleFunc("POST /app/voice/mute", b.muteVoice)
	m.HandleFunc("GET /app/voice/events", b.voiceEvents)
	m.HandleFunc("GET /app/voice/levels", b.voiceLevels)
}

// voiceLevels: how loud you (in) and the voice (out) are, 0..1 on a scale
// people hear (loudness), while a call is on; nothing while muted or when
// the platform cannot say (available false: the App animates by state).
func (b *Backend) voiceLevels(w http.ResponseWriter, r *http.Request) {
	v := b.voiceState()
	v.mu.Lock()
	on, muted := v.call != nil, v.call != nil && v.call.muted
	v.mu.Unlock()
	lv, ok := b.Voice.(VoiceLevels)
	if !ok || !on {
		writeJSON(w, http.StatusOK, map[string]any{"available": ok, "in": 0, "out": 0})
		return
	}
	in, out := lv.Levels()
	if muted {
		in = 0
	}
	writeJSON(w, http.StatusOK, map[string]any{"available": true, "in": loudness(in), "out": loudness(out)})
}

// loudness maps a root mean square (0..1) to 0..1 the way it sounds:
// -50 dBFS (a quiet room) and below is 0, -10 dBFS (close, loud speech)
// and above is 1.
func loudness(rms float64) float64 {
	if !(rms > 0) {
		return 0
	}
	x := (20*math.Log10(rms) + 50) / 40
	return math.Round(math.Max(0, math.Min(1, x))*1000) / 1000
}

// voiceKeys says which keys are saved: the model's (its own, or the
// translation's OpenAI-compatible one at the same address) and Doubao's.
func (b *Backend) voiceKeys(c VoiceConfig) (llm, tts string) {
	llm, _ = b.Secrets.Get(voiceLLMSecret)
	if llm == "" {
		tc := b.translatorState().config()
		if tc.Provider == "openai" && (c.LLMBaseURL == "" || strings.TrimRight(c.LLMBaseURL, "/") == strings.TrimRight(tc.BaseURL, "/")) {
			llm, _ = b.Secrets.Get(secretName("openai"))
		}
	}
	tts = b.ttsKey(c.TTSProvider)
	return llm, tts
}

// effectiveConfig fills the model from the translation settings when voice
// has none of its own.
func (b *Backend) effectiveVoiceConfig() VoiceConfig {
	c := b.voiceState().config()
	if c.LLMBaseURL == "" || c.LLMModel == "" {
		if tc := b.translatorState().config(); tc.Provider == "openai" {
			if c.LLMBaseURL == "" {
				c.LLMBaseURL = tc.BaseURL
			}
			if c.LLMModel == "" {
				c.LLMModel = tc.Model
			}
		}
	}
	return c
}

func (b *Backend) getVoice(w http.ResponseWriter, r *http.Request) {
	v := b.voiceState()
	// The first look at the hubs for the settings kept there, in the
	// background: a device set up elsewhere becomes ready by itself.
	v.sync.once.Do(func() {
		v.sync.background.Add(1)
		go func() {
			defer v.sync.background.Done()
			ctx, cancel := context.WithTimeout(context.Background(), 8*time.Second)
			defer cancel()
			b.syncVoice(ctx)
		}()
	})
	b.voiceResponse(w, r)
}

// Mutation routes already synchronized their settings. Rendering their response
// must not launch another sync after the request has finished.
func (b *Backend) voiceResponse(w http.ResponseWriter, r *http.Request) {
	v := b.voiceState()
	c := b.effectiveVoiceConfig()
	llm, tts := b.voiceKeys(c)
	v.mu.Lock()
	state, on := v.state, v.call != nil
	if on && v.with.CallID != "" && !v.call.ready.Load() {
		on = false
	}
	muted := on && v.call.muted
	session := map[string]any{"on": on, "state": state, "muted": muted}
	if on {
		session["hub_id"], session["agent"] = v.with.HubID, v.with.Agent
		if v.with.CallID != "" {
			session["call_id"] = v.with.CallID
		}
	}
	v.mu.Unlock()
	// ready: a call can start (this App has a microphone, and the model and
	// the voice are set up); the App shows the way in only then.
	ready := b.Voice != nil && c.LLMBaseURL != "" && c.LLMModel != "" && llm != "" && tts != ""
	writeJSON(w, http.StatusOK, map[string]any{
		"available": b.Voice != nil, "ready": ready, "config": c, "has_llm_key": llm != "", "has_tts_key": tts != "",
		"session": session, "has_asr_key": b.savedASRKey() != "", "has_asr_fallback_key": b.ttsKey("doubao") != "",
		// The speech services this App can speak with (the pages draw
		// these), and how the hubs stand with the settings.
		"tts_providers": b.voiceTTSProviders(), "share": c.shares(), "sync": b.lastVoiceSync(),
	})
}

func (b *Backend) putVoiceConfig(w http.ResponseWriter, r *http.Request) {
	var in struct {
		VoiceConfig
		Recognition     *string `json:"input_recognition"`
		CallRecognition *string `json:"call_recognition"`
		LLMKey          string  `json:"llm_key"`
		TTSKey          string  `json:"tts_key"`
		ASRKey          string  `json:"asr_key"`
		ClearLLM        bool    `json:"clear_llm_key"`
		ClearTTS        bool    `json:"clear_tts_key"`
		ClearASR        bool    `json:"clear_asr_key"`
	}
	if !decode(w, r, &in) {
		return
	}
	c := in.VoiceConfig
	if in.Recognition != nil {
		c.InputRecognition = *in.Recognition
	}
	if in.CallRecognition != nil {
		c.CallRecognition = *in.CallRecognition
	}
	trimVoiceConfig(&c)
	if c.CallRecognition != "" && c.CallRecognition != "system" && c.CallRecognition != "doubao" {
		writeErr(w, &client.Error{Status: 400, Code: "invalid_argument", Message: "call_recognition must be system or doubao"})
		return
	}
	switch c.InputRecognition {
	case "", "auto", "doubao", "system":
	default:
		writeErr(w, &client.Error{Status: 400, Code: "invalid_argument", Message: "input_recognition must be auto, doubao or system"})
		return
	}
	if err := validateSpeechConfig(c); err != nil {
		writeErr(w, &client.Error{Status: 400, Code: "invalid_argument", Message: err.Error()})
		return
	}
	if c.TTSRate < -50 || c.TTSRate > 100 {
		writeErr(w, &client.Error{Status: http.StatusBadRequest, Code: "invalid_argument", Message: "speech rate must be between -50 and 100"})
		return
	}
	if ttsProviderOf(c.TTSProvider) == nil {
		writeErr(w, &client.Error{Status: http.StatusBadRequest, Code: "invalid_argument", Message: "unknown speech service " + c.TTSProvider,
			Suggestion: "GET /app/voice lists the speech services under tts_providers"})
		return
	}
	// The key typed is the chosen speech service's. Sharing stays as it
	// was unless this change says otherwise.
	// One change at a time: a look at the hubs must not see the keys of
	// this save without its choices.
	v := b.voiceState()
	v.sync.changing.Lock()
	defer v.sync.changing.Unlock()
	was := v.stored()
	if in.Recognition == nil {
		c.InputRecognition = was.InputRecognition
	}
	if in.CallRecognition == nil {
		c.CallRecognition = was.CallRecognition
	}
	if c.Share == nil {
		c.Share = was.Share
	}
	// An App or phone that does not know the words leaves them as they are.
	if c.Words == nil {
		c.Words = was.Words
	}
	if c.Polish == nil {
		c.Polish = was.Polish
	}
	// Later than what it replaces, also within the same second: the
	// hubs keep the newer by this time.
	c.UpdatedAt = time.Now().UTC().Truncate(time.Second)
	if !c.UpdatedAt.After(was.UpdatedAt) {
		c.UpdatedAt = was.UpdatedAt.Add(time.Second)
	}
	set := func(name, key string, clear bool) error {
		switch {
		case clear:
			return b.Secrets.Delete(name)
		case strings.TrimSpace(key) != "":
			return b.Secrets.Set(name, strings.TrimSpace(key))
		}
		return nil
	}
	if err := set(voiceLLMSecret, in.LLMKey, in.ClearLLM); err != nil {
		writeErr(w, err)
		return
	}
	if err := set(ttsSecret(c.TTSProvider), in.TTSKey, in.ClearTTS); err != nil {
		writeErr(w, err)
		return
	}
	if err := set(voiceASRSecret, in.ASRKey, in.ClearASR); err != nil {
		writeErr(w, err)
		return
	}
	if err := v.save(c); err != nil {
		writeErr(w, err)
		return
	}
	// The person's other devices get it from the hubs.
	b.syncVoiceLocked(r.Context())
	b.voiceResponse(w, r)
}

func (b *Backend) startVoice(w http.ResponseWriter, r *http.Request) {
	var in struct {
		CallID string `json:"call_id"`
		HubID  string `json:"hub_id"`
		Agent  string `json:"agent"`
		Peer   string `json:"peer"`
		Lang   string `json:"lang"`
	}
	if !decode(w, r, &in) {
		return
	}
	in.Agent = strings.TrimSpace(in.Agent)
	if in.Agent == "" {
		writeErr(w, &client.Error{Status: http.StatusBadRequest, Code: "invalid_argument", Message: "agent is required: a voice call is with one agent"})
		return
	}
	if b.Voice == nil {
		writeErr(w, &client.Error{Status: http.StatusConflict, Code: "unsupported", Message: "voice calls need the desktop app on a Mac for now"})
		return
	}
	hub, err := b.find(in.HubID)
	if err != nil {
		writeErr(w, err)
		return
	}
	c := b.effectiveVoiceConfig()
	llmKey, ttsKey := b.voiceKeys(c)
	if c.LLMBaseURL == "" || c.LLMModel == "" || llmKey == "" || ttsKey == "" {
		// Maybe set up on another device since: look at the hubs once more.
		b.syncVoice(r.Context())
		c = b.effectiveVoiceConfig()
		llmKey, ttsKey = b.voiceKeys(c)
	}
	provider := ttsProviderOf(c.TTSProvider)
	// The hints follow the call's language (zh-CN unless it is English).
	en := strings.HasPrefix(strings.TrimSpace(in.Lang), "en")
	hint := func(zh, en2 string) string {
		if en {
			return en2
		}
		return zh
	}
	if c.LLMBaseURL == "" || c.LLMModel == "" || llmKey == "" {
		writeErr(w, &client.Error{Status: http.StatusBadRequest, Code: "not_configured", Message: "choose the model the voice assistant talks with",
			Suggestion: hint("设置 › 语音：填 OpenAI 兼容接口的地址、模型和密钥（或在「翻译」里配好 OpenAI 兼容接口）",
				"Settings › Voice: fill in the address, model and key of an OpenAI-compatible API (or set one up under Translation)")})
		return
	}
	if provider == nil || ttsKey == "" {
		name := c.TTSProvider
		if provider != nil {
			name = hint(provider.Name, provider.NameEn)
		}
		writeErr(w, &client.Error{Status: http.StatusBadRequest, Code: "not_configured", Message: "add the speech service's key (" + c.TTSProvider + ")",
			Suggestion: hint("设置 › 语音：填语音合成（"+name+"）的 API Key", "Settings › Voice: add the API key for speech ("+name+")")})
		return
	}
	hc, err := b.client(hub)
	if err != nil {
		writeErr(w, err)
		return
	}
	var incoming *api.Call
	if in.CallID != "" {
		b.withSealer(r.Context(), hub.ID, hc)
		incoming, err = hc.ConnectedCall(r.Context(), in.CallID)
		if err != nil {
			writeErr(w, err)
			return
		}
		if incoming.Agent != in.Agent {
			writeErr(w, &client.Error{Status: 403, Code: "permission_denied", Message: "call agent mismatch"})
			return
		}
	}
	lang := strings.TrimSpace(in.Lang)
	if lang == "" {
		lang = "zh-CN"
	}
	peer := strings.TrimSpace(in.Peer)
	if peer == "" {
		if peer, err = consoleAddress(r.Context(), hc); err != nil {
			writeErr(w, err)
			return
		}
	}
	v := b.voiceState()
	v.mu.Lock()
	if v.call != nil {
		v.mu.Unlock()
		writeErr(w, &client.Error{Status: http.StatusConflict, Code: "conflict", Message: "a voice call is already on"})
		return
	}
	// What recognition listens for, and corrects to.
	words, aliases := b.speechVocab(r.Context())
	audio := b.callAudio(c)
	var actions voiceHub = &hubActions{hubID: hub.ID, agent: in.Agent, peer: peer, c: hc, en: strings.HasPrefix(lang, "en")}
	if incoming != nil {
		actions = &incomingVoiceHub{c: hc, call: *incoming, hub: hub.ID}
	}
	memo := memoPrompt(lang, v.memo(memoKey(hub.ID, in.Agent)))
	if incoming != nil {
		memo = ""
	}
	call := newVoiceCall(v, voiceDeps{
		audio:        audio,
		model:        &openAIModel{base: c.LLMBaseURL, model: c.LLMModel, key: llmKey, session: "myco-voice-" + requestID()},
		tts:          provider.speech(ttsKey, c),
		hub:          actions,
		lang:         lang,
		greet:        true,
		backchannels: true,
		hints:        words,
		fix:          newSpeechFixer(lang, words, aliases),
		polish:       b.speechPolisher(lang, words),
		memo:         memo,
		ended: func(history []chatMsg) {
			if incoming == nil {
				v.keepMemo(memoKey(hub.ID, in.Agent), history)
			}
		},
	})
	if incoming != nil {
		call.muted = true
	}
	v.call = call
	v.with = voiceWith{HubID: hub.ID, Agent: in.Agent, CallID: in.CallID}
	v.mu.Unlock()
	if incoming != nil {
		if m, ok := audio.(interface{ SetMuted(bool) }); ok {
			m.SetMuted(true)
		}
	}
	if err := call.startAudio(lang); err != nil {
		call.hangUp()
		writeErr(w, err)
		return
	}
	if incoming != nil {
		check, stop := context.WithTimeout(r.Context(), 4*time.Second)
		_, err := hc.ConnectedCall(check, incoming.ID)
		stop()
		if err != nil || call.ctx.Err() != nil {
			call.hangUp()
			if err == nil {
				err = context.Canceled
			}
			writeErr(w, err)
			return
		}
		v.mu.Lock()
		call.muted = false
		v.mu.Unlock()
		if m, ok := audio.(interface{ SetMuted(bool) }); ok {
			m.SetMuted(false)
		}
	}

	call.begin()
	if incoming != nil {
		go b.guardIncoming(call, hc, incoming.ID)
	}
	b.voiceResponse(w, r)
}

// consoleAddress: the person's own address in a workspace (what their
// messages from the App are from).
func consoleAddress(ctx context.Context, c *client.Client) (string, error) {
	who, err := c.Whoami(ctx)
	if err != nil {
		return "", err
	}
	switch {
	case who.Member != nil:
		return "@console:" + who.Member.Name, nil
	case who.Device != nil:
		return "@console:" + who.Device.Name, nil
	}
	return "@console:admin", nil
}

func (b *Backend) stopVoice(w http.ResponseWriter, r *http.Request) {
	var in struct {
		CallID string `json:"call_id"`
	}
	if r.ContentLength != 0 && !decode(w, r, &in) {
		return
	}
	v := b.voiceState()
	v.mu.Lock()
	call := v.call
	matches := in.CallID == "" || v.with.CallID == in.CallID
	v.mu.Unlock()
	if call != nil && matches {
		call.hangUp()
	}
	b.voiceResponse(w, r)
}

func (b *Backend) muteVoice(w http.ResponseWriter, r *http.Request) {
	var in struct {
		Muted  bool   `json:"muted"`
		CallID string `json:"call_id"`
	}
	if !decode(w, r, &in) {
		return
	}
	v := b.voiceState()
	v.mu.Lock()
	call := v.call
	matches := in.CallID == ""
	if v.with.CallID != "" {
		matches = in.CallID == v.with.CallID && call != nil && call.ready.Load()
	} else if in.CallID != "" {
		matches = false
	}
	if v.call != nil && matches {
		v.call.muted = in.Muted
	}
	v.wakeLocked()
	v.mu.Unlock()
	if call != nil && matches {
		if m, ok := call.d.audio.(interface{ SetMuted(bool) }); ok {
			m.SetMuted(in.Muted)
		}
	}
	if call != nil && in.Muted {
		call.do(func() {
			call.userSpeaking = false
			call.hasActivity = false
			if call.partial != "" {
				call.armUtterance()
			}
			if call.cuePlaying {
				call.audioMu.Lock()
				call.d.audio.Flush()
				call.audioMu.Unlock()
				call.cuePlaying = false
				call.speaking = false
			}
		})
	}
	b.voiceResponse(w, r)
}

// voiceEvents: the lines after `after`, waiting up to 25 seconds for one.
func (b *Backend) voiceEvents(w http.ResponseWriter, r *http.Request) {
	v := b.voiceState()
	after, _ := strconv.Atoi(r.URL.Query().Get("after"))
	deadline := time.NewTimer(25 * time.Second)
	defer deadline.Stop()
	for {
		v.mu.Lock()
		var out []VoiceEvent
		for _, e := range v.events {
			if e.Seq > after {
				out = append(out, e)
			}
		}
		state, on, seq, ch := v.state, v.call != nil, v.seq, v.changed
		muted := on && v.call.muted
		v.mu.Unlock()
		if len(out) > 0 || after < 0 {
			writeJSON(w, http.StatusOK, map[string]any{"state": state, "on": on, "muted": muted, "seq": seq, "events": nonNilEvents(out)})
			return
		}
		select {
		case <-ch:
			// a new line, or the state changed: answer if it was the state
			v.mu.Lock()
			changedState := v.state != state || (v.call != nil) != on
			v.mu.Unlock()
			if changedState {
				writeJSON(w, http.StatusOK, map[string]any{"state": v.state, "on": v.call != nil, "seq": seq, "events": []VoiceEvent{}})
				return
			}
		case <-deadline.C:
			writeJSON(w, http.StatusOK, map[string]any{"state": state, "on": on, "seq": seq, "events": []VoiceEvent{}})
			return
		case <-r.Context().Done():
			return
		}
	}
}

func nonNilEvents(e []VoiceEvent) []VoiceEvent {
	if e == nil {
		return []VoiceEvent{}
	}
	return e
}

// clip shortens s to n characters.
func clipRunes(s string, n int) string {
	if utf8.RuneCountInString(s) <= n {
		return s
	}
	r := []rune(s)
	return string(r[:n]) + "…"
}

var errVoiceStopped = errors.New("voice call ended")

// writeFileAtomic writes b to path (mode 600) through a temporary file.
func writeFileAtomic(path string, b []byte) error {
	if err := os.MkdirAll(filepath.Dir(path), 0o700); err != nil {
		return err
	}
	tmp := path + ".tmp"
	if err := os.WriteFile(tmp, b, 0o600); err != nil {
		return err
	}
	return os.Rename(tmp, path)
}
