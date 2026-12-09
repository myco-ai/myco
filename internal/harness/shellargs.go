package harness

import (
	"path/filepath"
	"runtime"
	"strings"
)

// DefaultShell runs shell harnesses and exec nodes: /bin/sh, or PowerShell
// on Windows (present on every Windows 10/11, and it parses its command
// line by the same rules Go quotes with, unlike cmd.exe).
func DefaultShell() string {
	if runtime.GOOS == "windows" {
		return "powershell.exe"
	}
	return "/bin/sh"
}

func shellKind(shell string) string {
	base := strings.ToLower(filepath.Base(strings.ReplaceAll(shell, `\`, "/")))
	base = strings.TrimSuffix(base, ".exe")
	switch base {
	case "powershell", "pwsh":
		return "powershell"
	case "cmd":
		return "cmd"
	}
	return "posix"
}

// IsPOSIXShell reports whether shell takes `-c script [$0 args...]`.
func IsPOSIXShell(shell string) bool { return shellKind(shell) == "posix" }

// PowerShellUTF8 starts a PowerShell script so that what it writes (its
// output, its error records, and what native programs it runs print) is
// UTF-8, as everything that reads it expects. Left alone, Windows PowerShell
// writes the system's OEM code page (936 on Chinese Windows), and its
// messages arrive garbled. No byte-order mark; a console it cannot set
// (none at all) leaves things as they were.
const PowerShellUTF8 = "try{[Console]::OutputEncoding=[Text.UTF8Encoding]::new($false);$OutputEncoding=[Text.UTF8Encoding]::new($false)}catch{}; "

// ShellArgs are the arguments that make shell run script, followed by args.
// POSIX shells get `-c script args...` (so args[0] is $0); PowerShell gets
// `-NoProfile -NonInteractive -Command script args...`, its output in UTF-8
// (PowerShellUTF8); cmd.exe `/D /C`.
func ShellArgs(shell, script string, args ...string) []string {
	var out []string
	switch shellKind(shell) {
	case "powershell":
		out = []string{"-NoLogo", "-NoProfile", "-NonInteractive", "-Command", PowerShellUTF8 + script}
	case "cmd":
		out = []string{"/D", "/C", script}
	default:
		out = []string{"-c", script}
	}
	return append(out, args...)
}
