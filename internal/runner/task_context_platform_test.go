package runner

import (
	"os"
	"path/filepath"
	"testing"

	"github.com/myco-ai/myco/internal/api"
	"github.com/myco-ai/myco/internal/harness"
	"github.com/myco-ai/myco/internal/runcontext"
)

func TestUnsupportedOriginPlatformKeepsFreshTaskEnvironment(t *testing.T) {
	if runcontext.OriginSupported {
		t.Skip("origin verification supported here")
	}
	r := New(newFakeHub(), preparingHarness{}, NewMemorySessions(), nil, Options{StatePath: filepath.Join(t.TempDir(), "state.json")}, quiet())
	exe, _ := os.Executable()
	for _, id := range []string{"msg_first", "msg_second"} {
		m := api.Message{ID: id, Type: "task"}
		req := harness.Request{Env: append(runcontext.Legacy(runcontext.Data{Message: id, Type: "task"}), "MYCO_BIN="+exe)}
		end, err := r.bindTaskContext(t.Context(), "session", m, &req)
		if err != nil {
			t.Fatal(err)
		}
		if err = end(); err != nil {
			t.Fatal(err)
		}
		if runcontext.EnvValue(req.Env, "MYCO_MESSAGE_ID") != id || runcontext.EnvValue(req.Env, runcontext.PathEnv) != "" || r.contextStore != nil {
			t.Fatal("unsupported platform opted into shared task context")
		}
	}
}
