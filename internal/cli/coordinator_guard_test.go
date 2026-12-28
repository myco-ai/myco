package cli

import (
	"os"
	"path/filepath"
	"slices"
	"strings"
	"testing"

	"github.com/myco-ai/myco/internal/api"
)

func guardRepos(t *testing.T) (code, notes string) {
	t.Helper()
	dir := t.TempDir()
	code, notes = filepath.Join(dir, "myco"), filepath.Join(dir, "myco-harness")
	for _, d := range []string{filepath.Join(code, ".git"), filepath.Join(code, "docs", "design"), filepath.Join(code, "internal"), filepath.Join(notes, ".git")} {
		if err := os.MkdirAll(d, 0o755); err != nil {
			t.Fatal(err)
		}
	}
	code, _ = filepath.EvalSymlinks(code)
	notes, _ = filepath.EvalSymlinks(notes)
	return code, notes
}

func TestGuardCheckFiles(t *testing.T) {
	code, notes := guardRepos(t)
	outside := t.TempDir()
	w := defaultCoordinatorWritable
	edit := func(tool, file string) string {
		p := guardPayload{Tool: tool, Cwd: code}
		p.ToolInput.FilePath = file
		return guardCheck(p, w, "")
	}
	for _, f := range []string{filepath.Join(code, "internal", "x.go"), "README.md", filepath.Join(code, "new", "dir", "file.go"), filepath.Join(code, "docs", "api.md")} {
		if edit("Edit", f) == "" || edit("Write", f) == "" {
			t.Errorf("%s: not refused", f)
		}
	}
	for _, f := range []string{filepath.Join(code, "docs", "design", "plan.md"), filepath.Join(code, "notes", "a.md"), filepath.Join(notes, "docs", "x.md"), filepath.Join(outside, "scratch.txt"), "docs/design/new.md"} {
		if got := edit("Write", f); got != "" {
			t.Errorf("%s refused: %s", f, got)
		}
	}
	nb := guardPayload{Tool: "NotebookEdit", Cwd: code}
	nb.ToolInput.NotebookPath = "internal/a.ipynb"
	if guardCheck(nb, w, "") == "" {
		t.Error("notebook edit not refused")
	}
	if guardCheck(guardPayload{Tool: "Read", Cwd: code}, w, "") != "" {
		t.Error("read refused")
	}
	// A list of its own replaces the defaults.
	if got := guardCheck(func() guardPayload {
		p := guardPayload{Tool: "Edit", Cwd: code}
		p.ToolInput.FilePath = "internal/x.go"
		return p
	}(), []string{"internal"}, ""); got != "" {
		t.Errorf("own writable list ignored: %s", got)
	}
	if got := coordinatorWritable(func(string) string { return " a, ,b/c " }); !slices.Equal(got, []string{"a", "b/c"}) {
		t.Fatal(got)
	}
}

func TestGuardCheckBash(t *testing.T) {
	code, notes := guardRepos(t)
	outside := filepath.ToSlash(filepath.Join(t.TempDir(), "x.txt"))
	w := defaultCoordinatorWritable
	bash := func(cmd, cwd string) string {
		p := guardPayload{Tool: "Bash", Cwd: cwd}
		p.ToolInput.Command = cmd
		return guardCheck(p, w, filepath.Dir(code))
	}
	refused := []string{
		`git commit -m "fix"`,
		`git add -A && git commit -am x && git push origin HEAD`,
		`git -C ` + code + ` push`,
		`cd ` + code + `; git push -u origin main`,
		`cd ~/myco && git rebase main`,
		`GIT_AUTHOR_NAME=x git -c user.name=y commit -m z`,
		`echo hi > internal/x.go`,
		`cat a >> README.md`,
		`echo x | tee -a internal/y.go`,
	}
	for _, c := range refused {
		if bash(c, code) == "" {
			t.Errorf("not refused: %s", c)
		}
	}
	allowed := []string{
		`git status && git diff && git log --oneline -5`,
		`git fetch origin && git checkout -b x`,
		`go test ./... 2>&1 | tail -3`,
		`echo hi > ` + outside,
		`echo note >> docs/design/plan.md`,
		`myco message send --to bob --type task --body "git commit the fix > done"`,
		`cd ` + notes + ` && git commit -am notes && git push`,
		`git -C ` + notes + ` push`,
		`ls >&2`,
		`echo $X > "$OUT"`,
	}
	for _, c := range allowed {
		if got := bash(c, code); got != "" {
			t.Errorf("refused %s: %s", c, got)
		}
	}
	if got := bash(`git commit -m x`, notes); got != "" {
		t.Errorf("harness repository refused: %s", got)
	}
	if got := bash(`git commit -m x`, t.TempDir()); got != "" {
		t.Errorf("no repository refused: %s", got)
	}
}

func TestShellWords(t *testing.T) {
	got := shellWords(`a "b c" 'd;e' f\ g; h 2>/dev/null | i &> j && k C:\Users\x`)
	want := [][]string{{"a", "b c", "d;e", "f g"}, {"h", ">", "/dev/null"}, {"i", ">", "j"}, {"k", `C:\Users\x`}}
	if len(got) != len(want) {
		t.Fatalf("%q", got)
	}
	for i := range want {
		if !slices.Equal(got[i], want[i]) {
			t.Fatalf("segment %d: %q", i, got[i])
		}
	}
}

func TestGuardReason(t *testing.T) {
	r := guardReason("myco", "coord", "Edit /r/x.go", []string{"docs/design"}, []api.AgentPick{{Name: "coord"}, {Name: "worker", Reason: "idle"}})
	for _, s := range []string{"coordinators do not change the code themselves", "myco agent pick --project myco", "worker (idle)", "myco project coordinator unlock --name myco --agent coord --for 30m", "docs/design"} {
		if !strings.Contains(r, s) {
			t.Errorf("reason lacks %q:\n%s", s, r)
		}
	}
	if strings.Contains(r, "coord (") {
		t.Error("the coordinator is its own candidate")
	}
}
