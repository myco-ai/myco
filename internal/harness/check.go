package harness

import (
	"context"
	"os/exec"
	"regexp"
	"strings"
	"time"
)

// Check is the result of probing a harness installation (no quota spent).
type Check struct {
	Binary  string `json:"binary"`
	Path    string `json:"path,omitempty"`
	Version string `json:"version,omitempty"`
	Error   string `json:"error,omitempty"`
}

// Checker is implemented by harnesses that can verify their CLI is usable.
type Checker interface {
	Check(ctx context.Context) Check
}

// CheckAgentBinary probes a named adapter without mistaking Grok's executable
// aliases for Cursor. Other adapters retain the ordinary version check.
func CheckAgentBinary(ctx context.Context, name, binary string, versionArgs ...string) Check {
	c := CheckBinary(ctx, binary, versionArgs...)
	if c.Error == "" {
		c.Error = AgentIdentityError(name, c.Version)
	}
	return c
}

// AgentIdentityError checks the identity reported by a CLI's version command.
// Both harness probes and the App inventory use this rule for shared aliases.
func AgentIdentityError(name, version string) string {
	if fields := strings.Fields(version); name == "cursor" && len(fields) > 0 && strings.EqualFold(fields[0], "grok") {
		return "executable reports Grok, not Cursor"
	}
	return ""
}

// CheckBinary looks the binary up on PATH and runs it with versionArgs.
func CheckBinary(ctx context.Context, binary string, versionArgs ...string) Check {
	c := Check{Binary: binary}
	path, err := exec.LookPath(binary)
	if err != nil {
		c.Error = "not found on PATH"
		return c
	}
	c.Path = path
	if len(versionArgs) == 0 {
		versionArgs = []string{"--version"}
	}
	ctx, cancel := context.WithTimeout(ctx, 15*time.Second)
	defer cancel()
	out, err := exec.CommandContext(ctx, path, versionArgs...).CombinedOutput()
	c.Version = VersionLine(out)
	if err != nil {
		c.Error = "version check failed: " + err.Error()
	}
	return c
}

var cliVersionLine = regexp.MustCompile(`^(?:[A-Za-z][A-Za-z0-9 ._-]* )?[vV]?[0-9]+\.[0-9]+\.[0-9]+`)

// VersionLine prefers the version over trailing update hints or build metadata.
func VersionLine(out []byte) string {
	lines := strings.Split(strings.TrimSpace(string(out)), "\n")
	for _, line := range lines {
		if line = strings.TrimSpace(line); cliVersionLine.MatchString(line) {
			return line
		}
	}
	return strings.TrimSpace(lines[len(lines)-1])
}
