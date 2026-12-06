package console

import (
	"context"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/myco-ai/myco/internal/api"
)

type asideVoiceHub struct {
	voiceHub
	available bool
	calls     int
}

func (h *asideVoiceHub) AsideAvailable() bool { return h.available }
func (h *asideVoiceHub) AskSelf(context.Context, string) (string, error) {
	h.calls++
	return "private answer", nil
}
func TestVoiceAsideGatingAndCallLimit(t *testing.T) {
	for _, kv := range os.Environ() {
		k, _, _ := strings.Cut(kv, "=")
		if strings.HasPrefix(k, "MYCO_") || strings.HasPrefix(k, "CLAUDE") {
			t.Setenv(k, "")
		}
	}
	h := &asideVoiceHub{}
	c := &voiceCall{d: voiceDeps{hub: h}}
	has := func() bool {
		for _, tool := range c.tools() {
			if tool.Function.Name == "ask_self" {
				return true
			}
		}
		return false
	}
	if has() {
		t.Fatal("unsupported tool advertised")
	}
	h.available = true
	if !has() {
		t.Fatal("supported tool missing")
	}
	call := toolCall{}
	call.Function.Name = "ask_self"
	call.Function.Arguments = `{"question":"what did we decide?"}`
	for i := 0; i < 10; i++ {
		if out := c.runTool(context.Background(), call); !strings.Contains(out, "private answer") {
			t.Fatal(out)
		}
	}
	if out := c.runTool(context.Background(), call); !strings.Contains(out, "limit") {
		t.Fatal(out)
	}
	if h.calls != 10 || !c.privateAside.Load() {
		t.Fatal("bound/taint missing")
	}
	for _, lang := range []string{"en", "zh"} {
		if !strings.Contains(voiceSystemPrompt(lang, "agent", ""), "ask_self") || toolAck(lang, "ask_self") == "" {
			t.Fatal("missing prompt/ack")
		}
	}
}
func TestVoiceAsideNeverPersistsDerivedSpeech(t *testing.T) {
	for _, kv := range os.Environ() {
		k, _, _ := strings.Cut(kv, "=")
		if strings.HasPrefix(k, "MYCO_") || strings.HasPrefix(k, "CLAUDE") {
			t.Setenv(k, "")
		}
	}
	dir := t.TempDir()
	v := &voice{logPath: filepath.Join(dir, "log.json"), changed: make(chan struct{})}
	c := &voiceCall{v: v}
	v.call = c
	c.privateAside.Store(true)
	v.add(VoiceEvent{Kind: vAssistant, Text: "private answer"})
	v.update(1, "private derived gist", false)
	raw, e := os.ReadFile(v.logPath)
	if e != nil || strings.Contains(string(raw), "private") {
		t.Fatalf("privacy %s %v", raw, e)
	}
	if lines := memoOf([]chatMsg{{Role: "assistant", Content: "private answer", Private: true}}); len(lines) != 0 {
		t.Fatal(lines)
	}
}
