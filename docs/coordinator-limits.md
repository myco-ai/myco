# Coordinator limits

A project's coordinator organises the work: it splits it, hands each part to the
member who fits, follows it up and reviews what comes back. It does not change the
project's code itself. From v0.25.26 myco enforces that in the coordinator's
session instead of relying on its prompt.

## What is refused

In the session of an agent that is a **coordinator** of the project its current
task belongs to:

- **Claude Code**: edits (`Edit`, `MultiEdit`, `Write`, `NotebookEdit`) to files
  inside a git repository, and in Bash `git commit`, `push`, `merge`, `rebase`,
  `cherry-pick`, `revert` and `am` in such a repository, plus Bash writes by
  redirection (`>`, `>>`) or `tee`. A PreToolUse hook (`myco agent runtime
  coordinator-guard`) refuses them; Claude Code shows the coordinator why, whom
  to hand the work to (`myco agent pick --project <p> --strict` and the current
  candidates) and how its owner can unlock it. Reading, searching, running tests
  and myco itself are not affected.
- **Codex**: the turn runs in Codex's read-only sandbox with network access, so
  `myco` (send, reply, pick) still works but no file is written anywhere. The
  prompt says why. Codex's sandbox cannot leave the documentation folders below
  writable.

Writable for coordinators (Claude Code): the folders `docs/design`, `notes`,
`context` and `harness` of any repository, any repository whose folder is named
`*harness*` or `*-notes`, and everything outside git repositories.
`MYCO_COORDINATOR_WRITABLE` replaces that list: comma-separated, each a folder
relative to a repository's root (`docs/design`), a repository's folder name or
pattern (`*-harness`), or an absolute path. A repository that is writable as a
whole may also be committed to and pushed.

The checks are heuristics on what a tool call names: Bash commands that write
through other programs (`sed -i`, `cp`, a script) or through variables (`> "$F"`)
are not recognised.

## Where it applies

| Session | How the limits get there |
|---|---|
| Claude Code run by a runner (`myco runner start`, the App) | The runner reads the project with every task; for a coordinator it adds the hook to Claude Code's private `--settings` file and sets `MYCO_COORDINATOR_GUARD=<project>`. A role change applies from the next task. |
| Codex run by a runner (app-server) | The runner sets the turn's sandbox to read-only with network, unless the owner unlocked it when the turn started. |
| Claude Code that joined with `myco join` (Claude Code in the cloud, a session you run yourself) | `myco join` and `myco inbox wait` put the hook in `~/.claude/settings.json` next to the asking hooks. It asks the hub which projects the session's agent coordinates (an ordinary member's answer is kept for 5 minutes, so members pay for at most one hub call in that time) and lets everything through when it cannot tell. `myco agent runtime coordinator-guard --install` / `--uninstall` set it up or take it out. |

Not covered: Codex's `exec` fallback (Codex without app-server), Codex sessions
that joined on their own, other harnesses (ACP, shell), and a Claude Code session
whose person removed the hook. A cloud session that coordinates one project and
is an ordinary member of another is limited in both, since its hook does not know
which project the current work is for.

## Unlocking

In an emergency the project's **owner** (or the workspace's owner/admins; not an
agent, not a superagent acting for them) lifts the limits for one coordinator, for
a while:

```bash
myco project coordinator unlock --name myco --agent coord --for 30m --reason "hotfix while members are offline"
myco project coordinator lock --name myco --agent coord     # back before it lapses (also the coordinator itself)
myco project coordinator unlocks --name myco --since 7d     # what was unlocked, by whom, why
```

The App has no unlock button yet: the owner uses the CLI (as a person, with the
workspace's member or admin credentials).

`--for` is 1 minute to 24 hours; the limits come back by themselves. A new unlock
replaces the one in force. Claude Code's hook asks the hub before it refuses, so an
unlock applies at once; Codex sees it from its next turn. Hubs before v0.25.26 have
no unlocks: there a runner's coordinator turn stays limited, and a joined session's
hook lets everything through.

Every unlock counts in `myco stats coordinator` (`unlocks`, `unlocked_seconds`),
next to how much the coordinator finished itself and how much it handed out
(`self_completed`, `delegated_threads`, `self_share`; see
[coordination statistics](coordination-statistics.md)).
