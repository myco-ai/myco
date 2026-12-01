package cli

import (
	"errors"
	"path/filepath"
	"testing"

	"github.com/myco-ai/myco/internal/config"
	"github.com/myco-ai/myco/internal/harness"
	"github.com/myco-ai/myco/internal/runner"
)

func spawnSessionFixture(t *testing.T) (*spawnedSessions, *config.Config) {
	t.Helper()
	cfg := &config.Config{Hub: "https://hub.example", Agent: "worker", Token: "fixture-token", Harness: "codex", SessionID: harness.NewSessionMarker(), Runner: config.Runner{InitialContext: "first instructions", Provider: "cc-switch:demo"}}
	path := filepath.Join(t.TempDir(), "profile.yaml")
	if e := config.Save(path, cfg); e != nil {
		t.Fatal(e)
	}
	mem := runner.NewMemorySessions()
	_ = mem.Put("agent", cfg.SessionID)
	return &spawnedSessions{SessionStore: mem, path: path, hub: cfg.Hub, agent: cfg.Agent, token: cfg.Token, initial: cfg.SessionID, harness: cfg.Harness}, cfg
}
func TestSpawnSessionPersistsAndRecoversLocalBinding(t *testing.T) {
	for _, recover := range []bool{false, true} {
		t.Run(map[bool]string{false: "first task", true: "hub bind survived restart"}[recover], func(t *testing.T) {
			s, _ := spawnSessionFixture(t)
			if recover {
				_ = s.SessionStore.Put("agent", "native-session")
			}
			if e := s.Put("agent", "native-session"); e != nil {
				t.Fatal(e)
			}
			got, e := config.Load(s.path)
			if e != nil || got.SessionID != "native-session" || got.Runner.InitialContext != "" || got.Runner.Provider != "cc-switch:demo" {
				t.Fatal("native binding not persisted or unrelated settings changed", e)
			}
		})
	}
}
func TestSpawnSessionDoesNotOverwriteAReplacedProfile(t *testing.T) {
	for _, field := range []string{"token", "harness", "session"} {
		t.Run(field, func(t *testing.T) {
			s, cfg := spawnSessionFixture(t)
			switch field {
			case "token":
				cfg.Token = "replacement-token"
			case "harness":
				cfg.Harness = "claude"
			case "session":
				cfg.SessionID = "replacement-session"
			}
			if e := config.Save(s.path, cfg); e != nil {
				t.Fatal(e)
			}
			if e := s.Put("agent", "native-session"); e == nil {
				t.Fatal("a replaced profile was overwritten")
			}
			got, e := config.Load(s.path)
			if e != nil || got.Token != cfg.Token || got.Harness != cfg.Harness || got.SessionID != cfg.SessionID {
				t.Fatal("replacement identity changed", e)
			}
		})
	}
}

type failedSpawnBind struct{ runner.SessionStore }

func (failedSpawnBind) Put(string, string) error { return errors.New("binding refused") }
func TestSpawnSessionRequiresSuccessfulHubBinding(t *testing.T) {
	s, cfg := spawnSessionFixture(t)
	s.SessionStore = failedSpawnBind{s.SessionStore}
	if e := s.Put("agent", "native-session"); e == nil {
		t.Fatal("failed Hub binding accepted")
	}
	got, e := config.Load(s.path)
	if e != nil || got.SessionID != cfg.SessionID || got.Runner.InitialContext != cfg.Runner.InitialContext {
		t.Fatal("local native identity advanced before Hub acceptance", e)
	}
}
