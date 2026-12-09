package harness

import (
	"context"
	"strings"
	"testing"
	"time"
	"unicode/utf8"
)

// What a PowerShell command writes comes back as UTF-8, its error records
// too: on a Windows set to another code page (936 in China) it used to
// arrive garbled in the app's terminal.
func TestPowerShellWritesUTF8(t *testing.T) {
	ctx, cancel := context.WithTimeout(context.Background(), 60*time.Second)
	defer cancel()
	// (the text is built from code points: no doubt about how this file
	// or the command line is encoded)
	script := "$t = [string][char]0x4E2D + [char]0x6587 + [char]0x00E9; Write-Output $t; Write-Error $t"
	out, err := Exec(ctx, Process{Binary: "powershell.exe", Args: ShellArgs("powershell.exe", script)})
	if !out.Started {
		t.Skipf("powershell.exe did not start: %v", err)
	}
	want := "中文é"
	if !utf8.ValidString(out.Stdout) || !strings.Contains(out.Stdout, want) {
		t.Errorf("stdout = %q, want UTF-8 with %q", out.Stdout, want)
	}
	if !utf8.ValidString(out.Stderr) || !strings.Contains(out.Stderr, want) {
		t.Errorf("stderr = %q, want UTF-8 with %q", out.Stderr, want)
	}
	if strings.HasPrefix(out.Stdout, "\xef\xbb\xbf") {
		t.Errorf("stdout starts with a byte-order mark: %q", out.Stdout)
	}
}
