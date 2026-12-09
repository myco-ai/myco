package oscap

import (
	"context"
	"strings"
)

// BrowserTab is the tab a browser on this computer shows in its front
// window.
type BrowserTab struct {
	Browser string `json:"browser"`
	URL     string `json:"url"`
	Title   string `json:"title,omitempty"`
}

// ClipboardText returns the text on this computer's clipboard.
func ClipboardText(ctx context.Context, env *Env) (string, error) {
	if m := clipboardMissing(env); m != "" {
		return "", &Error{Code: CodeUnsupported, Message: m}
	}
	return clipboardGet(ctx, env)
}

// FrontTabs returns the front tab of each web browser that is running
// (macOS: Safari and the Chromium browsers, asked through AppleScript; the
// first time, macOS asks the person to let myco control each browser).
// Elsewhere it returns none. A browser that does not answer is left out.
func FrontTabs(ctx context.Context, env *Env) []BrowserTab {
	return frontTabs(ctx, env)
}

// parseTabLines reads "url\ttitle" lines, one per browser, as
// "browser\turl\ttitle".
func parseTabLines(out string) []BrowserTab {
	var tabs []BrowserTab
	for _, line := range strings.Split(out, "\n") {
		f := strings.SplitN(strings.TrimRight(line, "\r"), "\t", 3)
		if len(f) < 2 || !strings.HasPrefix(f[1], "http") {
			continue
		}
		t := BrowserTab{Browser: f[0], URL: f[1]}
		if len(f) == 3 {
			t.Title = strings.TrimSpace(f[2])
		}
		tabs = append(tabs, t)
	}
	return tabs
}
