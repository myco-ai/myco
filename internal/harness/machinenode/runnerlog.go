package machinenode

import (
	"context"
	"errors"
	"io"
	"io/fs"
	"os"
	"regexp"
	"strings"
	"time"
	"unicode/utf8"

	"github.com/myco-ai/myco/internal/api"
	"github.com/myco-ai/myco/internal/harness"
)

// logTailBytes is how much of the log's end is read: enough for
// api.MaxLogLines ordinary lines, bounded for a log of very long ones.
const logTailBytes = 256 << 10

// maxLogLine cuts a very long line (a dumped payload) to this many bytes.
const maxLogLine = 600

var (
	logCredInURL = regexp.MustCompile(`//[^/@\s]*@`)
	logTokenLike = regexp.MustCompile(`(?i)(myco_[a-z]+_|bearer\s+|token[=:]\s*|key[=:]\s*|secret[=:]\s*|password[=:]\s*|sk-)[A-Za-z0-9._\-]{8,}`)
)

// maskLogLine hides what looks like a credential in a log line: a user
// and password in a URL, tokens and keys after their usual labels.
func maskLogLine(s string) string {
	s = logCredInURL.ReplaceAllString(s, "//***@")
	return logTokenLike.ReplaceAllString(s, "${1}***")
}

// runnerLog answers LogCLI: the last lines of this machine's runner log,
// masked, for the computer's owner only (the hub checked its owner; this
// computer checks it is the owner it accepted).
func (n *Node) runnerLog(ctx context.Context, req harness.Request) api.SpawnResult {
	if req.From != AdminSender {
		return denied("only the computer's owner may read its runner log")
	}
	if err := n.ownerCheck(ctx); err != nil {
		return denied("%s", err.Error())
	}
	path := ""
	if n.Deps.RunnerLog != nil {
		path = n.Deps.RunnerLog()
	}
	if path == "" {
		return api.SpawnResult{CLI: api.LogCLI, Error: "this computer does not offer its runner log"}
	}
	out, err := readLogTail(path, api.MaxLogLines)
	if errors.Is(err, fs.ErrNotExist) {
		return api.SpawnResult{CLI: api.LogCLI, Error: "no runner log yet: the runner here is not running as a background service (myco runner service install)"}
	}
	if err != nil {
		return api.SpawnResult{CLI: api.LogCLI, Error: "cannot read the runner log: " + err.Error()}
	}
	out.Path = n.tilde(path)
	return api.SpawnResult{CLI: api.LogCLI, Log: out}
}

// readLogTail reads the last max lines of the file at path (from its last
// logTailBytes at most), each cut to maxLogLine bytes and masked.
func readLogTail(path string, max int) (*api.MachineLog, error) {
	f, err := os.Open(path)
	if err != nil {
		return nil, err
	}
	defer f.Close()
	st, err := f.Stat()
	if err != nil {
		return nil, err
	}
	if !st.Mode().IsRegular() {
		return nil, errors.New("not a regular file")
	}
	size := st.Size()
	from := int64(0)
	if size > logTailBytes {
		from = size - logTailBytes
	}
	b := make([]byte, size-from)
	if _, err := f.ReadAt(b, from); err != nil && !errors.Is(err, io.EOF) {
		return nil, err
	}
	text := strings.TrimRight(strings.ReplaceAll(string(b), "\r\n", "\n"), "\n")
	lines := strings.Split(text, "\n")
	truncated := from > 0
	if from > 0 && len(lines) > 0 {
		lines = lines[1:] // (the first is likely cut in the middle)
	}
	if len(lines) > max {
		lines = lines[len(lines)-max:]
		truncated = true
	}
	if len(lines) == 1 && lines[0] == "" {
		lines = nil
	}
	out := make([]string, 0, len(lines))
	for _, l := range lines {
		if len(l) > maxLogLine {
			l = l[:maxLogLine]
			for !utf8.ValidString(l) && len(l) > 0 {
				l = l[:len(l)-1]
			}
			l += "…"
		}
		out = append(out, maskLogLine(l))
	}
	return &api.MachineLog{Lines: out, Size: size, Truncated: truncated, At: time.Now().UTC().Format(time.RFC3339)}, nil
}
