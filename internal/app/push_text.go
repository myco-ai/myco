package app

import (
	"context"
	"strings"
	"unicode"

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
