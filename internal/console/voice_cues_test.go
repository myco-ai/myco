package console

import (
	"context"
	"strings"
	"sync"
	"testing"
	"time"
)

type heldSpeech struct {
	first, release chan struct{}
	once           sync.Once
}

func (s *heldSpeech) Speak(ctx context.Context, text string, play func([]byte, int)) error {
	if text == "嗯。" || text == "我看看。" {
		play([]byte{1, 0}, 24000)
		return nil
	}
	s.once.Do(func() { close(s.first) })
	<-s.release
	// Deliberately ignore cancellation, like a tardy provider callback.
	play([]byte{2, 0}, 24000)
	return nil
}
func cueReady(c *voiceCall) bool  { c.cueMu.Lock(); defer c.cueMu.Unlock(); return len(c.cues) == 2 }
func audioCount(a *fakeAudio) int { a.mu.Lock(); defer a.mu.Unlock(); return a.played }
func loopSync(c *voiceCall, f func()) {
	done := make(chan struct{})
	c.do(func() { f(); close(done) })
	<-done
}

// No filler of its own: nothing in the person's pause, and no "let me
// check" while the reply is still coming when nothing is being looked up.
func TestVoiceSaysNoFillerInPausesOrWhileThinking(t *testing.T) {
	_, c, a := newTestCall(t, &scriptModel{}, &fakeHub{}, func(d *voiceDeps) { d.backchannels = true; d.endOfSpeech = 2 * time.Second })
	waitFor(t, "warm cues", func() bool { return cueReady(c) })
	c.SpeechActivity(true)
	c.Heard("我想先说清楚需求", false)
	c.SpeechActivity(false)
	time.Sleep(1200 * time.Millisecond)
	if n := audioCount(a); n != 0 {
		t.Fatalf("a filler played in the pause (%d chunks)", n)
	}
}

func TestVoiceBargeInRejectsLateProviderAudio(t *testing.T) {
	s := &heldSpeech{first: make(chan struct{}), release: make(chan struct{})}
	t.Cleanup(func() {
		select {
		case <-s.release:
		default:
			close(s.release)
		}
	})
	_, c, a := newTestCall(t, &scriptModel{replies: []chatMsg{{Role: "assistant", Content: "这是正在生成的回答。"}}}, &fakeHub{}, func(d *voiceDeps) { d.backchannels = true; d.tts = s })
	waitFor(t, "warm cues", func() bool { return cueReady(c) })
	c.Heard("现在进展怎么样", true)
	select {
	case <-s.first:
	case <-time.After(time.Second):
		t.Fatal("sentence was not streamed to TTS")
	}
	turnOn := false
	waitFor(t, "reply turn", func() bool { loopSync(c, func() { turnOn = c.turn != nil }); return turnOn })
	c.SpeechActivity(true)
	loopSync(c, func() {
		if c.turn != nil {
			t.Error("barge-in did not cancel model turn")
		}
	})
	n := audioCount(a)
	loopSync(c, func() {
		for _, m := range c.history {
			if m.Role == "assistant" && strings.Contains(m.Content, "这是正在生成") {
				t.Error("unplayed text leaked into model history")
			}
		}
	})
	close(s.release)
	time.Sleep(80 * time.Millisecond)
	if audioCount(a) != n {
		t.Fatal("late audio arrived after Flush")
	}
}

func TestVoiceFirstClauseStreamsBeforeWholeAnswer(t *testing.T) {
	_, c, a := newTestCall(t, &scriptModel{slow: 10 * time.Millisecond, replies: []chatMsg{{Role: "assistant", Content: "可以，我先看一下，这后面是刻意写得很长的解释，确保第一段音频播放时整个回复还没有生成完成。"}}}, &fakeHub{})
	c.Heard("请说说目前的情况", true)
	waitFor(t, "first clause", func() bool { return audioCount(a) > 0 })
	loopSync(c, func() {
		if c.turn == nil {
			t.Error("waited for the entire answer before audio")
		}
	})
}

type readVoiceHub struct {
	*fakeHub
	reads []string
}

func (h *readVoiceHub) Read(_ context.Context, name string, _ map[string]string) string {
	h.mu.Lock()
	defer h.mu.Unlock()
	h.reads = append(h.reads, name)
	return `{"state":"working"}`
}
func TestVoiceReadToolsAnswerWithoutDispatch(t *testing.T) {
	for _, name := range []string{"agent_status", "latest_release", "project_info", "project_document", "quota"} {
		t.Run(name, func(t *testing.T) {
			h := &readVoiceHub{fakeHub: &fakeHub{}}
			tc := toolCall{ID: "read", Type: "function"}
			tc.Function.Name = name
			tc.Function.Arguments = `{"document":"guide"}`
			_, c, _ := newTestCall(t, &scriptModel{replies: []chatMsg{{Role: "assistant", ToolCalls: []toolCall{tc}}, {Role: "assistant", Content: "目前还在处理。"}}}, h.fakeHub, func(d *voiceDeps) { d.hub = h })
			c.Heard("查询一下", true)
			waitFor(t, "read done", func() bool {
				done := false
				loopSync(c, func() { done = c.turn == nil && len(c.history) > 1 })
				return done
			})
			h.mu.Lock()
			defer h.mu.Unlock()
			if len(h.told) != 0 || len(h.reads) != 1 {
				t.Fatal(h.reads, h.told)
			}
		})
	}
}

func TestVoiceRecognizerRestartKeepsUnfinishedUtterance(t *testing.T) {
	v, c, a := newTestCall(t, &scriptModel{}, &fakeHub{}, func(d *voiceDeps) { d.backchannels = true })
	c.SpeechActivity(true)
	c.Heard("请查项目", true)
	c.Heard("里的文档", false)
	loopSync(c, func() {
		if c.turn != nil || c.partial != "请查项目 里的文档" {
			t.Error("ASR restart lost words or answered over active speech")
		}
	})
	if audioCount(a) != 0 {
		t.Fatal("audio while user was speaking")
	}
	c.SpeechActivity(false)
	waitFor(t, "combined utterance", func() bool { return has(v, vUser, "请查项目 里的文档") })
}

type immediatelyPlayedAudio struct{ fakeAudio }

func (a *immediatelyPlayedAudio) Play(pcm []byte, rate int) {
	a.fakeAudio.Play(pcm, rate)
	a.ev.Played()
}
func TestVoiceImmediatePlaybackCompletionDoesNotLeaveSpeakingState(t *testing.T) {
	a := &immediatelyPlayedAudio{}
	_, c, _ := newTestCall(t, &scriptModel{replies: []chatMsg{{Role: "assistant", Content: "你好。"}}}, &fakeHub{}, func(d *voiceDeps) { d.audio = a })
	a.ev = c
	c.Heard("现在情况如何", true)
	waitFor(t, "playback completed", func() bool {
		done := false
		loopSync(c, func() { done = c.turn == nil && !c.speaking && len(c.history) > 1 })
		return done
	})
}

func TestVoiceCachedAcknowledgementIsNotRepeatedByModel(t *testing.T) {
	_, c, a := newTestCall(t, &scriptModel{}, &fakeHub{}, func(d *voiceDeps) { d.backchannels = true })
	waitFor(t, "warm cues", func() bool { return cueReady(c) })
	for i := 0; i < 2; i++ {
		if err := c.saySentence(context.Background(), nil, "我看看。", a.Play); err != nil {
			t.Fatal(err)
		}
	}
	if audioCount(a) != len([]rune("我看看。"))*2 {
		t.Fatal("the same acknowledgement played twice")
	}
}

func TestVoiceMutedMicrophoneActivityDoesNotInterruptReply(t *testing.T) {
	s := &heldSpeech{first: make(chan struct{}), release: make(chan struct{})}
	defer close(s.release)
	v, c, _ := newTestCall(t, &scriptModel{replies: []chatMsg{{Role: "assistant", Content: "这是回答。"}}}, &fakeHub{}, func(d *voiceDeps) { d.tts = s; d.backchannels = true })
	c.Heard("现在情况如何", true)
	select {
	case <-s.first:
	case <-time.After(time.Second):
		t.Fatal("no reply")
	}
	v.mu.Lock()
	c.muted = true
	v.mu.Unlock()
	c.SpeechActivity(true)
	loopSync(c, func() {
		if c.turn == nil || c.userSpeaking {
			t.Error("muted activity interrupted reply")
		}
	})
}

func TestVoiceAcknowledgementDedupIsScopedToTurn(t *testing.T) {
	_, c, a := newTestCall(t, &scriptModel{}, &fakeHub{}, func(d *voiceDeps) { d.backchannels = true })
	waitFor(t, "warm cues", func() bool { return cueReady(c) })
	first, second := &voiceTurn{}, &voiceTurn{}
	for _, turn := range []*voiceTurn{first, first, second} {
		if err := c.saySentence(context.Background(), turn, "我看看。", a.Play); err != nil {
			t.Fatal(err)
		}
	}
	want := len([]rune("我看看。")) * 4
	if audioCount(a) != want {
		t.Fatal("dedup crossed a turn", audioCount(a), want)
	}
	for i := 0; i < 2; i++ {
		if err := c.saySentence(context.Background(), second, "嗯。", a.Play); err != nil {
			t.Fatal(err)
		}
	}
	if audioCount(a) != want+len([]rune("嗯。"))*4 {
		t.Fatal("suppressed a substantive short answer")
	}
}

func TestVoiceRejectsIncompleteToolStreams(t *testing.T) {
	for _, body := range []string{
		`data: {"choices":[{"delta":{"content":"partial"}}]}` + "\n\n",
		`data: {"choices":[{"delta":{},"finish_reason":"length"}]}` + "\n\ndata: [DONE]\n\n",
		`data: {"choices":[{"delta":{"tool_calls":[{"index":0,"id":"a","function":{"name":"do_work","arguments":"{"}}]}}]}` + "\n\ndata: [DONE]\n\n",
		`data: {"error":{"message":"fake-secret-provider-key"}}` + "\n\n",
	} {
		_, err := readChatStream(strings.NewReader(body), nil, nil)
		if err == nil || strings.Contains(err.Error(), "fake-secret-provider-key") {
			t.Fatal("accepted incomplete stream or leaked provider error", err)
		}
	}
}

// playingSpeech plays its first sound at once, then keeps talking until cut off.
type playingSpeech struct{}

func (playingSpeech) Speak(ctx context.Context, text string, play func([]byte, int)) error {
	play([]byte{3, 0}, 24000)
	<-ctx.Done()
	return ctx.Err()
}

// While the reply is heard, a sound on the microphone alone (a cough, a key,
// the reply's own voice not fully cancelled) does not cut it off mid-word;
// the person's words do.
func TestVoiceSoundAloneDoesNotCutOffAReplyBeingHeard(t *testing.T) {
	_, c, _ := newTestCall(t, &scriptModel{replies: []chatMsg{{Role: "assistant", Content: "这是一个比较长的回答。"}}}, &fakeHub{}, func(d *voiceDeps) { d.tts = playingSpeech{} })
	c.Heard("现在情况如何", true)
	waitFor(t, "reply playing", func() bool {
		on := false
		loopSync(c, func() { on = c.turn != nil && c.speaking })
		return on
	})
	c.SpeechActivity(true)
	c.SpeechActivity(false)
	loopSync(c, func() {
		if c.turn == nil || !c.speaking {
			t.Error("a sound alone cut off the reply")
		}
	})
	c.SpeechActivity(true)
	c.Heard("等一下先别说", false)
	loopSync(c, func() {
		if c.turn != nil || c.speaking {
			t.Error("the person's words did not cut in")
		}
	})
}
