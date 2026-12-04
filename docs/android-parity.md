# Android feature coverage

The Android app follows the desktop and iOS behavior, but is still a preview.
The table below describes implemented behavior, not a promise of full parity.
It was checked against the public desktop and iOS sources on December 4, 2026.

| Area | Android coverage | Remaining difference |
| --- | --- | --- |
| Conversations | Send, steer, stop, queue/edit, encrypted drafts/cache and interrupted-send inspection | Rich run timelines, handover presentation and conversation import remain incomplete |
| Questions | The pending question takes priority over a newer running task. Options fill the draft; the person sends it. A changed question leaves the draft intact and refuses the old answer | Changes concurrent with the final HTTP request remain subject to Hub validation |
| Goal/workflow messages | Existing Hub messages become native cards, with outcomes and facts in the app language; the complete original is available | Full goal creation, live goal/watch controls and workflow decision/run navigation are not implemented |
| Plans | Progress checklists and TodoWrite trace checklists appear in a pinned bar. Completion hides the bar; closing it is stored locally per conversation and survives reopening | The process timeline still has simpler presentation than desktop/iOS |
| Usage limits | Shared-account snapshots, remaining percentages, near-limit warnings, expired windows, observation times and local authentication failures | Account/provider setup and manual usage refresh remain on the computer |
| Lists | State filters, most-recent conversation order, answer previews and terminal-node exclusion | iOS-style grouping/custom ordering and unread/search behavior are not fully ported |
| Starting work | Existing conversations/projects can be opened | Creating conversations on computers, selecting local sessions/folders, creating projects and full member management remain to be ported from iOS |
| Composer commands and forks | Ordinary text input | Desktop slash-command menus, conversation forks and local-session imports are not implemented |
| Scheduled conversation wakeups | Not implemented | Desktop schedule presets, conditions and owner-policy controls still need a native Android flow |
| Work from elsewhere | The current direct/project conversation | Desktop bulk completion and richer inter-agent handover controls remain incomplete |
| Connectors | Not implemented | Desktop connector authorization, account import and per-conversation tool controls are not advertised on Android |
| Model settings | Basic model/effort settings in conversation details | The composer's full model/access controls and provider-list refresh remain incomplete |
| Speech | Installed Android speech provider returns text to the draft, for review before sending | Inline continuous dictation, Doubao recognition choice and voice calls are not implemented. No cloud recognition is enabled implicitly |
| Notifications | Foreground refresh | Local notifications, quiet hours and off-screen workspace refresh are not implemented |
| Files | File selection, upload, download/open and app document export through the system picker | Camera capture, image normalization and gallery/media acceptance need further work |
| Embedded apps | Existing state/data/storage/network/media/remote bridges and page deep links | New desktop bridges, page-owned attachment APIs and strict account/page isolation are not claimed. Unsupported native features must not be advertised |
| Settings | Persistent appearance/language, device-local workspace name | Full language catalog, proxy settings, chat backgrounds and device management remain incomplete |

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
