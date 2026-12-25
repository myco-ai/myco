# Identity binding and waking

## agent = one session + one environment + one harness

In myco, **an agent is one specific session**. A new blank session is a new agent node. The registration records where the agent is bound:

| Field | Meaning | Example |
|---|---|---|
| `binding.harness` | Runtime | `claude`, `codex`, `shell`, `claude-cloud`, `inbox` |
| `binding.session_id` | The session to resume | A Claude session UUID, `session_01…`, a codex thread ID |
| `binding.environment` | Where the session lives | Hostname, `claude-cloud_default` |
| `binding.workdir` | Working directory | `/srv/agents/coder` |

- `myco runner start` uses `--session-scope agent` by default: every message resumes **the same** session. If there is no session yet, the runner creates one on the first run and writes its ID back to the Hub.
- If the agent is already bound to another environment or another harness, the runner **refuses to start** and exits with 5, because that session does not exist on this machine. To really move it, add `--rebind`.
- To use an existing session, run `myco agent register --session-id …` or `myco agent bind --session-id …`.
- In a Claude Code cloud session, `myco agent bind --detect` picks up `CLAUDE_CODE_REMOTE_SESSION_ID` automatically.

## Starting sessions without a warm-up

An updated machine runner enrolls `agent spawn` requests immediately with an
opaque `new:<id>` session marker. No model is called until real work arrives.
The first task starts the CLI without resume/fork flags and replaces the marker
with its real session ID on the Hub and in the local profile; subsequent tasks
resume that session. Role, creator,
machine, directory and initial instructions are kept in the private local profile
and included in that first run, never encoded in the Hub's session ID.
`myco agent spawn --prompt "..."` queues the instructions as the caller's first
task on updated CLIs; older callers' instructions remain in the first-run context.
The spawn result has an empty `reply` until real work runs. An unstarted agent
has no native history to copy: send its first task before forking it. All spawnable CLIs use
their existing new-session path; take-over and fork behavior is unchanged.

Only the machine runner/CLI needs upgrading: older Apps and Hubs accept the
opaque binding and empty reply, and newer callers still accept older runners'
warm-up replies. `Spawned()` triggers an immediate profile rescan, not a wait for
the periodic scan. Queued work still obeys the machine's concurrency limit.

Runner preparation overlaps independent read-only Hub requests with Ack. Model,
effort, access and project/MCP changes are checked each turn; a task that waited
for a thread or execution slot discards speculative reads and refreshes them.
Ack retries and snapshots older than one second also force a refresh, including
after slow attachment downloads.
The local `max_access` cap is read again at each run. Provider parsing is reused
only while its profile selection and local files (including SQLite WAL) are
unchanged. Project sections are reused by their version after a fresh authorized
read. Attachment download/decryption and provider application remain before CLI
execution; MCP status telemetry uploads alongside execution. Harnesses with a
transport preparer initialize alongside prompt/context construction, after the
final environment, provider, MCP and permissions are known. Preparation keeps
the same process owner and complete myco context as the run, finishes before
`request_ready`, and leaves startup/fallback errors to the normal run path.

## Copying a conversation

This is the App/native `SpawnRequest.fork_from` path; managed batch copies
and external-session import retain their separate eligibility rules.

The App's **Fork a copy** action uses the same availability rule in the
conversation-list menu, profile inspector and busy-conversation banner. An
unavailable copy remains visible with its reason: inbox/cloud-only sessions,
terminals, missing history or folder, an unknown/offline computer, lack of
permission, or a CLI version that cannot fork. The computer still enforces its
own spawn allowlist, directories and maximum access.

Claude Code and Codex keep their native fork paths. Pi uses its native
`--fork <session>` when the installed version advertises that flag. ACP presets
(Gemini, Qwen, OpenCode, Kimi, Kiro, Cursor, CodeBuddy, Antigravity, Qoder,
goose, Copilot, Auggie, Kilo, Cline, Grok and AtomCode) use `session/fork` only
when their actual `initialize` response advertises
`agentCapabilities.sessionCapabilities.fork`. A resume capability or an
interactive `/fork` command alone does not establish headless ACP support.
Kiro still uses the V2 engine configured by its preset; this does not switch
engines to obtain a capability.

The runner reports `fork`, `fork_pending` or `fork_unsupported` through the
existing `runtime.features` list. ACP support is learned on the session's next
run. Update myco on the computer, then run a session once to discover it; old
Claude/Codex runners remain compatible. The machine performs its own
capability preflight before enrolling a copy. A refused fork, missing fork ID
or returned source ID fails without prompting the source or creating an empty
replacement. The first real task makes the native copy and saves its distinct
ID; later tasks resume that copy. Generic configured `acp`/`template` profiles
can implement the protocol or explicit `fork_args`, but the App cannot recreate
an arbitrary profile's launch configuration, so its copy action stays disabled.

The protocol's [fork capability](https://docs.rs/agent-client-protocol-schema/latest/agent_client_protocol_schema/v1/struct.SessionCapabilities.html)
and Pi's [native CLI fork](https://github.com/earendil-works/pi/blob/main/packages/coding-agent/docs/cli.md)
are version-dependent. OpenCode 1.19.6 and Qoder 1.1.104 advertise the ACP fork
capability; Pi 1.7.0 advertises its native flag. For example, Kimi 0.14.2,
Qwen 0.29.2, Antigravity 1.5.20 and the
Cursor ACP version tested during this change did not advertise fork support;
upgrading a CLI may change its negotiated capability.

Copy availability by built-in adapter (the installed version is authoritative):

| Adapter | Copy path and limits |
|---|---|
| Claude Code, Codex | Existing native session fork. |
| Pi | Native `--fork`; installed help must advertise the exact flag. Pi 1.7.0 copied a neutral history without modifying the source. |
| OpenCode | Negotiated ACP fork. OpenCode 1.19.6 created a distinct copy and still loaded the original. |
| Qoder | Negotiated ACP fork; Qoder 1.1.104 advertised it in a real initialization. |
| Kimi | Negotiated ACP fork on versions that expose it. Kimi 0.14.2 did not. |
| Antigravity, Cursor | Negotiated ACP fork only; the tested installations did not expose it (Antigravity 1.5.20). Their installed help offered resume, not a native copy flag. |
| Qwen, CodeBuddy | Negotiated ACP fork only. Qwen 0.29.2 and CodeBuddy 2.188.1 did not expose it; their native/interactive copy APIs do not establish ACP support. |
| Kiro, Gemini, goose, Copilot, Auggie, Kilo, Cline, Grok, AtomCode | The same negotiated ACP fork path; no local CLI was available to confirm a particular version. Kiro retains its V2 engine. |
| Generic ACP / custom template | Runtime protocol support or explicit `fork_args` is possible, but App spawning cannot reconstruct arbitrary custom startup configuration. |
| Cloud/inbox-only, shell, exec, machine | No managed local conversation to duplicate. |

Native session-copy references: [Qoder CLI](https://docs.qoder.com/cli/cli-reference),
[Kimi ACP](https://www.kimi.com/code/docs/en/kimi-code-cli/reference/kimi-acp.html),
[Qwen session branching](https://qwenlm.github.io/qwen-code-docs/en/users/features/commands/)
and [CodeBuddy SDK fork options](https://www.codebuddy.ai/docs/cli/sdk-typescript).
Native, interactive and ACP interfaces are separate contracts: myco never sends
unadvertised fork RPCs or rewrites a CLI's private session files to simulate one.



## Delivery modes (`--delivery`)

| Mode | How the Hub wakes it | How the agent replies | Good for |
|---|---|---|---|
| `pull` (default) | No waking needed; the runner long-polls the inbox | myco CLI | CLIs such as claude and codex, locally and on a VPS |
| `webhook` | POSTs JSON signed with `X-Myco-Signature: sha256=HMAC(secret, body)`; the event includes session_id | myco CLI | A waker you write yourself, for example one that runs `claude --resume <session_id>` on receipt |
| `claude_routine` | Calls the API trigger of a Claude Code routine, with the message description passed as `text` | myco CLI in the cloud session | A stateless cloud worker: each wake is a new session of that routine |
| `github_dispatch` | Sends `repository_dispatch` with the message ID and description in `client_payload` | myco CLI in Actions | Running claude or codex in GitHub Actions |
| `github_issue` | Opens an issue per message, then @mentions in a comment (`@codex` by default) | A GitHub webhook to `/v1/ingress/github`, turned into a reply | GitHub-native agents that cannot run myco, such as Codex cloud |

About waking:
- **Coalesced wakes**: one agent is woken at most once within the cooldown (`--wake-cooldown`, 2 minutes by default). A woken agent should keep pulling its inbox until it is empty.
- **Catch-up**: a background scan every 30 seconds wakes push agents that still have unhandled messages again. Failed wakes are retried with exponential backoff.
- **Extending**: to add a wake mode, implement `app.Waker` and register it in `hubserver.DefaultWakers`.

### Examples

```bash
# webhook: your own waker on a VPS
myco agent register --name reviewer --harness claude --session-id 7f3c... --environment vps-1 \
  --delivery webhook --wake-url https://vps-1.example.com/myco-wake --wake-secret-file hook.secret

# Claude Code routine (stateless): copy the URL and token from the routine's settings page
myco agent register --name cloud-worker --harness claude-cloud --delivery claude_routine \
  --wake-url https://api.anthropic.com/v1/claude_code/routines/trig_.../fire --wake-secret-file routine.token

# Codex cloud: hand off through GitHub issues
myco hub serve ... --github-webhook-secret-file gh-hook.secret --github-reply-from 'chatgpt-codex-connector[bot]'
myco agent register --name codex --harness codex-cloud --environment github:me/app \
  --delivery github_issue --wake-param repo=me/app --wake-secret-file gh.token
```

When firing a routine, the request headers default to `anthropic-version: 2023-06-01` and `anthropic-beta: experimental-cc-routine-2026-04-01`. If the example curl on the routine's page differs, override them with `--wake-param anthropic_beta=...`.

## Two ways to receive: background wake and live in the session

A node receives messages one way at a time, and the Hub picks it automatically:

| Way | How it receives | Good for |
|---|---|---|
| Background wake | The runner pulls messages and resumes the session for each one to handle it (`claude -p --resume` and so on) | You are not in the session, or the session is not open |
| Live in the session | The session keeps `myco inbox wait` running in the background, is woken when a message arrives, and handles it with `inbox pull` | claude.ai cloud sessions (the only way); a local session you have open and want to receive messages right in its window |

A session's `myco inbox pull` consumes informational messages (notes, replies,
events and progress questions) once, without requiring an ack. This closes only
the notification; a question's task remains held until answered. Task and steer
leases remain unchanged. Runner pulls still use leases until the runner accepts
the message, preserving retry after an interrupted handoff. This behavior needs
an updated Hub; old CLIs and runners continue to work. Explicit ack/done of an
already consumed informational message is idempotent.

After a session gets a task with `myco inbox pull`, it runs `myco message ack --id <task ID>` **when it starts working on it**, and `myco message reply --id <task ID>` when done. A pull only gives the message a temporary lease and does not yet mean work has started; only after the ack does the Hub count the node as "at work", and a long task is not delivered again because its lease expired. In the overview, `queued` includes tasks not yet pulled and tasks pulled but not acked; `in_progress` includes only acked ones; held tasks are counted separately in `held` and do not count as at work. The runner acks tasks itself before starting them.

- **Automatic switching**: as long as an `inbox wait` is waiting, the Hub treats the session as receiving live, and the runner's pull (`PullRequest.via = "runner"`) gets nothing; about 30 minutes after the last wait ends, the runner takes over automatically (from v0.18.18; 5 minutes before that). The two never grab the same message. While the session is still open (desktop App, IDE, terminal), let it keep `inbox wait` running itself: the runner can tell whether a session is in use only from activity in the last 90 seconds, so an open but idle session is treated as free and resumed in the background; the open window does not see that work, and continuing the chat there forks it. The 30-minute gap is for open sessions: between two waits they are not resumed in the background.
- **Inbox-only nodes**: when no resumable session can be detected, `myco join` registers `harness: inbox`; you can also pass `--harness inbox` explicitly. These nodes receive only through `myco inbox wait` inside the session, which has to be started again after it exits. The runner always skips them; once the session is closed, nothing wakes it.
- **Session in use**: when the runner finds the session in use by someone else (recently written to by someone else, or the CLI reports the session busy), it does not interrupt. It hands the message back, retries later with backoff, and tells the Hub why (`release` with `reason: "in_use"`). Writes by this machine's own runs are not someone else's: a session at work on another task of the same agent (a task in another thread, or the same session joined to another workspace, from v0.21.12) puts the message back as plainly queued, behind that task; and a task run again after a restart cut it short is not held back by the transcript its first run wrote. The App shows the node as "Session in use"; the node's details give a sentence you can copy to that session to make it receive live; the conversation page offers "Continue in a copy" (copies it into a new node and moves the waiting tasks there).
- **Sending back results**: after a run ends, if the Hub is unreachable for the moment or answers 5xx, the runner retries reading the message status, the reply and the completion with backoff, within a separate 3-minute limit. When the limit is used up, the runner logs the error and the beginning of the output with common secrets masked, to help track down results that were not delivered.
- **Pausing a task**: inside a runner, send a delegated task first, then run
  `myco message hold --until <delegated task ID>`. The runner resumes the original
  task when the delegated task ends and includes its reply or failure. Use
  `myco message ask` for the sender's decision. For CI, commands, or delays, wait
  in the foreground. When supported by both Hub and runner, an old hold without
  a wake condition is requeued once after 30 minutes with a progress update.
  Intentional manual holds and tasks still waiting for an answer are excluded.
- **Planned service restarts**: on macOS, an idle upgrade handoff confirms a fresh runner instance and version after the service manager starts it. If launchd rejects startup with exit 78, the helper re-registers the existing plist once, preserving all options and code-signing constraints. It reports `service_failed` rather than success if the replacement is not confirmed, and saves a credential-free `upgrade-restart-failure.json` receipt beside the config. Independently, the Hub checks enrolled machine nodes every 15 seconds: an expired 90-second restart lease creates one owner notice per incident through the normal notification preferences and push channels, including after a Hub restart. A healthy replacement cancels a queued expiration check. These protections require the updated runner CLI and Hub; the UI's bounded updating label alone does not send an alert.

- **Leftover tasks**: the runner writes the IDs, node names and start times of running tasks into its state file; on restart it checks these records and puts a task still `acked` back in the queue once, so it runs again (the agent is told its earlier run was cut short and to check what is already done); a command on an exec node, or a task cut short a second time, is marked failed instead, telling the sender to send it again. For tasks that already ended, it only clears the local record. If the Hub is unreachable for the moment it retries; if the retries are used up, it keeps the records for the next start.
- **Tasks that may be stuck**: `active_at` is the last time the recipient of an `acked` / `held` task did something with it (read the task, progress, ask, trace upload); from v0.20.28 it is stored on the task (written at most every 30 seconds), so a Hub restart does not lose it. A sender can stop a task it sent with `myco message stop --id <task ID>`, and then decide whether to send it again.
- **"At work" needs something alive behind it** (from v0.20.28): an acked task counts as "at work" only while the recipient is online and has been active recently. While the runner runs a task it reads the task every few seconds, and after 5 minutes without activity it no longer counts; for agents in a session it is 30 minutes. A task that no longer counts is "left open" (`stale` / `stale_tasks` in the overview): the task is not closed automatically; the agent is just no longer shown as at work. There are three common causes: the agent forgot to reply; the session has ended; the runner died and did not come back. From v0.21.1 there are two more: when a Codex / Claude Code started by the runner prints nothing at all for 5 minutes after it starts, the runner stops that turn and fails the task, with the last lines of its stderr as the reason (before, it waited for the 30-minute idle limit, and the task showed "Working" all that time); and in the App, task cards between members say "No activity" instead of "Working" when the task is left open.
  - In the App, an agent with only left-open tasks shows a hollow circle on the left, and the Dynamic Island no longer lists it. Under that task in the conversation is "Nudge", with "Mark done", "Resend" and "Stop" behind its ⋯:
    - Mark done: closes the task without a reply;
    - Nudge: sends it a follow-up asking how the task is going.
  - On the agent's side: `myco inbox pull` lists the tasks it acked that are not yet closed (`open`), reminding it to reply or `done`.
  - A common cause is an agent answering with `myco message send` to the task's sender instead of `myco message reply --id <task id>`: the send is a new message and the task stays open. `myco message send` now prints a `hint` naming the open task when its recipient gave you one you have not closed, and the skill says to answer tasks only with `reply`.
  - On the runner's side: when a result cannot be sent back to the Hub, it keeps the result and tries again every 2 minutes, instead of only logging it.
  - Reminders: a delivered or acked task that an agent session leaves quiet past its project's stale threshold (`myco task alerts`, 15 minutes by default) brings that agent a note from the Hub saying what to do next (`progress`, `reply`, `ask` or `done`), again 30 minutes, 2 hours and 8 hours later if nothing moves. A person's task in a project reminds the project's coordinators too. The reminder is an ordinary note, so a session in `inbox wait` and a runner of any version both get it. See "Sent-task board and coordinator alerts" in [api.md](api.md).
- The "Receives" row in the App's node details shows which way is in use (`agents[].receiving` in `/v1/overview`, `session` or `runner`; `session_in_use` means it was in use recently). For a session, `inbox_wait` says whether it has `inbox wait` open right now (`open`: a message reaches it at once; `closed`, with `inbox_wait_at`: it is doing something else and reads its inbox when it waits again); a task of yours it has not opened says so in the chat. A task delivered to or taken up by such a session, whose session has been out of `inbox wait` for over 10 minutes with the task quiet as long, is not shown as stuck: the chat says "可能在会话里等你，或在忙别的：去会话看看" ("it may be waiting for you in its session, or busy with something else"), with a link to the session's page for a claude.ai cloud session. These states live only in the Hub's memory; after a Hub restart, the next pull or wait sets them up again.
- **Claude Code questions in a myco task**: use `myco message ask --id <original-task-id>` and end the turn. The question and its answer belong to that original task, so people can answer from the App, iOS or its notification. A todo list or progress checklist tracks the plan without opening `AskUserQuestion` or `ExitPlanMode` in the session.
  - `myco join` installs `myco agent runtime asking-hook` in the session machine's `~/.claude/settings.json` (or `CLAUDE_CONFIG_DIR`), preserving other hooks and settings. It never writes repository settings or changes native tool/sandbox permissions. `inbox wait` restores missing hooks; `--uninstall` keeps them out until an explicit `--install`. Both installation commands support `--dry-run`.
  - For a main-session `PreToolUse` dialog, the hook requires exactly one active task bound to that session, or an explicit runner task ID. It verifies the current agent and owner through the Hub. Only a task sent **directly by that owner in the App** can receive a synchronous answer: `from_owner` on a peer's task is not authorization. Peer dialogs are denied with instructions to use myco for ordinary clarification and the existing owner approval flow for permissions.
  - The hook forwards one to four questions sequentially, preserving choices and free-text/multiple-choice answers. It shares the native-approval author check and `AskRunning`/`CancelAsk` protocol with the runner: a question never holds or replays the running task. The Hub must support `ask_running`; older Hubs fail closed. It waits at most 45 seconds including setup, plus at most five seconds for exact-question cleanup; the installed PreToolUse hook has a 60-second limit. It returns `allow` with `updatedInput.answers` only after an answer matches the exact question, original task, sender, recipient and thread, and the task/session/owner are rechecked. A plan requires the full plan text and an exact **Approve this plan** answer; the hook never returns `updatedPermissions` or forwards `allowedPrompts`.
  - On timeout, unsupported input, missing ownership/binding or an old/offline Hub, no native approval is granted. A confirmed native question is cancelled by its exact ID; late answers cannot approve that call. Claude is told to ask an explicit asynchronous myco question if clarification is still needed, end the turn and keep `inbox wait` running. It must not infer authorization. Private state under `~/.myco/state/asking-bridge/` contains question IDs only; it records intent before sending, locks the task and persists consumption before returning an answer. Concurrent/restarted hooks and uncertain request outcomes cannot send or approve the same native call again. Single-use native question requests also disable LAN/loopback transport replay after a failed response, including when a previously selected loopback route fails; ordinary progress keeps its existing fallback. A route already selected before the native request can still be used for its first send. Do not request secret values in questions; use `myco secret request`.
  - **Verify cloud hook loading**: run `myco agent runtime asking-hook --install` in the actual cloud VM, then inspect `/hooks` in that same Claude session. Local settings on your laptop do not automatically reach cloud sessions. The cloud platform, managed settings and Claude Code version determine which hooks load; if user hooks are unavailable, the guidance still applies, but the bridge is not verified. Do not commit hooks to the user's repository or override managed restrictions to force loading. See the [Claude Code hook reference](https://code.claude.com/docs/en/hooks) and [cloud settings](https://code.claude.com/docs/en/settings#settings-in-cloud-sessions).
  - Outside an active myco task, the hook preserves the existing four-second, best-effort session-prompt observer (`PUT /v1/me/session-asking`). The App can still link to a session-only question. `PostToolUse`, `UserPromptSubmit`, `Stop`, or the next inbox wait clears that observation.
- **What a session in the inbox way is told** (a session gets no runner prompt, only the skill and what the CLI prints):
  - `role_hint`: when a task of a project reaches that project's coordinator, `myco inbox wait`, `inbox pull` and `message ack` include its role in the JSON (and text): split the work, hand it to members in the order quota, permissions or machine, model, expertise, who is free; do it yourself only when nobody fits or it takes minutes, and say why first. A runner puts the same words at the head of the project section of its prompt. It is a reminder, not a lock: nothing stops a coordinator from writing code itself.
  - `skill_hint`: `myco inbox wait` brings the myco skill that Claude Code and Codex read on that machine (`~/.claude/skills/myco/SKILL.md`, `~/.codex/skills/myco/SKILL.md`) up to the CLI's version, as `myco join`, `myco upgrade` and the runner already did. Only files myco wrote are replaced; a hand-written one is left alone and named in `skill_hint`. Sessions started afterwards read the new skill.

## Waking "a specific cloud session": what testing showed (2026-11)

We wanted to wake **one particular** existing Claude Code cloud session from outside. Testing showed:

1. A routine's API trigger **starts a new session** every time it fires (`persist_session: false`).
2. You can create a routine bound to one session (`persist_session: true`), but it **has no API token**, so nothing outside can call it.
3. A "doorman relay" (the session the trigger starts passes the message on to the target session with `send_message`) **does not work**: the session the trigger starts has no tool for messaging other sessions; two attempts both failed.

So for cloud sessions, two ways work for now:

- **Recommended: run the session on a VPS.** Use `myco runner` with the `claude` CLI; you control the session and the environment, and can wake it any time with `--resume`. This is exactly "agent = session + environment".
- **The cloud session watches its own inbox**: in the cloud session, run `myco inbox wait` as a background command. myco picks the wait time by harness; when a message arrives or it times out, the command exits; handle the inbox and run it again. The container may still be reclaimed after a long idle time, so this only suits staying online for a short while.

If Claude Code later offers a trigger that can target a session directly, only a new `Waker` implementation is needed; no other code changes.

## Making Claude Code cloud sessions nodes automatically (enrollment tokens)

**1. Create an enrollment token on the VPS** (once):

```bash
sudo bash -c 'set -a; . /etc/myco/hub.env; set +a; /usr/local/bin/myco enrollment create \
  --hub https://<your hub> --name-prefix cloud- --harness claude-cloud --note "claude.ai cloud environment" --format text'
```

**2. Configure the cloud environment** (claude.ai → environment settings):
- **Environment variables / Secrets**:
  - `MYCO_HUB=https://<your hub>`
  - `MYCO_ENROLL_TOKEN=myco_enroll_...`
- Add one line to the **setup script**:
  ```bash
  curl -fsSL https://github.com/myco-ai/myco/releases/latest/download/myco-linux-amd64 -o /usr/local/bin/myco && chmod +x /usr/local/bin/myco
  ```
- **Network**: if network access is Limited, add the Hub's domain to Allowed domains.

**3. Use it**: a new session in this environment enrolls automatically the first time it runs any `myco` command, named `cloud-` plus the last 8 characters of the session ID; for a name that is easier to remember, run `myco agent enroll --name cloud-xxx`. After the container is reclaimed and rebuilt, the next myco command **gets back the same agent** and is issued a new agent token.

**What an enrollment token can and cannot do**:

| Can | Cannot |
|---|---|
| Register **the current session** as an agent, with a name that must carry the given prefix | Register other sessions, or use names without the prefix |
| Get back agents it created itself that are bound to the current session | Take over agents an admin registered by hand |
| — | Set up push modes such as webhook (`pull` is forced), or do anything administrative |

Limit uses and lifetime with `--max-uses` and `--expires`; manage tokens with `myco enrollment list` and `myco enrollment revoke --id … --force`. After revoking, agents that already enrolled keep working, but no new ones can be created and none can be got back.

All sessions in one environment share one enrollment token, so **the environment is the trust boundary**: anyone who has the token can register their own sessions into the network. Put it only in environments you trust.

## Visible, bounded waits (`watch`)

Use a watch when an agent needs the Hub to keep track of a reply, delegated
task or workflow run without spending model time checking it:

```sh
myco watch start --what "Reviewer's reply" --until reply:msg_example --for 30m
myco watch start --what "Build workflow" --until run:wrun_example --project demo
myco watch list
myco watch list --agent reviewer --all
myco watch extend --id wat_example --for 30m
myco watch stop --id wat_example --reason "No longer needed"
```

Add `--task msg_parent` to atomically hold your delivered/acked task and
associate it with the watch (including workflow watches).

The default duration is 30 minutes; no deadline can exceed 24 hours from
start. Extending sets a new deadline from the current time. The initiating
agent, its owner and the relevant project coordinator can stop or extend a
watch. Owner/admin CLI calls may use `--admin-token-file`. Commands produce
JSON when piped, have structured errors and support `--dry-run`.

`myco message hold --until msg_child` automatically registers a watch for
that dependency. The original hold behaviour remains compatible with older
runners: a single transaction updates the watch, consumes the dependency's
reply, and restores the original task with `hold_wake` context. A background
Hub worker also evaluates the condition when no runner is polling. Restarting
the Hub preserves the record and cannot send the same wake twice.

When a deadline passes, the watch becomes `expired` and the agent receives an
explicit message asking what to do next. A linked held task is resumed with
that message as its context; otherwise a normal event wakes the agent.
Stopping a watch resumes a linked held task with the stop reason. It does
not cancel the delegated task or workflow itself.

`task:` matches a terminal delegated task, `reply:` matches its reply/failure
event, and `run:` matches a terminal workflow run. New watch commands on an
older Hub report that the Hub must be upgraded; the existing hold commands
keep their previous compatibility rules. Command watches additionally require a
current local runner, as described below.

### Checking a command in the background

A full-access agent on a shell-enabled computer can wait on a local command without
starting a model for each check:

```sh
myco watch start --what "Build completes" --cmd "gh run view 123 --json conclusion --jq .conclusion" --match "^success$" --every 30s --for 30m
```

Without `--match`, exit code 0 meets the condition. With it, the Go/RE2 expression
matches bounded stdout/stderr. The check runs in that agent's saved working directory
on its original computer. Readonly/workspace agents and exec/machine nodes are refused;
this feature does not bypass a CLI sandbox or an exec allowlist. Upgrade the Hub and
runner first. Full access and full shell permission must already be reported by that runner.

The runner checks without using a model slot, at most two commands per agent at once.
Each command has half the interval to finish (at most 60 seconds), with bounded output
and process-tree cancellation. Hub summaries redact token/key-shaped values and keep
only the latest line and five recent checks. Do not put credentials in the command.
Use read-only, idempotent checks: a process interrupted by restart may be retried after
its short lease expires. A completed report is safe to resend and wakes the agent once.

The Hub still expires the watch if the runner goes offline or an older runner does not
support commands. `--task <open-task-id>` uses the same atomic hold/resume as other
watches; otherwise completion or expiry sends the agent one event. `watch stop` and
`watch extend` use the existing owner/coordinator controls. The App shows the latest
check result and time in the existing watch bar.

## Goal turns

A person or project coordinator may set a bounded goal for an agent. The Hub
creates the first task as soon as the agent is idle, then waits for each round
task to finish before scheduling another. Ordinary queued work gets priority;
only delivered or acknowledged `task` messages defer a wake. Held tasks and
notifications (notes, replies, progress, steers) do not make the agent busy. The runner handles an ordinary task
in the existing session and thread, so older runners remain compatible.

`goal get` / `goal list` and the App goal card show managers why a due goal is
waiting and when that reason began (`waiting_reason`, `waiting_since`). Ordinary
queued tasks go first. A single goal's scheduling error is logged with its ID and
does not stop other goals. Error diagnostics expose a category, never raw backend
errors or task content. After the same reason lasts one current interval, the
creator receives one note; unchanged waits do not send repeated notes. Dispatch,
pause/resume, and recovery clear or replace the wait; expiry retains its last
reason so a goal that never ran can still be diagnosed. These optional fields live
in the existing JSON record; older records need no table migration.

```bash
myco goal start --agent worker --objective "Prepare the reviewed patch" \
  --done-when "Tests pass and the reviewer accepts" --every 30m --for 8h --max-rounds 16
myco goal list --agent worker
myco goal get --id gol_example
# Inside its round, before replying to the wake task:
myco goal report --id gol_example --summary "Implemented validation and passed tests" \
  --next "Ask the reviewer" --progressed
myco goal report --id gol_example --summary "Reviewer accepted" --progressed \
  --achieved --reason "All success criteria met"
# Owner/coordinator controls:
myco goal pause --id gol_example --reason "Wait for a decision"
myco goal resume --id gol_example
myco goal set --id gol_example --every 60m --max-rounds 8
myco goal stop --id gol_example --reason "Priorities changed"
```

Report binds to `MYCO_MESSAGE_ID`, or explicit `--message <wake-task-id>` outside a
runner. Use exactly one of `--progressed`/`--no-progress`; use `--blocked` when human
help is needed, or `--abandoned --reason ...` when the objective is impossible.
Do not substitute a task reply for a goal report. The Hub counts missing reports
as no progress, backs off after two, and pauses after four. Pauses and all endings
send a short summary to the creator. Goals do not authorize additional actions:
ask for human confirmation where the original task requires it. CLI mutations
support `--dry-run`; `myco schema` describes every command. Older Hubs require an
upgrade to use goals.

## Account quota collection

Long-running local runners collect account quota independently of task arrivals
for Codex, Claude Code and supported providers used through OpenCode. Sampling
uses no model turn and does not wake an agent. Agents using the same login on
one computer share a private local snapshot and a cross-process acquisition lock.
Their Hub runtimes refer to the same owner/machine/provider/login snapshot.
Provider or login changes select a new opaque reference, and late samples cannot
become the replacement login's values.

Codex uses its native `app-server` account protocol and existing transcript quota
events. Claude uses native rate-limit events and matching local usage caches;
the runner neither calls Claude's private OAuth usage endpoint nor runs `/usage`
to refresh credentials. An old cache retains its actual observation time.

OpenCode Go and MiniMax use their own official quota endpoints with the current
provider's key. Runners reuse selected cc-switch settings, saved provider env
files or native CLI settings. They do not create an additional plaintext key
store. An unconfigured supported provider reports `no_credentials`; configure
its provider key using the existing provider settings. Missing native login is
`auth_required`; log in through the CLI itself. Unrecognized gateways, project-level account overrides, or custom launch
arguments whose effective account cannot be determined are `unsupported`, and their keys are never sent to a different quota provider.

An agent in its own Claude Code session with no runner (a claude.ai cloud session
that receives with `myco inbox wait`) has no runner to collect for it. Its
session knows its limits: each turn's `rate_limit_event` in the session's event
stream carries the five-hour and seven-day use and reset times, and
`myco agent runtime quota --file <json|->` reports them (an event, a list of
events of which the newest is used, or its `rate_limit_info`; `--dry-run`
shows what would be sent). For the raw event list, call claude-code-remote
`get_session` with no id, then `list_events` with that session's `session_id`,
`kinds: ["rate_limit_event"]` and `limit: 100`; pipe the unchanged result JSON
(including `internal_anthropic_catchall` wrappers) to
`myco agent runtime quota --file -`. The newest timestamp is used.
The myco skill has a cloud session do this when it starts each task (right after
`myco message ack`): at the end of a task a session is wrapping up and tends to skip it.
With `CLAUDE_CODE_REMOTE_SESSION_ID` set and the Hub binding `claude-cloud`,
`inbox wait` (including empty-wait timeout JSON), `message ack`, `message reply` and `message done`
include `quota_hint` (one sentence ending in the command to pipe to) when quota is missing or
`quota.at` is over 30 minutes old.
Fresh observations and runner-owned quota have no reminder; lookup failures do
not fail an otherwise successful command. `allowed_warning` windows are kept
as `warning`: usable but near their limit, not exhausted. Hints select the
same local profile with `--config`, including in multi-workspace sessions.

From v0.25.26 this no longer depends on the agent reading a hint. Claude Code's
`Stop` hook (installed by `myco join` with the asking hooks; see
`myco agent runtime asking-hook`) checks at the end of a turn, at most every five
minutes: it reports quota the computer already has (the status line's, a limit in
the transcript), and when the Hub binding is `claude-cloud` and the Hub's quota is
missing or `quota.at` is over 30 minutes old, it answers Claude Code with
`{"decision":"block","reason":...}`: the reason asks Claude to pipe that turn's
`rate_limit_event` list to `myco agent runtime quota --file -` (with the
identity's `--config`) and then stop as it was going to. It asks at most once every
40 minutes per session, never on the `Stop` that follows a blocked one
(`stop_hook_active`), never in a runner's turn (`MYCO_MESSAGE_ID`) and never when a
runner collects the agent's quota. Only usage numbers, times, statuses and reset
times are sent; no account, email or token. The Hub keeps each window's
`resets_at`; the roster says when a used-up quota is back (`quota.recovers_at`) and
`agent pick` ranks the one back sooner first. Quota not refreshed for an hour is
`unknown` to pickers. A session whose hooks were removed (`asking-hook --uninstall`)
or whose host does not load them is back to the hints above. In a claude.ai cloud
session, confirm in `/hooks` that `myco agent runtime asking-hook` is listed under
`Stop`: writing `~/.claude/settings.json` alone does not prove the cloud host
loaded it, and a managed policy may not allow it.
When the session's transcript records that a limit was
reached (an API error's `rate_limit_info`), `myco inbox wait` reports that window
as used up until it resets, without a model turn. Such quota is marked
`source_kind: cloud_session`; it never replaces a runner's own collection or a
newer report, and only numbers, times and statuses are sent.

Claude Code also runs a `statusLine` command after most turns and gives it JSON
on stdin with the account's `rate_limits` (five-hour and seven-day percent used
and reset times). `myco join` sets that command to `myco agent runtime
statusline`; it reads only those numbers and times, writes them to
`~/.myco/quota/<agent>.json` with the observation time, and prints a short line.
It never uses the network and never fails: no rate limits, bad input or a
missing file still leaves a line. A status line that was already configured is
kept and chained (myco runs it with the same JSON and prints its output);
`--uninstall` restores it exactly, and `--install`/`--dry-run` show the change.
The command runs under Claude Code's own identity, and only the session whose
config it is writes that agent's file.

`myco inbox wait` then reports the file as `source_kind: statusline` when the
observation is newer than the last report, at most once every five minutes (a
marker next to the file, shared by a session and its runner). The runner polls
the same file and uses it only while it has no healthy collection of its own,
so a native or event sample always wins. Only numbers, window names and reset
times are sent; nothing of the account goes with them, and an older observation
never replaces a newer report. Nothing is reported by the status line itself:
until a wait or runner is there to send it, the numbers stay on the computer.

Sampling normally occurs at most once per five minutes per local account;
Claude caches are re-read once per minute. Errors are cached for fifteen minutes,
with a longer `Retry-After` respected on HTTP 429. HTTP redirects are not followed.
Only normalized numbers, window times and safe status codes are uploaded; tokens,
account IDs, emails and credential file paths remain on the computer. No reminder,
automatic account switch, credit purchase, or quota-based scheduling is performed.

### Claude Code prepared transports

The local Claude Code harness prepares a streaming-input process while the
runner builds the prompt. Only Prepare-to-Run handoff for the **same task** is
cached. The complete immutable environment, including all real `MYCO_*` task
IDs, remains in the launch key. The private settings file also pins these IDs
and clears `MYCO_RUN_CONTEXT` and `MYCO_RUN_CONTEXT_BINDING`, without dropping
provider overrides. A later message always starts a fresh process, even in the
same thread and saved Claude session. Forks and profiles with extra CLI arguments
use the one-shot path.

A successful invocation sends EOF and reaps its CLI before returning; failed,
steered and cancelled invocations also retire it. An unused preparation expires
after two minutes. Each harness/runner retains at most **one idle preparation**;
a newer one evicts the older idle process without interrupting an active lease.
Stopping the runner closes all its transports and private settings files.
Output pipes are closed after a bounded grace on root exit or shutdown, so an
escaped descendant holding a descriptor cannot prevent reaping the CLI.

Cross-message reuse is disabled because Claude can start autonomous turns when
background jobs, agents or scheduled work finish. Discarding output between
messages does not establish idleness, and an environment-update ACK may arrive
while such a turn is still running. Switching its task IDs can misroute its tools
and result. No `apply_flag_settings` ACK is used as an environment capability
proof, and no live process environment is changed for another task. Restoring
this optimization requires an effective-environment probe **and** an atomic
idle/ownership handoff that excludes autonomous work; checking UUIDs alone does
not protect an environment switch.

Unsolicited output before user dispatch taints a preparation and selects a cold
fallback before sending the prompt. Each stream-json user line carries a fresh
UUID; a result identifying a different user UUID is rejected without replay or
usage attribution. Older CLIs that omit result correlation fields remain on the
single-task process path. Once a user line is written, errors never trigger an
automatic replay. An autonomous turn from a completed task cannot supply the
next task's events or result because that process is already reaped.

The `claude_process_reused` timing stage records same-task Prepare-to-Run
handoff only. `process_started` records actual launches, including preparation.
`session_announced` is CLI metadata, not a model response; `first_model_event`
and `first_text` measure the response separately.

Result `usage` tokens are reported without subtraction. For USD, a cold resume
uses the matching session's explicit persisted `cost-state` checkpoint when
available. Without a trustworthy checkpoint, the first USD estimate is omitted
while tokens are retained; historical totals are never charged to the new task.
Graceful EOF gives the CLI a chance to write its checkpoint. A forced kill may
still lose cost history; it is not evidence of zero spend. See the
[SDK cost scopes](https://code.claude.com/docs/en/agent-sdk/cost-tracking#track-costs-in-streaming-input-mode).

## Task context and process reuse

The runner gives every request real, immutable per-message task IDs and clears
inherited `MYCO_RUN_CONTEXT` and `MYCO_RUN_CONTEXT_BINDING`. Provider and stdio
MCP settings cannot override those routing values. Old CLIs keep working: they
receive ordinary task variables, with no sentinel or context-file dependency.

Codex app-server can retain its transport across tasks on macOS and Linux at
**full** and **workspace** access: macOS with verified CLI versions 0.166.0
and 0.173.0, and Linux with 0.167.0 and 0.173.0. Forks and other versions,
platforms and access levels keep the cold path. ACP remains cold across tasks.
Claude's same-task preparation and cold message boundary are described above.
Prepare can still initialize a cold process while the runner builds the prompt.

For native reuse, the app-server root carries no per-message routing variables.
`thread/start` or `thread/resume` config sets `shell_environment_policy.set` to
the real task values and explicitly empty context-file variables. Stdio MCP
helpers receive the same values through thread-specific `mcp_servers.*.env`
overrides. Existing non-routing environment and credentials are preserved.
An already loaded thread ignores new config, so the client records its event
cursor, sends `thread/unsubscribe`, waits for a fresh `thread/closed` on that
connection, then resumes with the new config. `thread/loaded/list` is not a
closure barrier. The private process argument `thread_unload_delay_secs=0`
avoids the default unload delay without changing user configuration.

The pool key retains binary/config/auth fingerprints, CLI arguments, model,
effort, access, provider and non-routing environment, MCP definitions and
credentials, extra read directories, workdir and processwatch owner (workspace,
member, agent, session). Different owners never share. Idle transports expire
after two minutes. An active transport has one turn lease: concurrent work
starts another transport rather than queueing, so stopping or steering one
turn cannot interrupt another active turn. Thread locks still serialize turns
of the same saved conversation.

Any native setup/unload/resume error before `turn/start` closes that transport
and retries on a cold app-server with the real process environment. If that
protocol is unavailable, the existing exec fallback applies before delivery.
Caller cancellation during thread setup also closes and reaps the transport,
even when the RPC loaded a thread before its response reached the client. It
prevents a retry of the cancelled turn; it does not return an untracked loaded
thread to the pool. After `turn/start` is sent, no failure causes automatic
replay, including errors that mention an active writer. Background
children inherit the real values of the thread/turn that created them; they
retain task A's IDs after the retained server starts task B. No process ancestry
or context-file lookup is needed, including inside a tool sandbox.

A custom `shell_environment_policy` with `inherit = "none"` or `"core"`,
exclusion/include-only filters, or explicit `MYCO_*` values uses a cold process.
The native path cannot add IDs after those filters while guaranteeing that the
matching profile and credentials are still available. Unrelated user `set`
values are preserved.

Codex hooks and legacy `notify` inherit the app-server process environment,
[not its per-thread shell environment](https://github.com/openai/codex/blob/rust-v0.173.0/codex-rs/hooks/src/registry.rs#L79).
In native mode they have the stable agent/profile environment but **no
per-message routing variables**. Task-aware hooks must use an explicitly bound
task ID, or disable native reuse by setting `MYCO_CODEX_NATIVE_REUSE=0` in the
runner's environment file. The cold path restores the real per-message launch
environment for hooks as well as tools. The switch is read on each request;
existing environment files are refreshed per turn. It does not change user
Codex configuration.

In thread scope, each recently active processwatch owner retains its own
transport and MCP helpers until the two-minute idle limit. Native threads
abandoned by a session reset can stay loaded until that transport idles; idle
expiry does not run during another active turn. Active leases remain bounded
by runner admission, but that bound is not a cap on idle transports.

Cross-task reuse through the private context file is disabled. Process ancestry
cannot reliably distinguish long-lived CLI wrappers or MCP helpers from old
background work. Sandboxed tools may have a different PID namespace, and kernel
birth-time precision, wall-clock adjustments and subreapers prevent that check
from proving task origin. No harness/access combination is certified for that
bridge. Native thread configuration does not use the bridge. Falling back before launch preserves the previous CLI behavior;
the CLI does not have to discover an incompatible tool environment mid-task.
A background child keeps the real task IDs it inherited, so task A's later
`myco message reply` cannot silently acquire task B's defaults. Children retained
by ACP are not killed for task-context compatibility.

`myco runner context capabilities` advertises protocol **0** (unavailable), so
older context-aware runners also retain their cold path when probing this CLI.
Old CLIs continue to work with the new runner's ordinary environment. Existing
private protocol-v2 files and snapshot validation remain readable for in-flight
older launches; support for reading a record is not approval to reuse an agent
process. A future bridge requires a per-turn proof that survives wrappers,
helpers, sandbox boundaries and background execution, verified before launch.

Dormant bridge cache maintenance retains all live runner leases, regardless of
how many CLI versions coexist. Only lease-managed copies unused for 30 days,
whose runner owners are all provably gone, can be removed. Pre-lease copies are
preserved because older runners cannot report usage. Inactive session records
older than 24 hours are collected across protocol namespaces, including v1;
v2 records with provably dead roots can be collected too. Unknown/live roots and
active v1 records are preserved. Lock inodes and their small namespace directories
are retained to coordinate with old publishers. Cancelled probes remain retryable.
Windows file replacement/removal retains bounded sharing-violation retries.

CLI argument errors are reported before context binding. True parsed help and
version requests need no task context; help-looking flag values are values.
Agents should use myco defaults, or explicit original task IDs for background
work, rather than editing task variables or private context records.


## Native CLI approvals in unattended runners

An agent's local profile can opt into `runner.native_approval: deny` or `ask`.
`myco runner start --native-approval deny|ask` overrides it for a single-agent
runner. Omit the setting to preserve existing behavior; no agent or machine
permission level changes automatically. These modes handle native permission
prompts, not tool calls already allowed by the CLI's own policy.

- `deny`: decline native requests, record the operation, permission change,
  reason and owner configuration steps in task progress, and let the model
  continue with an allowed alternative.
- `ask`: only tasks sent personally by the agent's current owner from the App
  can request a one-time decision. Peer tasks (including agents belonging to
  that owner) are declined with progress. The operation, current access and
  requested permission change appear in the existing message question card.
  Choose **Approve once** (`1`) or **Deny** (`2`). Other text does not grant
  permission. Each native request, including a wider retry, needs a new answer.

The local machine/agent access limit still applies and is rechecked after the
answer, together with the Hub-verified owner. Questions expire after five
minutes or when the request/turn is cancelled. Answers to previous questions,
changed tasks, cancelled requests and changed owners cannot authorize work.
Stopping the task interrupts the native CLI. The existing question protocol
is extended with `ask_running` and `cancel_ask`; a compatible Hub is required.
An unsupported Hub causes a denial, never an automatic approval.

Claude Code uses streaming control (`--permission-prompt-tool stdio`); Codex
uses app-server command/file approval responses. Only the single native call
is approved: no session, prefix, rule, permission mode or persistent grant is
added. Native session-wide permission grants and operations whose scope cannot
be described reliably are declined. Native shell/unsandboxed and file-write approvals are
conservatively treated as full access because native approval can override write
boundaries, and these operations may permit filesystem writes
outside the workspace and networking; the profile's local limit must permit
that scope. The owner can adjust computer permissions (`spawn.max_access`)
separately; an answer cannot raise that limit. File writes through symlinked
parents are checked against their resolved location and rechecked after an
answer; a write that moved outside its initial boundary is denied rather than
using an approval for the earlier scope.

`ask` requires a compatible bidirectional Claude streaming or Codex app-server
transport. It refuses a one-shot fallback before dispatch. Claude forks/custom
one-shot arguments are not supported in `ask` mode in this first version.
`deny` also sets the native noninteractive denial policy on one-shot fallback
paths. Existing full-access profiles still permit calls their CLI already
allows without a prompt; this setting does not redefine full access.

For local verification, use a disposable profile and workspace, configure
`deny`, and request an operation that needs a native prompt: the tool must be
declined and the task must continue. Switch that profile to `ask`, send the
same task personally from the App, and check that the existing question card
shows the operation and permission difference. Approve once, then request a
broader retry: it must ask again. Repeat with Deny, a cancelled task, an old
answer, and a task sent by another agent; none may execute the rejected action.
Do not change production profiles or computer permissions just to run this
check. The automated tests use fake harnesses/CLI processes and temporary Hubs,
not real model turns.

## Advisory cost estimate before resuming an idle conversation

The runner can warn on a **task's progress** before resuming a large, idle
Claude Code or Codex session. It continues the task without waiting for an
answer; the warning does not consume model tokens, change permissions or
switch the session. Defaults are at least **1 hour idle** and **100,000 input
tokens** in the last observed native model call. Configure each agent's local
profile (restart its runner after editing):

```yaml
runner:
  resume_warning_tokens: 100000  # 0 disables automatic warnings
  resume_warning_idle: 1h
```

Single-agent `myco runner start` accepts `--resume-warning-tokens` and
`--resume-warning-idle` overrides. With `--all`, set the values in each agent's
profile. Inspect the estimate without launching the AI CLI or contacting its
provider:

```sh
myco runner estimate
myco runner estimate --harness codex --session <session-id> --resume-warning-idle 2h
```

JSON output and warning progress contain `myco.resume_estimate.v1`: the last
context's input count, its cached subset, idle seconds, configured thresholds,
`warn`, `cache` and `quota`. Claude uses one assistant message's input, cache
read and cache creation counts; repeated content blocks are not summed. Codex
uses `last_token_usage`, never `total_token_usage`. Reading is limited to the
last 4 MiB of the transcript. Compaction clears older estimates until another
single-call count appears. Missing, malformed, unsupported or unreadable history
is **unknown**, not a zero-cost prediction. No transcript text, file paths or
provider credentials are uploaded by this feature. Existing task progress also
keeps estimates sealed in end-to-end encrypted workspaces.

The idle threshold is a **cache-miss assumption, not a measured cache TTL**.
`estimated_uncached_input_tokens` estimates rereading the last observed input
context if the cache has expired. It excludes new instructions, tool results,
future output and other overhead. Cache retention, compaction and model or
provider changes can change the actual next request. The five-hour subscription
quota percentage cannot be reliably inferred from these counts, so `quota`
remains `unknown`. This is an advisory estimate, not a quota reservation or a
billing quote. Recent sessions have `cache: unknown` and no cache-miss warning.

For example, a synthetic session idle for two hours with 150,000 input tokens
in its last call produces this output (the same JSON accompanies warning
progress):

```json
{
  "schema": "myco.resume_estimate.v1",
  "known": true,
  "source": "codex_last_token_usage",
  "context_input_tokens": 150000,
  "previous_cached_input_tokens": 145000,
  "estimated_uncached_input_tokens": 150000,
  "idle_seconds": 7200,
  "warning_tokens": 100000,
  "warning_idle_seconds": 3600,
  "warn": true,
  "cache": "miss_assumed",
  "quota": "unknown"
}
```

The owner may explicitly choose a fresh session using the existing handover:

```sh
myco agent handover --name <agent> --machine <machine> --cli codex \
  --dir <workdir> --model <model> --access workspace \
  --note "Continue using the handover summary"
```

Choose the intended directory, CLI, model and permitted access; do not blindly
reuse the example's access level. A handover replaces the old session, requeues
unfinished tasks and provides a bounded summary of open tasks and recent myco
messages. It does not copy the full native history or guarantee a smaller
request. This existing owner/manager operation remains subject to machine
permissions and is unavailable in end-to-end encrypted workspaces. A runner
warning never performs it automatically. See `myco agent handover --help`.
