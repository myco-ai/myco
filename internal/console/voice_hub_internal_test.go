package console

import (
	"context"
	"fmt"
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
	if _, err := ac.Register(ctx, api.RegisterRequest{Name: "frontend", DisplayName: "前端", Description: "做页面"}, false); err != nil {
		t.Fatal(err)
	}
	if _, err := cc.CreateProject(ctx, api.CreateProjectRequest{Name: "shop", Title: "商城", Goal: "上线支付"}); err != nil {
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
	// The call knows the person's other agents and projects.
	for _, want := range []string{"其他 agent", "- frontend（前端）", "做页面", "这个人的项目", "- shop（商城）：上线支付"} {
		if !strings.Contains(s, want) {
			t.Fatalf("context lacks %q: %q", want, s)
		}
	}
	if strings.Contains(s, ct.Token) || strings.Contains(s, reg.Token) {
		t.Fatal("context carries a token")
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

// The workspace block is capped and leaves out the agent itself, machine
// nodes and archived projects.
func TestVoiceWorkspaceIsCapped(t *testing.T) {
	ha := &hubActions{agent: "me", en: true}
	ha.team = append(ha.team, api.AgentStatus{Agent: api.Agent{Name: "me"}}, api.AgentStatus{Agent: api.Agent{Name: "box", Kind: "machine"}})
	for i := 0; i < 20; i++ {
		ha.team = append(ha.team, api.AgentStatus{Agent: api.Agent{Name: fmt.Sprintf("a%02d", i), Description: strings.Repeat("x", 300)}, State: "idle"})
		ha.projects = append(ha.projects, api.Project{Name: fmt.Sprintf("p%02d", i), Goal: "ship\nit"})
	}
	ha.projects = append(ha.projects, api.Project{Name: "old", Archived: true})
	w := ha.workspace()
	if strings.Contains(w, "- me") || strings.Contains(w, "box") || strings.Contains(w, "- old") {
		t.Fatalf("listed what it should not: %q", w)
	}
	if !strings.Contains(w, "- a11, free: ") || strings.Contains(w, "- a12") || !strings.Contains(w, "- and 8 more") {
		t.Fatalf("agents not capped at %d: %q", voiceWorkspaceAgents, w)
	}
	if !strings.Contains(w, "- p00: ship it") || !strings.Contains(w, "- p11") || strings.Contains(w, "- p12") {
		t.Fatalf("projects not capped at %d: %q", voiceWorkspaceProjs, w)
	}
	if n := len([]rune(w)); n > voiceWorkspaceMax+3 {
		t.Fatalf("workspace too long: %d", n)
	}
	if strings.Contains(w, strings.Repeat("x", voiceWorkspaceClip+1)) {
		t.Fatal("description not clipped")
	}
}

// The prompt says what myco is and makes the loop explicit: look things
// up (ask_self or the read tools) or do_work, then speak the result.
func TestVoicePromptExplainsMycoAndTheLoop(t *testing.T) {
	for lang, wants := range map[string][]string{
		"en-US": {"myco is the App the person is using right now", "this call happens inside it", "ask_self if it is listed", "project_info", "then do_work", "speak its gist on the call", "Never answer such questions from general knowledge"},
		"zh-CN": {"myco 就是对方此刻正在用的 App", "这通电话就在 myco 里", "有 ask_self 就用 ask_self", "project_info", "再用 do_work 接下来", "在电话里用一两句说出重点", "绝不凭常识或猜测回答"},
	} {
		p := voiceSystemPrompt(lang, "agent", "")
		for _, w := range wants {
			if !strings.Contains(p, w) {
				t.Errorf("%s prompt lacks %q", lang, w)
			}
		}
	}
}
