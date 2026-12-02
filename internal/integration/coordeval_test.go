package integration_test

import (
	"bytes"
	"context"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/myco-ai/myco/internal/coordeval"
	"github.com/myco-ai/myco/internal/testutil"
)

// fakeCoordinator stands in for Claude Code as the coordinator under test:
// it hands the whole goal to the first agent through the real myco CLI and
// answers with what came back. A coordinator this naive gets the right
// result but nothing in parallel; what matters here is the way there.
const fakeCoordinator = `#!/bin/sh
case " $* " in *" --version "*) echo "2.1.300 (Claude Code)"; exit 0;; esac
respond() {
myco agent list --format json >/dev/null || exit 1
answer=$(printf '%s' "$prompt" | myco message send --to counter-a --type task --project drill --body-file - --wait 60s --format json |
  python3 -c 'import json,sys; d=json.load(sys.stdin); r=d.get("reply") or {}; print(r.get("body",""))')
python3 - "$answer" <<'PY'
import json, sys
print(json.dumps({"type": "system", "subtype": "init", "session_id": "coord-sess-1"}))
print(json.dumps({"type": "result", "subtype": "success", "is_error": False, "result": sys.argv[1], "session_id": "coord-sess-1"}))
PY
}
stream=0; prev=
for arg in "$@"; do [ "$prev" = --input-format ] && [ "$arg" = stream-json ] && stream=1; prev="$arg"; done
if [ "$stream" = 0 ]; then prompt=$(cat); respond; exit; fi
while IFS= read -r line; do
 case "$line" in
 *'"subtype":"initialize"'*) printf '%s\n' '{"type":"control_response","response":{"subtype":"success","request_id":"myco-init","response":{}}}';;
 *'"type":"user"'*) prompt=$(printf '%s\n' "$line" | python3 -c 'import json,sys;print(json.load(sys.stdin)["message"]["content"])'); respond;;
 *'"subtype":"interrupt"'*) exit;;
 esac
done
`

// The coordination test drives a real agent CLI the way `make coord-eval`
// does: myco's runner serves the coordinator with it, the session's myco
// talks to the drill's hub as the coordinator, and the run is scored from
// the hub's records.
func TestTheCoordinationTestDrivesARealCLIThroughTheRunner(t *testing.T) {
	testutil.NeedsPOSIXShell(t)
	if _, err := exec.LookPath("python3"); err != nil {
		t.Skip("needs python3 for the fake CLI")
	}
	// The caller's Go caches, read before the home moves: a module cache
	// made under the test's temporary home would be read-only, and slow.
	goEnv := map[string]string{}
	for _, k := range []string{"GOMODCACHE", "GOCACHE", "GOPATH"} {
		out, err := exec.Command("go", "env", k).Output()
		if err != nil {
			t.Fatalf("go env %s: %v", k, err)
		}
		goEnv[k] = strings.TrimSpace(string(out))
	}
	isolatedHome(t)
	bin := t.TempDir()
	myco := filepath.Join(bin, "myco")
	build := exec.Command("go", "build", "-modcacherw", "-o", myco, "../../cmd/myco")
	build.Env = append(os.Environ(), "CGO_ENABLED=0")
	for k, v := range goEnv {
		build.Env = append(build.Env, k+"="+v)
	}
	if out, err := build.CombinedOutput(); err != nil {
		t.Fatalf("building myco: %v\n%s", err, out)
	}
	claude := filepath.Join(bin, "fake-claude")
	if err := os.WriteFile(claude, []byte(fakeCoordinator), 0o755); err != nil {
		t.Fatal(err)
	}
	ctx, cancel := context.WithTimeout(context.Background(), 3*time.Minute)
	defer cancel()
	var log bytes.Buffer
	res, run, err := coordeval.RunScenario(ctx, coordeval.ScenarioByName("parallel-five"),
		coordeval.CLI{Harness: "claude", Myco: myco, Binary: claude, Log: &log},
		coordeval.RunOptions{Options: coordeval.Options{Dir: t.TempDir(), Unit: 300 * time.Millisecond, Seed: 3}})
	if err != nil {
		t.Fatal(err)
	}
	if !res.Correct {
		t.Fatalf("the CLI's answer: %+v\nrunner log:\n%s", res, log.String())
	}
	parallel := false
	for _, d := range res.Deductions {
		parallel = parallel || strings.Contains(d, "nothing ran in parallel")
	}
	if !parallel || res.Score > 70 {
		t.Fatalf("one agent did all five, and it did not count: %+v", res)
	}
	// it went the way a real session would: tasks from the coordinator
	// through the hub, to the agent, answered to the person
	sent := 0
	for _, m := range run.Messages {
		if string(m.From) == coordeval.Lead && string(m.To) == "counter-a" {
			sent++
		}
	}
	if sent != 1 {
		t.Fatalf("tasks from the coordinator: %d", sent)
	}
}
