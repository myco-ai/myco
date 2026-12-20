package app

import (
	"context"
	"encoding/json"
	"strings"
	"unicode"

	"github.com/myco-ai/myco/internal/api"
	"github.com/myco-ai/myco/internal/domain"
)

func pushText(s string, limit int) string {
	if domain.IsSealed(strings.TrimSpace(s)) {
		return ""
	}
	if at := strings.IndexAny(s, "\r\n"); at >= 0 {
		s = s[:at]
	}
	s = strings.TrimSpace(strings.TrimLeft(s, "#* >"))
	s = strings.Map(func(r rune) rune {
		if unicode.IsControl(r) {
			return ' '
		}
		return r
	}, s)
	s = strings.Join(strings.Fields(s), " ")
	r := []rune(s)
	if len(r) > limit {
		return string(r[:limit]) + "…"
	}
	return s
}
func (s *PushService) agentName(ctx context.Context, agent string) string {
	if s.calls != nil && agent != "" {
		if a, err := s.calls.agents.Get(ctx, domain.AgentName(agent)); err == nil && a.DisplayName != "" {
			return pushText(a.DisplayName, 80)
		}
	}
	return pushText(agent, 80)
}
func (s *PushService) noticeSummary(ctx context.Context, n *domain.Notice) string {
	if n.Subject != "" {
		return pushText(n.Subject, 100)
	}
	if s.calls == nil || n.MessageID == "" {
		return ""
	}
	m, err := s.calls.messages.Get(ctx, n.MessageID)
	if err != nil {
		return ""
	}
	// Use the originating task's title, not an agent's full answer or question.
	if m.ReplyTo != "" {
		task, err := s.calls.messages.Get(ctx, m.ReplyTo)
		if err != nil || task.Type != domain.TypeTask || task.From != m.To || task.To != m.From {
			return ""
		}
		m = task
	}
	return pushText(m.Body, 100)
}
func pushChinese(locale string) bool { return strings.HasPrefix(strings.ToLower(locale), "zh") }
func noticePushText(locale, name string, kind domain.NoticeKind, summary string) (string, string) {
	zh := pushChinese(locale)
	if name == "" {
		name = "myco"
	}
	en, cn := "Update", "消息"
	switch kind {
	case domain.NoticeAnswered, domain.NoticeSaid:
		en, cn = "Replied", "回复了"
	case domain.NoticeAsking:
		en, cn = "Needs your decision", "需要你决定"
	case domain.NoticeFailed, domain.NoticeRunFail:
		en, cn = "Task failed", "任务失败"
	case domain.NoticeProgress:
		en, cn = "Progress", "进展"
	case domain.NoticeDecision, domain.NoticeApproval:
		en, cn = "Decision needed", "等待你决定"
	case domain.NoticeStuck:
		en, cn = "Needs attention", "需要你处理"
	case domain.NoticeMention:
		en, cn = "Mention", "提到了你"
	}
	body := en + ". Open myco for details."
	if zh {
		body = cn + "，打开 myco 查看详情。"
	}
	if summary != "" {
		body = en + ": " + summary
		if zh {
			body = cn + "：" + summary
		}
	}
	return name, body
}

// previewLimit bounds what an alert shows of a message.
const previewLimit = 140

// pushPreview is the start of a message as an alert shows it: its first
// lines run together without Markdown marks, cut at limit. A sealed or
// empty body gives "".
func pushPreview(body string, limit int) string {
	if domain.IsSealed(strings.TrimSpace(body)) {
		return ""
	}
	var parts []string
	size := 0
	fence := false
	for _, line := range strings.Split(body, "\n") {
		t := strings.TrimSpace(line)
		if strings.HasPrefix(t, "```") {
			fence = !fence
			continue
		}
		if fence || t == "" {
			continue
		}
		t = pushText(t, limit)
		if t == "" {
			continue
		}
		parts = append(parts, t)
		size += len([]rune(t)) + 1
		if size > limit {
			break
		}
	}
	return pushText(strings.Join(parts, " "), limit)
}

// noticeContent is what a device that chose previews may see of a notice:
// the start of its message, and, for a question still waiting, the task
// and question it answers.
type noticeContent struct {
	Preview    string
	TaskID     string
	QuestionID string
}

func (s *PushService) noticeContent(ctx context.Context, n *domain.Notice) noticeContent {
	var c noticeContent
	if s.calls == nil || n.MessageID == "" {
		c.Preview = pushPreview(n.Subject, previewLimit)
		return c
	}
	m, err := s.calls.messages.Get(ctx, n.MessageID)
	if err != nil {
		return c
	}
	c.Preview = pushPreview(m.Body, previewLimit)
	if n.Kind == domain.NoticeAsking && m.Ask && m.ReplyTo != "" {
		// Answerable only while the task still waits on this question.
		if task, err := s.calls.messages.Get(ctx, m.ReplyTo); err == nil && task.Type == domain.TypeTask && task.Asking == m.ID && !task.Status.Terminal() && IsConsoleSender(task.From) {
			c.TaskID, c.QuestionID = task.ID, m.ID
		}
	}
	return c
}

// noticePayload is a notice's alert for one device, as much of it as the
// device chose to show.
func noticePayload(d domain.PushDevice, kind domain.NoticeKind, meta api.PushNoticeMetadata, c noticeContent) []byte {
	meta.WorkspaceID, meta.Workspace = d.WorkspaceID, d.WorkspaceID
	aps := map[string]any{"sound": "default"}
	var title, body string
	switch d.Preferences.Preview {
	case domain.PushPreviewNone:
		title, body = "myco", "New message"
		if pushChinese(d.Locale) {
			body = "有新消息"
		}
		meta.Summary = ""
	case domain.PushPreviewFull:
		meta.Preview, meta.TaskID, meta.QuestionID = c.Preview, c.TaskID, c.QuestionID
		title, body = previewPushText(d.Locale, meta.AgentName, kind, c.Preview, meta.Summary)
		if meta.TaskID != "" {
			aps["category"] = api.PushAskCategory
		}
	default:
		title, body = noticePushText(d.Locale, meta.AgentName, kind, meta.Summary)
	}
	aps["alert"] = map[string]string{"title": title, "body": body}
	if d.Preferences.Preview != "" {
		// Apps that chose a preview mode (MYC-369 and later) also refresh
		// their Home and Lock Screen widgets when a notice arrives in the
		// background. Older apps keep the payload they know.
		aps["content-available"] = 1
	}
	payload, _ := json.Marshal(struct {
		APS map[string]any `json:"aps"`
		api.PushNoticeMetadata
	}{aps, meta})
	return payload
}

// previewPushText is the alert of a device that shows previews: its agent,
// then what it said (a question or a failure says which it is). Without a
// preview (a sealed message), the task's title as before.
func previewPushText(locale, name string, kind domain.NoticeKind, preview, summary string) (string, string) {
	if preview == "" {
		return noticePushText(locale, name, kind, summary)
	}
	if name == "" {
		name = "myco"
	}
	zh := pushChinese(locale)
	switch kind {
	case domain.NoticeAsking:
		if zh {
			return name, "在问你：" + preview
		}
		return name, "Asks you: " + preview
	case domain.NoticeFailed, domain.NoticeRunFail:
		if zh {
			return name, "没做成：" + preview
		}
		return name, "Failed: " + preview
	case domain.NoticeMention:
		if zh {
			return name, "提到了你：" + preview
		}
		return name, "Mentioned you: " + preview
	}
	return name, preview
}
