# Coordinator state card and heartbeat

A project coordinator should not have to remember what it handed out. From
v0.25.26 the Hub keeps that for it: a **state card** read from the task board
(the one source of truth) and put in front of every wake, and a **heartbeat**
that wakes the coordinator while work is open and nothing else did. A
coordinator's own notes or session task list are only a draft.

## The state card

```sh
myco coordinator card --project myco
myco coordinator card                  # one card per project you coordinate
myco coordinator card --format json
```

Only an agent with the `coordinator` role in a project has a card for it. The
card holds metadata only (no task bodies) and stays within a few thousand
characters:

- **Goal**: the project's goal (`myco project edit --name <p> --goal "..."`).
- **Open tasks you sent** in the project: recipient, state, how long ago it was
  sent, when it was expected finished (`--expect`, below) and whether it is
  **OVERDUE** or **STALE** (no activity for the project's stale threshold, see
  [task-board.md](task-board.md)). Overdue and stale come first; at most 10 are
  listed, with the total.
- **Waiting on a decision**: held tasks whose question waits for an answer:
  from a member to you, or from you to whoever gave you the task, with how long
  it has waited (at most 5).
- **Members** that work for the project (`external` members, which work for
  another project, are left out): free ones (online, nothing queued or at work,
  quota not used up) with their quota, busy ones with what they hold, and how
  many are offline, away or out of quota. People, shell and machine nodes are
  not counted.
- **Finished in the last 24 hours**: how many of the tasks you sent closed
  (done or failed), and the latest five.

### At every wake

- A **runner** puts the card at the very top of the prompt of every task it
  starts for a coordinator (a person's message, a member's reply turned task,
  a wakeup, a heartbeat): the card of the message's project, or of every project
  it coordinates (two at most) for a message outside one. For an agent that
  coordinates nothing the runner asks the Hub again only every two minutes.
- **`myco inbox wait`** (cloud and inbox sessions) returns the same card as
  `coordinator_card` in JSON, and prints it first in text.
- Older runners and CLIs simply go without; the heartbeat task itself says to
  run `myco coordinator card`.

## Heartbeat

While a coordinator has unfinished tasks it sent in a project (including ones
whose holder asks it a question), and nothing woke it for the project's interval
(45 minutes by default), the Hub sends it one task from itself in that project.
A question the coordinator itself asked a person does not trigger heartbeats:
awake, it could only wait. Such questions still show on the card.
It asks for three things only: read the card, chase what is overdue or stale,
and move work from busy or unavailable members to free ones
(`myco message reassign` for a task still queued). With nothing open it is never
woken, so no quota is spent.

- Any message that reaches the coordinator (a reply, a person's message, a task
  alert) counts as a wake: the interval starts again from it.
- One heartbeat at a time: a new one is not sent before the last is finished.
- Not sent when the agent's own wakeup policy is **Off**, when its quota is used
  up, or to shell, exec and machine nodes.
- Heartbeat tasks carry `automation: "coord-heartbeat"`. The App shows them as
  self wakeups, and `myco stats coordinator` and `myco agent stats` leave them
  out (other self wakeups are still counted as before).

```sh
myco coordinator heartbeat show --project myco
myco coordinator heartbeat set --project myco --every 1h
myco coordinator heartbeat set --project myco --off --dry-run
```

The interval is 10 minutes to 24 hours. The project's owner, its coordinators
and workspace administrators may change it (the same people as task alert
settings).

## Expected finish time

```sh
myco message send --to coder --project myco --expect 2h --body-file task.md
```

`--expect` (tasks only, 1 minute to 30 days) says when you expect the task
finished, counted from when it is sent. Past that time the task is overdue: on
`myco task board` (`expect_at`, `overdue`), on the state card, and in a task
alert note to its sender (once per task; not while the task waits for the
sender's answer). Without `--expect` a task has no expected time: the Hub sets no
default. A Hub before v0.25.26 ignores `--expect`; the CLI then warns that it was
not kept.

## Known limitations

- The heartbeat interval is at least 10 minutes. The coordination test
  (`make coord-eval`, [coord-eval.md](coord-eval.md)) runs at a few seconds a
  unit, so heartbeats never fire there: `silent-stall` relies on stale alerts,
  the card and overdue alerts from `--expect`.
- The App does not show the card, the heartbeat setting or expected times yet,
  and only the coordinator itself can read its card (not the project owner).
- `myco inbox wait` for several identities at once does not carry the card.

## Compatibility

Older Hubs answer `unsupported` to `myco coordinator ...` (upgrade the workspace
Hub). Runners and CLIs need no upgrade for heartbeats, which are ordinary tasks;
they need one to show the card at the top of each wake.
