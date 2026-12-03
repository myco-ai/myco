package console

import (
	"context"
	"errors"
	"net/http"
	"strings"
	"sync"
	"time"

	"github.com/myco-ai/myco/internal/api"
	"github.com/myco-ai/myco/internal/client"
)

// Two things about voice settings that are not about a call:
//
// The speech service is one of several. Which ones this App can speak with
// is a list here; the settings name the one chosen and
// keep a key for each, and the pages draw what this list says, so another
// service is added here and nowhere else.
//
// The settings are the person's, not this computer's. They are kept on the
// hubs the App is signed in to (GET/PUT /v1/console/voice), so the phone
// and another computer have them without setting them up again. The newest
// change wins, by the time the person made it.

// A speech service the voice can speak with.
type ttsProvider struct {
	ID string
	// What people call it.
	Name, NameEn string
	// The voice used when none is chosen, and how to get a key and a voice.
	DefaultSpeaker string
	Help, HelpEn   string
	// The voices to choose from (another may still be typed in).
	Voices []TTSVoice
	speech func(key string, c VoiceConfig) voiceSpeech
}

// VoiceTTSProvider is a speech service as the pages show it.
type VoiceTTSProvider struct {
	ID             string     `json:"id"`
	Name           string     `json:"name"`
	NameEn         string     `json:"name_en"`
	DefaultSpeaker string     `json:"default_speaker,omitempty"`
	Help           string     `json:"help,omitempty"`
	HelpEn         string     `json:"help_en,omitempty"`
	Voices         []TTSVoice `json:"voices,omitempty"`
	// HasKey: this App holds a key for it.
	HasKey bool `json:"has_key"`
}

const defaultTTSProvider = "doubao"

var ttsProviders = []ttsProvider{{
	ID: "doubao", Name: "豆包语音", NameEn: "Doubao Speech",
	DefaultSpeaker: defaultVoiceSpeaker,
	Help:           "在火山引擎控制台「豆包语音」里开通语音合成 2.0、创建 API Key。音色从列表里选，选好点「试听」；复刻的声音选「其他」，填 S_ 开头的 ID。",
	HelpEn:         "Turn on speech synthesis 2.0 under Doubao Speech in the Volcengine console and create an API key. Pick a voice from the list and try it; for a cloned voice choose Other and type its ID (it starts with S_).",
	Voices:         doubaoVoices,
	speech: func(key string, c VoiceConfig) voiceSpeech {
		return &doubaoTTS{key: key, speaker: c.TTSSpeaker, rate: c.TTSRate}
	},
}, {
	ID: "minimax", Name: "MiniMax", NameEn: "MiniMax", DefaultSpeaker: "male-qn-qingse",
	Help:   "在 MiniMax 开放平台的账户设置创建 API Key；选择与账户对应的中国大陆或国际接口。当前接口无需 GroupId。",
	HelpEn: "Create an API key in MiniMax Open Platform account settings; choose the mainland or international endpoint matching your account. GroupId is not required by the current API.",
	Voices: []TTSVoice{{ID: "male-qn-qingse", Name: "青涩青年", NameEn: "Young Man", Lang: "zh", Gender: "male"}, {ID: "female-shaonv", Name: "少女", NameEn: "Young Woman", Lang: "zh", Gender: "female"}, {ID: "English_Graceful_Lady", Name: "Graceful Lady", Lang: "en", Gender: "female"}},
	speech: func(key string, c VoiceConfig) voiceSpeech {
		return &httpTTS{provider: "minimax", key: key, speaker: c.TTSSpeaker, model: c.TTSModel, region: c.TTSRegion, rate: c.TTSRate}
	},
}, {
	ID: "openai", Name: "OpenAI", NameEn: "OpenAI", DefaultSpeaker: "alloy",
	Help:   "在 OpenAI 开发者平台的 API keys 页面创建密钥，并开通 API 计费。声音由 AI 生成。",
	HelpEn: "Create a key on the OpenAI developer platform API keys page and enable API billing. The voice is AI-generated.",
	Voices: []TTSVoice{{ID: "alloy", Name: "Alloy", Lang: "en", Gender: "female"}, {ID: "echo", Name: "Echo", Lang: "en", Gender: "male"}, {ID: "fable", Name: "Fable", Lang: "en", Gender: "male"}, {ID: "onyx", Name: "Onyx", Lang: "en", Gender: "male"}, {ID: "nova", Name: "Nova", Lang: "en", Gender: "female"}, {ID: "shimmer", Name: "Shimmer", Lang: "en", Gender: "female"}},
	speech: func(key string, c VoiceConfig) voiceSpeech {
		return &httpTTS{provider: "openai", key: key, speaker: c.TTSSpeaker, model: c.TTSModel, rate: c.TTSRate}
	},
}}

// ttsProviderOf finds a speech service; "" is the default one.
func ttsProviderOf(id string) *ttsProvider {
	if id == "" {
		id = defaultTTSProvider
	}
	for i := range ttsProviders {
		if ttsProviders[i].ID == id {
			return &ttsProviders[i]
		}
	}
	return nil
}

// ttsSecret is where a speech service's key is kept in the keychain.
// Doubao's keeps the name it had when it was the only one.
func ttsSecret(provider string) string {
	if provider == "" || provider == defaultTTSProvider {
		return voiceTTSSecret
	}
	return voiceTTSSecret + ":" + provider
}

func (b *Backend) ttsKey(provider string) string {
	k, _ := b.Secrets.Get(ttsSecret(provider))
	return k
}

// Recognition may use its own key; synthesis never reads this secret.
const voiceASRSecret = "voice-asr:doubao"

func (b *Backend) savedASRKey() string {
	k, _ := b.Secrets.Get(voiceASRSecret)
	return k
}

func (b *Backend) asrKey() string {
	if k := b.savedASRKey(); k != "" {
		return k
	}
	return b.ttsKey("doubao")
}

func (b *Backend) voiceTTSProviders() []VoiceTTSProvider {
	out := make([]VoiceTTSProvider, 0, len(ttsProviders))
	for _, p := range ttsProviders {
		out = append(out, VoiceTTSProvider{ID: p.ID, Name: p.Name, NameEn: p.NameEn, DefaultSpeaker: p.DefaultSpeaker,
			Help: p.Help, HelpEn: p.HelpEn, Voices: p.Voices, HasKey: b.ttsKey(p.ID) != ""})
	}
	return out
}

// --- kept on the hubs ---

// VoiceSyncHub says how one hub stands with the voice settings.
type VoiceSyncHub struct {
	ID   string `json:"id"`
	Name string `json:"name"`
	// synced | unsupported (a hub from before this) | unreachable
	State string `json:"state"`
}

// voiceSync is the last look at the hubs.
type voiceSync struct {
	mu         sync.Mutex
	hubs       []VoiceSyncHub
	at         time.Time
	once       sync.Once
	background sync.WaitGroup // initial GET sync outlives its HTTP request
	// One change to the settings at a time: a save (keys, then choices)
	// and a look at the hubs never see each other half done.
	changing sync.Mutex
}

// voiceDoc is what this App has, as the document the hubs keep: the model
// in use (the translation's when voice has none of its own), the speech
// service, and every key it holds.
func (b *Backend) voiceDoc() api.VoiceSettings {
	c := b.effectiveVoiceConfig()
	llm, _ := b.voiceKeys(c)
	asr := b.savedASRKey()
	doc := api.VoiceSettings{
		ASRKey:     &asr,
		LLMBaseURL: c.LLMBaseURL, LLMModel: c.LLMModel, LLMKey: llm,
		TTSProvider: c.TTSProvider, TTSSpeaker: b.voiceState().stored().TTSSpeaker, TTSRate: c.TTSRate, TTSModel: c.TTSModel, TTSRegion: c.TTSRegion,
		UpdatedAt: c.UpdatedAt,
	}
	for _, p := range ttsProviders {
		if k := b.ttsKey(p.ID); k != "" {
			if doc.TTSKeys == nil {
				doc.TTSKeys = map[string]string{}
			}
			doc.TTSKeys[p.ID] = k
		}
	}
	return doc
}

func voiceDocEmpty(d api.VoiceSettings) bool {
	return d.LLMBaseURL == "" && d.LLMModel == "" && d.LLMKey == "" && d.TTSSpeaker == "" && d.TTSRate == 0 && len(d.TTSKeys) == 0 && (d.ASRKey == nil || *d.ASRKey == "")
}

// adoptVoice makes a hub's settings this App's: the choices to the
// settings file, the keys to the keychain. A key the document does not
// have is removed here too (it was removed on another device).
func (b *Backend) adoptVoice(doc api.VoiceSettings) error {
	c := b.voiceState().stored()
	c.LLMBaseURL, c.LLMModel = doc.LLMBaseURL, doc.LLMModel
	c.TTSProvider, c.TTSSpeaker, c.TTSRate = doc.TTSProvider, doc.TTSSpeaker, doc.TTSRate
	c.TTSModel, c.TTSRegion = doc.TTSModel, doc.TTSRegion
	c.UpdatedAt = doc.UpdatedAt
	put := func(name, key string) error {
		if key == "" {
			if have, _ := b.Secrets.Get(name); have == "" {
				return nil
			}
			return b.Secrets.Delete(name)
		}
		return b.Secrets.Set(name, key)
	}
	if err := put(voiceLLMSecret, doc.LLMKey); err != nil {
		return err
	}
	for _, p := range ttsProviders {
		if err := put(ttsSecret(p.ID), doc.TTSKeys[p.ID]); err != nil {
			return err
		}
	}
	// Omission is an older client, not a request to erase this new secret.
	if doc.ASRKey != nil {
		if err := put(voiceASRSecret, *doc.ASRKey); err != nil {
			return err
		}
	}
	return b.voiceState().save(c)
}

// syncVoice brings this App and its hubs to the newest voice settings:
// it reads every hub's, takes the newest (a hub's, when newer than this
// App's), and sends it to the hubs that are behind. Off when the person
// turned sharing off. It never fails: a hub that cannot be reached is
// tried again next time.
func (b *Backend) syncVoice(ctx context.Context) []VoiceSyncHub {
	v := b.voiceState()
	v.sync.changing.Lock()
	defer v.sync.changing.Unlock()
	return b.syncVoiceLocked(ctx)
}

// syncVoiceLocked is syncVoice for whoever holds voiceSync.changing.
func (b *Backend) syncVoiceLocked(ctx context.Context) []VoiceSyncHub {
	v := b.voiceState()
	if !v.stored().shares() || b.Store == nil {
		v.sync.mu.Lock()
		v.sync.hubs, v.sync.at = nil, time.Now()
		v.sync.mu.Unlock()
		return nil
	}
	hubs, err := b.Store.List()
	if err != nil || len(hubs) == 0 {
		return nil
	}
	ctx, cancel := context.WithTimeout(ctx, 6*time.Second)
	defer cancel()
	type seen struct {
		c   *client.Client
		doc *api.VoiceSettings
		err error
	}
	got := make([]seen, len(hubs))
	var wg sync.WaitGroup
	for i, h := range hubs {
		wg.Add(1)
		go func() {
			defer wg.Done()
			c, err := b.client(h)
			if err != nil {
				got[i].err = err
				return
			}
			got[i].c = c
			got[i].doc, got[i].err = c.VoiceSettings(ctx)
		}()
	}
	wg.Wait()

	local := b.voiceDoc()
	newest, fromHub := local, false
	for _, g := range got {
		if g.err == nil && g.doc != nil && g.doc.UpdatedAt.After(newest.UpdatedAt) {
			newest, fromHub = *g.doc, true
		}
	}
	if fromHub {
		if err := b.adoptVoice(newest); err == nil {
			local = b.voiceDoc()
		}
	} else if local.UpdatedAt.IsZero() && !voiceDocEmpty(local) {
		// Set up before settings were shared: they count as changed now.
		c := v.stored()
		c.UpdatedAt = time.Now().UTC().Truncate(time.Second)
		if v.save(c) == nil {
			local.UpdatedAt = c.UpdatedAt
		}
	}
	out := make([]VoiceSyncHub, len(hubs))
	for i, h := range hubs {
		out[i] = VoiceSyncHub{ID: h.ID, Name: h.Name, State: "synced"}
		g := got[i]
		var ce *client.Error
		switch {
		case g.err != nil && errors.As(g.err, &ce) && (ce.Status == http.StatusNotFound || ce.Code == "not_found"):
			out[i].State = "unsupported"
			continue
		case g.err != nil:
			out[i].State = "unreachable"
			continue
		}
		if local.UpdatedAt.IsZero() || !g.doc.UpdatedAt.Before(local.UpdatedAt) {
			continue
		}
		wg.Add(1)
		go func() {
			defer wg.Done()
			if _, err := g.c.PutVoiceSettings(ctx, local); err != nil {
				out[i].State = "unreachable"
			}
		}()
	}
	wg.Wait()
	v.sync.mu.Lock()
	v.sync.hubs, v.sync.at = out, time.Now()
	v.sync.mu.Unlock()
	return out
}

// lastVoiceSync is how the hubs stood at the last look.
func (b *Backend) lastVoiceSync() []VoiceSyncHub {
	v := b.voiceState()
	v.sync.mu.Lock()
	defer v.sync.mu.Unlock()
	return append([]VoiceSyncHub{}, v.sync.hubs...)
}

// syncVoiceRoute is POST /app/voice/sync: look at the hubs now (the
// settings page asks when it opens), then answer as GET /app/voice.
func (b *Backend) syncVoiceRoute(w http.ResponseWriter, r *http.Request) {
	b.syncVoice(r.Context())
	b.voiceResponse(w, r)
}

func trimVoiceConfig(c *VoiceConfig) {
	c.TTSModel, c.TTSRegion = strings.TrimSpace(c.TTSModel), strings.TrimSpace(c.TTSRegion)
	c.LLMBaseURL, c.LLMModel = strings.TrimSpace(c.LLMBaseURL), strings.TrimSpace(c.LLMModel)
	c.TTSProvider, c.TTSSpeaker = strings.TrimSpace(c.TTSProvider), strings.TrimSpace(c.TTSSpeaker)
	if c.Words != nil {
		words := []string{}
		for _, w := range c.Words {
			if w = strings.TrimSpace(w); w != "" && len(words) < maxSpeechWords {
				words = append(words, clipRunes(w, 120))
			}
		}
		c.Words = words
	}
}
