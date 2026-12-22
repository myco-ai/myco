package console_test

import (
	"context"
	"encoding/json"
	"fmt"
	"path/filepath"
	"testing"

	"github.com/myco-ai/myco/internal/console"
)

func TestLocalJoinCopyHintIsOnlyForANewImmutableIdentity(t *testing.T) {
	for _, tt := range []struct {
		name          string
		fork, created bool
		id            string
	}{
		{"new-copy", true, true, "agent-new"}, {"reused-agent", true, false, "agent-old"}, {"original-session", false, true, "agent-original"}, {"old-cli-without-id", true, true, ""},
	} {
		t.Run(tt.name, func(t *testing.T) {
			r := newRig(t)
			local := &console.Local{Home: t.TempDir(), Device: "test", Dirs: []string{t.TempDir()}, LookPath: func(string) (string, error) { return "/test/myco", nil }, ShellEnv: func() []string { return []string{} }}
			joins := 0
			local.Run = func(ctx context.Context, env []string, name string, args ...string) ([]byte, error) {
				if len(args) > 0 && args[0] == "join" {
					joins++
					return json.Marshal(map[string]any{"agent": map[string]string{"id": tt.id, "name": "agent"}, "created": tt.created})
				}
				if len(args) > 0 && args[0] == "runner" {
					return []byte(`{"running":true}`), nil
				}
				return nil, fmt.Errorf("unexpected command %v", args)
			}
			b := &console.Backend{Store: console.NewStore(r.store), Secrets: r.secrets, Local: local}
			r.app.Config.Handler = b.Handler()
			code, out, raw := r.do("POST", "/app/hubs", map[string]string{"name": "test", "url": r.hubURL, "token": r.consoleToken("local-copy")})
			if code != 201 {
				t.Fatalf("%d %s", code, raw)
			}
			hub := out["id"].(string)
			code, out, raw = r.do("POST", "/app/hubs/"+hub+"/local-join", map[string]any{"cli": "claude", "session_id": "local-session", "workdir": filepath.Dir(r.store), "fork": tt.fork})
			if code != 200 || joins != 1 || out["created"] != tt.created {
				t.Fatalf("%d %s joins=%d", code, raw, joins)
			}
			if tt.id != "" && out["agent_id"] != tt.id {
				t.Fatal(out)
			}
			if tt.id == "" {
				if _, ok := out["agent_id"]; ok {
					t.Fatal("old CLI invented identity", out)
				}
			}
			if tt.fork && tt.created {
				if out["is_copy"] != true {
					t.Fatal("missing new-copy hint", out)
				}
			} else if _, ok := out["is_copy"]; ok {
				t.Fatal("original/reused agent claimed as new copy", out)
			}
		})
	}
}
