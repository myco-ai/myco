# Read later (稍后读)

**English** · [中文](read-later.zh-CN.md)

The read-later app (`myco/read-later`, in [myco-ai/apps](https://github.com/myco-ai/apps)) keeps
the links a person wants to read; an agent fetches each one's text and writes a summary.
This page covers how links get there from everywhere, and how the agent is told.
Hub, CLI and desktop App v0.24.19 or later.

## Saving a link

Every entry point calls the hub's `POST /v1/read-later` ([API](api.md)). The hub finds the
person's own read-later page, makes one from the app the first time, and writes one record
per link. The same link written another way (`www.`, `#fragment`, `utm_*` and other tracking
parameters, a trailing slash, query order) is the same record: saving it again leaves it
alone, or brings it back to the inbox if it was archived. The rule lives in
`internal/readlater` (Go) and the app's `model.ts`, with shared test vectors.

| Where | How |
| --- | --- |
| Android | Share a link (or text with a link) from any app and pick **myco · Read later** (稍后读). A toast says it was saved; the phone's selected workspace is used. |
| Desktop App | **File › Save to Read Later…** (⌘⇧S / Ctrl+Shift+S) or the menu-bar/tray menu. On a Mac it lists the page each running browser shows (Safari, Chrome, Arc, Edge, Brave, Chromium, Vivaldi; macOS asks once to let myco read each) and a link on the clipboard; paste any other link. |
| Chat | Right-click a link in a message › **Read later**. Or send an agent (your superagent included) the link with "稍后读" / "read later": it runs `myco page read-later --url "<message>" --source chat`. |
| Apps | An app page calls `myco.readLater.save({url, title})` (feature `read-later`); the person confirms in the same dialog. The Web automation app can offer it for the tab it controls. |
| CLI / agents | `myco page read-later --url <link>` (`--title`, `--note`, `--tag`, `--page`, `--dry-run`). `myco page list --template myco/read-later` finds the page; `--template` works for any app. |

## Who processes the links

A page made from an app has no agent of its own. The person chooses one, once: when the page
asks (`myco.handler.choose()`), from the page card's menu (**Choose who handles it…**), or
with `myco page set --page <pg> --handler <agent>`. Only a person who manages the page can,
and only one of their own agents that sees the page; agents and superagents cannot.

From then on:

- each link saved from elsewhere (phone, desktop, chat, CLI) is sent to that agent as a task
  from whoever saved it, so it is processed while nobody has the page open;
- what the page sends (`myco.send`) goes to that agent rather than to the page's publisher.

A link to this computer or a private network (`localhost`, `10.x`, `192.168.x`,
`169.254.169.254`, `*.local`, ...) is saved but handed to the agent only when the agent's owner
saved it, so nobody else who may add to the page can make that agent fetch addresses on its
owner's network. If the agent is removed or no longer sees the page, the page has no handler
until the person chooses again.

Records wait with `process: "queued"` until the agent fills them in and sets `"done"`, so
nothing is lost if the agent is offline: the next task (or the page's own `send`) lists the
queued ones.

## Daily digest and weekly nudge

The app proposes its automations through `myco.automation.propose({name, cron, tz, task})`:
"3 to read tonight" every day at 18:30 and a backlog nudge on Sundays at 10:00. The App shows
the name, the time in words, the task and the agent it goes to; **Create** makes an ordinary
automation as the person (listed under Automations, where it can be turned off or removed).
Nothing is scheduled without that click.

## iOS

The iOS app does not have a share extension yet. It needs:

1. An app extension target (`com.apple.share-services`) in `ios/project.yml`, with an
   `NSExtensionActivationRule` for web URLs and plain text.
2. A shared keychain access group and an App Group entitlement for the app and the
   extension, and `KeychainStore` (`MycoStore`) moved to that group (today it is
   `AfterFirstUnlockThisDeviceOnly` without a group, so an extension cannot read the
   workspace credential). Existing items need a one-time migration.
3. A small call in `MycoAPI` (`POST /v1/read-later`) shared by both targets, plus a compact
   confirmation view.

This needs signing changes and a device or simulator to verify, so it is left for a session
with Xcode. Until then, iPhone users can send the link to their superagent with "稍后读".
