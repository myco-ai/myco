# Agent wakeups

A wakeup delivers an earlier note as an ordinary task, scheduled by the agent
itself, its owner, or a project coordinator.
It grants no new permission and never impersonates the owner. Open **Wakeups**
beside **Set a goal** in the conversation menu or slash commands. When wakeups
exist, a clock button in the conversation header shows their count; hover to see
the nearest enabled run, or that all are paused. A warning dot marks conditions
waiting to be checked. Click it to manage wakeups: the list shows the next and
last run, with Run and Pause / Resume / Remove actions, and **Add** opens the
scheduling form. The Inspector keeps the complete list. Wakeups do not take up
space above the chat messages.

The form offers common delays (15 or 30 minutes, 1 / 2 / 4 hours, or this time
tomorrow); **Custom** reveals a minutes field. **At a time** starts with a local
time about an hour ahead, rounded to five minutes. **Recurring** uses the same
schedule picker as automations: daily, weekdays, a day of the week, or every
1 / 2 / 3 / 4 / 6 / 8 / 12 hours. Its summary shows the local time zone and the
next run; there is no cron or time-zone text field. Lists describe recognized
schedules in words, while older custom expressions keep their cron fallback.
Use the CLI for other expressions or zones. **Condition** is the last tab and
is intended for agents or people familiar with commands.

```sh
myco wake add --in 45m --note "Check whether the review finished"
myco wake add --name morning --cron "0 9 * * 1-5" --tz Asia/Shanghai --note "Summarize overnight CI"
myco wake add --at 2030-01-02T09:00:00+08:00 --note "Revisit the release checklist"
myco wake list
myco wake show wak_example
myco wake get --id wak_example
myco wake pause wak_example --dry-run
myco wake runs wak_example
myco wake edit wak_example --cron "30 9 * * 1-5" --note "Summarize overnight CI and flaky tests"
myco wake remove wak_example
```

## In the chat

A delivered wakeup shows in its owner's chat with the agent (and in the chat of
the person who set it through a coordinator) as a card: which wakeup, why it
ran, and the note. Below it goes what the agent did with it, as for any task:
its steps and progress while it works, then its reply, which quotes the
wakeup's name and note. Hubs before v0.24.22 send only the card.

The card says when the wakeup fired. From the second delivery of the same
wakeup on it also counts them ("Trigger #3"); a one-shot wakeup fires once, so
an agent that sets a new one each time shows no count. If the agent closes a
delivery as done with no reply and no progress, a grey note under the card
says so ("Done, no reply to this wakeup"): what it did may be in messages it
sent others, such as handoffs, or outside myco. A delivery it has not picked
up yet says "Not picked up yet". So that you can see what it did and whether it
was right, every delivery asks the agent to reply with what it did and found
(a `Report:` line in the footer, on hubs newer than v0.25.5), and the myco skill says the
same.

The first delivery carries the full note. With a runner advertising
`wake_reference_v1`, subsequent deliveries of the same SHA-256 note contain only
the wake ID, name, trigger number, time and a reminder to use
`myco wake get --id ID` if the agent has forgotten the instructions. Editing the
note makes the next delivery complete again; renaming or rescheduling alone does
not. This applies to scheduled, manual and condition deliveries, including steers.
The App shows a localized unchanged-content hint; **Manage** retains the full note.

The lookup returns the current note and requires that wake's own immutable agent
identity, even if another agent can manage the wake as a coordinator. Deleted
wakes cannot be read. Old Hubs keep delivering complete notes; runners without
the feature (including inbox sessions) also receive complete notes. The ordinal
counts dispatch attempts, excluding policy/busy skips; failed or uncertain sends
can leave gaps. The digest is saved only after a successful dispatch, so a failure
may conservatively repeat the full note. Delivery history starts at one on upgrade.

## Run history and editing

Every run is recorded: when, why it ran (on schedule, by hand, or a matched
condition), and whether it was delivered (with the task it sent), deferred (and
why: busy, quota, policy off, daily limit) or failed. In the App, the last run
in a wakeup's row, or **Run history** in its menu, opens the list; **Task** on a
delivered run jumps to that task in the chat. `myco wake runs ID [--limit N]`
prints the same. The Hub keeps the last 200 runs of each wakeup.

**Edit** (the App's row menu, or `myco wake edit ID` with any of `--name`,
`--note`, `--cron`, `--tz`, `--at`, `--in`, `--starts`, `--ends`, `--busy`)
changes a wakeup in place: its id and run history stay, and a paused one stays
paused. Only a person who manages the agent can edit; an agent removes the
wakeup and adds a new one instead. A condition wakeup keeps its command,
interval, match and dates: for a new condition add a new wakeup. Editing and
run history need a Hub after v0.24.19; an older Hub says it must be upgraded.

Use cron or an absolute time with a zone, or a relative delay. An optional
`--project` makes the wake visible to that project's coordinators, who may pause
it. Personal wakes stay private. Wakes bind to the immutable agent identity;
registering the same name after removal does not inherit its old notes. An agent may create for itself, or for an eligible member of a project it coordinates.
Its owner or a Hub administrator can use `--agent` (the API's `?agent=` parameter) to create for it.

In agent settings, **May schedule its own wakeups** defaults to **Allow**.
**Ask each time** requests approval for each new wake created by the agent;
**Off** blocks creation and delivery, including manual runs. Approval authorizes
one immutable note and schedule; it does not change this policy.

Limits are 10 enabled wakes per agent, cron spacing of at least 30 minutes,
one-off times from 1 minute to 90 days ahead, and at most 48 deliveries per UTC
day across the agent's wakes. The daily counter survives restarts and deletion
of wakes. Dispatch reserves a slot first, so a failed dispatch can conservatively
consume a slot. When capped the owner receives one notice for the day.

What a wake does when it comes due while its agent is busy on a task is its
busy policy (`--busy`, the App's **While it is busy** choice):

- `queue` (the default from v0.24.20): delivered at once as a task in its
  inbox, which it takes when it is free, as it would a person's message.
  Nothing is skipped or put off.
- `steer`: delivered into the task it is working on as a steer, the way a
  person corrects a running task from the App (from the agent to itself, with
  the wake's `automation` id); when it is not busy, a normal task.
- `skip`: put off while it is busy (below).

Upgrading to v0.24.20 moves every existing wake to `queue`, once. Wakes kept
before then cannot tell a `skip` someone chose from the old default, so those
flip too; set `--busy skip` again (or choose **Put off** when editing it in the
App) for one that should wait. Editing a wake keeps its busy policy unless the
edit names another.

Busy means a task with recent activity. It uses
`Message.LastActive` (recipient activity or its last state transition) and the
same live/stale window as the App's unfinished-task indicator: 5 minutes for a
runner, 30 minutes for an inbox session (10 minutes if overview configuration is
unavailable). Held tasks and tasks waiting for an answer do not count. A queued
task counts only if it was created within that window; changing an old queued
task does not make it busy again. An old, unclosed acked task cannot block wakes
forever. A steer goes into the most recently active of these tasks.

With `skip`, a one-off delayed by busy retries once per minute. Starting 30 minutes after its
original scheduled time it queues normally even if the agent is still working;
the original deadline survives retries and Hub restarts. This bypass applies
only to busy: known exhausted quota, owner policy Off, and the daily cap still
prevent delivery. Unknown quota does not claim exhaustion. Recurring schedules
skip that occurrence and advance from the current time, without replaying
missed slots.

Each wake persists `skipped_count` (skipped attempts since this counter was
introduced) and `last_skip_reason`. Existing records start at zero on upgrade;
their older run history remains available.
The App shows **Waiting until idle · Deferred N times**, or the quota, policy,
or daily-limit reason. Run history retains the time and outcome; successful
delivery removes the current deferral hint while keeping the historical count.

Wakes share the Hub's automation scheduler and storage but do not appear among
owner automations. Self wakeups are sent with the agent as both sender and recipient,
marked **Self wakeup** with a clock. Existing automations and clients
retain their behavior. New CLI calls to older Hubs return structured
`unsupported` errors. Upgrade the Hub to enable this feature and this activity-aware busy fix. Wakeups
use the existing `task` type, not a new message type; older Codex and Claude
runners handle them through their ordinary inbox/ACK/reply path. Older Apps
ignore the new optional deferral fields and keep showing their last-run result.

For waiting inside an existing task use `message hold --until` or a bounded
`watch`; for sustained goal-directed work use goals. Wakes must not replace
replies or form a polling loop.

## Coordinator follow-ups

As a project coordinator, schedule a check-in for work you handed out:

```sh
myco wake add --agent reviewer --project release --in 45m --note "Check the review and report what remains"
myco wake add --agent reviewer --project release --at 2030-01-02T09:00:00+08:00 --note "Review the release checklist"
myco wake list --project release
```

`--cron` also works. Use `myco automation create --project` for standing recurring
work. The coordinator sets up the **member's own wakeup**. It is delivered from
the member to itself, in the project, using the usual self-wake protocol. The
member controls it just like any self wake. Its footer says **Set up for you by
coordinator <name> (project <p>)**, and the App list shows **Set by <coordinator>**.

The project must be active, its owner active, and the target an ordinary agent
member owned by that project owner. With coordinator scheduling enabled in
project settings and the target's policy **Allow**, creation applies immediately.
Otherwise the project owner receives one approval card for the exact target,
project, coordinator, note and schedule. Pending creates no wake; a relative
delay starts after approval. **Off** refuses the request. Approval rechecks
membership, identities, ownership, policy, schedule and limits. A coordinator
cannot schedule `--cmd` conditions for another agent: commands require the
agent itself or its owner.

The creating coordinator may pause, resume or remove the wakes it set up;
resume rechecks the project permission and policy, requiring the original
approval or current Allow plus coordinator scheduling enabled. Coordinators
cannot run another member's wake. Other project coordinators may only pause.
The member may pause, resume, run or remove its own wake, following its usual
self-wake policy. Owner and
administrator controls remain available. Their explicit Resume / Run needs no
separate approval card; Off policy and the frozen project scope still apply.

Before every delivery the Hub rechecks the frozen identities, active project
and owner, coordinator role, target membership and ownership, and Off policy.
Lost scope skips delivery, records `last_skip_reason`, and pauses the wake.
Coordinator wakes share the recipient's busy, quota, 10-enabled and 48-per-day
limits with its other self wakeups. Delivery uses the existing self-wake
authorization, including when the member is private or excludes itself from
its incoming-message allow list; it does not grant the coordinator message or
command authority. Upgrade the Hub for cross-agent scheduling; older Hubs with self
wakeups return a structured permission error for these requests.

## Standing command conditions

With a full-access local runner, a wake can wait for an outside condition:

```sh
myco wake add --name ci-red --cmd 'gh api repos/o/r/commits/main/status -q .state' \
  --match '^failure$' --every 5m --cooldown 1h \
  --note 'Main went red: inspect the failing job.'
```

`--cmd` is mutually exclusive with `--cron`, `--at` and `--in`. `--every`
requires at least one minute. An empty `--match` uses exit code zero;
otherwise the expression uses RE2 on stdout and stderr. The check runs in the
agent's bound working directory with the same permissions, clean environment,
output limit, timeout and runner lease fences as command watches. Workspace,
readonly, cloud inbox, exec/machine nodes and old runners without
`command_watch` cannot create conditions. No additional raw-command authority
is granted by a wake.

The default is **edge** mode: a false-to-true match fires once. `--each-match`
fires on each match. Both obey `--cooldown` (default 30 minutes; zero is
permitted), the busy policy, account quota and daily cap. The delivered footer
includes only the sanitized final output line (at most 1 KiB); full command
output stays on the computer.

`myco wake run ID` requests an immediate check. It does not deliver a note
until the runner reports a matching result, reset a live lease, or bypass the
edge/cooldown rules. Pause and Remove also stop command checks; Resume starts
with a fresh edge. Use `myco wake` to control these standing checks, rather
than the bounded `myco watch stop/extend` commands.

When the runner is offline, missed intervals are not replayed. List and the
App show `waiting_for_runner`; after a long gap or a runner replacement, the
next true result starts a new edge and can fire once, subject to cooldown.
After seven days without a check, the Hub pauses the wake and notifies the
owner. The owner or agent may resume it when that computer is available.

Current runners already use the existing claim/check API, so they require no
new executable to run standing checks if they advertise `command_watch` and
allow command watches locally. The condition fields require a new Hub and App.
