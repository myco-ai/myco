# ACP session reuse

ACP harnesses retain the initialized connection and loaded conversation between
compatible turns. Both stdio and CodeBuddy's local HTTP transport use this
lifecycle. An optional preparation step starts the process and negotiates ACP
while the runner builds the prompt; it does not create a session or send a turn.

A loaded session skips load/resume on its next turn. In a new process, myco
prefers an advertised `session/resume`, avoiding history replay, and otherwise
uses `session/load`. A missing resume method can fall back to load before the
prompt is sent. An unavailable saved session retains the existing behavior of
starting a new session. Errors after dispatching `session/prompt` never cause
automatic replay.

Reuse requires the same binary, launch arguments, working directory, complete
environment, provider, model, access policy, extra directories, MCP definitions
and credentials, and process ownership. Changes create a separate process;
the prior idle writer exits before the same session is reopened. Task context
variables remain included with real per-message values. All runner ACP presets
and custom commands use the cold per-message path; cross-task context bridging
is disabled until it can reliably support wrappers, MCP helpers and sandboxed
tools. Same-turn preparation remains available. See
[task context](delivery.md#task-context-and-process-reuse).
Different conversations use independent connections and do not serialize their
model requests. Compatible turns of one conversation remain ordered.

Connections expire after two minutes idle and close when their runner stops.
Cancellation first sends `session/cancel`, allowing the CLI to save its turn.
If it does not finish within the cancellation deadline, myco closes that
connection before another turn can use it. CLI authentication requirements and
permission policies are unchanged.
