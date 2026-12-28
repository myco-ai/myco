# Sent-task board and alerts

Use `myco task board` to see every unfinished task you sent, with its recipient,
state, current queue age, idle time and stale flag. JSON output is the default
when piped. The command reads metadata only, including for encrypted tasks.

```sh
myco task board --project acme --stale 15m
myco task board --project acme --all --format json
myco task alerts show --project acme
myco task alerts set --project acme --stale 20m --dry-run
myco task alerts set --project acme --stale 20m
```

`--all` requires an explicit project and a coordinator agent, human project owner,
or workspace administrator. Alert settings have the same permissions. The board's
`--stale` overrides its display only; `task alerts set` persists the alert threshold.
The default is 15 minutes. Current queue age is not historical time spent queuing.

A task sent with `myco message send --expect 2h` carries `expect_at` and, once that
time passes, `overdue` (sorted after stale tasks); its sender gets one task alert
about it. See [Coordinator state card and heartbeat](coordinator-card.md).

The Hub batches stale tasks, overdue tasks, expired recipient heartbeats during work, and failures
on three distinct agents on one verified machine within ten minutes into notes to
their task sender. It sends at most one alert note per sender every five minutes,
up to 50 conditions per note, preserving overflow for later batches. Each task
condition or machine incident is delivered once even after Hub restarts. A condition
resolved before its delayed note is sent is cancelled. Alerts contain references
and commands, not task bodies or another sender's task list. A same-machine incident
does not identify a root cause. Existing reply/failure messages are unaffected.

Old Hubs return a clear `unsupported` error; upgrade the workspace Hub to enable
these commands. Offline detection uses the Hub's existing heartbeat online window,
not a new runner flag; old runners continue to work.

## Dispatch checks

From v0.25.26 the Hub checks a task before it queues it when all of these hold:
it is a `task`, it is sent with `--project` (or `MYCO_PROJECT`), and the sender is
an agent with the `coordinator` role in that project. People (the App, console
tasks), ordinary members, notes and tasks without a project are never checked.
Only AI agents are checked as recipients: people, shell and machine nodes are not.

| Error | When | Candidates |
|---|---|---|
| `wrong_project` | The recipient is not a member of the project, or it is a member but works for another one (its home project, see [Coordination statistics](coordination-statistics.md#project-ownership)). The message names the project(s) it works for that you can see. | Free members with the same skills |
| `target_unavailable` | The recipient is offline or away, or its quota is used up (`blocked`). Also when its quota was never reported or is over an hour old, **if** a member with the same skills has known quota with room; unknown quota is not taken as full. A quota you may not read (another member's paid account) decides nothing. | Free members with the same skills (with known quota for the quota case) |
| `overloaded` | The recipient already has two or more tasks queued or at work, **and** a member with the same skills is idle (nothing queued or at work, online, quota not used up). | Those idle members |

"The same skills" means sharing at least one skill, capability or label with the
recipient (any member when the recipient has none). Candidates are other members of
the project that work for it and accept your tasks, at most three, known quota first,
then the least loaded. They carry `name`, `queued`, `in_progress`, `quota`,
`quota_age_seconds`, `model`, `cli` and the shared `skills`.

The error is HTTP 409, `retryable: false`, with a `suggestion` and a `dispatch`
object: `check`, `target`, `project`, `target_projects`, `reasons` (`not_member`,
`home=<project>`, `offline`, `away=<why>`, `quota_blocked`, `quota_unknown`,
`quota_stale`, `queue=<n>`), `candidates` and `next_steps` (commands with their
arguments filled in: `send` to a candidate, `add` the recipient to the project,
`fork` a member with the skills, `invite` a new cloud agent, `force`). The CLI
prints the candidates and commands, and exits 13.

```sh
myco message send --to coder --project myco --body-file task.md
# error: coder already has 3 tasks queued or at work, and a member with the same skills is idle
#   candidate coder-2: queued 0, active 0, quota available, model opus
#   next (send): myco message send --to coder-2 --project myco --body-file <task>
#   next (force): myco message send --to coder --project myco --force --reason '<why>' --body-file <task>
myco message send --to coder --project myco --force --reason "only coder has the branch checked out" --body-file task.md
```

`--force` needs `--reason` (up to 500 characters). It sends the task past the check;
the Hub records the task, the check and the reason, and `myco stats coordinator`
counts them as `forced` and `forced_by_check`. `--force` never overrides permissions:
a recipient that is not a member of the project still gets `permission_denied` (add
it with `myco project add --name <p> --agent <name>` first if it should work for the
project). `--dry-run` runs the same checks without sending or recording anything.

Older Hubs run no checks and ignore `--force`/`--reason`. Older CLIs against a new
Hub receive the same errors without the `dispatch` details in text output (JSON
output carries only code, message and suggestion); upgrade the CLI to pass
`--force`. Runners need no upgrade.
