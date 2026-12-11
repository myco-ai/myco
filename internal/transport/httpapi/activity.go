package httpapi

import (
	"context"
	"time"

	"github.com/myco-ai/myco/internal/api"
	"github.com/myco-ai/myco/internal/domain"
)

// touchTask records that a task's recipient is working on it: at once in
// memory (what the App reads), and kept with the task (what the overview
// and a restarted hub go by).
func (s *Server) touchTask(id string) {
	s.activity.Store(id, s.agents.Now())
	if s.messages != nil {
		ctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
		s.messages.TouchActive(ctx, id)
		cancel()
	}
}

// taskActivityAt is independent of authentication and inbox/agent polling.
func (s *Server) taskActivityAt(id string) time.Time {
	if v, ok := s.activity.Load(id); ok {
		return v.(time.Time)
	}
	return time.Time{}
}

func (s *Server) messageDTO(m *domain.Message) api.Message {
	out := messageDTO(m)
	if m.Type == domain.TypeTask && (m.Status == domain.StatusAcked || m.Status == domain.StatusHeld) {
		at := m.LastActive()
		if fresh := s.taskActivityAt(m.ID); fresh.After(at) {
			at = fresh
		}
		out.ActiveAt = &at
	} else {
		s.activity.Delete(m.ID)
	}
	return out
}

func (s *Server) messageList(msgs []*domain.Message) api.MessageList {
	out := api.MessageList{Messages: make([]api.Message, 0, len(msgs))}
	for _, m := range msgs {
		out.Messages = append(out.Messages, s.messageDTO(m))
	}
	return out
}
