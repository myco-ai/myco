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
variables remain included. Updated runners can supply stable placeholders and a
verified per-session task context bridge instead of real per-message values;
older runners or unsupported CLIs keep the cold per-message path. See
[task context](delivery.md#task-context-in-reusable-cli-processes).
Different conversations use independent connections and do not serialize their
model requests. Compatible turns of one conversation remain ordered.

Connections expire after two minutes idle and close when their runner stops.
Cancellation first sends `session/cancel`, allowing the CLI to save its turn.
If it does not finish within the cancellation deadline, myco closes that
connection before another turn can use it. CLI authentication requirements and
permission policies are unchanged.
