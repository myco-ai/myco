package httpapi

import (
	"bytes"
	"os/exec"
	"runtime"
	"strings"
	"testing"
)

func TestInstallerPinsTheHubsReleaseTag(t *testing.T) {
	for _, tc := range []struct{ version, ref string }{
		{"v0.25.14", "v0.25.14"},
		{"dev", "main"},
		{"", "main"},
		{"v0.25.14-3-gabcdef", "main"},
	} {
		in := (&Server{version: tc.version}).installer()
		if in.Ref != tc.ref || in.Pinned != (tc.ref != "main") {
			t.Errorf("%q: ref %q pinned %v", tc.version, in.Ref, in.Pinned)
		}
		if want := "https://raw.githubusercontent.com/myco-ai/myco/" + tc.ref + "/deploy/install-client.sh"; in.Sh != want {
			t.Errorf("%q: sh %q", tc.version, in.Sh)
		}
		if !strings.HasSuffix(in.PS1, "/"+tc.ref+"/deploy/install-client.ps1") {
			t.Errorf("%q: ps1 %q", tc.version, in.PS1)
		}
		note := in.Note()
		if !strings.Contains(note, in.Sh) || !strings.Contains(note, "SHA256") || !strings.Contains(note, "~/.local/bin") {
			t.Errorf("%q: note %q", tc.version, note)
		}
		for _, l := range strings.Split(strings.TrimSuffix(note+in.PSNote(), "\n"), "\n") {
			if !strings.HasPrefix(l, "# ") {
				t.Errorf("%q: note line %q is not a comment", tc.version, l)
			}
		}
	}
}

// The scripts a link serves must parse, and their install step must use
// the pinned installer, ~/.local/bin in a cloud session and no rc edits there.
func TestInstallScriptsParse(t *testing.T) {
	if runtime.GOOS == "windows" {
		t.Skip("needs a POSIX shell")
	}
	in := (&Server{version: "v0.25.14"}).installer()
	var join, invite bytes.Buffer
	if err := joinScript.Execute(&join, joinView{Hub: "https://hub.example", Token: "myco_join_x", Install: in}); err != nil {
		t.Fatal(err)
	}
	if err := inviteScript.Execute(&invite, inviteView{Hub: "https://hub.example", Code: "pair_x", Pairing: true, Install: in}); err != nil {
		t.Fatal(err)
	}
	scripts := map[string]string{
		"join":   join.String(),
		"invite": invite.String(),
		"bare":   "#!/usr/bin/env sh\n" + in.Note() + "set -eu\n" + in.InstallSh() + "\"$MYCO\" version\n",
	}
	for name, s := range scripts {
		if strings.Contains(s, "/main/") || !strings.Contains(s, "'"+in.Sh+"'") {
			t.Errorf("%s: not pinned:\n%s", name, s)
		}
		if !strings.Contains(s, `MYCO_INSTALL_DIR="${MYCO_INSTALL_DIR:-$HOME/.local/bin}"`) || strings.Contains(s, "MYCO_ADD_PATH=1 bash") {
			t.Errorf("%s: cloud install step missing:\n%s", name, s)
		}
		for _, sh := range []string{"sh", "bash"} {
			if name != "bare" && sh == "sh" {
				continue // bash scripts
			}
			if _, err := exec.LookPath(sh); err != nil {
				continue
			}
			cmd := exec.Command(sh, "-n")
			cmd.Stdin = strings.NewReader(s)
			if out, err := cmd.CombinedOutput(); err != nil {
				t.Errorf("%s does not parse with %s: %v %s", name, sh, err, out)
			}
		}
	}
}
