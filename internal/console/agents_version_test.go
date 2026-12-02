package console

import "testing"

func TestCLIVersionLine(t *testing.T) {
	for _, tc := range []struct{ output, want string }{
		{"GitHub Copilot CLI 1.0.117.\nRun 'copilot update' to check for updates.\n", "GitHub Copilot CLI 1.0.117."},
		{"1.2.3\ncommit: abc\nbuilt: 2026-11-25T02:34:57Z\n", "1.2.3"},
		{"Warning: startup message\ncodex-cli 0.166.0\n", "codex-cli 0.166.0"},
		{"2026.10.01-e373342\n", "2026.10.01-e373342"},
		{"2.1.314 (Claude Code)\n", "2.1.314 (Claude Code)"},
		{"unrecognized format\n", "unrecognized format"},
		{"", ""},
	} {
		if got := versionLine([]byte(tc.output)); got != tc.want {
			t.Errorf("versionLine(%q) = %q, want %q", tc.output, got, tc.want)
		}
	}
}
