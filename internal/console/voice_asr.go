package console

import (
	"context"
	"errors"
	"strings"
	"sync"
	"sync/atomic"
	"time"
)

// Only an explicit local choice enables upload. Keys alone never select cloud
// recognition. Unsupported audio engines keep the system recognizer.
func (b *Backend) callAudio(c VoiceConfig) VoiceAudio {
	if c.CallRecognition != "doubao" {
		return b.Voice
	}
	return &doubaoCallAudio{native: b.Voice, key: b.asrKey()}
}

type callPCM struct {
	epoch uint64
	data  []byte
}
type doubaoCallAudio struct {
	native     VoiceAudio
	key        string
	dial       func(context.Context, string, []string, func(*doubaoResult, bool)) (*doubaoStream, error)
	mu         sync.Mutex
	nativeMu   sync.Mutex
	stopped    bool
	stream     *doubaoStream
	cancel     context.CancelFunc
	stop       sync.Once
	muted      atomic.Bool
	capture    atomic.Bool
	audioEpoch atomic.Uint64
	epoch      atomic.Uint64
	control    chan struct{}
	chunks     chan callPCM
	overflow   chan uint64
}

func (a *doubaoCallAudio) Start(lang string, ev VoiceEvents) error {
	pcm, ok := a.native.(VoicePCM)
	fallback := func(code string) error {
		a.nativeMu.Lock()
		defer a.nativeMu.Unlock()
		a.mu.Lock()
		stopped := a.stopped
		a.mu.Unlock()
		if stopped {
			return context.Canceled
		}
		if n, ok := ev.(interface{ RecognitionNotice(string) }); ok {
			n.RecognitionNotice(code)
		}
		return a.native.Start(lang, ev)
	}
	if a.key == "" {
		return fallback("doubao-no-key")
	}
	if !ok {
		return fallback("doubao-unavailable")
	}
	ctx, cancel := context.WithCancel(context.Background())
	a.mu.Lock()
	if a.stopped {
		a.mu.Unlock()
		cancel()
		return context.Canceled
	}
	a.cancel = cancel
	a.control = make(chan struct{}, 1)
	a.chunks = make(chan callPCM, 32)
	a.overflow = make(chan uint64, 1)
	a.mu.Unlock()
	epoch := a.epoch.Add(1)
	var hints []string
	if h, ok := ev.(VoiceHints); ok {
		hints = h.Hints()
	}
	open := func(generation uint64) (*doubaoStream, error) {
		utterance := callUtterances{}
		result := func(r *doubaoResult, last bool) {
			if a.muted.Load() || a.epoch.Load() != generation || ctx.Err() != nil {
				return
			}
			utterance.update(r, last, func(text string, final bool) {
				valid := func() bool { return !a.muted.Load() && a.epoch.Load() == generation && ctx.Err() == nil }
				if gated, ok := ev.(interface {
					HeardWhen(string, bool, func() bool)
				}); ok {
					gated.HeardWhen(text, final, valid)
				} else if valid() {
					ev.Heard(text, final)
				}
			})
		}
		dial := a.dial
		if dial == nil {
			dial = func(ctx context.Context, key string, hints []string, result func(*doubaoResult, bool)) (*doubaoStream, error) {
				return dialDoubaoStreamResults(ctx, key, hints, nil, result)
			}
		}
		s, e := dial(ctx, a.key, hints, result)
		if e != nil {
			return nil, e
		}
		a.mu.Lock()
		a.stream = s
		a.mu.Unlock()
		prime, end := context.WithTimeout(ctx, 5*time.Second)
		defer end()
		if e = s.Send(prime, make([]byte, 6400)); e == nil {
			select {
			case <-s.ready:
			case <-s.done:
				e = s.err
				if e == nil {
					e = errors.New("recognition ended at startup")
				}
			case <-prime.Done():
				e = prime.Err()
			}
		}
		if e != nil {
			s.conn.CloseNow()
			return nil, e
		}
		return s, nil
	}
	s, e := open(epoch)
	if e != nil {
		cancel()
		return fallback("doubao-unavailable")
	}
	a.nativeMu.Lock()
	a.mu.Lock()
	stopped := a.stopped
	a.mu.Unlock()
	if stopped {
		a.nativeMu.Unlock()
		cancel()
		s.conn.CloseNow()
		return context.Canceled
	}
	if e = pcm.StartPCM(ctx, lang, ev, func(data []byte) {
		generation := a.audioEpoch.Load()
		if ctx.Err() != nil || !a.capture.Load() || a.muted.Load() || len(data) == 0 {
			return
		}
		if len(data) > 128<<10 {
			select {
			case a.overflow <- generation:
			default:
			}
			return
		}
		chunk := callPCM{generation, append([]byte(nil), data...)}
		select {
		case a.chunks <- chunk:
		default:
			select {
			case a.overflow <- generation:
			default:
			}
		}
	}); e != nil {
		a.native.Stop()
		a.nativeMu.Unlock()
		cancel()
		s.conn.CloseNow()
		return fallback("doubao-unavailable")
	}
	a.capture.Store(true)
	a.nativeMu.Unlock()
	go func() {
		defer cancel()
		defer func() {
			a.mu.Lock()
			if a.stream != nil {
				a.stream.conn.CloseNow()
			}
			a.mu.Unlock()
		}()
		tick := time.NewTicker(200 * time.Millisecond)
		defer tick.Stop()
		var pending []byte
		started := time.Now()
		reopen := false
		quickEnds := 0
		fail := func() {
			a.capture.Store(false)
			a.epoch.Add(1)
			if s != nil {
				s.conn.CloseNow()
			}
			if ctx.Err() != nil {
				return
			}
			a.nativeMu.Lock()
			defer a.nativeMu.Unlock()
			if ctx.Err() != nil {
				return
			}
			if n, ok := ev.(interface{ RecognitionReset() }); ok {
				n.RecognitionReset()
			}
			if n, ok := ev.(interface{ RecognitionNotice(string) }); ok {
				n.RecognitionNotice("doubao-unavailable")
			}
			var err error
			if switcher, ok := a.native.(VoiceSystemRecognition); ok {
				err = switcher.UseSystemRecognition(ctx, lang, ev)
			} else {
				a.native.Stop()
				err = a.native.Start(lang, ev)
			}
			if err != nil && ctx.Err() == nil {
				code := "doubao-disconnected"
				switch err.Error() {
				case "speech-denied", "mic-denied", "unavailable", "microphone":
					code = err.Error()
				}
				go ev.Ended(code)
			}
		}
		clearAudio := func() {
			a.capture.Store(false)
			a.audioEpoch.Add(1)
			pending = nil
			for {
				select {
				case <-a.chunks:
				case <-a.overflow:
				default:
					return
				}
			}
		}
		pressure := 0
		for ctx.Err() == nil {
			// Muting closes the current recognizer, discarding both buffered audio
			// and late transcripts. Unmuting starts an empty recognition generation.
			if reopen || a.epoch.Load() != epoch || a.muted.Load() {
				s.conn.CloseNow()
				clearAudio()
				for a.muted.Load() {
					select {
					case <-ctx.Done():
						return
					case <-a.control:
					}
				}
				epoch = a.epoch.Load()
				var err error
				s, err = open(epoch)
				if err != nil {
					fail()
					return
				}
				started = time.Now()
				reopen = false
				clearAudio()
				a.capture.Store(true)
			}
			select {
			case <-ctx.Done():
				return
			case <-a.control:
				continue
			case generation := <-a.overflow:
				if generation == a.audioEpoch.Load() {
					pressure++
					clearAudio()
					a.capture.Store(true)
					if pressure >= 3 {
						fail()
						return
					}
				}
			case <-s.done:
				if a.epoch.Load() != epoch || a.muted.Load() {
					continue
				}
				if time.Since(started) < time.Second {
					quickEnds++
				} else {
					quickEnds = 0
				}
				if s.err != nil || quickEnds >= 3 {
					fail()
					return
				}
				// The service may end an idle stream normally. Keep the existing audio
				// engine and reopen only the recognizer; no system replay of prior words.
				reopen = true
			case chunk := <-a.chunks:
				if chunk.epoch == a.audioEpoch.Load() && !a.muted.Load() {
					pending = append(pending, chunk.data...)
				}
				if len(pending) > 64000 {
					pressure++
					clearAudio()
					a.capture.Store(true)
					if pressure >= 3 {
						fail()
						return
					}
				}
			case <-tick.C:
				if a.muted.Load() || a.epoch.Load() != epoch {
					pending = nil
					continue
				}
				for len(pending) > 0 {
					n := min(len(pending), 6400)
					send, end := context.WithTimeout(ctx, 3*time.Second)
					e := s.Send(send, pending[:n])
					end()
					if e != nil {
						if a.epoch.Load() != epoch || a.muted.Load() {
							break
						}
						clearAudio()
						reopen = true
						break
					}
					pending = pending[n:]
					if len(pending) == 0 {
						pressure = 0
					}
				}
			}
		}
	}()
	return nil
}
func (a *doubaoCallAudio) SetMuted(muted bool) {
	if a.muted.Swap(muted) == muted {
		return
	}
	a.capture.Store(false)
	a.audioEpoch.Add(1)
	a.epoch.Add(1)
	a.mu.Lock()
	if a.stream != nil {
		a.stream.conn.CloseNow()
	}
	control := a.control
	a.mu.Unlock()
	select {
	case control <- struct{}{}:
	default:
	}
}
func (a *doubaoCallAudio) Play(p []byte, rate int) { a.native.Play(p, rate) }
func (a *doubaoCallAudio) Flush()                  { a.native.Flush() }
func (a *doubaoCallAudio) Stop() {
	a.stop.Do(func() {
		a.epoch.Add(1)
		a.mu.Lock()
		a.stopped = true
		cancel := a.cancel
		s := a.stream
		a.mu.Unlock()
		if cancel != nil {
			cancel()
		}
		if s != nil {
			s.conn.CloseNow()
		}
		a.nativeMu.Lock()
		a.native.Stop()
		a.nativeMu.Unlock()
	})
}

// Results contain the entire stream. Forward only the current utterance and
// retire definite ones, so old words cannot dispatch work twice or barge in.
type callUtterances struct {
	through float64
	partial string
	sent    string
}

func (u *callUtterances) update(r *doubaoResult, last bool, heard func(string, bool)) {
	if r != nil && len(r.Utterances) > 0 {
		var parts []string
		end := u.through
		definite := true
		for _, v := range r.Utterances {
			if v.EndTime <= u.through {
				continue
			}
			if text := strings.TrimSpace(v.Text); text != "" {
				parts = append(parts, text)
			}
			if v.EndTime > end {
				end = v.EndTime
			}
			definite = definite && v.Definite
		}
		text := strings.Join(parts, " ")
		if text == "" {
			return
		}
		u.partial = text
		if text != u.sent || definite || last {
			heard(text, definite || last)
			u.sent = text
		}
		if definite || last {
			u.through = end
			u.partial = ""
			u.sent = ""
		}
		return
	}
	// Without utterance metadata, hold cumulative text until the final stream
	// boundary. A partial would let the call invent several end-of-speech
	// boundaries and later replay the already committed prefix.
	if u.through == 0 && r != nil && strings.TrimSpace(r.Text) != "" {
		u.partial = strings.TrimSpace(r.Text)
	}
	if last && u.partial != "" {
		heard(u.partial, last)
		u.sent = u.partial
	}
	if last {
		u.partial = ""
		u.sent = ""
	}
}
