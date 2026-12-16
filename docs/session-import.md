# Moving from t3code / Orca

[简体中文](session-import.zh-CN.md)

When source data is found on this computer, the first-run setup offers to bring
your conversations over. Select the conversations you want and choose **Import
conversations**. Skipping or finishing dismisses the offer on this computer.
You can open the same list later in **Settings → Agents → Import conversations
from t3code / Orca**. Each selected conversation becomes
one myco agent, with its title as the display name and its original working
folder. Agent addresses follow the existing join naming rules.

**Import copies, keeping the originals** is selected by default. Copies use
myco's existing Claude Code / Codex fork path: their context is copied when the
agent receives its first task. To continue the same session instead, turn off
that option and close the conversation in t3code first. Two applications must
not drive one session at the same time. Copying does not transfer a t3code
account or grant access to a different provider account.

## Command line

First join this computer to a myco workspace as usual. Listing and dry runs
also work before joining a workspace:

```sh
myco session import --from t3code --list
# Copy an exact ID from that output, including its native session suffix:
myco session import --from t3code --ids 'statev2.sqlite:THREAD_ID:NATIVE_ID' --fork --dry-run
myco session import --from t3code --ids 'statev2.sqlite:THREAD_ID:NATIVE_ID' --fork
```

`--ids` accepts comma-separated IDs. `--list` never imports. `--dry-run` never
contacts a Hub, starts a CLI, creates a profile or forks a transcript (exit 10
means the preview succeeded). Without `--fork`, the existing session joins;
close it in the source app first. The normal join path uses your configured
local CLI account and provider environment.

## What can be imported

The t3code reader discovers `~/.t3/userdata/statev2.sqlite` and `state.sqlite`.
For a custom state directory, pass `--path /absolute/path/to/statev2.sqlite` to
the CLI. It recognizes the legacy `projection_threads` +
`provider_session_runtime` layout and the newer `orchestration_v2_projection_*`
layout with a strong `nativeThreadRef`. It lists up to 2,000 recent, non-deleted
conversations per database. The reader copies the DB, WAL and SHM to a private
temporary directory, opens only the copy read-only, and removes it afterwards.
If the database changes during copying, close t3code and retry.

Claude Code (`claudeAgent`, `claude`, `claude-code`) and Codex (`codex`) native
sessions are supported. Other providers remain visible but unavailable. A
conversation also needs an existing local working folder and a matching native
CLI transcript in the configured `CODEX_HOME` / `CLAUDE_CONFIG_DIR` (or normal
CLI directories). Remote sessions, private account homes managed by another
app, migrated transcripts without a native session reference, and unknown
layouts are not imported. The importer never opens source-app account files or
copies credentials. The source application is left untouched.

The verified source contracts are t3code's
[SQLite migrations](https://github.com/pingdotgg/t3code/tree/05bd8e5c/apps/server/src/persistence/Migrations)
and [native thread types](https://github.com/pingdotgg/t3code/blob/46f558a487060d83b64b0415d1900e8199e7dfe2/packages/contracts/src/orchestrationV2.ts).

**Orca** here means [stablyai/orca](https://github.com/stablyai/orca), the agent
development environment. Direct import is currently unavailable. Its
profile-scoped, split-document state includes remote-host sessions and account
settings, which need a separately verified session ownership mapping. Detection
only checks its data directory; no profile documents or credentials are read.
Use **A session already there** for Claude Code / Codex sessions that are already
available to your local CLI. `myco session import --from orca --list` returns a
structured `unsupported_source` error with that guidance.

## Local Codex desktop conversations

**New conversation → A session already there** also lists local conversations
created in the Codex desktop app. Discovery checks the configured `CODEX_HOME`
and `~/.codex`. New Codex versions keep titles and activity in `state_*.sqlite`
and may compress history as `.jsonl.zst`; myco reads a private, read-only snapshot
of that metadata without decompressing the conversation. A user-assigned `name`
takes precedence over the generated `title`. Older installations still use
rollout JSONL and `session_index.jsonl`.

Each opening refreshes the list. Search matches the displayed title, working
folder and CLI name. Discovery retains its limits: the last 180 days, up to
4,000 candidates, 200 conversations and 100 unjoined automated sessions.
Archived entries and records whose local history is missing are not offered
by the metadata reader. Importing a copy still uses Codex's native fork by
session ID; myco does not rewrite or decompress the source history.
