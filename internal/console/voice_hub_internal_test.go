package console

import (
	"context"
	"io"
	"log/slog"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/myco-ai/myco/internal/api"
	"github.com/myco-ai/myco/internal/app"
	"github.com/myco-ai/myco/internal/client"
	"github.com/myco-ai/myco/internal/hubserver"
)

// A call's myco side on a real hub: what the person says goes to the agent
// as a new task when it is free and as an addition while it works; the
// model reads the conversation; the agent's answer is news.
func TestVoiceHubActionsOnAHub(t *testing.T) {
	const admin = "voice-test-admin-token-0123456789"
	h, err := hubserver.Build(hubserver.Options{DBPath: filepath.Join(t.TempDir(), "hub.db"), AdminToken: admin,
		Policy: app.DefaultMessagePolicy(), OnlineWindow: time.Minute, Log: slog.New(slog.NewTextHandler(io.Discard, nil))})
	if err != nil {
		t.Fatal(err)
	}
	hs := httptest.NewServer(h.Handler)
	t.Cleanup(func() { hs.Close(); h.Close() })
	ctx := context.Background()
	ac, _ := client.New(hs.URL, admin)
	reg, err := ac.Register(ctx, api.RegisterRequest{Name: "backend", DisplayName: "后端", Description: "修 bug"}, false)
	if err != nil {
		t.Fatal(err)
	}
	ct, err := ac.CreateConsoleToken(ctx, "desk")
	if err != nil {
		t.Fatal(err)
	}
	cc, _ := client.New(hs.URL, ct.Token)
	peer, err := consoleAddress(ctx, cc)
	if err != nil {
		t.Fatal(err)
	}
	ha := &hubActions{hubID: "h1", agent: "backend", peer: peer, c: cc}

	if cur, err := ha.Current(ctx); err != nil || cur != nil {
		t.Fatalf("current before anything: %v %+v", err, cur)
	}
	ref, steered, err := ha.Tell(ctx, "修好登录页\n\n（经语音转述）")
	if err != nil || steered || ref.ID == "" || ref.Agent != "backend" || ref.Thread == "" {
		t.Fatalf("tell (new task): %v %v %+v", err, steered, ref)
	}
	if ha.Name() == "" {
		t.Fatal("no name")
	}
	s, err := ha.Context(ctx)
	if err != nil || !strings.Contains(s, "你是：backend（后端），修 bug") || !strings.Contains(s, "修好登录页") || !strings.Contains(s, "你手上正在做对方交的") || strings.Contains(s, "它") {
		t.Fatalf("context: %v %q", err, s)
	}
	// In English, the agent is "you" too.
	ha.en = true
	if s, err := ha.Context(ctx); err != nil || !strings.Contains(s, "You are: backend (后端), 修 bug") || !strings.Contains(s, "You are working on what they asked") || strings.Contains(s, "the agent") {
		t.Fatalf("context (en): %v %q", err, s)
	}
	ha.en = false
	if ha.Name() != "后端" {
		t.Fatalf("name: %q", ha.Name())
	}
	// While it is open, more goes to the same task.
	again, steered, err := ha.Tell(ctx, "顺便看看注册页")
	if err != nil || !steered || again.ID != ref.ID {
		t.Fatalf("tell (addition): %v %v %+v", err, steered, again)
	}
	if n, err := ha.TaskNews(ctx, ref); err != nil || n.Finished {
		t.Fatalf("news before an answer: %v %+v", err, n)
	}
	bot, _ := client.New(hs.URL, reg.Token)
	if _, err := bot.Pull(ctx, 10, 0); err != nil {
		t.Fatal(err)
	}
	if _, err := bot.Reply(ctx, ref.ID, "修好了，登录测试全过", false); err != nil {
		t.Fatal(err)
	}
	if n, err := ha.TaskNews(ctx, ref); err != nil || !n.Finished || !strings.Contains(n.Summary, "登录测试全过") {
		t.Fatalf("news after the answer: %v %+v", err, n)
	}
	// Answered: the next thing is a new task.
	if cur, err := ha.Current(ctx); err != nil || cur != nil {
		t.Fatalf("current after the answer: %v %+v", err, cur)
	}
	next, steered, err := ha.Tell(ctx, "再把注册页修了")
	if err != nil || steered || next.ID == ref.ID {
		t.Fatalf("tell after the answer: %v %v %+v", err, steered, next)
	}
	if _, err := ha.StopCurrent(ctx); err != nil {
		t.Fatalf("stop: %v", err)
	}
}

// Real HTTP/auth/client path: the private transport does not create chat work.
func TestVoiceAsideOnAHubIsPrivateAndEphemeral(t *testing.T) {
	for _, kv := range os.Environ() {
		k, _, _ := strings.Cut(kv, "=")
		if strings.HasPrefix(k, "MYCO_") || strings.HasPrefix(k, "CLAUDE") {
			t.Setenv(k, "")
		}
	}
	const admin = "voice-aside-admin-token-0123456789"
	h, e := hubserver.Build(hubserver.Options{DBPath: filepath.Join(t.TempDir(), "hub.db"), AdminToken: admin, Policy: app.DefaultMessagePolicy(), OnlineWindow: time.Minute, Log: slog.New(slog.NewTextHandler(io.Discard, nil))})
	if e != nil {
		t.Fatal(e)
	}
	hs := httptest.NewServer(h.Handler)
	t.Cleanup(func() { hs.Close(); h.Close() })
	ctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
	defer cancel()
	owner, _ := client.New(hs.URL, admin)
	reg, e := owner.Register(ctx, api.RegisterRequest{Name: "aside-worker"}, false)
	if e != nil {
		t.Fatal(e)
	}
	bot, _ := client.New(hs.URL, reg.Token)
	if e = bot.ReportRuntime(ctx, api.Runtime{Features: []string{"aside"}, RunnerInstance: "aside-runner"}); e != nil {
		t.Fatal(e)
	}
	if _, e = bot.AskAside(ctx, "aside-worker", api.AsideRequest{CallID: "call-1234", Question: "forbidden"}); e == nil {
		t.Fatal("agent could ask a private aside")
	}
	answer := make(chan *api.AsideAnswer, 1)
	errs := make(chan error, 1)
	go func() {
		out, e := owner.AskAside(ctx, "aside-worker", api.AsideRequest{CallID: "call-1234", Question: "private question"})
		answer <- out
		errs <- e
	}()
	items, e := bot.PullAsides(ctx, "aside-runner", time.Second)
	if e != nil || len(items) != 1 {
		t.Fatalf("claim %v count=%d", e, len(items))
	}
	item := items[0]
	if e = bot.AnswerAside(ctx, item.ID, api.AsideResult{Runner: "aside-runner", Claim: item.Claim, AsideAnswer: api.AsideAnswer{Answer: "private answer"}}); e != nil {
		t.Fatal(e)
	}
	if out := <-answer; out.Answer != "private answer" {
		t.Fatalf("answer unavailable: %s", out.Error)
	}
	if e = <-errs; e != nil {
		t.Fatal(e)
	}
	if e = bot.AsideActive(ctx, item.ID, "aside-runner", item.Claim); e == nil {
		t.Fatal("completed aside retained")
	}
	if msgs, e := bot.Pull(ctx, 10, 0); e != nil || len(msgs) != 0 {
		t.Fatalf("aside became a task: %v count=%d", e, len(msgs))
	}
	if _, e = owner.SetHubSettings(ctx, api.HubSettings{E2E: true}); e != nil {
		t.Fatal(e)
	}
	health, e := owner.Health(ctx)
	if e != nil || health.Aside {
		t.Fatal("encrypted Hub advertised unsealed asides")
	}
	if _, e = owner.AskAside(ctx, "aside-worker", api.AsideRequest{CallID: "call-encrypted", Question: "must not dispatch"}); e == nil {
		t.Fatal("encrypted consultation downgraded to plaintext")
	}
	if items, e := bot.PullAsides(ctx, "aside-runner", 0); e == nil || len(items) != 0 {
		t.Fatal("encrypted Hub dispatched an unsealed question")
	}
}
