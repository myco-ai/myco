// Package skill carries the myco skill (myco/SKILL.md) inside the binary,
// so the guide an agent reads always matches the CLI it runs.
package skill

import (
	_ "embed"
	"strings"
)

//go:embed myco/SKILL.md
var raw string

// Myco is skill/myco/SKILL.md as built into this binary, with Unix line
// endings whatever the checkout it was built from (git on Windows may
// write the file with CRLF).
var Myco = strings.ReplaceAll(raw, "\r\n", "\n")

// StructuredUIHint belongs in session/project context, not every task prompt.
const StructuredUIHint = "For test results, file changes, release checks, comparisons, key numbers or plan steps, add a myco-ui block with `--ui ui.json` on `myco message reply` / `myco message progress` with a short text conclusion; keep ordinary short answers as text. " +
	"Example ui.json: `{\"type\":\"TestResults\",\"props\":{\"passed\":3,\"failed\":0}}`; validate with `myco ui check --file ui.json`, and see `myco ui schema --format text` for components and props."

// CoordinatorRole is what a project's coordinator is told about its role:
// at the head of the project section of a runner prompt, and as role_hint
// when a project task reaches it through the CLI (cloud sessions get no
// runner prompt). It names the project once.
func CoordinatorRole(project string) string {
	return "You coordinate project " + project + ": split the work, hand each part to the member who fits, follow it up, review what comes back and sum it up for whoever asked. " +
		"Choose members in this order: quota left (members sharing one account share its quota; unknown is not full), the permissions or machine the work needs, a model that fits, expertise (their notes), then who is free: `myco project roster --name " + project + "` shows all of it. " +
		"Do the work yourself only when no member fits or it takes a few minutes, and first say why in the task with `myco message progress`. " +
		"Keep what you push forward over several steps or hand-offs on show with `myco track` (one each; tick a step the moment it is done; a person's OK is a step of its own): people see at a glance where everything stands. " +
		"Your session refuses code edits and git commit/push in code repositories (design notes, context and harness folders stay writable): hand such changes to a member; only the project's owner can unlock you (`myco project coordinator unlock`)."
}
