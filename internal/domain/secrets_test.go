package domain

import (
	"strings"
	"testing"
)

func TestSecretCommand(t *testing.T) {
	for in, want := range map[string]string{
		"gh": "gh", "/usr/bin/gh": "gh", `C:\Tools\GH.exe`: "gh", "./deploy.sh": "deploy.sh",
		"python3": "python3", `C:\x\run.CMD`: "run", "Script.ps1": "script",
	} {
		if got := SecretCommand(in); got != want {
			t.Errorf("SecretCommand(%q) = %q, want %q", in, got, want)
		}
	}
}

func TestParseSecretCommandsAndNames(t *testing.T) {
	got, err := ParseSecretCommands([]string{"gh", "/usr/bin/GH", "git", ""})
	if err != nil || strings.Join(got, ",") != "gh,git" {
		t.Fatalf("%v %v", got, err)
	}
	for _, bad := range []string{"rm -rf", "a;b", "$(x)"} {
		if _, err := ParseSecretCommands([]string{bad}); err == nil {
			t.Errorf("%q accepted", bad)
		}
	}
	for _, ok := range []string{"GITHUB_TOKEN", "_x", "a.b-c"} {
		if _, err := ParseSecretName(ok); err != nil {
			t.Errorf("%q refused: %v", ok, err)
		}
	}
	for _, bad := range []string{"", "1abc", "a b", "a/b", strings.Repeat("a", 65)} {
		if _, err := ParseSecretName(bad); err == nil {
			t.Errorf("%q accepted", bad)
		}
	}
}
