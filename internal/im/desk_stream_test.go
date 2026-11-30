package im

import (
	"context"
	"encoding/json"
	"errors"
	"io"
	"net/http"
	"net/http/httptest"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/myco-ai/myco/internal/frontdesk"
)

func TestDeskLLMStreamsTextAndPreservesToolReasoning(t *testing.T) {
	gotText := make(chan struct{})
	var once sync.Once
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		var req map[string]json.RawMessage
		_ = json.NewDecoder(r.Body).Decode(&req)
		if string(req["stream"]) != "true" || req["temperature"] != nil || r.Header.Get("Authorization") != "Bearer fake-test-key" {
			t.Error("stream/auth/Kimi sampling contract")
		}
		w.Header().Set("Content-Type", "text/event-stream")
		_, _ = io.WriteString(w, "data: {\"choices\":[{\"delta\":{\"reasoning_content\":\"private reasoning\",\"content\":\"先看看\",\"tool_calls\":[{\"index\":0,\"id\":\"read1\",\"function\":{\"name\":\"agent_status\",\"arguments\":\"{\"}}]}}]}\n\n")
		w.(http.Flusher).Flush()
		select {
		case <-gotText:
		case <-r.Context().Done():
			return
		case <-time.After(time.Second):
			t.Error("no incremental text before response ended")
			return
		}
		_, _ = io.WriteString(w, "data: {\"choices\":[{\"delta\":{\"tool_calls\":[{\"index\":0,\"function\":{\"arguments\":\"}\"}}]},\"finish_reason\":\"tool_calls\"}]}\n\ndata: [DONE]\n\n")
	}))
	defer srv.Close()
	ctx, cancel := context.WithTimeout(context.Background(), 2*time.Second)
	defer cancel()
	var text strings.Builder
	reply, err := (LLM{BaseURL: srv.URL, Model: "kimi-k3.1-pro", Key: "fake-test-key"}).Stream(ctx, nil, deskTools, func(s string) { text.WriteString(s); once.Do(func() { close(gotText) }) })
	if err != nil || text.String() != "先看看" || reply.ReasoningContent != "private reasoning" || len(reply.ToolCalls) != 1 || reply.ToolCalls[0].Function.Arguments != "{}" {
		t.Fatalf("%+v %q %v", reply, text.String(), err)
	}
}

type incrementalModel struct {
	scripted
	release chan struct{}
	fail    bool
}

func (m *incrementalModel) Stream(ctx context.Context, _ []deskMsg, _ []deskTool, delta func(string)) (deskMsg, error) {
	delta("我在处理，")
	select {
	case <-m.release:
	case <-ctx.Done():
		return deskMsg{}, ctx.Err()
	}
	if m.fail {
		return deskMsg{}, errors.New("failed")
	}
	delta("目前没有新结果。")
	return say("我在处理，目前没有新结果。"), nil
}
func TestDeskEditsOnePartialMessageWithoutDispatch(t *testing.T) {
	b, ad, hub, cancel := newTestBridge(t)
	defer cancel()
	m := &incrementalModel{release: make(chan struct{})}
	defer func() {
		select {
		case <-m.release:
		default:
			close(m.release)
		}
	}()
	b.SetModel(m)
	b.Handle(Inbound{ChatID: "demo-chat", MessageID: "demo1", ThreadKey: "demo-chat", UserID: "ou_owner", Text: "进度如何"})
	eventually(t, "partial status", func() bool { return ad.last("status").text == "我在处理，" })
	if hub.nsent() != 0 {
		t.Fatal("read-only conversation dispatched work")
	}
	first := ad.last("status").id
	close(m.release)
	eventually(t, "final update", func() bool { return ad.last("update").text == "我在处理，目前没有新结果。" })
	eventually(t, "history saved", func() bool { c := b.conv("demo-chat"); return c != nil && len(c.Desk) > 0 })
	if ad.last("update").id != first || ad.last("post").text != "" {
		t.Fatal("stream flooded separate messages")
	}
}

type readHub struct {
	*fakeHub
	muRead sync.Mutex
	reads  []string
	scopes []frontdesk.Scope
}

func (h *readHub) Read(_ context.Context, s frontdesk.Scope, name string, _ map[string]string) string {
	h.muRead.Lock()
	defer h.muRead.Unlock()
	h.reads = append(h.reads, name)
	h.scopes = append(h.scopes, s)
	return `{"state":"working"}`
}
func TestDeskReadToolsDoNotDispatch(t *testing.T) {
	newReadBridge := func(t *testing.T) (*Bridge, *fakeAdapter, *readHub) {
		ad := &fakeAdapter{}
		h := &readHub{fakeHub: newFakeHub()}
		b, err := New(Config{Name: "demo", Platform: "feishu", Owner: "ou_owner", OwnerName: "Owner", Agent: "coder", Project: "demo"}, ad, h, stateDir(t), nil)
		if err != nil {
			t.Fatal(err)
		}
		return b, ad, h
	}
	for _, name := range []string{"agent_status", "latest_release", "project_info", "project_document", "quota"} {
		t.Run(name, func(t *testing.T) {
			b, ad, h := newReadBridge(t)
			b.SetModel(&scripted{replies: []deskMsg{call(name, `{"document":"guide"}`), say("查到了。")}})
			in := Inbound{ChatID: "demo", MessageID: "read", ThreadKey: "demo", UserID: "ou_owner", Text: "查询"}
			if !b.desk(context.Background(), in, Ref{ChatID: "demo"}, nil, "Owner", in.Text) || ad.last("post").text != "查到了。" {
				t.Fatal("missing read reply")
			}
			if h.nsent() != 0 {
				t.Fatal("query became a task")
			}
			if len(h.reads) != 1 || !h.scopes[0].Private || h.scopes[0].Project != "demo" {
				t.Fatal(h.reads, h.scopes)
			}
		})
	}
	b, _, h := newReadBridge(t)
	for _, in := range []Inbound{{UserID: "someone"}, {UserID: "ou_owner", Group: true}} {
		for _, name := range []string{"quota", "project_info", "project_document"} {
			c := call(name, `{}`).ToolCalls[0]
			if out := b.deskTool(context.Background(), in, Ref{}, c, "", "query"); !strings.Contains(out, "private owner") {
				t.Fatal(out)
			}
		}
	}
	if len(h.reads) != 0 {
		t.Fatal("private reads crossed the platform identity boundary")
	}
}

func TestStreamingFailureCannotDispatchUnclassifiedWork(t *testing.T) {
	b, ad, h, cancel := newTestBridge(t)
	defer cancel()
	release := make(chan struct{})
	close(release)
	b.SetModel(&incrementalModel{release: release, fail: true})
	b.Handle(Inbound{ChatID: "demo", MessageID: "err", ThreadKey: "demo", UserID: "ou_owner", Text: "项目记忆是什么"})
	eventually(t, "failed read feedback", func() bool { return strings.Contains(ad.last("update").text, "请再试一次") })
	if h.nsent() != 0 {
		t.Fatal("provider failure silently dispatched work")
	}
}

func TestDeskStreamErrorsAreSanitized(t *testing.T) {
	for _, status := range []int{http.StatusUnauthorized, http.StatusOK} {
		t.Run(http.StatusText(status), func(t *testing.T) {
			srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
				w.Header().Set("Content-Type", "text/event-stream")
				w.WriteHeader(status)
				_, _ = io.WriteString(w, `data: {"error":{"message":"fake-secret-key"}}`+"\n\n")
			}))
			defer srv.Close()
			_, err := (LLM{BaseURL: srv.URL, Key: "fake-secret-key"}).Stream(context.Background(), nil, nil, nil)
			if err == nil || strings.Contains(err.Error(), "fake-secret-key") {
				t.Fatalf("unsafe error: %v", err)
			}
		})
	}
}

func TestDeskRejectsIncompleteAndMalformedToolResponses(t *testing.T) {
	for _, body := range []string{
		`data: {"choices":[{"delta":{"content":"partial"}}]}` + "\n\n",
		`data: {"choices":[{"delta":{},"finish_reason":"length"}]}` + "\n\ndata: [DONE]\n\n",
		`data: {"choices":[{"delta":{"tool_calls":[{"index":0,"id":"a","function":{"name":"tell","arguments":"{"}}]}}]}` + "\n\ndata: [DONE]\n\n",
		`{"choices":[{"message":{"tool_calls":[{"id":"a","function":{"name":"tell","arguments":"{"}}]}}]}`,
		`{"choices":[{"message":{"content":"partial"},"finish_reason":"content_filter"}]}`,
	} {
		t.Run(body[:20], func(t *testing.T) {
			srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
				if strings.HasPrefix(body, "{") {
					w.Header().Set("Content-Type", "application/json")
				}
				_, _ = io.WriteString(w, body)
			}))
			defer srv.Close()
			_, err := (LLM{BaseURL: srv.URL}).Stream(context.Background(), nil, nil, nil)
			if err == nil {
				t.Fatal("accepted incomplete tool response")
			}
		})
	}
}
