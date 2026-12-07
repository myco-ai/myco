package cli

import (
	"bytes"
	"io"
	"os"
	"path/filepath"
	"regexp"
	"strings"
	"time"

	"github.com/myco-ai/myco/internal/api"
)

// claudeProjectChars are the characters Claude Code replaces with "-" when
// it names a folder's directory under ~/.claude/projects.
var claudeProjectChars = regexp.MustCompile(`[^a-zA-Z0-9]`)

// claudeTranscriptName is a session transcript (<uuid>.jsonl), not another
// file Claude Code keeps there.
var claudeTranscriptName = regexp.MustCompile(`^[0-9a-f]{8}-[0-9a-f]{4}-[0-9a-f]{4}-[0-9a-f]{4}-[0-9a-f]{12}\.jsonl$`)

// claudeGuessWindow is how recently the running session's transcript must
// have been written to (this command's own tool call was just recorded).
const claudeGuessWindow = 3 * time.Minute

// detectJoinBinding is detectBinding, plus a guess for Claude Code before
// 2.1, which sets CLAUDECODE=1 for its commands but exports the session id
// only behind a flag. The guess is only for the commands a person runs to
// join this session (join, resume), which say what they found; never for
// the identity other commands act as, nor for enrolling or resuming on the
// fly from MYCO_ENROLL_TOKEN or MYCO_RESUME.
func detectJoinBinding(getenv func(string) string) api.Binding {
	b := detectBinding(getenv)
	if b.SessionID != "" || getenv("CLAUDECODE") != "1" {
		return b
	}
	if id, ok := recentClaudeSession(getenv, b.Workdir, time.Now()); ok {
		b.Harness, b.SessionID = "claude", id
	}
	return b
}

// recentClaudeSession finds the Claude Code session running in wd from its
// transcripts (~/.claude/projects/<folder with non-alphanumerics as "-">/
// <session id>.jsonl). The session may have started in a parent folder (its
// shell cd'd since), so parents are tried too, up to but not including the
// home folder; at each level both the path and its resolved form (macOS
// /tmp is /private/tmp). It answers only when exactly one transcript of any
// session was written in the last 3 minutes, in one of those folders, and
// it mentions myco: with two (a copy of this session at work in the same
// folder, a second terminal, a session elsewhere) it cannot tell which one
// runs this command.
func recentClaudeSession(getenv func(string) string, wd string, now time.Time) (string, bool) {
	dir := getenv("CLAUDE_CONFIG_DIR")
	home, _ := os.UserHomeDir()
	if dir == "" {
		if home == "" {
			return "", false
		}
		dir = filepath.Join(home, ".claude")
	}
	projects := filepath.Join(dir, "projects")
	stops := map[string]bool{}
	if home != "" {
		stops[filepath.Clean(home)], stops[realPath(home)] = true, true
	}
	tried := map[string]bool{}
	for _, level := range claudeSearchLevels(wd, stops) {
		for _, d := range level {
			tried[claudeProjectChars.ReplaceAllString(d, "-")] = true
		}
	}
	// Unique among every session's transcript, not only the folders tried:
	// this session may have started where the walk does not look (the home
	// folder, a sibling added with --add-dir) while another session is at
	// work in a folder it does.
	recent := recentTranscripts(filepath.Join(projects, "*"), now)
	if len(recent) != 1 || !tried[filepath.Base(filepath.Dir(recent[0]))] || !mentionsMyco(recent[0]) {
		return "", false
	}
	return strings.TrimSuffix(filepath.Base(recent[0]), ".jsonl"), true
}

// claudeSearchLevels are wd and its parents, nearest first, each level with
// the path as given and resolved. The walk stops before a home folder (one
// of stops) and before the root; wd itself is always a level.
func claudeSearchLevels(wd string, stops map[string]bool) [][]string {
	paths := []string{filepath.Clean(wd)}
	if r := realPath(wd); r != paths[0] {
		paths = append(paths, r)
	}
	var levels [][]string
	for len(paths) > 0 {
		levels = append(levels, paths)
		var next []string
		for _, p := range paths {
			if stops[p] {
				continue // the home folder itself: its parents are not this session's
			}
			parent := filepath.Dir(p)
			if parent == p || filepath.Dir(parent) == parent || stops[parent] {
				continue // not the root, nor the home folder
			}
			next = append(next, parent)
		}
		paths = next
	}
	return levels
}

// recentTranscripts are the transcripts in the folders dirs matches written
// within the window (not in the future: a clock-skewed file says nothing
// about now).
func recentTranscripts(dirs string, now time.Time) []string {
	files, _ := filepath.Glob(filepath.Join(dirs, "*.jsonl"))
	var out []string
	for _, f := range files {
		if !claudeTranscriptName.MatchString(filepath.Base(f)) {
			continue
		}
		st, err := os.Stat(f)
		if err != nil || st.IsDir() {
			continue
		}
		age := now.Sub(st.ModTime())
		if age > claudeGuessWindow || age < -5*time.Second {
			continue
		}
		out = append(out, f)
	}
	return out
}

// mentionsMyco says whether the end of a transcript mentions myco: the
// session that runs this command has just asked to run it.
func mentionsMyco(path string) bool {
	f, err := os.Open(path)
	if err != nil {
		return false
	}
	defer f.Close()
	const tail = 256 << 10
	if st, err := f.Stat(); err == nil && st.Size() > tail {
		if _, err := f.Seek(st.Size()-tail, io.SeekStart); err != nil {
			return false
		}
	}
	b, err := io.ReadAll(io.LimitReader(f, tail))
	return err == nil && bytes.Contains(b, []byte("myco"))
}

func realPath(p string) string {
	if r, err := filepath.EvalSymlinks(p); err == nil {
		return r
	}
	return filepath.Clean(p)
}
