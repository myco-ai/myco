package cli

import (
	"os"
	"path/filepath"
	"regexp"
	"slices"
	"strings"
	"time"
)

// claudeProjectChars are the characters Claude Code replaces with "-" when
// it names a folder's directory under ~/.claude/projects.
var claudeProjectChars = regexp.MustCompile(`[^a-zA-Z0-9]`)

// claudeTranscriptName is a session transcript (<uuid>.jsonl), not another
// file Claude Code keeps there.
var claudeTranscriptName = regexp.MustCompile(`^[0-9a-f]{8}-[0-9a-f]{4}-[0-9a-f]{4}-[0-9a-f]{4}-[0-9a-f]{12}\.jsonl$`)

// recentClaudeSession finds the Claude Code session running in wd from its
// transcripts (~/.claude/projects/<wd with non-alphanumerics as "-">/
// <session id>.jsonl): the one written to in the last 3 minutes, newest
// first. The session may have started in a parent folder of wd (its shell
// cd'd since), so those folders are tried next, nearest first.
func recentClaudeSession(getenv func(string) string, wd string, now time.Time) (string, bool) {
	dir := getenv("CLAUDE_CONFIG_DIR")
	if dir == "" {
		home, err := os.UserHomeDir()
		if err != nil {
			return "", false
		}
		dir = filepath.Join(home, ".claude")
	}
	projects := filepath.Join(dir, "projects")
	var tried []string
	for _, start := range []string{wd, realPath(wd)} {
		for d := start; d != ""; {
			key := claudeProjectChars.ReplaceAllString(d, "-")
			if !slices.Contains(tried, key) {
				tried = append(tried, key)
				if id, ok := newestClaudeTranscript(filepath.Join(projects, key), now); ok {
					return id, true
				}
			}
			parent := filepath.Dir(d)
			if parent == d {
				break
			}
			d = parent
		}
	}
	return "", false
}

func newestClaudeTranscript(dir string, now time.Time) (string, bool) {
	files, _ := filepath.Glob(filepath.Join(dir, "*.jsonl"))
	var id string
	var at time.Time
	for _, f := range files {
		st, err := os.Stat(f)
		if err != nil || st.IsDir() || now.Sub(st.ModTime()) > 3*time.Minute || !st.ModTime().After(at) {
			continue
		}
		if !claudeTranscriptName.MatchString(filepath.Base(f)) {
			continue
		}
		id, at = strings.TrimSuffix(filepath.Base(f), ".jsonl"), st.ModTime()
	}
	return id, id != ""
}

func realPath(p string) string {
	if r, err := filepath.EvalSymlinks(p); err == nil {
		return r
	}
	return p
}
