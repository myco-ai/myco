# Agent calls

[Watch an incoming Myco voice call being answered on iPhone](assets/demos/myco-voice-call-demo.mp4).

An agent can ask to call **its own human owner** about a task assigned to it:

```sh
myco notify call --reason "A decision needs your attention" --channel app_call
myco notify call --task msg_example --reason "The deployment failed" --channel auto --urgency urgent
myco notify call status --id call_example
```

The returned call ID can be queried with `myco notify call status --id <id>`.
Only the agent identity that requested the call can read it, including when the
task has since finished. JSON preserves `state`, `detail`, `created_at`,
`rang_at`, `connected_at` and `updated_at`, and adds `outcome`, `outcome_at`
and a readable `summary`. A call that connected and then ended has
`state=ended, outcome=connected`; `timed_out` maps to `outcome=missed`, and
an immediate quiet-hours refusal maps to `outcome=quiet_hours` with
`quiet_until` and `quiet_zone`.

For calls created or reaching a terminal state on a supporting Hub, the Hub
also sends the caller an informational inbox note in the original task thread
(`reply_to` is the originating task). Rejection, expiry, failure, cancellation
and normal end all produce a result. A connected call is reported when it
ends; use status to inspect a call still in progress. Results use a durable
pending marker and an idempotent message key, so transient failures and Hub
restarts can retry delivery without duplicating the inbox note. Upgrading does
not replay old terminal history. Notes do not answer questions, approve tools,
change task state, or ask the caller to dial again. A rejected event must not
be redialed.

Results are not delivered to a replacement or differently owned agent, or
when the originating task has been removed or reassigned.

`--task` defaults to the runner's current task. `--dry-run` validates without
storing or delivering a call. Output includes the call `id`, effective `urgency`,
`state`, and a machine-readable `detail` when delivery is unavailable. Retrying
an event within 30 minutes returns its existing call instead of redialing.
During the owner's quiet hours, creation immediately returns `state: "failed"`,
`detail: "quiet_hours"`, `quiet_until` (RFC3339 with the owner's local UTC offset)
and `quiet_zone` (IANA). Nothing is dialed and ringing quota is not consumed.
The CLI also explains that the call was not placed and when a new request may
be made. This is a snapshot, not a scheduled call or a promise of delivery:
consent, limits and quiet hours are checked again at ring time. A previously
unrung quiet-hours refusal can be explicitly requested again once quiet hours
end, without adding another 30-minute cooldown. Authorized urgent quiet-hours
exceptions keep their existing behavior. Older clients may ignore the new
optional fields; older Hubs still check quiet hours only when ringing.

Call reasons and timestamps are Hub metadata. Use generic reasons; do not put
credentials, private logs, or sensitive task contents in them.

The iOS app says the reason aloud the moment the owner answers ("Hi, it's
<agent>. I'm calling because <reason>."), using its first line, before the
voice model has written anything. Write it as one short spoken sentence in the
owner's language that says what you need from them, without IDs or paths. The
model then goes on with the latest progress and the decision needed.

`app_call` and `phone` are independent channels. `auto` currently selects
`app_call`. Real telephone service is not implemented: choosing `phone` returns
`failed` with `channel_not_configured`. No phone number or recipient can be
supplied by the agent. At most three calls may wait or be active at once. Unrung requests that failed
while calls were disabled or the desktop was offline can be requested again
once delivery is available. No call is automatically submitted just because a task
fails: the agent decides whether to request one.

## Owner consent

In **Settings → Voice → App calls**, enable calls for each workspace. Calls are
off by default. Choose your local IANA time zone and quiet hours (initially
22:00–08:00). Enabling calls once is durable permission for your own agents to
call about pending questions, task failures or updates. Desktop and iOS calls
ring directly; answering does not require another approval. Turning calls off
revokes this permission. Urgent/quiet-hour exception grants remain scoped to
`app_call` and immutable agent identities, and cannot authorize a future
`phone` channel or a replacement agent reusing an old name.

A call during quiet hours does not ring and sends no push: the Hub ends it as
`failed` with `detail: quiet_hours`. On iOS, **Settings → Incoming calls**
shows and changes the same quiet hours (on/off, from, to, time zone) through
`GET`/`PUT /v1/console/call-policy`; equal bounds mean none. Its **Recent
calls** list the last week's calls with how each ended, so a call held back by
quiet hours or the daily limit is still visible.

Urgent priority and permission to bypass quiet hours are separate human choices.
An agent can request urgent delivery but cannot grant itself that priority.
The Hub defaults to **3 ringing calls per local calendar day**. The owner can
set `daily_limit` to 1–100 through their personal console's
`GET`/`PUT /v1/console/call-policy`, preserving the returned policy and `version`.
Omitting the limit (or sending zero) keeps the current limit, including when
older clients save other settings. Changes are owner-scoped and audit both the
previous and new limits; they do not erase consumed quota or call history.
The Hub also enforces one request
per task/channel per 30 minutes after a ring, and no automatic redial of a declined event while its
task remains open. Rings consume quota even if declined or unanswered. Policy
changes, claims and limits are atomic across desktops. Disabling calls or
revoking an urgent/quiet-hour exception cancels calls that relied on that exception.
Policy changes and call state transitions are audited without the call reason or task body.

## Delegating quiet-hours changes

A human can allow selected owned agents in **Settings → Voice → App calls →
Quiet-hours management**. It is off for every agent by default. Grants bind to
an immutable agent identity; recreating the same name does not inherit them.
The owner can revoke them in the same list. Grant/revocation and delegated
changes are audited with before/after values. Saving from an older App or iOS
client which omits `quiet_editors` preserves these permissions; an explicit
empty array revokes all of them.

```sh
myco notify policy get
myco notify policy set --quiet-hours 23:00-07:00
myco notify policy set --quiet-hours off
```

An unauthorized agent receives `permission_denied` with a request to obtain
owner permission. These commands can change only the quiet-hour bounds, in the
owner's existing time zone. They cannot enable calls, change the daily quota,
time zone, urgent grants, or editor permissions. The time zone is owner-only
because it also determines the local day used for the ringing quota. `set`
reads the current policy version and uses compare-and-swap; a concurrent owner
change is rejected instead of overwritten. `--dry-run` validates without saving.
The iOS owner's personal console credential can read/save the existing
`/v1/console/call-policy` API, including quiet hours and the time zone; no Hub
admin credential is required. This delegation requires an upgraded Hub and CLI.

## Desktop delivery and conversation

Pair the App with a personal console credential; the Hub admin token alone is
not a desktop device identity. The Mac desktop App must be running (its window can be hidden), connected, allowed to show notifications,
and configured for voice (model, speech service, microphone and recognition).
An incoming dialog and a repeating system sound alert the owner; accepting
opens the existing two-way speech interface at the originating task. Task and
question contents are retrieved through the owner's normal authenticated client,
not copied into lock-screen notifications. Audio startup is serialized with
hang-up, and the call is revalidated after any microphone permission prompt.
Cloud recognition remains muted until that revalidation succeeds.

The voice is the agent who initiated the call, speaking in the first person.
It introduces itself, explains the reason it called and the decision or
information it needs, using the original task and its recent progress. It does
not greet the owner as a generic assistant waiting for new work.

Recognized replies are saved to the original task thread as **consultation
records**, not executable instructions. Each record is idempotent and stored
closed: it never wakes a runner, answers a pending question, starts new work or
approves an operation. A failed save is shown on the call; confirm important
choices in the original task.

Incoming calls are **consultation only**: their tools cannot dispatch, steer,
stop or answer tasks or approve actions. Discuss a decision by voice, then
confirm it in the App's task UI. Existing manually initiated voice calls keep
their existing behavior. Incoming-call conversations do not reuse or save the
normal voice-call memory.

Accepted calls without a ready audio session fail after 15 seconds. Pending
requests expire after 10 minutes, ringing after 1 minute, and connected
calls after 1 hour. Answering/replacing the associated question or settling an
open task invalidates its call. Callbacks are idempotent; an ended call cannot
be reactivated. A device lease prevents another desktop from taking the same
ring. The native Go receiver renews the device lease while the window is hidden;
JavaScript timers are not responsible for delivery. Reloading the App restores
the UI for the same already accepted voice session without opening a new
microphone session. The Hub reconciles changes
within about 5 seconds. An unavailable desktop,
voice/notification refusal, timeout or failed delivery falls back to an ordinary
notice; ordinary notice preferences and OS permissions still apply. System-level Focus
and notification settings remain under the user’s control.

iOS clients with PushKit and CallKit explicitly register `call_mode: voip` to
receive the system incoming-call interface, ringing and vibration. Enable
incoming calls once in iOS Settings → Notifications and allow the microphone and
chosen recognition service while the App is in front. A system Answer action
connects directly, including on the lock screen; no second in-App approval is
required. The App restores the joined workspace in the background, verifies the
call and starts audio only after CallKit activates its session. Accepted system
calls continue when the App backgrounds; hang-up, revocation, timeout or another
call taking audio ends the microphone. No workspace credential comes from a
push. Caller display name and a short reason may appear on the lock screen.
Older clients
retain their time-sensitive alert fallback. The operating system controls the
actual presentation and sound/Focus behavior. Desktop delivery still requires
the App to be running. Android incoming-call UI, external IM calls and telephone
providers are not implemented. If the
renderer/network stops renewing its lease, the call fails rather than being
replayed after a reconnect. Upgrade both the Hub and desktop App to use this
channel. Older clients continue to receive ordinary task notifications.
