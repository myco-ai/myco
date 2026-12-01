package cli

import (
	"errors"
	"sync"

	"github.com/myco-ai/myco/internal/config"
	"github.com/myco-ai/myco/internal/runner"
)

// A deferred spawn has no native ID when its profile is written. Keep the
// verified local binding in step with the Hub once its first real turn ends:
// managed forks intentionally require both to agree before copying a session.
type spawnedSessions struct {
	runner.SessionStore
	mu                                        sync.Mutex
	path, hub, agent, token, initial, harness string
}

func (s *spawnedSessions) Put(key, id string) error {
	s.mu.Lock()
	defer s.mu.Unlock()
	before := s.SessionStore.Get(key)
	if err := s.SessionStore.Put(key, id); err != nil {
		return err
	}
	if id == "" {
		return nil
	}
	cfg, err := config.Load(s.path)
	if err != nil {
		return err
	}
	if !config.SameHub(cfg.Hub, s.hub) || cfg.Agent != s.agent || cfg.Token != s.token || cfg.Harness != s.harness {
		return errors.New("profile identity changed; native session not saved locally")
	}
	if cfg.SessionID == id {
		return nil
	}
	if cfg.SessionID != s.initial && cfg.SessionID != before {
		return errors.New("profile session changed; native session not overwritten")
	}
	cfg.SessionID = id
	cfg.Runner.InitialContext = "" // its native history now contains this context
	return config.Save(s.path, cfg)
}
