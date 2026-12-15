package app

import (
	"context"
	"encoding/json"
	"regexp"
	"sort"
	"strings"

	"github.com/myco-ai/myco/internal/api"
	"github.com/myco-ai/myco/internal/domain"
)

type CallConversation struct {
	Call     *domain.Call
	Agent    *domain.Agent
	Task     *domain.Message
	Messages []*domain.Message
}

// Conversation keeps the originating task even if newer work has started.
func (s *CallService) Conversation(ctx context.Context, owner, device, id string) (*CallConversation, error) {
	c, err := s.Connected(ctx, owner, device, id)
	if err != nil {
		return nil, err
	}
	a, err := s.agents.Get(ctx, domain.AgentName(c.Agent))
	if err != nil {
		return nil, err
	}
	if a.ID != c.AgentID || a.Owner != owner {
		return nil, domain.Errf(domain.CodePermissionDenied, "call ownership changed")
	}
	task, err := s.messages.Get(ctx, c.TaskID)
	if err != nil {
		return nil, err
	}
	if task.Type != domain.TypeTask || string(task.To) != c.Agent {
		return nil, domain.Errf(domain.CodeInvalidState, "call task changed")
	}
	messages, err := s.messages.ListThread(ctx, task.ThreadID)
	if err != nil {
		return nil, err
	}
	recent := make([]*domain.Message, 0)
	for _, m := range messages {
		if m.ReplyTo == task.ID {
			recent = append(recent, m)
		}
	}
	sort.SliceStable(recent, func(i, j int) bool { return recent[i].CreatedAt.Before(recent[j].CreatedAt) })
	// Keep the pending question even when many later progress notes exist.
	var question *domain.Message
	for _, m := range recent {
		if m.ID == c.QuestionID {
			question = m
		}
	}
	if len(recent) > 12 {
		recent = recent[len(recent)-12:]
	}
	if question != nil {
		found := false
		for _, m := range recent {
			if m.ID == question.ID {
				found = true
			}
		}
		if !found {
			recent = append([]*domain.Message{question}, recent...)
		}
	}
	return &CallConversation{Call: c, Agent: a, Task: task, Messages: recent}, nil
}

var callEntryID = regexp.MustCompile(`^[a-zA-Z0-9_-]{1,64}$`)

// RecordTranscript is deliberately not MessageService.Send/Steer: the note is
// stored closed and never enters a runner inbox. The original task and pending
// question remain untouched. Sender, recipient, thread and project are derived
// from the authenticated owner and connected call, never request parameters.
func (s *CallService) RecordTranscript(ctx context.Context, owner, device, name, id string, in api.CallTranscriptRequest) (*domain.Message, error) {
	c, err := s.Connected(ctx, owner, device, id)
	if err != nil {
		return nil, err
	}
	if !callEntryID.MatchString(in.EntryID) || strings.TrimSpace(in.Body) == "" || len(in.Body) > 32*1024 {
		return nil, domain.Errf(domain.CodeInvalidArgument, "entry_id and a nonempty transcript of at most 32768 bytes are required")
	}
	from := domain.AgentName("@console:" + name)
	key := "call:" + c.ID + ":" + in.EntryID
	if previous, err := s.messages.FindByIdempotencyKey(ctx, from, key); err == nil {
		return previous, nil
	} else if !domain.IsCode(err, domain.CodeNotFound) {
		return nil, err
	}
	task, err := s.messages.Get(ctx, c.TaskID)
	if err != nil {
		return nil, err
	}
	if task.Type != domain.TypeTask || string(task.To) != c.Agent {
		return nil, domain.Errf(domain.CodeInvalidState, "call task changed")
	}
	m, err := domain.NewMessage(s.ids.New("msg"), from, task.To, domain.TypeNote, in.Body, task.ThreadID, task.ID, key, s.clock.Now())
	if err != nil {
		return nil, err
	}
	m.Status = domain.StatusDone
	m.Project = task.Project
	m.FromOwner = name
	metadata, _ := json.Marshal(map[string]string{"kind": "call_consultation", "call_id": c.ID, "task_id": task.ID, "confirmation": "none"})
	m.Result = string(metadata)
	if err = s.messages.Create(ctx, m); domain.IsCode(err, domain.CodeConflict) {
		return s.messages.FindByIdempotencyKey(ctx, from, key)
	}
	if err != nil {
		return nil, err
	}
	return m, nil
}
