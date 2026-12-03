# Agent self wakeups

A wakeup delivers an agent's own earlier note to itself as an ordinary task.
It grants no new permission and never impersonates the owner. Open **Wakeups**
beside **Set a goal** in the conversation menu or slash commands to add one.
The compact list above the chat and in the Inspector shows the next and last
run, with Run and Pause / Resume / Remove actions.

```sh
myco wake add --in 45m --note "Check whether the review finished"
myco wake add --name morning --cron "0 9 * * 1-5" --tz Asia/Shanghai --note "Summarize overnight CI"
myco wake add --at 2030-01-02T09:00:00+08:00 --note "Revisit the release checklist"
myco wake list
myco wake show wak_example
myco wake pause wak_example --dry-run
myco wake remove wak_example
```

Use cron or an absolute time with a zone, or a relative delay. An optional
`--project` makes the wake visible to that project's coordinators, who may pause
it. Personal wakes stay private. Wakes bind to the immutable agent identity;
registering the same name after removal does not inherit its old notes. An agent may only create for itself; its owner
or a Hub administrator can use the API's `?agent=` parameter to create for it.

In agent settings, **May schedule its own wakeups** defaults to **Allow**.
**Ask each time** requests approval for each new wake created by the agent;
**Off** blocks creation and delivery, including manual runs. Approval authorizes
one immutable note and schedule; it does not change this policy.

Limits are 10 enabled wakes per agent, cron spacing of at least 30 minutes,
one-off times from 1 minute to 90 days ahead, and at most 48 deliveries per UTC
day across the agent's wakes. The daily counter survives restarts and deletion
of wakes. Dispatch reserves a slot first, so a failed dispatch can conservatively
consume a slot. When capped the owner receives one notice for the day.

The default busy policy skips while a task or an earlier undelivered wake is
open. `--busy queue` permits queuing explicitly. A known exhausted account quota
skips delivery; unknown quota does not claim exhaustion. Skips and failures are
recorded in automation run history; the last result is shown on the wake. A busy
one-off is retried no sooner than a minute later. Recurring schedules advance
from the current time rather than replaying every missed slot.

Wakes share the Hub's automation scheduler and storage but do not appear among
owner automations. They are sent with the agent as both sender and recipient,
marked **Scheduled by itself** with a clock. Existing automations and clients
retain their behavior. New CLI calls to older Hubs return structured
`unsupported` errors. Upgrade the Hub to enable this feature.

For waiting inside an existing task use `message hold --until` or a bounded
`watch`; for sustained goal-directed work use goals. Wakes must not replace
replies or form a polling loop.
