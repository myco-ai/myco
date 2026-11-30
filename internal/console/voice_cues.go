package console

import (
	"context"
	"strings"
	"sync"
	"time"
)

// speechText is read by barge-in on the call loop while model deltas arrive.
type speechText struct {
	mu   sync.Mutex
	text strings.Builder
}

func (s *speechText) WriteString(v string) (int, error) {
	s.mu.Lock()
	defer s.mu.Unlock()
	return s.text.WriteString(v)
}
func (s *speechText) String() string { s.mu.Lock(); defer s.mu.Unlock(); return s.text.String() }

type voiceAck struct {
	turn *voiceTurn
	text string
	at   time.Time
}

type voiceCue struct {
	pcm  []byte
	rate int
}

// Warm only a couple of neutral acknowledgements in the selected voice. The
// audio stays in memory for this call; no credentials or recordings go to disk.
func (c *voiceCall) warmCues() {
	for _, text := range []string{c.say("嗯。", "Mm-hm."), c.say("我看看。", "Let me check.")} {
		ctx, cancel := context.WithTimeout(c.ctx, 10*time.Second)
		var cue voiceCue
		overflow := false
		err := c.d.tts.Speak(ctx, text, func(pcm []byte, rate int) {
			if len(cue.pcm)+len(pcm) <= 256<<10 {
				cue.pcm = append(cue.pcm, pcm...)
				cue.rate = rate
			} else {
				overflow = true
			}
		})
		cancel()
		if err == nil && !overflow && cue.rate == 24000 && len(cue.pcm) > 0 && len(cue.pcm) <= cue.rate*2*3/2 && c.ctx.Err() == nil {
			c.cueMu.Lock()
			c.cues[text] = cue
			c.cueMu.Unlock()
		}
		if c.ctx.Err() != nil {
			return
		}
	}
}

func (c *voiceCall) cue(text string) bool {
	c.v.mu.Lock()
	muted := c.muted
	c.v.mu.Unlock()
	if muted {
		return false
	}
	if !c.d.backchannels || c.userSpeaking || c.speaking || (c.turn != nil && c.turn.playing.Load()) || c.ctx.Err() != nil || (!c.lastCue.IsZero() && time.Since(c.lastCue) < 8*time.Second) {
		return false
	}
	c.cueMu.Lock()
	cue, ok := c.cues[text]
	c.cueMu.Unlock()
	if !ok {
		return false
	}
	c.audioMu.Lock()
	defer c.audioMu.Unlock()
	if c.ctx.Err() != nil {
		return false
	}
	c.d.audio.Play(cue.pcm, cue.rate)
	c.cuePlaying = true
	c.speaking = true
	c.lastCue = time.Now()
	c.lastAck.Store(&voiceAck{text: normalizeSpeech(text), at: c.lastCue, turn: c.turn})
	return true
}

// SpeechActivity is optional: native AEC/VAD reports the microphone before
// ASR text arrives. Old recognizers still cancel a cue on any new transcript.
func (c *voiceCall) SpeechActivity(active bool) {
	c.do(func() {
		c.v.mu.Lock()
		muted := c.muted
		c.v.mu.Unlock()
		if muted {
			return
		}
		c.hasActivity = true
		c.userSpeaking = active
		c.lastSound = time.Now()
		if active {
			c.committed = ""
			c.quietAt = time.Time{}
			c.quietSeq++
			if c.cueTimer != nil {
				c.cueTimer.Stop()
			}
			if c.endTimer != nil {
				c.endTimer.Stop()
			}
			if c.turn != nil || c.speaking {
				c.interrupt()
			}
		} else {
			c.quietAt = time.Now()
			if c.partial != "" {
				c.armUtterance()
			}
		}
	})
}

func (c *voiceCall) armUtterance() {
	if c.endTimer != nil {
		c.endTimer.Stop()
	}
	if c.cueTimer != nil {
		c.cueTimer.Stop()
	}
	if c.hasActivity && c.userSpeaking {
		return
	}
	c.quietSeq++
	seq := c.quietSeq
	at := c.partialAt
	if c.d.backchannels {
		c.cueTimer = time.AfterFunc(c.afterSilence(450*time.Millisecond), func() {
			c.do(func() {
				if c.partial != "" && c.partialAt.Equal(at) && c.quietSeq == seq && !c.userSpeaking {
					if c.listeningCues < 1 && c.cue(c.say("嗯。", "Mm-hm.")) {
						c.listeningCues++
					}
				}
			})
		})
	}
	c.endTimer = time.AfterFunc(c.afterSilence(c.d.endOfSpeech), func() {
		c.do(func() {
			if c.partialAt.Equal(at) && c.quietSeq == seq && !c.userSpeaking {
				c.finishUtterance()
			}
		})
	})
}

func (c *voiceCall) waitingCue(t *voiceTurn) {
	if !c.d.backchannels {
		return
	}
	delay := c.afterSilence(450 * time.Millisecond)
	go func() {
		timer := time.NewTimer(delay)
		defer timer.Stop()
		for {
			select {
			case <-c.ctx.Done():
				return
			case <-t.done:
				return
			case <-timer.C:
				c.do(func() {
					if c.turn == t && (t.waiting.Load() || !t.audible.Load()) && t.cues < 2 && c.partial == "" && !c.userSpeaking {
						if c.cue(c.say("我看看。", "Let me check.")) {
							t.cues++
						}
					}
				})
				timer.Reset(2 * time.Second)
			}
		}
	}()
}

// Use microphone silence time rather than the arrival of a tardy ASR result.
func (c *voiceCall) afterSilence(delay time.Duration) time.Duration {
	if c.hasActivity && !c.quietAt.IsZero() {
		delay = time.Until(c.quietAt.Add(delay))
		if delay < 0 {
			return 0
		}
	}
	return delay
}

// Reuse the warmed voice for model-generated acknowledgements too, and do not
// repeat a phrase that the waiting cue just played.
func (c *voiceCall) saySentence(ctx context.Context, t *voiceTurn, text string, play func([]byte, int)) error {
	if !c.d.backchannels {
		return c.d.tts.Speak(ctx, text, play)
	}
	key := normalizeSpeech(text)
	isAck := key == normalizeSpeech(c.say("嗯。", "Mm-hm.")) || key == normalizeSpeech(c.say("我看看。", "Let me check."))
	if !isAck {
		return c.d.tts.Speak(ctx, text, play)
	}
	canDedup := key == normalizeSpeech(c.say("我看看。", "Let me check."))
	if prev := c.lastAck.Load(); canDedup && prev != nil && prev.turn == t && prev.text == key && time.Since(prev.at) < 3*time.Second {
		return nil
	}
	first, skip := true, false
	deliver := func(pcm []byte, rate int) {
		if ctx.Err() != nil {
			return
		}
		if first {
			first = false
			if prev := c.lastAck.Load(); canDedup && prev != nil && prev.turn == t && prev.text == key && time.Since(prev.at) < 3*time.Second {
				skip = true
			} else {
				at := time.Now()
				c.lastAck.Store(&voiceAck{text: key, at: at, turn: t})
				c.do(func() { c.lastCue = at })
			}
		}
		if !skip {
			play(pcm, rate)
		}
	}
	c.cueMu.Lock()
	var cached voiceCue
	for name, v := range c.cues {
		if normalizeSpeech(name) == key {
			cached = v
			break
		}
	}
	c.cueMu.Unlock()
	if len(cached.pcm) > 0 {
		if ctx.Err() != nil {
			return ctx.Err()
		}
		deliver(cached.pcm, cached.rate)
		return nil
	}
	return c.d.tts.Speak(ctx, text, deliver)
}
