package app_test

import (
	"encoding/json"
	"strings"
	"testing"

	"github.com/myco-ai/myco/internal/api"
	"github.com/myco-ai/myco/internal/domain"
)

type previewAlert struct {
	APS struct {
		Alert            struct{ Title, Body string } `json:"alert"`
		Category         string                       `json:"category"`
		ContentAvailable int                          `json:"content-available"`
	} `json:"aps"`
	api.PushNoticeMetadata
}

// pushPreviewRig is a push rig whose phone chose how much alerts show, with
// a task of mine to the worker that asked a question.
func pushPreviewRig(t *testing.T, preview, locale string) *pushRig {
	t.Helper()
	r := newPush(t)
	ds, err := r.repo.Devices(r.ctx, "owner")
	if err != nil {
		t.Fatal(err)
	}
	d := ds[0]
	d.Preferences.Preview, d.Locale = preview, locale
	if err := r.repo.PutDevice(r.ctx, d); err != nil {
		t.Fatal(err)
	}
	now := r.clock.Now()
	for _, m := range []*domain.Message{
		{ID: "pv-task", ThreadID: "pv-task", Type: domain.TypeTask, From: "@console:owner", To: "worker", Body: "Deploy the site", Status: domain.StatusAcked, Asking: "pv-ask"},
		{ID: "pv-ask", ThreadID: "pv-task", ReplyTo: "pv-task", Type: domain.TypeProgress, Ask: true, From: "worker", To: "@console:owner", Body: "## Which region?\n\n1. Tokyo — closer\n2. Virginia"},
		{ID: "pv-reply", ThreadID: "pv-task", ReplyTo: "pv-task", Type: domain.TypeReply, From: "worker", To: "@console:owner", Body: "```\nlog\n```\nDeployed to Tokyo.\nAll checks green."},
		{ID: "pv-sealed", ThreadID: "pv-task", ReplyTo: "pv-task", Type: domain.TypeReply, From: "worker", To: "@console:owner", Body: domain.SealedPrefix + "sealed-private-body"},
	} {
		m.CreatedAt, m.UpdatedAt = now, now
		if m.Status == "" {
			m.Status = domain.StatusDone
		}
		if err := r.messages.Create(r.ctx, m); err != nil {
			t.Fatal(err)
		}
	}
	return r
}

func sendNotice(t *testing.T, r *pushRig, kind domain.NoticeKind, message string, seq int64) previewAlert {
	t.Helper()
	before := len(r.sender.messages)
	r.s.Deliver(r.ctx, &domain.Notice{ID: "n-" + message, Seq: seq, Recipient: "owner", Actor: "worker", Target: "agent:worker", Kind: kind, Announce: true, MessageID: message})
	r.s.DeliverOne(r.ctx)
	if len(r.sender.messages) != before+1 {
		t.Fatal("notice not sent")
	}
	var p previewAlert
	if err := json.Unmarshal(r.sender.messages[before].Payload, &p); err != nil {
		t.Fatal(err)
	}
	return p
}

func TestPushPreviewShowsTheStartOfWhatWasSaid(t *testing.T) {
	r := pushPreviewRig(t, domain.PushPreviewFull, "en-US")
	ask := sendNotice(t, r, domain.NoticeAsking, "pv-ask", 1)
	if ask.APS.Alert.Title != "worker" || ask.APS.Alert.Body != "Asks you: Which region? 1. Tokyo — closer 2. Virginia" {
		t.Fatalf("question alert: %+v", ask.APS.Alert)
	}
	// A question still waiting can be answered from the notification.
	if ask.APS.Category != api.PushAskCategory || ask.TaskID != "pv-task" || ask.QuestionID != "pv-ask" || ask.Preview == "" {
		t.Fatalf("question is not answerable: %+v", ask)
	}
	// The old field keeps its meaning: the task's title.
	if ask.Summary != "Deploy the site" {
		t.Fatalf("summary changed meaning: %q", ask.Summary)
	}
	reply := sendNotice(t, r, domain.NoticeAnswered, "pv-reply", 2)
	if reply.APS.Alert.Body != "Deployed to Tokyo. All checks green." || reply.APS.Category != "" || reply.TaskID != "" {
		t.Fatalf("reply alert: %+v", reply)
	}
	// A sealed reply is never shown: the task's title as before.
	sealed := sendNotice(t, r, domain.NoticeAnswered, "pv-sealed", 3)
	if sealed.Preview != "" || strings.Contains(string(r.sender.messages[2].Payload), "sealed-private-body") || sealed.APS.Alert.Body != "Replied: Deploy the site" {
		t.Fatalf("sealed alert: %+v", sealed)
	}
}

func TestPushPreviewLongMessagesAreCut(t *testing.T) {
	r := pushPreviewRig(t, domain.PushPreviewFull, "zh-CN")
	now := r.clock.Now()
	long := &domain.Message{ID: "pv-long", ThreadID: "pv-long", Type: domain.TypeNote, From: "worker", To: "@console:owner", Body: strings.Repeat("字", 400) + "\nSECOND LINE", Status: domain.StatusDone, CreatedAt: now, UpdatedAt: now}
	if err := r.messages.Create(r.ctx, long); err != nil {
		t.Fatal(err)
	}
	p := sendNotice(t, r, domain.NoticeSaid, "pv-long", 1)
	if n := len([]rune(p.APS.Alert.Body)); n > 141 || strings.Contains(p.APS.Alert.Body, "SECOND") {
		t.Fatalf("preview not bounded: %d runes", n)
	}
}

func TestPushPreviewOffSaysOnlyThatThereIsNews(t *testing.T) {
	for _, locale := range []string{"zh-CN", "en"} {
		r := pushPreviewRig(t, domain.PushPreviewNone, locale)
		p := sendNotice(t, r, domain.NoticeAsking, "pv-ask", 1)
		want := "New message"
		if locale == "zh-CN" {
			want = "有新消息"
		}
		payload := string(r.sender.messages[0].Payload)
		if p.APS.Alert.Title != "myco" || p.APS.Alert.Body != want || p.Summary != "" || p.Preview != "" || p.APS.Category != "" || p.TaskID != "" ||
			strings.Contains(payload, "region") || strings.Contains(payload, "Deploy the site") {
			t.Fatalf("%s: preview off still shows content: %s", locale, payload)
		}
	}
}

func TestPushQuestionAlreadyAnsweredIsNotAnswerable(t *testing.T) {
	r := pushPreviewRig(t, domain.PushPreviewFull, "en")
	if _, err := r.messages.Mutate(r.ctx, "pv-task", func(m *domain.Message) ([]*domain.Message, error) {
		m.Asking = ""
		return nil, nil
	}); err != nil {
		t.Fatal(err)
	}
	p := sendNotice(t, r, domain.NoticeAsking, "pv-ask", 1)
	if p.APS.Category != "" || p.TaskID != "" || !strings.HasPrefix(p.APS.Alert.Body, "Asks you: Which region?") {
		t.Fatalf("answered question offered a reply: %+v", p)
	}
}

func TestPushPreviewModeIsChecked(t *testing.T) {
	r := newPush(t)
	in := api.PushDeviceRegistration{WorkspaceID: "workspace-fixture", NotificationPrefs: domain.PushPreferences{Enabled: true, Zone: "UTC", Preview: "everything"}, Environment: "sandbox", AlertToken: "aabb"}
	if _, err := r.s.Register(r.ctx, "owner", "phone", in); !domain.IsCode(err, domain.CodeInvalidArgument) {
		t.Fatalf("unknown preview mode accepted: %v", err)
	}
	in.NotificationPrefs.Preview = domain.PushPreviewFull
	if _, err := r.s.Register(r.ctx, "owner", "phone", in); err != nil {
		t.Fatal(err)
	}
	ds, _ := r.repo.Devices(r.ctx, "owner")
	if ds[0].Preferences.Preview != domain.PushPreviewFull {
		t.Fatal("preview mode not kept")
	}
}

// A phone that chose a preview mode refreshes its widgets on a notice
// (content-available); an older app's payload stays as it was.
func TestPushNoticeWakesWidgetsOnlyOnNewerApps(t *testing.T) {
	for _, preview := range []string{domain.PushPreviewFull, domain.PushPreviewNone} {
		r := pushPreviewRig(t, preview, "en")
		if p := sendNotice(t, r, domain.NoticeAsking, "pv-ask", 1); p.APS.ContentAvailable != 1 {
			t.Fatalf("%s: no background refresh: %s", preview, r.sender.messages[0].Payload)
		}
	}
	r := pushPreviewRig(t, "", "en")
	sendNotice(t, r, domain.NoticeAsking, "pv-ask", 1)
	if strings.Contains(string(r.sender.messages[0].Payload), "content-available") {
		t.Fatalf("legacy payload changed: %s", r.sender.messages[0].Payload)
	}
}
