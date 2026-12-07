//go:build !darwin

package oscap

import "context"

// (only macOS lets one program ask a browser for its tab)
func frontTabs(context.Context, *Env) []BrowserTab { return nil }
