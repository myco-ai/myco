package codex

import (
	"bufio"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"sync"
	"time"

	"github.com/myco-ai/myco/internal/harness"
)

type rpcFailure struct {
	Code    int    `json:"code"`
	Message string `json:"message"`
}

func (e *rpcFailure) Error() string { return e.Message }

type rpcMessage struct {
	ID     json.RawMessage `json:"id,omitempty"`
	Method string          `json:"method,omitempty"`
	Params json.RawMessage `json:"params,omitempty"`
	Result json.RawMessage `json:"result,omitempty"`
	Error  *rpcFailure     `json:"error,omitempty"`
}
type serverSubscription struct {
	events chan rpcMessage
	access harness.Access
	native bool
}
type appServer struct {
	cfg           serverConfig
	mu            sync.Mutex
	writeMu       sync.Mutex
	stdin         io.WriteCloser
	pending       map[string]chan rpcMessage
	subscriptions map[string]*serverSubscription
	loaded        map[string]string
	seq           uint64
	eventCursor   uint64
	closedAt      map[string]uint64
	lifecycle     chan struct{}
	done          chan struct{}
	exited        chan struct{}
	cancel        context.CancelFunc
	once          sync.Once
}

func startAppServer(parent context.Context, cfg serverConfig, timing func(string)) (*appServer, error) {
	ctx, cancel := context.WithCancel(context.WithoutCancel(parent))
	s := &appServer{cfg: cfg, pending: map[string]chan rpcMessage{}, subscriptions: map[string]*serverSubscription{}, loaded: map[string]string{}, closedAt: map[string]uint64{}, lifecycle: make(chan struct{}), done: make(chan struct{}), exited: make(chan struct{}), cancel: cancel}
	cmd := harness.Command(ctx, harness.Process{Binary: cfg.binary, Args: cfg.args, Workdir: cfg.dir, Env: cfg.env, CleanEnv: true})
	stdin, err := cmd.StdinPipe()
	if err != nil {
		cancel()
		return nil, errServerUnavailable
	}
	s.stdin = stdin
	stdout, err := cmd.StdoutPipe()
	if err != nil {
		stdin.Close()
		cancel()
		return nil, errServerUnavailable
	}
	stderr, err := cmd.StderrPipe()
	if err != nil {
		stdin.Close()
		cancel()
		return nil, errServerUnavailable
	}
	if err = cmd.Start(); err != nil {
		stdin.Close()
		cancel()
		return nil, errServerUnavailable
	}
	if timing != nil {
		timing("process_started")
	}
	go func() {
		sc := bufio.NewScanner(stderr)
		sc.Buffer(make([]byte, 4096), 1<<20)
		for sc.Scan() {
			if text, ok := stderrProblem(sc.Text()); ok {
				s.broadcastProblem(text)
			}
		}
	}()
	go func() {
		sc := bufio.NewScanner(stdout)
		sc.Buffer(make([]byte, 64<<10), 16<<20)
		for sc.Scan() {
			var msg rpcMessage
			if json.Unmarshal(sc.Bytes(), &msg) != nil {
				continue
			}
			s.receive(msg)
		}
		if sc.Err() != nil {
			s.close()
		} else {
			s.retire() // EOF must wake pending runs even if the child has not exited.
		}
		_ = cmd.Wait()
		close(s.exited)
		s.close()
	}()
	initCtx, stop := context.WithTimeout(parent, serverStartTimeout)
	defer stop()
	var response json.RawMessage
	if err = s.call(initCtx, "initialize", map[string]any{"clientInfo": map[string]string{"name": "myco", "title": "myco", "version": cfg.version}}, &response); err != nil {
		s.stopAndWait()
		if parent.Err() != nil {
			return nil, parent.Err()
		}
		return nil, errServerUnavailable
	}
	if timing != nil {
		timing("first_cli_event")
	}
	if err = s.write(map[string]any{"method": "initialized"}); err != nil {
		s.stopAndWait()
		return nil, errServerUnavailable
	}
	return s, nil
}
func (s *appServer) close() { s.once.Do(func() { close(s.done); s.cancel(); _ = s.stdin.Close() }) }

// Failed initialization must release process handles before the caller can
// discard its temporary configuration or start a replacement (notably Windows).
func (s *appServer) stopAndWait() {
	s.close()
	s.cancel() // also stop a transport already in graceful retirement
	timer := time.NewTimer(serverCancelTimeout + 2*time.Second)
	defer timer.Stop()
	select {
	case <-s.exited:
	case <-timer.C:
	}
}

// retire allows the CLI to shut down its MCP transports before reaping it.
// Do not send a process-group cancellation after a successful CLI exit: the
// session's independently running helpers remain owned by processwatch.
func (s *appServer) retire() {
	s.once.Do(func() {
		close(s.done)
		_ = s.stdin.Close()
		go func() {
			timer := time.NewTimer(serverCancelTimeout)
			defer timer.Stop()
			select {
			case <-s.exited:
				s.cancel()
			case <-timer.C:
				s.cancel()
			}
		}()
	})
}
func (s *appServer) write(msg any) error {
	b, err := json.Marshal(msg)
	if err != nil {
		return err
	}
	b = append(b, '\n')
	s.writeMu.Lock()
	defer s.writeMu.Unlock()
	select {
	case <-s.done:
		return errors.New("app-server connection closed")
	default:
	}
	_, err = s.stdin.Write(b)
	return err
}
func (s *appServer) call(ctx context.Context, method string, params any, result any) error {
	s.mu.Lock()
	s.seq++
	id := fmt.Sprint(s.seq)
	reply := make(chan rpcMessage, 1)
	s.pending[id] = reply
	s.mu.Unlock()
	defer func() { s.mu.Lock(); delete(s.pending, id); s.mu.Unlock() }()
	written := make(chan error, 1)
	go func() {
		written <- s.write(map[string]any{"id": json.RawMessage(id), "method": method, "params": params})
	}()
	var writeErr error
	select {
	case writeErr = <-written:
	case <-ctx.Done():
		s.close()
		return ctx.Err()
	}
	if err := writeErr; err != nil {
		return err
	}
	select {
	case <-ctx.Done():
		return ctx.Err()
	case <-s.done:
		return errors.New("app-server connection closed")
	case msg := <-reply:
		if msg.Error != nil {
			return msg.Error
		}
		if result != nil {
			if err := json.Unmarshal(msg.Result, result); err != nil {
				return errors.New("invalid app-server response")
			}
		}
		return nil
	}
}
func (s *appServer) receive(msg rpcMessage) {
	if msg.Method == "" && len(msg.ID) > 0 {
		s.mu.Lock()
		reply := s.pending[string(msg.ID)]
		s.mu.Unlock()
		if reply != nil {
			select {
			case reply <- msg:
			default:
			}
		}
		return
	}
	var p struct {
		ThreadID string `json:"threadId"`
	}
	_ = json.Unmarshal(msg.Params, &p)
	s.mu.Lock()
	s.eventCursor++
	if msg.Method == "thread/closed" && p.ThreadID != "" {
		if s.closedAt == nil {
			s.closedAt = map[string]uint64{}
		}
		s.closedAt[p.ThreadID] = s.eventCursor
		delete(s.loaded, p.ThreadID)
		if s.lifecycle != nil {
			close(s.lifecycle)
		}
		s.lifecycle = make(chan struct{})
	}
	sub := s.subscriptions[p.ThreadID]
	s.mu.Unlock()
	if len(msg.ID) > 0 {
		if sub != nil && sub.native && nativeApprovalMethod(msg.Method) {
			select {
			case sub.events <- msg:
			case <-s.done:
			default:
				s.close()
			}
		} else {
			s.answer(msg, sub)
		}
		return
	}
	if p.ThreadID == "" && msg.Method == "account/rateLimits/updated" {
		s.mu.Lock()
		subs := make([]*serverSubscription, 0, len(s.subscriptions))
		for _, target := range s.subscriptions {
			subs = append(subs, target)
		}
		s.mu.Unlock()
		for _, target := range subs {
			select {
			case target.events <- msg:
			case <-s.done:
			default:
				s.close()
			}
		}
		return
	}
	if sub != nil {
		select {
		case sub.events <- msg:
		case <-s.done:
		default:
			s.close()
		}
	} // never silently lose deltas or stall other threads
}
func (s *appServer) answer(msg rpcMessage, sub *serverSubscription) {
	// Never let a server callback mutate durable approval rules. Headless exec
	// cannot approve an escalation; keep that behavior below full access.
	decision := "decline"
	if sub != nil && sub.access == harness.AccessFull {
		decision = "accept"
	}
	var result any
	switch msg.Method {
	case "item/commandExecution/requestApproval", "item/fileChange/requestApproval":
		result = map[string]any{"decision": decision}
	case "item/tool/requestUserInput":
		result = map[string]any{"answers": map[string]any{}}
	case "item/permissions/requestApproval":
		result = map[string]any{"permissions": map[string]any{}, "scope": "turn"}
	case "mcpServer/elicitation/request":
		result = map[string]any{"action": "decline", "content": nil}
	default:
		_ = s.write(map[string]any{"id": msg.ID, "error": rpcFailure{Code: -32601, Message: "unsupported headless client request"}})
		return
	}
	_ = s.write(map[string]any{"id": msg.ID, "result": result})
}
func (s *appServer) subscribe(id string, access harness.Access) *serverSubscription {
	s.mu.Lock()
	defer s.mu.Unlock()
	sub := &serverSubscription{events: make(chan rpcMessage, 1024), access: access}
	s.subscriptions[id] = sub
	return sub
}
func (s *appServer) unsubscribe(id string, sub *serverSubscription) {
	s.mu.Lock()
	defer s.mu.Unlock()
	if s.subscriptions[id] == sub {
		delete(s.subscriptions, id)
	}
}
func (s *appServer) markThread(id, model string) {
	s.mu.Lock()
	defer s.mu.Unlock()
	s.loaded[id] = model
}
func (s *appServer) loadedThread(id string) (string, bool) {
	s.mu.Lock()
	defer s.mu.Unlock()
	model, ok := s.loaded[id]
	return model, ok
}
func (s *appServer) broadcastProblem(text string) {
	// Startup diagnostics may name providers. Only the narrow legacy filter is
	// accepted; per-request secret redaction happens before emitting an event.
	s.mu.Lock()
	subs := make([]*serverSubscription, 0, len(s.subscriptions))
	for _, sub := range s.subscriptions {
		subs = append(subs, sub)
	}
	s.mu.Unlock()
	for _, sub := range subs {
		select {
		case sub.events <- rpcMessage{Method: "stderr/problem", Params: json.RawMessage(text)}:
		case <-s.done:
		default:
		}
	}
}

// Observe before unsubscribing: a fast server may emit closed before its RPC
// response. A stale notification from an earlier load is never a barrier.
func (s *appServer) unloadThread(ctx context.Context, id string) error {
	s.mu.Lock()
	cursor := s.eventCursor
	s.mu.Unlock()
	if err := s.call(ctx, "thread/unsubscribe", map[string]any{"threadId": id}, nil); err != nil {
		return err
	}
	for {
		s.mu.Lock()
		closed := s.closedAt[id] > cursor
		changed := s.lifecycle
		s.mu.Unlock()
		if closed {
			return nil
		}
		select {
		case <-changed:
		case <-ctx.Done():
			return ctx.Err()
		case <-s.done:
			return errors.New("Codex exited while closing thread")
		}
	}
}
