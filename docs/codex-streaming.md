# Codex streaming

The Codex harness uses `codex app-server` over stdio when supported. Agent text
and reasoning summaries stream into the existing trace as deltas. Command,
MCP tool and file-change items appear when they start; their results and the
turn's incremental usage follow at completion. Private reasoning is not exposed.
Unless the effective CLI configuration explicitly selects a summary policy
(including `none`), turns request `auto` summaries. Threads enable concurrent
reasoning summaries so supported providers can run tools without waiting for
summary generation. Summary availability and arrival time still depend on the
provider; enabling them does not guarantee an early summary. The content-free
`first_visible` latency stage measures the first nonempty text or summary,
separately from `first_text` and startup status.

The saved thread ID and Codex rollout remain available for resume, fork,
transcript and changes views.

If app-server cannot start or lacks the thread protocol, the harness uses
`codex exec --json`. It never retries a possibly accepted `turn/start` through
exec: a connection failure after dispatch reports failure and preserves the
known session ID rather than running the task twice.

A transport can be reused only with the same full effective environment,
working directory, processwatch owner, provider configuration, model, effort
and access settings. Binary, authentication and configuration-file changes
invalidate the transport. Idle transports expire after two minutes. Different
threads may run concurrently; turns of one thread are serialized. Cancellation
interrupts and drains the active turn before allowing a resume.

With a context-aware runner/CLI, a private per-session context file supplies
current task defaults after verifying current-generation process ancestry, while
launch variables remain stable non-ID placeholders
(see [task context](delivery.md#task-context-in-reusable-cli-processes)). Other
launch environment changes still require a new process. Without this bridge,
changing `MYCO_MESSAGE_ID` requires a new process. The current protocol cannot replace a loaded thread's
process environment per turn. Warm reuse across tasks requires the verified CLI/context bridge; older runners
retain full per-message isolation. An optional harness
`Prepare` hook initializes the isolated process without starting a model turn;
the runner can overlap it with preparation after the final environment and
process owner are known.

This needs an upgraded runner. Existing trace delta support is used; no new Hub
API or App protocol is required. Older Codex installations automatically retain
the exec path. Headless approvals and sandbox levels preserve the exec policy;
server callbacks cannot create durable approval rules.

## Verification

Normal Codex harness tests use a native Go fake app-server and no credentials or
network. An explicit local comparison makes three real model requests:

```sh
MYCO_CODEX_LIVE=1 GOMAXPROCS=2 go test -p 1 -tags codex_live \
  ./internal/harness/codex -run '^TestCodexLiveLatency$' -v -count=1
```

Set `CODEX_LIVE_MODEL` to override the local configured model,
`CODEX_LIVE_PROMPT` to choose a prompt, or `CODEX_LIVE_MODES=app-server`
to sample only a new conversation. By default, it uses the same prompt and
model for exec, a fresh app-server and a second turn
on that server, logging timing stages without model content or credentials.
These are harness timings; they exclude upstream runner preparation and trace
upload. The helper keeps its environment unchanged; real runner tasks can do so only
through the verified task-context bridge.
