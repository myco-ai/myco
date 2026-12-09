package oscap

import (
	"context"
	"time"
)

// Browsers asked for their front tab, in this order. "running" first, so
// that asking never starts one.
var tabScript = []string{
	`set out to ""`,
	`if application "Safari" is running then`,
	`  try`,
	`    tell application "Safari" to set out to out & "Safari" & tab & (URL of current tab of front window) & tab & (name of current tab of front window) & linefeed`,
	`  end try`,
	`end if`,
	`repeat with b in {"Google Chrome", "Arc", "Microsoft Edge", "Brave Browser", "Chromium", "Vivaldi"}`,
	`  if application (b as text) is running then`,
	`    try`,
	`      tell application (b as text) to set out to out & (b as text) & tab & (URL of active tab of front window) & tab & (title of active tab of front window) & linefeed`,
	`    end try`,
	`  end if`,
	`end repeat`,
	`return out`,
}

func frontTabs(ctx context.Context, env *Env) []BrowserTab {
	ctx, cancel := context.WithTimeout(ctx, 8*time.Second)
	defer cancel()
	argv := []string{"/usr/bin/osascript"}
	for _, l := range tabScript {
		argv = append(argv, "-e", l)
	}
	out, err := runOut(ctx, env, nil, utf8Env, argv...)
	if err != nil {
		return nil
	}
	return parseTabLines(string(out))
}
