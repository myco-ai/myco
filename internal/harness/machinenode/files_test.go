package machinenode

import (
	"context"
	"errors"
	"os"
	"path/filepath"
	"runtime"
	"strings"
	"testing"

	"github.com/myco-ai/myco/internal/api"
)

func filesRig(t *testing.T) *rig {
	t.Helper()
	r := newRig(t)
	r.node.Deps.OwnerCheck = func(context.Context) error { return nil }
	for p, body := range map[string]string{
		"code/app/README.md": "# App\n\nhello\n",
		"code/app/Zeta.go":   "package zeta\n",
		"code/app/alpha.txt": "a\n",
		"code/app/logo.png":  "\x89PNG\r\n\x1a\n\x00\x00",
		".ssh/keys/id":       "secret",
	} {
		if err := os.WriteFile(filepath.Join(r.home, p), []byte(body), 0o600); err != nil {
			t.Fatal(err)
		}
	}
	if err := os.MkdirAll(filepath.Join(r.home, "code/app/src"), 0o755); err != nil {
		t.Fatal(err)
	}
	return r
}

func TestFilesListsAFolder(t *testing.T) {
	r := filesRig(t)
	res := r.run(t, AdminSender, api.SpawnRequest{CLI: api.FilesCLI, Dir: "~/code/app"})
	if res.Error != "" || res.Files == nil {
		t.Fatalf("list: %+v", res)
	}
	if res.Files.Path != "~/code/app" || len(res.Files.Roots) != 1 || res.Files.Roots[0] != "~" {
		t.Fatalf("path %q roots %v", res.Files.Path, res.Files.Roots)
	}
	var names []string
	for _, e := range res.Files.Entries {
		names = append(names, e.Name)
	}
	// Folders first, then by name whatever the case.
	if got := strings.Join(names, ","); got != "src,alpha.txt,logo.png,README.md,Zeta.go" {
		t.Fatalf("entries %s", got)
	}
	if !res.Files.Entries[0].Dir || res.Files.Entries[1].Size != 2 {
		t.Fatalf("entries %+v", res.Files.Entries[:2])
	}
	// No path: the first folder it may be looked in.
	if res := r.run(t, AdminSender, api.SpawnRequest{CLI: api.FilesCLI}); res.Files == nil || res.Files.Path != "~" {
		t.Fatalf("default: %+v", res)
	}
}

func TestFilesReadsText(t *testing.T) {
	r := filesRig(t)
	res := r.run(t, AdminSender, api.SpawnRequest{CLI: api.FileReadCLI, Dir: "~/code/app/README.md"})
	if res.Error != "" || res.Files == nil || res.Files.File == nil || res.Files.File.Text != "# App\n\nhello\n" || res.Files.File.Binary {
		t.Fatalf("read: %+v", res)
	}
	bin := r.run(t, AdminSender, api.SpawnRequest{CLI: api.FileReadCLI, Dir: "~/code/app/logo.png"})
	if bin.Files == nil || !bin.Files.File.Binary || bin.Files.File.Text != "" {
		t.Fatalf("binary: %+v", bin)
	}
	big := strings.Repeat("é", api.MaxFileRead) // two bytes each
	if err := os.WriteFile(filepath.Join(r.home, "code/app/big.txt"), []byte(big), 0o600); err != nil {
		t.Fatal(err)
	}
	cut := r.run(t, AdminSender, api.SpawnRequest{CLI: api.FileReadCLI, Dir: "~/code/app/big.txt"})
	if cut.Files == nil || !cut.Files.File.Truncated || cut.Files.File.Binary || len(cut.Files.File.Text) != api.MaxFileRead {
		t.Fatalf("truncated: binary=%v truncated=%v len=%d", cut.Files.File.Binary, cut.Files.File.Truncated, len(cut.Files.File.Text))
	}
	if res := r.run(t, AdminSender, api.SpawnRequest{CLI: api.FileReadCLI, Dir: "~/code/app"}); res.Error == "" {
		t.Fatal("a folder is not read as a file")
	}
}

func TestFilesStayInside(t *testing.T) {
	r := filesRig(t)
	outside := t.TempDir()
	cases := []struct{ from, cli, dir string }{
		{"lead", api.FilesCLI, "~/code/app"},               // not the owner
		{AdminSender, api.FilesCLI, outside},               // outside the allowed folders
		{AdminSender, api.FilesCLI, "~/code/app/../../.."}, // climbing out
		{AdminSender, api.FilesCLI, "~/.ssh"},              // credentials
		{AdminSender, api.FileReadCLI, "~/.ssh/keys/id"},   // credentials
		{AdminSender, api.FilesCLI, "code/app"},            // relative
		{AdminSender, api.FilesCLI, "~/missing"},
	}
	for _, tc := range cases {
		res := r.run(t, tc.from, api.SpawnRequest{CLI: tc.cli, Dir: tc.dir})
		if res.Files != nil || res.Error == "" {
			t.Fatalf("%s %s %q: %+v", tc.from, tc.cli, tc.dir, res)
		}
	}
	// Only within spawn.dirs when the computer names them.
	r.node.Policy.Dirs = []string{"~/code"}
	if res := r.run(t, AdminSender, api.SpawnRequest{CLI: api.FilesCLI, Dir: "~"}); res.Files != nil {
		t.Fatalf("home is outside spawn.dirs: %+v", res)
	}
	if res := r.run(t, AdminSender, api.SpawnRequest{CLI: api.FilesCLI}); res.Files == nil || res.Files.Path != "~/code" {
		t.Fatalf("default is the first allowed folder: %+v", res)
	}
	// The owner this computer accepted, not only the hub's word.
	r.node.Deps.OwnerCheck = func(context.Context) error { return errors.New("not the accepted owner") }
	if res := r.run(t, AdminSender, api.SpawnRequest{CLI: api.FilesCLI, Dir: "~/code"}); !res.Denied {
		t.Fatalf("owner check: %+v", res)
	}
}

func TestFilesSymlinkOut(t *testing.T) {
	if runtime.GOOS == "windows" {
		t.Skip("symbolic links need privileges on Windows")
	}
	r := filesRig(t)
	outside := t.TempDir()
	if err := os.WriteFile(filepath.Join(outside, "x.txt"), []byte("x"), 0o600); err != nil {
		t.Fatal(err)
	}
	if err := os.Symlink(outside, filepath.Join(r.home, "code/app/out")); err != nil {
		t.Fatal(err)
	}
	list := r.run(t, AdminSender, api.SpawnRequest{CLI: api.FilesCLI, Dir: "~/code/app"})
	found := false
	for _, e := range list.Files.Entries {
		if e.Name == "out" {
			found = e.Link && e.Dir
		}
	}
	if !found {
		t.Fatalf("a link shows as one: %+v", list.Files.Entries)
	}
	// Followed, it leads outside: refused.
	if res := r.run(t, AdminSender, api.SpawnRequest{CLI: api.FileReadCLI, Dir: "~/code/app/out/x.txt"}); res.Files != nil {
		t.Fatalf("read through a link out: %+v", res)
	}
}

func TestInstallAIIsTheOwnersCall(t *testing.T) {
	r := filesRig(t)
	var asked []string
	r.node.Deps.InstallAI = func(_ context.Context, cli string, start bool) (*api.MachineAIInstall, error) {
		asked = append(asked, cli+map[bool]string{true: ":start", false: ":status"}[start])
		return &api.MachineAIInstall{CLI: cli, State: "running"}, nil
	}
	if res := r.run(t, "@someone", api.SpawnRequest{CLI: api.AIInstallCLI, Target: "codex"}); !res.Denied {
		t.Fatalf("not owner: %+v", res)
	}
	if res := r.run(t, AdminSender, api.SpawnRequest{CLI: api.AIInstallCLI}); res.Error != NoInstallTarget {
		t.Fatalf("no target: %+v", res)
	}
	if res := r.run(t, AdminSender, api.SpawnRequest{CLI: api.AIInstallCLI, Target: "codex"}); res.AIInstall == nil || res.AIInstall.State != "running" {
		t.Fatalf("start: %+v", res)
	}
	if res := r.run(t, AdminSender, api.SpawnRequest{CLI: api.AIInstallStatusCLI, Target: "codex"}); res.AIInstall == nil {
		t.Fatalf("status: %+v", res)
	}
	if strings.Join(asked, ",") != "codex:start,codex:status" {
		t.Fatalf("asked %v", asked)
	}
	r.node.Deps.OwnerCheck = func(context.Context) error { return errors.New("not the owner it accepted") }
	if res := r.run(t, AdminSender, api.SpawnRequest{CLI: api.AIInstallCLI, Target: "codex"}); !res.Denied {
		t.Fatalf("owner check: %+v", res)
	}
}
