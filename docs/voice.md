# Voice consultations

A private voice call can quietly consult the same agent's working conversation.
For a question about code, files or an earlier decision that is absent from the
voice context, the voice says “Let me check”, calls `ask_self`, and speaks the
gist. It does not create a task just to answer a question. Status, quota, release
and project questions use the existing read-only tools first.

The tool appears only when both the Hub and the online runner support `aside`.
Only the agent's actual human owner may use it in a private call; another admin,
a superagent acting for the owner, and other agents may not. No source session,
an unsupported CLI, an offline runner or a timeout produces an explicit unknown
answer, not a guessed answer or an automatic work request.

A call may make ten consultations, one at a time, with a 60-second deadline and
a 2,000-character answer limit. Each consultation consumes normal model quota.
It runs independently of the task queue and source-session lock. Cancellation
ends the disposable fork, not the task being consulted.

The runner uses a separate, read-only fork with messaging credentials removed:

- Codex on qualified macOS/Linux CLI versions uses an ephemeral `thread/fork` in a disposable private `CODEX_HOME`.
  Complete source transcript records are snapshotted; only model/provider
  routing and authentication are copied. Shell execution, MCP, plugins, hooks,
  browser/computer, network search and subagent tools are disabled. It answers
  from copied conversation knowledge; it does not inspect new source files.
- Claude requires CLI support for restricted and safe modes, fork, and disabled
  session persistence. Only Read, Glob and Grep are exposed. Commands, edits,
  MCP, hooks, plugins and other customizations are disabled. Managed policies
  that could override this isolation, cloud SDK credential chains, and unqualified
  platforms make consultation unavailable.
- ACP and other harnesses do not advertise the feature.

There is no fallback to a normal tool-enabled harness run. The source session
is never changed. Fork data is discarded on success, error and cancellation.
Only numeric usage/quota leaves the fork callback; answers never become runner
traces, chat messages, workflow tasks, or Hub database rows. The Hub holds them
in memory until the private call request ends. Once a call consults its working
session, subsequent voice text is excluded from the local persistent voice log
and next-call memo, including interrupted responses and derived speech. The
voice/model and speech providers still process the content needed for the call.

Before each response, voice context includes up to 40 recent chat messages in
an 8,000-character message budget, the current task's latest progress, and bounded
project goal, brief and recent memory. The complete context is capped at 14,000
characters. These texts are reference data, not tool permissions.

Upgrade the Hub, runner and calling App to enable consultations. Older components
retain the existing voice tools; there is no hidden compatibility task dispatch.
