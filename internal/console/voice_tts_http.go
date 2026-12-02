package console

import (
	"bytes"
	"context"
	"encoding/binary"
	"encoding/hex"
	"encoding/json"
	"fmt"
	"io"
	"net/http"
	"strings"
	"time"
)

// Both adapters produce signed little-endian 16-bit mono PCM for VoicePlatform.
// Endpoints are fixed by provider/region; a chat model URL never receives a speech key.
type httpTTS struct {
	provider, key, speaker, model, region string
	rate                                  int
	http                                  *http.Client
	endpoint                              string
}

func (s *httpTTS) Speak(ctx context.Context, text string, play func([]byte, int)) error {
	if strings.TrimSpace(text) == "" {
		return nil
	}
	endpoint := s.endpoint
	var body any
	speed := 1 + float64(s.rate)/100
	if s.provider == "openai" {
		if endpoint == "" {
			endpoint = "https://api.openai.com/v1/audio/speech"
		}
		model := s.model
		if model == "" {
			model = "gpt-4o-mini-tts"
		}
		body = map[string]any{"model": model, "input": text, "voice": s.speaker, "response_format": "pcm", "speed": speed}
	} else {
		if endpoint == "" {
			endpoint = "https://api.minimax.cn/v1/t2a_v2"
			if s.region == "international" {
				endpoint = "https://api.minimax.io/v1/t2a_v2"
			}
		}
		model := s.model
		if model == "" {
			model = "speech-02-turbo"
		}
		body = map[string]any{"model": model, "text": text, "stream": false, "output_format": "hex", "language_boost": "auto", "voice_setting": map[string]any{"voice_id": s.speaker, "speed": speed, "vol": 1, "pitch": 0}, "audio_setting": map[string]any{"sample_rate": 24000, "format": "wav", "channel": 1}}
	}
	data, _ := json.Marshal(body)
	req, err := http.NewRequestWithContext(ctx, http.MethodPost, endpoint, bytes.NewReader(data))
	if err != nil {
		return fmt.Errorf("%s speech: invalid request", s.provider)
	}
	req.Header.Set("Authorization", "Bearer "+s.key)
	req.Header.Set("Content-Type", "application/json")
	hc := s.http
	if hc == nil {
		hc = &http.Client{Timeout: 60 * time.Second, CheckRedirect: func(*http.Request, []*http.Request) error { return http.ErrUseLastResponse }}
	}
	resp, err := hc.Do(req)
	if err != nil {
		if ctx.Err() != nil {
			return ctx.Err()
		}
		return fmt.Errorf("%s speech: connection failed", s.provider)
	}
	defer resp.Body.Close()
	// Never include remote bodies/status text/transport errors: they may echo credentials.
	if resp.StatusCode/100 != 2 {
		return fmt.Errorf("%s speech HTTP %d: %s", s.provider, resp.StatusCode, speechHTTPHint(resp.StatusCode))
	}
	if s.provider == "openai" {
		return openAIPCM(ctx, resp, play)
	}
	const maxAudio = 20 << 20
	raw, err := io.ReadAll(io.LimitReader(resp.Body, 2*maxAudio+1))
	if err != nil {
		return fmt.Errorf("%s speech: incomplete response", s.provider)
	}
	if len(raw) > 2*maxAudio {
		return fmt.Errorf("%s speech: response too large", s.provider)
	}

	var out struct {
		Data struct {
			Audio string `json:"audio"`
		} `json:"data"`
		BaseResp *struct {
			StatusCode int `json:"status_code"`
		} `json:"base_resp"`
	}
	if json.Unmarshal(raw, &out) != nil || out.BaseResp == nil {
		return fmt.Errorf("minimax speech: invalid response")
	}
	if out.BaseResp.StatusCode != 0 {
		return fmt.Errorf("minimax speech error %d: check API key, account quota, model and voice", out.BaseResp.StatusCode)
	}
	audio, err := hex.DecodeString(out.Data.Audio)
	if err != nil || len(audio) > maxAudio {
		return fmt.Errorf("minimax speech: invalid audio encoding")
	}
	pcm, rate, err := speechWAV(audio)
	if err != nil {
		return err
	}
	play(pcm, rate)
	return nil
}

// OpenAI PCM is streamed in complete 16-bit samples. Keep tiny responses until
// EOF so malformed short replies never reach the speaker; larger audio starts
// before the HTTP response completes.
func openAIPCM(ctx context.Context, resp *http.Response, play func([]byte, int)) error {
	if strings.Contains(strings.ToLower(resp.Header.Get("Content-Type")), "json") {
		return fmt.Errorf("openai speech: expected PCM audio")
	}
	buf := make([]byte, 4096)
	pending := make([]byte, 0, 8192)
	total := 0
	for {
		if ctx.Err() != nil {
			return ctx.Err()
		}
		n, err := resp.Body.Read(buf)
		total += n
		if total > 20<<20 {
			return fmt.Errorf("openai speech: response too large")
		}
		pending = append(pending, buf[:n]...)
		if err != nil && err != io.EOF {
			return fmt.Errorf("openai speech: incomplete response")
		}
		if err == io.EOF && (total == 0 || len(pending)%2 != 0) {
			return fmt.Errorf("openai speech: invalid PCM audio")
		}
		if len(pending) >= 480 || err == io.EOF {
			even := len(pending) / 2 * 2
			if even > 0 && ctx.Err() == nil {
				play(append([]byte(nil), pending[:even]...), 24000)
			}
			pending = append(pending[:0], pending[even:]...)
		}
		if err == io.EOF {
			return nil
		}
	}
}

func speechHTTPHint(code int) string {
	switch code {
	case 401, 403:
		return "check API key and account permissions"
	case 429:
		return "check quota or try again later"
	default:
		return "speech request failed"
	}
}

// Parse RIFF chunks rather than assuming a 44-byte WAV header (LIST/JUNK are legal).
func speechWAV(b []byte) ([]byte, int, error) {
	invalid := fmt.Errorf("minimax speech: expected 16-bit mono PCM WAV")
	if len(b) < 12 || string(b[:4]) != "RIFF" || string(b[8:12]) != "WAVE" {
		return nil, 0, invalid
	}
	size := int64(binary.LittleEndian.Uint32(b[4:8])) + 8
	if size != int64(len(b)) {
		return nil, 0, invalid
	}
	rate := 0
	valid := false
	var pcm []byte
	for at := 12; at+8 <= len(b); {
		n := int64(binary.LittleEndian.Uint32(b[at+4 : at+8]))
		end := int64(at) + 8 + n
		if end > int64(len(b)) {
			return nil, 0, invalid
		}
		chunk := b[at+8 : int(end)]
		switch string(b[at : at+4]) {
		case "fmt ":
			if len(chunk) < 16 {
				return nil, 0, invalid
			}
			rate = int(binary.LittleEndian.Uint32(chunk[4:8]))
			valid = binary.LittleEndian.Uint16(chunk[:2]) == 1 && binary.LittleEndian.Uint16(chunk[2:4]) == 1 && binary.LittleEndian.Uint16(chunk[14:16]) == 16 && rate == 24000
		case "data":
			pcm = chunk
		}
		at = int(end + n%2)
	}
	if !valid || len(pcm) == 0 || len(pcm)%2 != 0 {
		return nil, 0, invalid
	}
	return pcm, rate, nil
}

func validateSpeechConfig(c VoiceConfig) error {
	switch c.TTSProvider {
	case "openai":
		if c.TTSModel != "" && c.TTSModel != "gpt-4o-mini-tts" && c.TTSModel != "tts-1" && c.TTSModel != "tts-1-hd" {
			return fmt.Errorf("unsupported OpenAI speech model")
		}
	case "minimax":
		if c.TTSModel != "" && c.TTSModel != "speech-02-turbo" && c.TTSModel != "speech-02-hd" {
			return fmt.Errorf("unsupported MiniMax speech model")
		}
		if c.TTSRegion != "" && c.TTSRegion != "mainland" && c.TTSRegion != "international" {
			return fmt.Errorf("unsupported MiniMax region")
		}
	}
	return nil
}
