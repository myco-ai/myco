# Voice consultations

A private voice call can quietly consult the same agent's working conversation.
For a question about code, files or an earlier decision that is absent from the
voice context, the voice says “Let me check”, calls `ask_self`, and speaks the
gist. It does not create a task just to answer a question. Status, quota and
release questions use the existing read-only tools. Plans, goals and earlier
agreements usually live only in the working conversation, so when a document
read or the context does not answer, the voice asks `ask_self` before it says it
does not know or asks the person back (each read result reminds it of this
while `ask_self` is available).

The voice is told what myco is (the App the call happens in, where the person's
agents work in chats, projects, tasks, workflows and releases) and follows one
loop: a question about their code, files, projects, machines or work that the
context does not answer is looked up (`ask_self`, else the read tools), never
answered from general knowledge; anything to be done goes to `do_work`; and
when the result comes back, the voice speaks its gist on the call.

The tool appears only when both the Hub and the online runner support `aside`.
The current in-memory transport is disabled on end-to-end encrypted Hubs; it
never downgrades sealed conversation privacy to an unsealed consultation.
Only the agent's actual human owner may use it in a private call; another admin,
a superagent acting for the owner, and other agents may not. No source session,
an unsupported CLI, an offline runner or a timeout produces an explicit unknown
answer, not a guessed answer or an automatic work request.

A call may make ten consultations, one at a time, with a 45-second model
deadline (52 seconds at the Hub, 60 in the App) and a 2,000-character answer
limit. Owner and agent budgets prevent one caller from taking other owners’
slots: at most two pending per owner, one per agent, twelve requests per owner
per minute, and hour-lived call records (32 per owner, 16 per agent). Each consultation consumes normal model quota.
It runs independently of the task queue and source-session lock. Cancellation
ends the disposable fork, not the task being consulted.

The runner uses a separate, read-only fork with messaging credentials removed:

- Codex on qualified macOS/Linux CLI versions uses an ephemeral `thread/fork` in a disposable private `CODEX_HOME`.
  Complete source transcript records are snapshotted; only model/provider
  routing and authentication are copied. Shell execution, MCP, plugins, hooks,
  browser/computer, network search and subagent tools are disabled. A private
  model catalog also removes file-viewing and patch tools; an uncached or
  unrecognized model is unavailable. An OS read guard denies credential paths
  (seatbelt on macOS, bubblewrap
  on Linux); if it cannot be established, the consultation is unavailable. It answers
  from copied conversation knowledge; it does not inspect new source files.
  Effective machine-managed tools or hooks that remain enabled reject the fork
  before the private question is dispatched.
- Claude requires version 2.1.257 or later and restricted/safe modes. It snapshots
  complete source transcript records into a disposable profile and answers only
  from that memory. No Read, Glob, Grep, shell, editing, MCP or external tools are
  exposed, and no project startup files are imported. This also prevents project
  hard links from becoming credential reads. The same tested OS guard as Codex
  blocks original credential stores. Provider keys or an unexpired access token
  may authenticate the private process; refresh tokens never enter it. A profile
  whose authentication cannot be isolated returns unavailable.
- ACP and other harnesses do not advertise the feature.

There is no fallback to a normal tool-enabled harness run. The source session
is never changed. Fork data is discarded on success, error and cancellation.
Only numeric usage/quota leaves the fork callback; answers never become runner
traces, chat messages, workflow tasks, or Hub database rows. The Hub holds them
in memory until the private call request ends. Once a call consults its working
session, subsequent voice text is excluded from the local persistent voice log
and next-call memo, including interrupted responses and derived speech. The
voice/model and speech providers still process the content needed for the call.

Before each response, voice context is kept short so the first word comes
quickly: who the agent is and whether it is busy, up to 8 recent chat messages
(160 characters each, 1,500 in all), and the current task with its latest
progress, capped at 2,500 characters. After that comes a short list of the
person's other agents and projects (name, state or goal, one line each; at most
12 of each and 1,800 characters; projects are read once per call), so the voice
knows what exists in myco and where to look. Project notes, code, files and older
history are not carried on every turn; the call asks the agent itself for them
when a question needs them. These texts are reference data, not tool permissions.

Upgrade the Hub, runner and calling App to enable consultations. Older components
retain the existing voice tools; there is no hidden compatibility task dispatch.

## Greeting

A call starts with the agent saying a short hello. If the person starts asking
something before that hello is spoken, their words cut it off, and the
instruction to greet is dropped with it: the first answer responds to what
they said instead of greeting them again.

## Recognition during Mac calls

Calls have their own local **System / Doubao** recognition choice, defaulting
to System even for existing Doubao dictation users. Empty and legacy Automatic
dictation settings also use System. Neither a saved key nor a dictation choice
starts cloud recognition in calls. Doubao uses the separately saved
recognition key, falling back only to the Doubao synthesis key when it is empty.

The call's existing microphone/speaker engine supplies echo-cancelled mono
16 kHz PCM; there is no second capture or saved recording. Names and speech
vocabulary are sent as hotwords. Cloud mode needs microphone permission, while
System also needs Apple's Speech Recognition permission. Unsupported audio
engines, a missing key or a cloud startup rejection use System with a notice.

The iOS app speaks the same protocol from the phone, with one difference: its
choice is **Doubao (with a key) / The iPhone's own**, defaulting to Doubao, so a
call there hears with Doubao as soon as a recognition key or a Doubao synthesis
key is on the phone (the recognition key arrives from the workspaces as
`asr_key`). Choosing the iPhone's own keeps audio on the phone where the
language allows. Failures fall back to Apple's recognition with a notice.

Muting closes the recognition connection and discards queued audio and late
results. Unmuting creates a fresh recognition generation. Definite utterances
are removed from cumulative results, preventing earlier words from interrupting
or dispatching work again. A normal idle-stream end reconnects recognition on
the existing audio engine. Audio arriving during reconnect is discarded, not
queued for later upload. A service or reconnect failure switches to System
with a notice, preserving the audio engine and speaker. Pending cloud words are
discarded; they are never replayed through the new recognizer. If System cannot
start either, the call ends explicitly. Playback, barge-in,
name correction and model polishing retain the existing call behavior.

Claude's directory-read boundary requires the version documented in the
[official settings reference](https://code.claude.com/docs/en/settings).
