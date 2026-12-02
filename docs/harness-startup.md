# Harness startup phases

The runner emits `status` trace events before invoking any harness, including
CLI/template, shell, machine and command nodes. ACP and Codex report additional
connection/session phases through the same path, including during `Prepare`.
These bounded events describe work already in progress. They are not recurring
heartbeats and do not claim that the model has produced an answer.

The existing event envelope and fields are used:

```json
{"kind":"status","status":"resuming_session","text":"Processing · restoring the conversation"}
```

| `status` | Meaning |
| --- | --- |
| `processing` | The runner is preparing this invocation. |
| `connecting` | The invocation is entering its harness. |
| `initializing` | A new protocol connection is being initialized. |
| `opening_session` | A new conversation is being opened. |
| `resuming_session` | A saved conversation is being restored. |
| `connecting_tools` | Session setup includes the requested MCP servers. |
| `waiting_for_response` | The harness is submitting/waiting for the prompt response. |

`connecting_tools` refers to explicit per-turn MCP overlays; it is not an
inventory or readiness guarantee for servers configured privately inside a CLI.
Detailed phases require protocol support. Other harnesses still receive the
runner's generic phases without exposing unverified CLI-specific diagnostics.

Only fixed labels are emitted. No arguments, paths, provider configuration,
account identifiers, prompt content or raw stderr are copied into these events.
Old Hubs can store them through the existing trace API. Existing clients can
ignore unfamiliar kinds. Trace-off settings and encrypted-task trace restrictions
continue to apply.

## Client integration

The current desktop trace view already renders reasoning-summary deltas, but
does not yet render `status` events. A client can localize `data.status`, using
`data.text` as a fallback. Show only the latest phase for the active invocation
until the first text, thinking or tool content appears. Clear it on completion,
failure, cancellation or a change of task/invocation; do not recover a startup
label from an older run. Present it as already processing, rather than implying
that the task has not started. No new credential or executable details should
be included in client copy.

`first_visible` latency measures actual text/thinking content. Startup statuses
have their own `startup_*` timing stages and do not count as model output or
`first_text`. The initial runner phase is visible in the trace even before a
transport timing callback exists.
