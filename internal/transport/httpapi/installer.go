package httpapi

import (
	"regexp"
	"strings"
)

// releaseTag matches a release version such as v0.25.14 (not a dev build).
var releaseTag = regexp.MustCompile(`^v\d+\.\d+\.\d+$`)

// installer says where the hub's setup scripts (join, invite, resume and
// take-over links) fetch install-client.sh and install-client.ps1: the
// repository at this hub's release tag, which no later push can change, so
// a link runs the installer that shipped with the hub, not whatever main
// holds now. A development build has no tag and uses main.
type installer struct {
	Ref     string // vX.Y.Z, or main for a development build
	Pinned  bool
	Sh, PS1 string // the installers' URLs at Ref
}

func (s *Server) installer() installer {
	ref, pinned := "main", false
	if releaseTag.MatchString(s.version) {
		ref, pinned = s.version, true
	}
	base := "https://raw.githubusercontent.com/myco-ai/myco/" + ref + "/deploy/"
	return installer{Ref: ref, Pinned: pinned, Sh: base + "install-client.sh", PS1: base + "install-client.ps1"}
}

// Note is the comment a script opens its install step with: where the
// installer comes from and what it does. Every line starts with "# ", so
// it fits shell and PowerShell alike.
func (in installer) Note() string {
	return in.note(in.Sh, true)
}

// PSNote is Note for the PowerShell scripts.
func (in installer) PSNote() string {
	return in.note(in.PS1, false)
}

func (in installer) note(url string, sh bool) string {
	var b strings.Builder
	b.WriteString("# Installer: " + url + "\n")
	if in.Pinned {
		b.WriteString("#   (the myco repository at " + in.Ref + ", this hub's release; a tag, so it\n#   cannot change under this link)\n")
	} else {
		b.WriteString("#   (this hub is a development build, so the installer comes from main)\n")
	}
	b.WriteString("#   It downloads the latest myco release from GitHub and checks its SHA256.\n")
	if sh {
		b.WriteString("#   In a Claude Code cloud session it installs into ~/.local/bin only: no\n" +
			"#   shell profile changes, no sudo. Elsewhere it upgrades an existing myco in\n" +
			"#   place (else ~/.local/bin) and adds that directory to PATH in your profile.\n")
	} else {
		b.WriteString("#   It installs myco.exe for this user and adds it to your user PATH.\n")
	}
	return b.String()
}

// InstallSh is the shell step that installs myco and leaves its path in
// $MYCO. It is POSIX sh, so the resume script (run by sh) can use it too.
func (in installer) InstallSh() string {
	return `MYCO_INSTALLED_FILE="$(mktemp)"
export MYCO_INSTALLED_FILE
if [ -n "${CLAUDE_CODE_REMOTE_SESSION_ID:-}" ]; then
  # A cloud session: ~/.local/bin only, no shell profile changes, no sudo.
  MYCO_INSTALL_DIR="${MYCO_INSTALL_DIR:-$HOME/.local/bin}"
  export MYCO_INSTALL_DIR
else
  MYCO_ADD_PATH="${MYCO_ADD_PATH:-1}"
  export MYCO_ADD_PATH
fi
curl -fsSL --retry 5 --retry-delay 2 ` + shq(in.Sh) + ` | MYCO_NO_DOCTOR=1 bash
MYCO="$(cat "$MYCO_INSTALLED_FILE" 2>/dev/null || true)"
rm -f "$MYCO_INSTALLED_FILE"
if [ -z "$MYCO" ] || [ ! -x "$MYCO" ]; then MYCO="$(command -v myco 2>/dev/null || true)"; fi
if [ -z "$MYCO" ]; then
  MYCO="${MYCO_INSTALL_DIR:-$HOME/.local/bin}/myco"
  if [ -f "$MYCO.exe" ]; then MYCO="$MYCO.exe"; fi # Windows (Git Bash)
fi
`
}
