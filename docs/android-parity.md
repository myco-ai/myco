# Android feature coverage

The Android app follows the desktop and iOS behavior, but is still a preview.
The table below describes implemented behavior, not a promise of full parity.
It was checked against the public desktop and iOS sources on December 18, 2026.

| Area | Android coverage | Remaining difference |
| --- | --- | --- |
| Conversations | Send, steer, stop, queue/edit, encrypted drafts/cache and interrupted-send inspection | Rich run timelines, handover presentation and conversation import remain incomplete; offline/dormant input and inbox-away hints now follow iOS |
| Questions | The pending question takes priority over a newer running task. Options fill the draft; the person sends it. A changed question leaves the draft intact and refuses the old answer | Changes concurrent with the final HTTP request remain subject to Hub validation |
| Goal/workflow messages | Existing Hub messages become native cards, with outcomes and facts in the app language; the complete original is available | Full goal creation, live goal/watch controls and workflow decision/run navigation are not implemented |
| Plans | Progress checklists and TodoWrite trace checklists appear in a pinned bar. Completion hides the bar; closing it is stored locally per conversation and survives reopening | The process timeline still has simpler presentation than desktop/iOS |
| Usage limits | Shared-account snapshots, remaining percentages, near-limit warnings, expired windows, observation times and local authentication failures | Account/provider setup and manual usage refresh remain on the computer |
| Read later | Sharing a link (or text with one) from any app saves it to the selected workspace's read-later page, with a toast ([Read later](read-later.md)). Pages send to the agent the person chose to handle them | Choosing that agent and confirming proposed automations happen in the desktop App |
| Lists | State filters, persistent pins, most-recent conversation order, answer/wakeup previews and terminal-node exclusion | Unread/off-screen refresh and full search behavior are not fully ported |
| Starting work | Create projects with goals/files; start a conversation on a selected computer/AI/folder, including a project’s first conversation | Importing existing local sessions and full member management remain to be ported from iOS |
| Composer commands and forks | Ordinary text input | Desktop slash-command menus, conversation forks and local-session imports are not implemented |
| Scheduled conversation wakeups | Not implemented | Desktop schedule presets, conditions and owner-policy controls still need a native Android flow |
| Work from elsewhere | The current direct/project conversation | Desktop bulk completion and richer inter-agent handover controls remain incomplete |
| Connectors | Not implemented | Desktop connector authorization, account import and per-conversation tool controls are not advertised on Android |
| Model settings | Basic model/effort settings in conversation details | The composer's full model/access controls and provider-list refresh remain incomplete |
| Speech | Installed Android speech provider returns text to the draft, for review before sending | Inline continuous dictation, Doubao recognition choice and voice calls are not implemented. No cloud recognition is enabled implicitly |
| Notifications | Foreground refresh | Local notifications, quiet hours and off-screen workspace refresh are not implemented |
| Files | File selection, upload, download/open and app document export through the system picker | In-chat video covers and a native preview player are supported; camera capture and message-image normalization still need work |
| Embedded apps | Existing state/data/storage/network/media/remote bridges and page deep links | New desktop bridges, page-owned attachment APIs and strict account/page isolation are not claimed. Unsupported native features must not be advertised |
| Settings | Persistent appearance/language, device-local workspace name/icon/photo and bottom-bar workspace switching | Full language catalog, proxy settings, chat backgrounds and device management remain incomplete; off-screen unread counts are not inferred |

## Recent iOS alignment (December 18)

Long-press a chat to pin or unpin it. Pins are saved on this device, newest
first, and remain isolated across saved workspace/account identities. With
multiple workspaces, the bottom bar offers **Switch workspace**; the picker
shows the account name when available. Workspaces are ordered by recent use.
The workspace menu offers a choice of eight icon colours, symbols, a local
photo or the default icon. Photos are cropped to a 256-pixel square and stored
encrypted on this device. Project rows have their own identifying marks.
Icon and pin controls wait for local preferences to finish loading, so editing
does not begin with default values or mistake a saved pin for an unpinned chat.
Refresh retries a failed preference read. Local file access is serialized across
store instances so a screen refresh cannot interrupt an in-progress save.

Rejoining a known person at the same workspace keeps their local identity;
a different person receives a separate one. Older saved entries whose person
was not recorded are retained separately rather than having their caches or
preferences reassigned by URL alone.

An online session that has left its inbox for at least ten minutes, with no
new task or conversation activity for as long, reads as **away**. Where it
reports a valid Claude cloud session ID, a button opens its fixed official
session URL. This takes precedence over an old stale-task flag. Offline or
possibly stuck work leaves an ordinary send composer; a pending question still
targets the task that asked it. A runner has a twenty-minute inactivity window;
a self-managed session has thirty minutes. Silence alone does not pause a turn.
Typing no longer invalidates the message feed on every character.

Scheduled wakeups and automations use native cards, with the original text
available on request. Unchanged wake content is folded; trigger time/count,
coordinator and next wake remain visible. This is read-only presentation of
existing Hub messages, not an Android wake-schedule editor.

Video attachments up to 24 MiB with a reported size load a cover from their
Hub-authenticated bytes. A tap opens a native player; backgrounding closes and
stops it. Larger or unknown-size files use the existing explicit file-opening
path, and undecodable videos fall back to a file row. No Hub credential or
external URL is passed to the video decoder/player.

The iOS voice-call redesign, Doubao call recognition, push registration, system
incoming calls, call records and call quiet-hours UI are **not implemented on
Android** by this batch. Android continues to offer system speech input into a
draft. A template or web update cannot add those missing native capabilities.

## Creating work on the phone

Use **+** in Chats to start a conversation, or **+** in Projects to create a
project. Inside a project, **+** starts a conversation in that project. Choose
a connected computer and an installed, signed-in AI, then write the first
message. A folder can be selected or typed; leaving it empty uses a new folder
inside the computer's configured location. Access is at most workspace, capped
by the computer's read-only setting. The computer remains authoritative for
folder and access checks. The phone never runs the AI locally.

Project names are one line of up to 80 characters. The goal is optional.
Documents use the system picker: up to 20 MiB per project file and 50 MiB per
conversation attachment. Duplicate or path-like file names are refused. Files
are read one at a time, with a size bound even when the provider omits metadata.

The frozen draft, uploaded file IDs and confirmed results are encrypted on this
device. Submitting waits for pending draft writes instead of dropping the tap;
repeat taps do not queue duplicate requests. Leaving the form does not cancel an active creation while the workspace
is open. Reopening after an interruption requires **Continue**; it never retries
a spawn automatically. A lost spawn response leaves the draft locked: refresh
the conversation list and inspect what the computer created before starting
again. A confirmed session is reused after a membership or upload failure.
The first task has a stable idempotency key across retries and is sent only
after project membership is confirmed. The first AI becomes coordinator when
there is no coordinator; this does not grant extra terminal access.

A partially created project stays available if an upload fails. Continue retries
only files not confirmed uploaded, using the same project address. Dismissing
a draft removes the local intent, not the created project, conversation or task.
Document-provider permission changes can require **Re-pick unfinished files**
with the same names; confirmed files cannot be replaced through this recovery. This
preview does not yet import computer-local session history or retain a global
background creation service after the application is stopped.

## Recent conversation behavior

When an agent asks on an older held task while a newer task is running, the
composer says **Answer this question**. Selecting a numbered option only fills
the draft; it never sends, resumes work or discards a typed draft on its own.
Free text and attachments still use the existing message path. A draft tied to a
question is not sent when that question changes in the latest loaded snapshot.
**More > Stop current task** remains available while answering an older question;
stopping the running task preserves the question-bound draft.

The pinned plan follows the active task's latest checklist, or the latest plan
in the conversation when there is no active task plan. Closing a plan hides that
task's plan until a different task has a plan. Persistence failure is visible;
no shared page data or workspace preference is changed.

Usage is informational. **Near limit** still means available; an authentication
error or old observation is shown as a reference, not as permission to run. A
shared snapshot's receipt time does not replace its original observation time.
Windows whose reset time has passed are excluded.

On short screens, with large system fonts or with the keyboard open, the question
uses a compact entry to its complete text. Plan and usage details use scrollable
dialogs; the plan/usage bars step aside while typing.

## Validation boundary

Unit tests cover the read-only parsers, question targeting, stale-draft refusal,
plan persistence and quota interpretation. Native journeys use a controlled Hub
fixture and the real Android view/lifecycle/storage stack. Screenshots use
simulated data. These checks do not replace a phone test for microphone quality,
notification delivery, keyboard behavior, camera formats or remote video/input.
See [testing on a phone](android-device.md) for USB installation and the first
physical-device checks.
