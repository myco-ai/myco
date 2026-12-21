# myco for iOS

The phone app: follow and direct your agents. Native SwiftUI, iOS 17 and later, iPhone in portrait. No third-party dependencies.

Status: the pages and the conversation, and joining a real workspace with a link (read and send). Checked in a simulator only, against a demo workspace and a throwaway local hub. Pictures and files go with a message and show in the ones that carry them; the microphone turns speech into text. Several workspaces can be joined at once. New messages can arrive through APNs when the workspace has configured it and the person enables notifications; older or unconfigured workspaces keep local checks (late while the app is not open). Incoming agent calls use PushKit and the CallKit system incoming-call screen, with direct Answer and background audio. Not built yet: scanning a code, end-to-end encryption (sealed messages and their files show as encrypted).

## Embedded app networking

Pages can use `myco.net.fetch` on iPhone, independently of desktop computer
access. The `net` bridge feature covers catalog searches, poster images and HLS
playlists/segments through the phone's network and the App's proxy setting.
Responses have the same status/headers/text-or-base64 shape as desktop
`myco.os.net.fetch`, with a 16 MB default and 64 MB maximum response size.
Workspace credentials, saved HTTP credentials and cookies are not attached.
Reloading, closing or backgrounding a page cancels outstanding requests.
The page sandbox continues to block direct external scripts and connections.

An older iOS App without the `net` feature needs a new native build; updating an
embedded app page alone cannot add the bridge to an installed iPhone App.

Pages with the `net-media` feature can set `audio.src` or `video.src` to
`myco.media.url(publicURL)`. The synchronous call returns a page-origin address;
the native scheme handler streams bytes, forwards Range/If-Range and preserves
200/206/416 responses. Only credential-free HTTP(S) targets resolving entirely
to public IPs are accepted, including every redirect. Connections are pinned to
validated IPs with the original TLS server name. Only audio, video, HLS, Ogg and
octet-stream content is returned; the page CSP is unchanged. This transport uses
the phone's direct network route (including a device VPN), independently of the
App's HTTP proxy setting. Pause closes the upstream socket; play resumes with
Range. Seeking, reloading, closing and backgrounding cancel outstanding streams.
An updated native build is required to add this feature to an installed App.

## Page deep links

Workspace page links may include an opaque fragment, for example
`https://hub.example.com/w/team/pages/pg_ab12#watch?movie=42&episode=2`.
Chat links, page cards and pinned links preserve it in the page's isolated
WebKit URL. Opening another fragment of the same page changes `location.hash`
and emits `hashchange` without reloading the document. Reopening the identical
link dispatches one `hashchange` event so the page can locate its target again.
The fragment is never
sent as a hub query or file path; fragments over 1024 encoded bytes are ignored.
`myco.ready` includes optional `page.url` from the hub's public page address,
without query credentials or a fragment. Local loopback or credential-bearing
addresses are omitted, with no fallback to the App's internal transport URL.

## Remote Desktop

The **Apps → Remote Desktop** page can control an explicitly sharing Mac or
Windows computer in the same workspace. The native bridge verifies the target
and asks for permission; WebKit receives H.264 video over WebRTC and sends input
over its encrypted data channel. No hosting engine or extra codec is bundled
with the phone App. The page follows the App language and theme, provides a
touchpad, zoom and keyboard, and disconnects when backgrounded or closed.
Authorized connections temporarily enter landscape with hidden navigation/status
bars and a trusted native exit button; other App screens stay portrait. The page
keeps tools in an overlay instead of shrinking the remote display.
Direct LAN/Tailscale connectivity is required; public relay and audio are not
included. Chinese and other Unicode input requires host component 0.2.0.

The remote App UI test uses a demo workspace to exercise real WebKit offer
creation, native consent, background revocation and controller-only permissions.
A fixture is not a substitute for testing video and input against a real host.

## Layout

```
Myco/                 the app target: only the entry point (puts the pieces together)
MycoAppUITests/       walks the key paths in a simulator, on the demo workspace
MycoKit/              a local Swift package with everything else
  Sources/
    MycoAPI/          the hub's JSON contract (mirrors internal/api) and the HubAPI protocol
    MycoCrypto/       end-to-end encryption envelopes
    MycoStore/        keychain, drafts, the list of workspaces
    MycoCore/         run state, the conversation and its input, sync, naming rules
    MycoFake/         an in-memory workspace behind HubAPI, for previews, tests and the demo
    MycoUI/           reusable views: plain values in, no network, no storage
    MycoFeatures/     pages and navigation (Router)
  Tests/
project.yml           the Xcode project's source (XcodeGen); Myco.xcodeproj is generated and committed
design/app-icon.svg   the app icon's source: the logo's ink mushroom on cream, on a full square (iOS cuts the corners)
scripts/              gen-look-fixtures.mjs: avatar fixtures made from web/src/app/persona.tsx;
                      testflight.sh: archives the app and uploads it to TestFlight
```

Dependencies point down only: `MycoFeatures` → `MycoUI`, `MycoCore` → `MycoAPI`, `MycoCrypto`, `MycoStore`. A page reads its model and draws; what a task's state is (`RunState`), what a member is up to (`MemberState`) and what the send button does (`ComposerAction`) are each worked out in one place in `MycoCore`. Navigation state lives only in `Router`.

## Commands

On a Mac with Xcode 26 or later:

```bash
cd ios/MycoKit && xcodebuild test -scheme MycoKit-Package -destination 'platform=iOS Simulator,name=iPhone 17'   # unit tests
cd ios && xcodebuild test -project Myco.xcodeproj -scheme Myco -destination 'platform=iOS Simulator,name=iPhone 17'   # UI tests
cd ios && xcodegen generate            # after changing project.yml or adding a file to Myco/ or MycoAppUITests/; commit the result
node ios/scripts/gen-look-fixtures.mjs # after changing how faces are drawn in web/src/app/persona.tsx
```

A few UI tests use the internet. `testPublicMediaPlaysPausesSeeksAndStaysPublic` streams a public podcast the way the app streams media: it resolves the host itself and connects only to public addresses. Behind a desktop proxy that answers DNS with stand-in addresses (`198.18.0.0/15`, `fc00::/7`, the "fake IP" mode), the stream refuses them, as it should, and the test fails with `State: error 4`. There, pass a public audio or video file of at least four minutes, on a host the proxy resolves to its real address, with Range support: `TEST_RUNNER_MYCO_MEDIA_TRACK=https://… xcodebuild test …`. Check the host with `dscacheutil -q host -a name <host>` first. `testTheWorldPodcastsAppPlaysAFeed` runs only with `TEST_RUNNER_MYCO_PODCAST_DIR` set, and the proxy test only while `ios/scripts/test-proxies.py` runs; both skip otherwise.

## Releasing to TestFlight

What is installed from Xcode is a development build: it runs only on devices registered in the developer account. Other people get the app through TestFlight.

Once, in the developer account: register the bundle id (`PRODUCT_BUNDLE_IDENTIFIER` in `project.yml`) as an explicit App ID, and create the app in App Store Connect with it. The name there must be one no other app has; the name under the icon is `CFBundleDisplayName` and stays "myco".

For an existing signed-in Xcode account, the preparation helper selects the unique
local iOS signing team without printing its identity and uses automatic provisioning
to refresh App capabilities and profiles. It filters Apple signing details before
saving Xcode output in a private temporary build folder, outside the checkout.
Build products and package caches also use that private folder. Xcode still needs
normal access to its user manifest cache and signed-in account; a restricted
automation session must report that limitation instead of claiming an upload.
The signing team is passed through a mode-600 temporary xcconfig and export plist,
never a command-line build setting. Those configuration files are removed on exit:

```bash
python3 ios/scripts/prepare-push.py --check  # local readiness only; no Apple writes
python3 ios/scripts/prepare-push.py          # signed archive only
python3 ios/scripts/prepare-push.py --upload # archive and submit to TestFlight
python3 ios/scripts/prepare-push.py --upload --internal-only # internal testers only
```

An existing App Store Connect key can come from the existing `ASC_KEY_PATH`,
`ASC_KEY_ID` and `ASC_ISSUER_ID` environment, or a mode-600 private
`~/.myco/ios-signing.json` with those keys and optional `TEAM`. The helper enables
Push through the public Apple API when such a key is available; otherwise it
uses Xcode's signed-in account. Time Sensitive follows the target entitlement
and Xcode automatic provisioning. It never creates or revokes an Apple account
or private key, and never chooses arbitrarily between multiple matching teams.
The usual developer-account permissions and Apple processing/review still apply.
Use `--internal-only` for a build that must stay with internal testers. This sets
Apple's `testFlightInternalTestingOnly` export option; the lower-level script also
accepts `TESTFLIGHT_INTERNAL_ONLY=1` through its environment.

The lower-level flow remains available with `TEAM` already set in a private
environment, or `TEAM_FILE` pointing to a mode-600 file containing the team value.
Do not paste account identifiers into shell commands or shared logs:

```bash
ios/scripts/testflight.sh            # archive (Release), export, upload
UPLOAD=0 ios/scripts/testflight.sh   # archive only: does a release build work?
```

The upload signs in as the account Xcode is signed in to on the Mac, or with an App Store Connect API key (`ASC_KEY_PATH`, `ASC_KEY_ID`, `ASC_ISSUER_ID`). Xcode's account must have App Store Connect access for the team ("Failed to Use Accounts" says it has not). A key must have the Admin role: the export asks Apple for the team's distribution certificate (cloud signing), which an App Manager key may not ("Cloud signing permission error", then "No profiles for … were found"). The build number is the time (UTC) unless `BUILD` is given, since it must grow with every upload; the version is the project's `MARKETING_VERSION` unless `VERSION` is given (a new version means a new beta review for outside testers, so it changes only on purpose). After some minutes the build shows in TestFlight: testers who are members of the team can install it at once; outside testers need the first build of a version to pass beta review. Outside testers join through the external group "Public" and its public link (https://testflight.apple.com/join/XDKvU8Jp, in the READMEs' download table); a new build reaches them once it is added to that group (and, for a new version, has passed beta review).

What an upload is checked for is in the project: the privacy manifest (`Myco/PrivacyInfo.xcprivacy`: no tracking, nothing collected, `UserDefaults` for the app's own settings), and the export compliance answer (`ITSAppUsesNonExemptEncryption` is false: the app encrypts nothing itself, it uses the system's HTTPS and keychain). Both must be kept true: change them the day the app collects something or encrypts messages itself. The privacy policy TestFlight and the App Store link to is [docs/privacy.md](../docs/privacy.md) (its GitHub address); keep it true in the same way.

## Trying it

The app opens the workspace joined earlier, or the welcome page: join with a link from the desktop app (Settings → Members → My devices → Add another device; in simple mode under Settings → Workspaces), or look around the demo workspace. Launch arguments pick what to show:

| Argument | Values |
|---|---|
| `-myco-start` | nothing: the workspace joined earlier, else the welcome page. `demo`, `empty`, `long` (the demo plus a 400-message conversation), `waiting` (the demo plus runs that are open but not at work, and no automations), `session` (the demo plus an agent in one long session, a message that was never delivered, a note that links to a web page, and an earlier handover), `rich` (运维 answers in structured parts), `cards` (运维's chat holds a goal's round and end, a workflow's step and end): a demo workspace. `two`: two demo workspaces joined side by side (any well-formed link joins a third). `welcome`: the welcome page |
| `-myco-join` | an "add a device" link to join with at launch |
| `-myco-route` | `tab:<chats\|projects\|members>`, `project:<name>`, `info:<project>`, `agent:<name>`, `member:<name>`, `sheet:<workspace\|add\|computer\|newProject\|import>`, `draft:` (a new conversation; `draft:<project>` in a project), `addTo:<project>`, `page:automations` |
| `-myco-attach` | an agent's name: the demo starts with a picture and a file picked for that agent, to see the input with files without the system's pickers |
| `-myco-dictation` | `scripted`: the microphone hears a script (nobody speaks to a simulator); `denied`: it is not allowed to listen |
| `-myco-incoming` | `pending`: an incoming call in the demo workspace; pair with `-myco-voice scripted` to test Answer/Decline without audio or keys |
| `-myco-proxy-target` | where Settings › Proxy's "Try it" sends its request (default: a workspace that is not on the local network, else GitHub); the proxy UI test sets it. That test needs `ios/scripts/test-proxies.py` running and is skipped without (see the script) |
| `-myco-voice` | `scripted`: a voice chat is a script (the microphone hears a question and a request, a scripted model answers, the voice is silent), with no key and nobody speaking; `denied`: the microphone may not open; `probe`: opens a call's real microphone and speaker alone for a few seconds, plays a short tone, and writes what happened to the system's log (subsystem `dev.myco.ios`, category `voice`; never what was said), to see on a phone why a call would not start |
| `-myco-trouble` | `links`: the demo's first join link fails as a gateway in front of the workspace would (502), to see what a failed request says |
| `-myco-latency` | milliseconds every answer of the demo takes: a slow connection, to see what loading looks like |
| `-myco-notifier` | `recorded`: notifications are kept in memory and the system is never asked for permission |
| `-myco-appearance` | `system`, `light`, `dark` |
| `-myco-lang` | `system`, `zh`, `en` |

In the demo, what you send is taken on after a moment and answered about nine seconds later, so adding to a running task and stopping it can be tried by hand.

## Pictures and files

The input's plus button offers the photo library, the camera and Files. What is picked is uploaded at once (`POST /v1/console/files`, as the desktop app does) and waits above the words as a tile; it is sent with them, or alone. A picture goes as something every agent reads: a PNG, JPEG, GIF or WebP of sensible size as it is, anything else (a phone's HEIC, a very large photo) as a JPEG no longer than 3072 pixels (`Pictures`). A file picked in Files goes as it is, up to 50 MB.

Messages show their pictures as thumbnails and other files as rows; a tap opens the system's preview (Quick Look), which zooms, shares and saves. Files are fetched once and kept in the caches folder (`FileShelf`), and forgotten when the workspace is left.

## The input

One card, two rows: the words get the whole width, and the controls sit under them. What adds to a message is on the left (the plus for pictures and files, the microphone); the one button that sends it, adds it to the running task, or stops the run is alone at the lower right, under the thumb. Once voice is set up, with nothing typed and nothing running that button starts a voice chat with the agent (below), as on the desktop. The microphone and Send are a whole card apart, so one is never hit for the other, and the microphone stays while there are words, so speaking can go on where it stopped (an input that swaps the microphone for Send, as Messages does, cannot do that). Every control is at least 44 points to the finger. A tap anywhere else on the card is a tap in the text.

Return breaks the line. What is said to an agent often takes several lines, sending wakes it or interrupts what it is doing, and a phone's keyboard has no Shift+Return, so sending stays on a button; "Return sends" in Settings is there for those who want a chat app's way, off by default. With a keyboard attached, ⌘Return sends.

## Speaking instead of typing

The microphone is in the input's lower left, beside the plus. It listens with Apple's speech recognition (`AppleSpeechListener`), on the phone when the language allows, in the language chosen for the app, and the words grow into the box after what was typed. A tap stops it; so does typing or sending, and nothing more is written after that. A pause does not end it: the recognizer ends its session at each pause, and the next one starts at once on the running microphone, its words after what was said (`Utterances`, the desktop's rule in `internal/console/dictation.go`); six silent sessions in a row end the listening. The system asks for the microphone and for speech recognition the first time; without them the button turns amber and a line says where to allow them.

## A voice chat

Talking with an agent out loud, in its conversation: the desktop app's voice call, with the same rules. Once it is set up in Settings, with nothing typed and nothing running the input's round button (a waveform) starts it; the call is a bar docked above the input with how it stands (listening, thinking, speaking, muted), the last few lines of the talk, mute and hang up. The conversation scrolls and the input types as always. The agent says hello when the call connects, and the captions use its name. Speaking interrupts its greeting or answer. Voice previews use the same wording as desktop.

- **The voice is the agent itself.** It speaks in the first person and takes on requests with `do_work`: added to its open task, else a new one, with no confirmation (`ConversationModel.tell`, the rule of the send button). Requests keep the desktop's shared trailer (`ViaVoice`), which the page shows as a small "By voice" mark; a tap shows the words as heard. Older desktop and phone clients still read this same format. It answers questions about its own progress from the conversation (`VoiceContext`); `stop_work` stops the open task, and `check_work` reads the conversation again. Its context is kept short so the first word comes quickly (the desktop's bounds: who it is, the last 8 messages within 1,500 characters, the open task and its latest progress, 2,500 in all), then a short list of the person's other agents and projects (12 of each, 1,800 characters). It is told what myco is and follows one loop: what the context does not answer it reads again (`check_work`) and otherwise offers to look into as work, never answering from general knowledge; work goes to `do_work`; when the result comes back, it says the gist.
- **It can be cut off.** Real words while it talks stop it at once (not an "嗯", not its own voice coming back); what the person heard of its answer is kept as said, marked as cut off. A question asked over its hello is answered, not greeted again: the instruction to say hello goes with the hello it was for.
- **News is told in a pause.** When its work has a result or a question, it says the gist in the first person, in the call's language (Chinese or English), once nobody has made a sound for a second and a half. A task typed in during the call is watched like one spoken.

A phone has no local backend, so the loop the desktop runs in Go (`internal/console/voice_call.go`) runs in the app (`VoiceCall`), in three parts behind protocols:

| Part | In the app | In the demo and tests |
|---|---|---|
| Hearing and playing (`VoiceAudio`) | `AppleVoiceAudio`: one audio engine with the system's voice processing (echo cancellation, noise suppression). It hears with Doubao streaming recognition when there is a Doubao key (`DoubaoStream`, the desktop's protocol in `DoubaoRecognition`), else with Apple's speech recognition on the phone when the language allows, one session after another; a pause of 0.9 s ends what is said. A cut-off answer fades out over 45 ms | `ScriptedVoiceAudio` |
| Thinking (`VoiceModel`) | `OpenAIChat`: any OpenAI-compatible chat API, streamed, with tools; the desktop's prompt | `ScriptedVoiceModel` |
| Speaking (`VoiceSpeech`) | `DoubaoSpeech` (the desktop's API and default voice); with no Doubao key, `SystemSpeech`: the phone's own voice, played through the same engine | `SilentSpeech` |

Settings › Voice chat takes the model's address, name and key, and the speech service: one of `SpeechService.all` (Doubao today; another is added to that list and nowhere else), with its key, voice and speed. On this phone the keys are in the keychain (`voice:llm`, and `voice:tts` or `voice:tts:<service>`) and are never shown again.

How a call hears the person is chosen there too: Doubao (the default) or the iPhone's own. With Doubao chosen, a call uses Doubao's streaming recognition whenever a key is on the phone: recognition's own (`voice:asr`, the desktop's separate recognition key, kept on the workspaces as `asr_key`), else the Doubao speech key. That key needs 豆包流式语音识别 turned on in the Volcengine console; the 2.0 model is tried, then 1.0. While Doubao hears, the call's sound goes to it as it is said (16 kHz, 200 ms at a time); muting closes the stream, so nothing goes out until unmuted. If the key is refused, the service is not on, or the connection keeps failing, Apple's recognition hears the rest of the call and the call says so in a line. Unlike the desktop, where a key alone never turns on cloud recognition, the phone uses Doubao by default once a key is there; choosing the iPhone's own keeps the sound on the phone when the language allows.

The settings are the person's, not the phone's (`VoiceSharing`): unless "Keep on the workspaces" is turned off, they are kept, keys and all, on every workspace this device joined (`GET`/`PUT /v1/console/voice`), so what was set in the desktop app is here without typing it again, and the other way round. The newest change wins, by the time the person made it. The app looks at the workspaces when it starts, when the settings page opens, and before a call that is not set up; a change goes out when the page is left. The page says where the settings are kept, which workspace's hub is too old to keep them (they stay on this device then), and which could not be reached. The keys are handed only to the person's own devices, but they are in the hub's database as they are: whoever administers the hub's machine can read them, which the page says. Until the model and its key are set there is no voice button: the round button is Send, as always (the desktop's rule; there Doubao's key is needed too).

The call lives in the app (`AppModel.ongoing`), not in the page it was started from: going to another chat, a project or the settings does not hang up. In its own chat it is the bar above the input; anywhere else a strip across the top says how it goes and with whom (`CallStrip`: a tap goes back to that chat, also in another workspace), mutes and hangs up. There is one call at a time: starting one with another agent hangs up the call before first (its button says so), and the microphone for dictation is out of the way meanwhile.

What differs from the desktop: the call hangs up when the app goes to the background, or when a phone call or another app takes the microphone (the screen stays on during a call); and the talk's lines are not kept after the call.

## A conversation, as the desktop app shows it

The rules are the desktop's (`web/src/app/ConversationDetail.tsx`, `TraceView.tsx`); when one changes there, it changes here.

- What is added to a running task is a plain bubble: no label.
- A message put behind another and taken back before its turn (edited or withdrawn) was never sent: it is not in the conversation. Editing one puts its words and its files back in the box; the files are not uploaded again.
- A task the agent set aside (held) does not take what is typed: that is a new task, unless it was set aside to ask a question.
- A question is answered for the task it was asked on: while one of my tasks waits on its question, what I type goes to it, even when a later task of mine is at work (`ConversationModel.answerTarget`).
- A task reads as a message, not as a state (the desktop's rule, `docs/design/app-ui.md`). A run that is open but not at work (its turn ended, it handed work out, it was set aside) gets no line saying so: what it said last stands, as in any chat. A task of mine that has not started has a few words under the message instead, like a receipt (`TaskReceipt`): "Not opened yet", "Queued behind the current one", "Offline; it reads it when back", "Its session is busy elsewhere", or, set aside, "Will answer later"; gone once it starts. Only a run really at work shows the mushroom; one that may be stuck still has its own line, because it carries something to do (Stop). And when the run has stopped or the task was set aside, the input is a plain message box again ("Message X", no stop button): what is typed is a new message, until the agent is at work again; one that asks me something still takes the answer (`ConversationBuilder.openTask`).
- Thinking is part of the steps ("thought, ran 2 commands"), there on a tap.
- A long press on a message offers Delete: it leaves this person's view on all their devices (`/v1/console/hidden`; on this device only with a workspace before v0.19.9), with Undo for a few seconds. Nothing is deleted for anyone else.

- A task that failed says why in words (`FailureWords`): one the workspace gave up delivering reads "没送到…", with "重新发送" under it (the same words and files, as a new task; the failed one stays).
- An agent in one long session files its steps under the task it took first. The page goes by time (`RunWindows`): a task shows its steps up to my next message that was taken up, and that message shows what came since. Only until that message is answered: what the earlier task says after that (a question too) goes in the chat, in time, not inside the answered run (`RunWindows.run(of:at:)`).
- Where another session took the agent over, a thin line says so (`HandoverWords.line`).
- A message an automation sent is marked 自动.
- A link to a page of this workspace has a card under its message and opens in the app (below).

## What else the desktop app has, here too

Each follows the desktop app's page of the same name; `docs/design/app-ui.md` says how the phone's differs.

- **The model beside the send button** (`RunChoice`): what the agent runs with, small and quiet; a menu to switch model and effort for an agent a runner wakes that I may manage (`PUT /v1/agents/{name}/run-settings`), a note saying who decides for any other.
- **A request that failed** (`Failure`, `FailureLine`): a workspace that is down or slow is said in words, with what to do, "重试" where the page can try again, and the raw reason (HTTP status, code, message) one tap away with a copy button.
- **Export** (`ConversationExport`, a conversation's "…"): the whole conversation as Markdown, in the shape `myco thread export` writes, with or without each task's tool calls, handed to the share sheet.
- **Secrets and questions** (`SecretBoxes`, `SecretRequestBox`, `SecretCommandBox`, `QuestionBox`, MycoUI `AskBox`): an agent's question (`myco message ask`) and its secret requests are boxes in its conversation, alike: a question mark, a title and the time; a darker edge while they wait. A secret request says who asks, the name, why, the commands it may be used with (fewer can be kept) and the computer it goes to, then a secure field and 保存 / 拒绝. The value is emptied from the field before it goes, sealed on the phone for the agent's receiving key (`Envelope.seal`, the Go `e2e` format, checked against its vectors both ways) and approved with the sealed form only; it is never put in a draft, a log or a notification, nor put back after a failure. A command outside those allowed is 不同意 / 仅这一次 / 一直允许. Only the box acted on is locked while it goes; once the workspace takes it, the box becomes a faint receipt with the time and the commands the workspace allows (asked again, not the ticks). With no clear answer it says 正在核对 and asks the workspace how it stands; it never sends again by itself.
- **Automations** (`AutomationsScreen`, the first row of Members): the list with a switch each, run now (swipe right), delete (swipe left), and an editor that reads as an automation does: to whom, what, when (`Every` is the schedule as people say it and the cron the workspace keeps). A webhook's secret is shown once, after saving.
- **A new conversation** (`DraftConversationScreen`, `DraftConversationModel`, the plus): a draft, not a dialog. The computer, the AI and the folder are picked already (what this workspace used last, a chip each to change; the computer says what it allows and has through `spawn {cli:"info"}`), and the first message starts it: the session on that computer named after the message, into the project when there is one (the project's first agent leads it), then the message itself, sent once whatever is tried again (`idempotency_key`). What was sent shows at once, with the step it is on; its conversation then takes the draft's place. A start keeps going when the page is left.
- **Sessions already on a computer** (`ImportSessionSheet`): the Claude Code and Codex sessions the computer lists, each brought in as a conversation that goes on from where it is (`fork_from`).
- **A new project** (`NewProjectSheet`, the plus on Projects): its name, what it should achieve, and files for its agents (up to 20 MB each), put in after it is made; files that did not go in are said, to try again or leave for later.
- **Conversations into a project** (`AddToProjectSheet`, a project's "…"): one of mine already here, a new one, one on a computer, or an AI from the cloud with a sentence that joins it to the project.
- **Add a computer** (`AddComputerSheet`, the plus): one command to run on that computer, in the folder agents should use; the page waits for the folder and puts it in the project chosen.
- **Web pages agents publish** (`PageCard`, `PageScreen`): the page's files are fetched by the app with its own token and handed to a web view through a scheme of its own (`myco-page://<page>/…`), each file with the desktop's content policy: a page loads only its own files, sends nothing elsewhere, and never sees the token. The page bridge and live reload are not here yet.
- **Hand over to another session** (`HandoverSheet`, at the foot of an agent's card): a new session on a computer, or a one-time command for any session; what will happen is said first; the card lists the handovers, each with a way back where there is one.

## Several workspaces

A link adds a workspace; the ones joined before stay (`Workspaces`, behind `WorkspaceBook`). Each keeps its own token in the keychain and its own cache; joining one already joined signs this device in again in the same row. The app opens on the one that was on screen last. The workspace panel (the badge at the top left) lists them: a tap switches, a swipe or a long press renames or leaves one, and leaving asks first. The ones off screen are looked at once a minute and when the panel opens: something new there is a blue dot on the badge and on its row. A workspace is called what its address says (the name after `/w/` on a hub that serves several, else its host; an address reads "My workspace"), numbered when two would read the same, until the person renames it; the name is only for this device.

## Notifications

Remote notifications are optional and off until the person enables **Settings → Notifications**. The App asks Apple's permission, registers its APNs token with each joined workspace using that workspace's personal device credential, and syncs muted chats, interim-update preferences, quiet hours and the local time zone. Settings show whether remote delivery is ready, unconfigured or waiting to sync. A failed settings write is retried while the App is in front; it does not count as a successful revocation. Leaving a workspace also requests removal before signing that device out.

With APNs configured, the workspace owns notification delivery for that device; local polling does not add a second banner. Foreground alerts share message deduplication with `NotificationDesk` and suppress the visible or muted conversation and quiet hours. A tap can open only an already-joined workspace and an agent/project conversation; a push cannot join a workspace, supply credentials or authorize an action. Unconfigured and older workspaces retain local notifications and `BGAppRefreshTask`; background checks remain opportunistic, minutes to hours. APNs also does not guarantee delivery or bypass the person's system notification preferences.

### Incoming agent calls: first version

Enable **Settings → Incoming calls** for this phone in the current workspace, and enable notifications for background alerts. Turning this phone off does not revoke other devices' call permissions. Existing desktop controls manage per-agent/event preauthorizations. The Hub enforces owner-only routing, daily limits, event deduplication, quiet hours and any separately granted urgency. Without a preauthorization, the person approves each call by choosing Answer. The App re-reads the queue, validates expiry, claims and accepts that original call through the Hub; a notification never opens the microphone itself. Decline is terminal and never auto-redials. A cancelled, answered-elsewhere or expired call cannot start voice.

Push registration checks the Hub's `voip` capability before sending new fields. Older Hubs keep ordinary alert registration without `locale` and use the legacy time-sensitive call mode; full system incoming calls require an upgraded Hub. With ordinary alerts disabled and no legacy alert token, an old registration is revoked rather than enabling ordinary notifications for calls.

Incoming calls register a separate PushKit VoIP token and `call_mode: voip` with the personal console credential. PushKit reports to CallKit immediately, before any HTTP or workspace restoration. The system owns ringing, vibration, lock-screen presentation and audio focus; unlocked presentation and Focus/silent behavior follow the person's iOS settings. Enable calls once, while in front, to check voice settings and request microphone/recognition permission. System Answer connects without another in-App approval. The joined workspace is restored in the background and verifies the exact call; audio waits for both Hub acceptance and CallKit activation. A ringing call never starts the microphone. Accepted system calls continue in the background. End, reset, expiry, ownership changes and audio deactivation invalidate pending callbacks and stop the microphone. Duplicate pushes use the same UUID and never create another voice session. A push cannot supply credentials or join an unknown workspace.

The caller display name and short reason are shown on the incoming screen. Normal notifications use the agent's display name and a localized notice type plus a bounded task title, not complete message bodies. Locale follows the App's Chinese/English choice. Ordinary notifications and call delivery can be enabled independently. Legacy clients can still use the time-sensitive alert mode.

Incoming voice speaks as the agent who called: its opening explains who it is, why it called, the original task's recent progress and what it needs from the owner. Only that task is available to `check_work`. Recognized replies are saved as idempotent, closed consultation notes in the original task thread. They cannot dispatch, steer, stop, answer or approve work; confirm high-risk actions explicitly in the original App task. Normal user-initiated voice chats retain their behavior and memory. Incoming calls never reuse normal voice memories.


Run the preparation helper to enable **Push Notifications** (through an existing App Store Connect API key when available) and let Xcode automatic provisioning reconcile **Time Sensitive Notifications** and refresh profiles. If no APNs key exists, the one manual browser flow is Apple Developer → Certificates, Identifiers & Profiles → Keys → + → Apple Push Notification service → Configure → choose the intended environment/topic → Confirm → Download. Keep its original `AuthKey_*.p8` filename and place it in the private `~/.myco/apple-push/` directory; do not paste any value into a message. The private deployment helper can read the key identifier from that filename and the team from existing signing metadata. Use a key authorized for production and this App's topic for TestFlight; sandbox builds require an appropriately authorized key. Give the Hub the file and identifiers through protected deployment configuration; never put the actual key, team identifier or signing identity in source, documentation, issue comments or message bodies. The App contains no APNs signing key. Debug builds register in the sandbox environment; Release/TestFlight builds use production. The entitlement and `MycoAPNSEnvironment` build setting must agree with the provisioning profile.

Before inviting testers, check on a real phone: registration after enabling notifications; one alert for an answer, failure and question with the App closed/phone locked; tap routing after a cold launch and across workspaces; muted/quiet-hour suppression; pending settings writes and token rotation; revoke/leave; owner-only calls; decline, expiry/cancel and another-device accept; microphone denial; and hangup/background stopping audio. Simulator fixtures and unsigned package builds cannot establish APNs delivery, signing, audible ringing or TestFlight availability. Internal TestFlight needs the normal signing/upload permission; outside testers may need Apple beta review.

Apple references: [APNs registration](https://developer.apple.com/documentation/usernotifications/registering-your-app-with-apns), [notification interruption levels](https://developer.apple.com/documentation/usernotifications/unnotificationinterruptionlevel), and [PushKit call handling requirements](https://developer.apple.com/documentation/pushkit/responding-to-voip-notifications-from-pushkit).

## Widgets

Three widgets, for the Home Screen (small, medium) and the Lock Screen
(circular, rectangular, inline), in a widget extension (`MycoWidgetsExtension`,
drawn by MycoKit's `MycoWidgets`, read by MycoCore's `WidgetFeed`):

- **等你处理 / Waiting for you**: how many questions, approvals and secrets
  wait for me in the workspace's projects (`GET /v1/tasks/waiting`, one call
  per project, newest first), and the newest one: which agent, what it asks,
  how long it has waited. A tap opens that agent's conversation at the task,
  where the question box answers it. The Lock Screen's circle and line show
  the number. A workspace whose hub has no such route (404 naming no route,
  405, 501) says "需要升级 hub"; nothing is pieced together from other calls.
- **正在干活 / At work**: how many agents are at work and what each says it
  is doing (its status line, else its task's first line).
- **额度 / Quota**: the tightest limit of each account the agents report
  (`runtime.quota`), with what is left and when it resets.

They show the workspace on screen in the app. The app hands it over when it
changes, along with the language and the **显示内容预览** setting: with
previews off, the widgets show numbers and names, never a question's or a
task's words, and what was read before loses them too. All they share goes
through a keychain group both are in (`$(AppIdentifierPrefix)dev.myco.ios.shared`,
readable after the first unlock, this device only): the workspace's address and
token, its name and settings, and what the widgets read last (shown with an
offline mark when the workspace cannot be reached). Nothing is shared through a
file, `UserDefaults` or a log. (No App Group: automatic signing with the App Store
Connect key cannot register one, and the keychain group needs no registration.)

A widget reads the workspace when the system asks, at most every twenty
minutes (a timeline of entries five minutes apart keeps "7 分钟" moving in
between). The app asks for a reading at once when the workspace, its name, the
language or the preview setting changes and when it leaves the front, and at
most once a minute when a notification arrives (in the background too: see
docs/ios-push.md) or a background refresh runs. The system's daily budget
still decides.

`-myco-widgets YES` shows every widget at every size inside the app, read
from the demo workspace as the extension reads a real one, with previews on and
off, an older hub, and nothing joined (`-myco-widgets-case preview|private|oldhub|signedout`
shows one). `testWidgetsShowWhatWaitsWhoWorksAndQuota` checks them.

## Loading

Nothing pops in. A list that waits for its first answer shows rows in its shape (`SkeletonRows`), breathing, and the list fades in over them. A conversation is laid out and scrolled to where it opens before it is shown, then fades in whole; one that takes longer than a moment shows `ConversationSkeleton` meanwhile, and one kept on the device opens before that. Its parts (what was asked, how it was worked on, the agent's other work) are asked for together and shown together; only after 1.5 seconds is the part that is here shown first. What comes once a page is open (a new message, an older page) arrives with `Arrival`: it fades in and rises a little, and the page glides to follow it.

## Staying fresh

An open conversation asks for its messages every two seconds and shows them as soon as they come. How the tasks were worked on (their steps) and what surrounds the conversation (the agent's work with colleagues) are fetched alongside, one round at a time, and shown when they come: one slow answer among them never keeps back a message that is already here (`ConversationModel.load`). The lists ask every five seconds. What is asked again and again is given up after 12 seconds, since the next asking is seconds away.

A look that fails is a blip: the lists, like a conversation, say the workspace cannot be reached only when the next look fails too, when the person pulled to refresh, or when nothing was ever shown (`WorkspaceSession.refresh`). A look may go 20 seconds without a byte before it is given up (`HubClient.pollTimeout`): through a slow proxy a look takes several seconds and stalls now and then for more than ten. With a proxy set here, a request that cannot get through makes its session again, so the next opens a new tunnel; each such failure is in the system's log (subsystem `dev.myco.ios`, category `network`: the error code, and whether it went through the proxy).

Leaving the app stops the asking; coming back starts it over at once, for the lists and for the conversation on screen alike, so the page never waits for an answer that was cut off when the app left the front.

The person can ask too: pulling a list down (the system's refresh; it runs in a task of its own, since SwiftUI gives up a `refreshable` task as soon as the list is drawn again, which its first answer does, and the spinner then never showed), or pulling a conversation up past its end (new messages come at the end, so that is where one pulls): a spinner turns in the room under the last message while the conversation and the lists are read again. When the workspace does not answer twice in a row, or when a refresh that was asked for fails, a line across the top of the conversation says that what is shown may not be the latest, as the lists do.

## Rules

- Everything tappable answers on the press (`RowButtonStyle`, `PressScaleStyle`), bars are translucent layers that content scrolls under, and motion is quick, bounce-free and off under Reduce Motion.
- The tab bar is the app's own (`MycoTabBar`): one row across, on each tab's first page. Faces carry no AI mark on the phone.
- Follow `docs/design/app-ui.md` for words, colours and states: the same state has the same colour and the same words as on the desktop.
- Text is `L("中文", "English")`, next to its use, as in `web/`.
- An agent's name (`Naming`) and face (`MushroomLook`) are ports of `web/src/app/nodes.ts` and `persona.tsx`. Change them together, then run `node ios/scripts/gen-look-fixtures.mjs`: `LookTests` checks the phone's faces against the desktop's, pixel for pixel, including how a workspace spreads faces that would clash (`MushroomLook.rememberWorkspaceFaces`, fed by `WorkspaceSession.agentsLoaded`).
