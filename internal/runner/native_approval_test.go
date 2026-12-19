package runner

import (
	"context"
	"errors"
	"fmt"
	"strings"
	"sync/atomic"
	"testing"
	"time"

	"github.com/myco-ai/myco/internal/api"
	"github.com/myco-ai/myco/internal/harness"
)

type nativeTestHub struct {
	*fakeHub
	owner     string
	ownerID   string
	question  string
	questions chan *api.Message
	progress  []string
	askError  bool
	sequence  int
}

func nativeHub(task api.Message) *nativeTestHub {
	return &nativeTestHub{fakeHub: newFakeHub(task), owner: "owner", ownerID: "owner-id", questions: make(chan *api.Message, 10)}
}
func (h *nativeTestHub) Me(context.Context) (*api.Agent, error) {
	h.mu.Lock()
	defer h.mu.Unlock()
	return &api.Agent{Owner: h.owner, OwnerID: h.ownerID}, nil
}
func (h *nativeTestHub) Progress(_ context.Context, id, body string, _ bool) (*api.Message, error) {
	h.mu.Lock()
	defer h.mu.Unlock()
	h.progress = append(h.progress, body)
	return &api.Message{}, nil
}
func (h *nativeTestHub) AskRunning(_ context.Context, id, body string) (*api.Message, error) {
	h.mu.Lock()
	defer h.mu.Unlock()
	if h.askError {
		return nil, errors.New("unsupported")
	}
	h.sequence++
	q := &api.Message{ID: fmt.Sprintf("q%d", h.sequence), Body: body}
	h.question = q.ID
	h.questions <- q
	return q, nil
}
func (h *nativeTestHub) CancelAsk(_ context.Context, id, q, body string) error {
	h.mu.Lock()
	defer h.mu.Unlock()
	if h.question == q {
		h.question = ""
	}
	return nil
}
func (h *nativeTestHub) GetMessage(ctx context.Context, id string) (*api.Message, error) {
	h.mu.Lock()
	defer h.mu.Unlock()
	return &api.Message{ID: id, Status: h.status[id], Asking: h.question}, nil
}
func nativeRequest() harness.NativeApproval {
	return harness.NativeApproval{ID: "native-1", Tool: "Bash", Operation: "run the scoped operation", Delta: "sandboxed workspace -> unsandboxed command (including outside-workspace writes and network)", RequiredAccess: harness.AccessFull}
}
func TestNativeApprovalFakeHarnessDenyContinues(t *testing.T) {
	for _, tc := range []struct {
		name, from string
		policy     harness.NativeApprovalPolicy
		limit      harness.Access
		want       string
	}{
		{"deny", "@console:owner", harness.NativeApprovalDeny, harness.AccessFull, "is deny"},
		{"peer", "other-agent", harness.NativeApprovalAsk, harness.AccessFull, "peer tasks"},
		{"other_person", "@console:other", harness.NativeApprovalAsk, harness.AccessFull, "personally"},
		{"limit", "@console:owner", harness.NativeApprovalAsk, harness.AccessWorkspace, "access limit"},
	} {
		t.Run(tc.name, func(t *testing.T) {
			task := api.Message{ID: "task", Type: "task", From: tc.from, ThreadID: "th"}
			hub := nativeHub(task)
			f := fakeHarness{fn: func(req harness.Request) (harness.Result, error) {
				if req.OnNativeApproval(context.Background(), nativeRequest()) {
					t.Error("unexpected grant")
				}
				return harness.Result{Output: "continued"}, nil
			}}
			r := New(hub, f, NewMemorySessions(), nil, Options{Self: "agent", Once: true, NativeApprovalPolicy: tc.policy, MaxAccess: tc.limit}, quiet())
			r.Handle(context.Background(), task)
			if hub.replies[task.ID] != "continued" || len(hub.progress) != 1 || !strings.Contains(hub.progress[0], tc.want) || !strings.Contains(hub.progress[0], "runner.native_approval: ask") {
				t.Fatalf("reply=%v progress=%v", hub.replies, hub.progress)
			}
		})
	}
}
func TestNativeApprovalFreshAnswerEveryRetry(t *testing.T) {
	task := api.Message{ID: "task", Type: "task", From: "@console:owner", ThreadID: "th"}
	hub := nativeHub(task)
	ctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
	defer cancel()
	var r *Runner
	granted := make(chan bool, 2)
	f := fakeHarness{fn: func(req harness.Request) (harness.Result, error) {
		for i := 0; i < 2; i++ {
			in := nativeRequest()
			if i == 1 {
				in.ID = "retry-2"
				in.Delta = "retry: add network and writes outside cwd"
			}
			granted <- req.OnNativeApproval(ctx, in)
		}
		return harness.Result{Output: "continued"}, nil
	}}
	r = New(hub, f, NewMemorySessions(), nil, Options{Self: "agent", NativeApprovalPolicy: harness.NativeApprovalAsk, MaxAccess: harness.AccessFull}, quiet())
	done := make(chan struct{})
	go func() { r.Handle(ctx, task); close(done) }()
	var prior string
	for i := 0; i < 2; i++ {
		var q *api.Message
		select {
		case q = <-hub.questions:
		case <-ctx.Done():
			t.Fatal(ctx.Err())
		}
		if !strings.Contains(q.Body, "Permission change:") || !strings.Contains(q.Body, "1. Approve once") {
			t.Fatal(q.Body)
		}
		if i == 1 && q.ID == prior {
			t.Fatal("reused question")
		}
		if i == 1 {
			r.routeSteer(ctx, quiet(), api.Message{ID: "stale", ReplyTo: task.ID, From: task.From, Answers: prior, Body: "1"})
			select {
			case <-granted:
				t.Fatal("stale answer granted")
			case <-time.After(20 * time.Millisecond):
			}
		}
		hub.mu.Lock()
		hub.question = ""
		hub.mu.Unlock()
		if !r.routeSteer(ctx, quiet(), api.Message{ID: "answer", ReplyTo: task.ID, From: task.From, Answers: q.ID, Body: "1"}) {
			t.Fatal("answer not routed")
		}
		select {
		case ok := <-granted:
			if !ok {
				t.Fatal("owner answer denied")
			}
		case <-ctx.Done():
			t.Fatal(ctx.Err())
		}
		prior = q.ID
	}
	select {
	case <-done:
	case <-ctx.Done():
		t.Fatal(ctx.Err())
	}
	if hub.replies[task.ID] != "continued" {
		t.Fatal(hub.replies)
	}
}
func TestNativeApprovalChangedOwnerAndCancellationDeny(t *testing.T) {
	for _, change := range []string{"owner", "limit", "cancel", "decline", "unavailable", "task_closed", "new_question"} {
		t.Run(change, func(t *testing.T) {
			task := api.Message{ID: "task", Type: "task", From: "@console:owner"}
			hub := nativeHub(task)
			var limit atomic.Int64
			limit.Store(3)
			r := New(hub, fakeHarness{}, NewMemorySessions(), nil, Options{NativeApprovalPolicy: harness.NativeApprovalAsk, MaxAccessFunc: func() harness.Access {
				if limit.Load() == 3 {
					return harness.AccessFull
				}
				return harness.AccessReadonly
			}}, quiet())
			r.trackTask(task.ID)
			hub.set(task.ID, "acked")
			req := harness.Request{NativeApprovalPolicy: harness.NativeApprovalAsk}
			var last atomic.Int64
			fn := r.nativeApprovalHandler(task, &req, &last)
			ctx, cancel := context.WithTimeout(context.Background(), time.Second)
			defer cancel()
			result := make(chan bool, 1)
			if change == "unavailable" {
				hub.askError = true
			}
			go func() { result <- fn(ctx, nativeRequest()) }()
			if change != "unavailable" {
				q := <-hub.questions
				hub.mu.Lock()
				hub.question = ""
				if change == "task_closed" {
					hub.status[task.ID] = "done"
				}
				if change == "new_question" {
					hub.question = "different-question"
				}
				if change == "owner" {
					hub.ownerID = "changed"
				}
				hub.mu.Unlock()
				if change == "limit" {
					limit.Store(1)
				}
				if change == "cancel" {
					cancel()
				} else {
					body := "1"
					if change == "decline" {
						body = "yes please"
					}
					r.routeSteer(context.Background(), quiet(), api.Message{ID: "ans", ReplyTo: task.ID, From: task.From, Answers: q.ID, Body: body})
				}
			}
			select {
			case ok := <-result:
				if ok {
					t.Fatal("unexpected grant")
				}
			case <-time.After(2 * time.Second):
				t.Fatal("hung")
			}
		})
	}
}
func TestNativeApprovalDefaultAndSecretRedaction(t *testing.T) {
	task := api.Message{ID: "task", Type: "task"}
	hub := nativeHub(task)
	f := fakeHarness{fn: func(req harness.Request) (harness.Result, error) {
		if req.OnNativeApproval != nil || req.NativeApprovalPolicy != "" {
			t.Fatal("default changed")
		}
		return harness.Result{Output: "ok"}, nil
	}}
	New(hub, f, NewMemorySessions(), nil, Options{}, quiet()).Handle(context.Background(), task)
	req := harness.Request{Env: []string{"MYCO_TOKEN=private-fixture"}}
	got := nativeApprovalText(&req, "echo private-fixture token=hidden-fixture --password flag-fixture Authorization: Bearer auth-fixture {\"api_key\":\"json-fixture\"}")
	if strings.Contains(got, "private-fixture") || strings.Contains(got, "hidden-fixture") || strings.Contains(got, "flag-fixture") || strings.Contains(got, "auth-fixture") || strings.Contains(got, "json-fixture") {
		t.Fatal("secret in question")
	}
}

func TestNativeApprovalNeverFlowsIntoPrivateAside(t *testing.T) {
	r := New(newFakeHub(), fakeHarness{}, NewMemorySessions(), nil, Options{}, quiet())
	req := harness.Request{NativeApprovalPolicy: harness.NativeApprovalAsk, OnNativeApproval: func(context.Context, harness.NativeApproval) bool {
		t.Fatal("aside inherited task approval")
		return true
	}}
	r.rememberAside("agent", req)
	got := r.asideRequest("")
	if got.NativeApprovalPolicy != "" || got.OnNativeApproval != nil || got.Access != harness.AccessReadonly {
		t.Fatal("native approval escaped into aside")
	}
}

func TestNativeApprovalDoesNotSwallowOtherQuestionAnswers(t *testing.T) {
	task := api.Message{ID: "task", Type: "task", From: "@console:owner"}
	hub := nativeHub(task)
	r := New(hub, fakeHarness{}, NewMemorySessions(), nil, Options{MaxAccess: harness.AccessFull}, quiet())
	r.trackTask(task.ID)
	hub.set(task.ID, "acked")
	ctx, cancel := context.WithCancelCause(context.Background())
	defer cancel(nil)
	r.setRunCancel(task.ID, cancel)
	req := harness.Request{NativeApprovalPolicy: harness.NativeApprovalAsk}
	var last atomic.Int64
	fn := r.nativeApprovalHandler(task, &req, &last)
	result := make(chan bool, 1)
	go func() { result <- fn(ctx, nativeRequest()) }()
	q := <-hub.questions
	// Use another question ID: this is a correction to the running task, not
	// an approval, and it must not disappear into the native waiting channel.
	r.routeSteer(context.Background(), quiet(), api.Message{ID: "foreign-answer", ReplyTo: task.ID, From: task.From, Answers: "another-question", Body: "changed requirements"})
	select {
	case ok := <-result:
		if ok {
			t.Fatal("foreign answer approved operation")
		}
	case <-time.After(2 * time.Second):
		t.Fatal("foreign answer lost")
	}
	steers := r.takeSteers(task.ID)
	if len(steers) != 1 || steers[0].ID != "foreign-answer" || context.Cause(ctx) != errSteered {
		t.Fatalf("steers=%v cause=%v question=%s", steers, context.Cause(ctx), q.ID)
	}
}

func TestNativeApprovalAdapterRevalidationFailureCanOnlyDeny(t *testing.T) {
	task := api.Message{ID: "task", Type: "task", From: "@console:owner"}
	hub := nativeHub(task)
	r := New(hub, fakeHarness{}, NewMemorySessions(), nil, Options{MaxAccess: harness.AccessFull}, quiet())
	req := harness.Request{NativeApprovalPolicy: harness.NativeApprovalAsk}
	var last atomic.Int64
	in := nativeRequest()
	in.RejectReason = "the write boundary changed after approval"
	if r.nativeApprovalHandler(task, &req, &last)(context.Background(), in) {
		t.Fatal("revalidation granted permission")
	}
	if len(hub.questions) != 0 || len(hub.progress) != 1 || !strings.Contains(hub.progress[0], in.RejectReason) {
		t.Fatal("did not report validation denial")
	}
}
