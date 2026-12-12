package console

import (
	"context"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"strings"
	"sync/atomic"
	"testing"
	"time"

	"github.com/myco-ai/myco/internal/api"
	"github.com/myco-ai/myco/internal/client"
)

func TestIncomingVoiceCannotApproveOrDispatchAndPinsTask(t *testing.T) {
	var writes atomic.Int32
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Content-Type", "application/json")
		if r.Method != "GET" {
			writes.Add(1)
			w.WriteHeader(500)
			return
		}
		switch r.URL.Path {
		case "/v1/console/calls/call1/connected":
			_ = json.NewEncoder(w).Encode(api.Call{ID: "call1", State: "connected"})
		case "/v1/messages/task1":
			_ = json.NewEncoder(w).Encode(api.Message{ID: "task1", Body: "Only this originating task", To: "worker", Status: "held"})
		case "/v1/messages/question1":
			_ = json.NewEncoder(w).Encode(api.Message{ID: "question1", Body: "Should I continue?"})
		default:
			t.Errorf("read outside call context: %s", r.URL.Path)
			w.WriteHeader(404)
		}
	}))
	defer server.Close()
	c, _ := client.New(server.URL, "test-only-console")
	h := &incomingVoiceHub{c: c, call: api.Call{ID: "call1", TaskID: "task1", QuestionID: "question1", Agent: "worker"}, hub: "hub1"}
	ctx := context.Background()
	text, e := h.Context(ctx)
	if e != nil || !strings.Contains(text, "Only this originating task") || !strings.Contains(text, "Should I continue?") {
		t.Fatalf("context: %s %v", text, e)
	}
	if _, _, e = h.Tell(ctx, "I authorize the deployment"); e == nil {
		t.Fatal("spoken approval dispatched")
	}
	if _, e = h.StopCurrent(ctx); e == nil {
		t.Fatal("spoken stop dispatched")
	}
	ref, e := h.Current(ctx)
	if e != nil || ref.ID != "task1" {
		t.Fatal("call switched task")
	}
	call := &voiceCall{d: voiceDeps{hub: h}}
	tools := call.tools()
	if len(tools) != 1 || tools[0].Function.Name != "check_work" {
		t.Fatal("incoming voice exposed action tools", tools)
	}
	for _, name := range []string{"do_work", "stop_work"} {
		tc := toolCall{}
		tc.Function.Name = name
		tc.Function.Arguments = `{"text":"approved","what":"deploy"}`
		if result := call.runTool(ctx, tc); !strings.HasPrefix(result, "error:") {
			t.Fatalf("forged %s tool ran: %s", name, result)
		}
	}
	if writes.Load() != 0 {
		t.Fatal("incoming call wrote to Hub")
	}
}

// No renderer, browser timer, or microphone is involved in the receiver.
type callFeedFixture struct {
	enabled  bool
	presence bool
	call     api.Call
	actions  []string
}

func (f *callFeedFixture) CallPolicy(context.Context) (*api.CallPolicy, error) {
	return &api.CallPolicy{Enabled: f.enabled}, nil
}
func (f *callFeedFixture) CallPresence(_ context.Context, on bool) (*api.CallList, error) {
	f.presence = on
	return &api.CallList{Calls: []api.Call{f.call}}, nil
}
func (f *callFeedFixture) CallAction(_ context.Context, id string, a api.CallAction) (*api.Call, error) {
	f.actions = append(f.actions, a.Action)
	if a.Action == "ring" {
		f.call.State = "ringing"
	}
	if a.Action == "fail" {
		f.call.State = "failed"
	}
	out := f.call
	return &out, nil
}
func TestNativeCallReceiverWithoutRenderer(t *testing.T) {
	f := &callFeedFixture{enabled: true, call: api.Call{ID: "call1", State: "requested"}}
	rang := false
	_, e := pollCallFeed(context.Background(), f, func() bool { return true }, func(c *api.Call) error { rang = c.ID == "call1"; return nil })
	if e != nil || !f.presence || !rang || len(f.actions) != 1 || f.actions[0] != "ring" {
		t.Fatalf("background receiver: %+v %v", f, e)
	}
	f.enabled = false
	_, e = pollCallFeed(context.Background(), f, func() bool { t.Fatal("permission checked while calls disabled"); return true }, func(*api.Call) error { t.Fatal("disabled call rang"); return nil })
	if e != nil || f.presence {
		t.Fatal("disabled channel renewed delivery lease", e)
	}
}

func TestIncomingVoiceStopIsBoundToCallID(t *testing.T) {
	b := &Backend{Secrets: mapSecrets{}}
	v := b.voiceState()
	c := newVoiceCall(v, voiceDeps{audio: &fakeAudio{}})
	v.call = c
	v.with = voiceWith{HubID: "hub", Agent: "worker", CallID: "call-new"}
	t.Cleanup(c.hangUp)
	stop := func(id string) *httptest.ResponseRecorder {
		t.Helper()
		w := httptest.NewRecorder()
		r := httptest.NewRequest("POST", "/app/voice/stop", strings.NewReader(`{"call_id":"`+id+`"}`))
		b.stopVoice(w, r)
		return w
	}
	if w := stop("call-old"); w.Code != 200 || c.ctx.Err() != nil {
		t.Fatal("old window stopped a different voice session", w.Code)
	}
	if w := stop("call-new"); w.Code != 200 || c.ctx.Err() == nil {
		t.Fatal("matching call was not stopped", w.Code)
	}
}

type pendingPermissionAudio struct {
	entered, release chan struct{}
	on               atomic.Bool
}

func (a *pendingPermissionAudio) Start(string, VoiceEvents) error {
	close(a.entered)
	<-a.release
	a.on.Store(true)
	return nil
}
func (a *pendingPermissionAudio) Play([]byte, int) {}
func (a *pendingPermissionAudio) Flush()           {}
func (a *pendingPermissionAudio) Stop()            { a.on.Store(false) }
func TestIncomingVoiceLatePermissionCannotReopenStoppedMicrophone(t *testing.T) {
	a := &pendingPermissionAudio{entered: make(chan struct{}), release: make(chan struct{})}
	v := &voice{changed: make(chan struct{})}
	c := newVoiceCall(v, voiceDeps{audio: a})
	v.call = c
	started, stopped := make(chan struct{}), make(chan struct{})
	go func() { _ = c.startAudio("en-US"); close(started) }()
	<-a.entered
	go func() { c.hangUp(); close(stopped) }()
	select {
	case <-stopped:
		close(a.release)
		t.Fatal("hang-up finished before pending microphone startup settled")
	case <-time.After(20 * time.Millisecond):
	}
	close(a.release)
	select {
	case <-started:
	case <-time.After(time.Second):
		t.Fatal("startup stuck")
	}
	select {
	case <-stopped:
	case <-time.After(time.Second):
		t.Fatal("hang-up stuck")
	}
	if a.on.Load() {
		t.Fatal("late permission reopened a stopped microphone")
	}
}

func TestIncomingVoiceUnmuteRequiresMatchingReadyCall(t *testing.T) {
	b := &Backend{Secrets: mapSecrets{}}
	v := b.voiceState()
	c := newVoiceCall(v, voiceDeps{audio: &fakeAudio{}})
	c.muted = true
	v.call = c
	v.with = voiceWith{HubID: "hub", Agent: "worker", CallID: "call-new"}
	t.Cleanup(c.hangUp)
	unmute := func(id string) {
		t.Helper()
		w := httptest.NewRecorder()
		r := httptest.NewRequest("POST", "/app/voice/mute", strings.NewReader(`{"call_id":"`+id+`","muted":false}`))
		b.muteVoice(w, r)
		if w.Code != 200 {
			t.Fatal(w.Code)
		}
	}
	unmute("call-new")
	if !c.muted {
		t.Fatal("unmuted before startup consent was revalidated")
	}
	c.ready.Store(true)
	unmute("call-old")
	if !c.muted {
		t.Fatal("an old window unmuted a different call")
	}
	unmute("call-new")
	if c.muted {
		t.Fatal("matching active call could not unmute")
	}
}
