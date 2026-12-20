# iOS push delivery

The Hub can send ordinary alerts and explicit, owner-authorized incoming-call
alerts through APNs. Delivery is optional: without private provider configuration,
the existing notice feed and desktop/local notifications keep working.

## Server configuration and installation

The private server environment uses `MYCO_APNS_KEY_ID`, `MYCO_APNS_TEAM_ID`,
`MYCO_APNS_TOPIC`, and `MYCO_APNS_KEY_FILE`. The last variable points to a private
PKCS#8 P-256 `.p8` key file. Actual authentication material, signing identities and
account identifiers must never enter command arguments, source, shared documents,
or messages. Partial invalid configuration prevents startup; absent configuration
disables APNs. Device tokens and database backups must also stay private.

`scripts/install-apns.py` automates installation on a Linux systemd Hub over an
existing SSH connection. Its private JSON input contains `host`, `key_file`,
`key_id`, `team_id`, `topic`, and optionally `service` and `health_url`. Defaults
are the `myco-hub.service` unit and its loopback health endpoint. A root SSH
session or noninteractive sudo permission and systemd 251 or later are required.
This installer restarts that service; choose an authorized deployment window
before running it.

Select the private input file with `MYCO_APNS_INSTALL_CONFIG_FILE`, then run
`python3 scripts/install-apns.py --dry-run` to validate locally. Omit `--dry-run`
to install. Private values travel only over SSH standard input. The script
restricts downloaded file permissions, atomically installs a private key and env
file, adds a systemd drop-in, restarts, and checks service health and push
configuration. The source directory is root-owned with mode 0700 and its key
has mode 0600. `LoadCredential` gives the service a private read-only key copy;
`MYCO_APNS_KEY_FILE` points into that credential directory through systemd's
`%d` specifier. This works with `DynamicUser` without persisting a temporary
service UID/GID in key ownership. The provider identifiers stay in the root-only
environment file, not in the drop-in or command arguments. Failure restores
previous files and directory permissions before restarting again.
Unconfirmed SSH results require checking the service before retrying. It never
prints private inputs, raw SSH output, or provider identifiers. Installation
checks configuration readiness, not delivery to a real iPhone.

The server fixes the bundle topic; devices select only sandbox or production.
Use a key authorized for the corresponding topic/environment. APNs requests use
HTTP/2 and TLS with an ES256 provider token cached for 50 minutes. Configure the
provider on each server process serving workspaces. Health exposes only
`ios_push` and `push_configured` booleans.

## Registration and preferences

A paired personal console credential registers its own tokens through
`/v1/console/push-device`. Token rotation and notification preference changes
replace the registration. Sign out by deleting it. Console token revocation or
member removal immediately suppresses delivery. Registrations last 30 days and
are renewed when the client next runs; they do not require continuous heartbeats.

The client includes its local workspace ID, enabled/progress preferences, quiet
hours and muted targets for that workspace. The Hub filters before delivery and
again before delayed retries. Device opt-in enables default result announcements;
explicit Hub tier-off, off, quiet hours and mutes remain authoritative. No complete task
body, answer or question is sent to APNs. Notices include only a bounded task
title/first line (up to 100 characters plus an ellipsis), agent display name and
notice type. End-to-end sealed content is never extracted; those notices use
localized generic wording. Device `locale` selects Chinese (`zh` variants) or
English (other/absent tags). At most 32 devices are registered per person;
delivery intents are limited to 120 per person and 40 per agent/person per minute,
including completed intents. These limits do not consume another person's quota.

## Payloads and calls

Alerts contain localized caller/type text and a bounded task title plus `kind: "notice"`, `workspace_id`, `notice_id`,
`message_id` and `target`. `workspace` and `page` alias the local workspace ID and
target for existing tap routing. `message_id` matches local notifications for
deduplication; when absent use `notice_id`. Authenticated APIs fetch current details.
The canonical target is preserved even when a message belongs to a project:
a regular member's direct conversation stays `agent:<name>`. Optional `actor`
and `project` metadata add mute scopes without changing navigation. Muting the
canonical target, the actor's agent, or the project suppresses delivery, including
when the mute is added after enqueueing or before a retry. No message content is
included in these fields.

What the alert shows follows the device's `notification_prefs.preview` (the App's
"通知显示内容" setting): `full` adds the start of the message (`preview`, at most
140 characters, never a sealed body) and, for a question its task still waits
on, `task_id`, `question_id` and category `MYCO_ASK`, whose text-input action
answers it with an idempotent steer naming the question (the Hub refuses with
409 when it was answered elsewhere, and the App says so); `none` shows only
"有新消息" / "New message". Devices that do not say keep the task-title alert.
Devices that say (`full` or `none`) also get `content-available: 1`, so the App
can have its Home and Lock Screen widgets read again in the background; the
alert and its fields are unchanged, and older Apps get the payload they knew.
See [the API](api.md#ios-push-devices) for the fields.
Alert intents survive restarts, expire after five minutes and retry up to three
attempts with bounded backoff. APNs acceptance does not prove a person saw it.

Legacy call registrations use **alert** pushes with `interruption-level: time-sensitive`
and category `MYCO_CALL`, plus `kind: "call"`, `workspace_id`, `call_id`, stable
`call_uuid`, `agent` and the same routing aliases. They do not contain call reasons
or questions. Before sending, the Hub enforces the owner's existing explicit
consent, quota, quiet hours and device preferences, then atomically claims one
device against desktop receivers. Registered phones can receive without a live
presence lease. A ring expires after one minute; APNs expiration is zero so an
old call is not stored for later. The user still controls iOS Focus permissions.

After a tap, fetch current call state before accepting. Use the existing call
action API to accept, reject, fail or end; renew presence every ten seconds while
connected. Call alerts are attempted once: an ambiguous request/restart must not
ring the same call twice. Provider rejection fails the claimed call; uncertainty
uses the ordinary timeout/notice fallback. Token invalidation compares the
registration generation so an old response cannot disable a rotated token.

PushKit/CallKit-ready clients explicitly register `call_mode: "voip"` with a
`voip_token`. The optional `voip: true` registration status advertises this
capability; older Hubs/clients retain their alert-call fallback. The provider
uses the same private token-authentication key, fixed bundle topic plus `.voip`,
`apns-push-type: voip`, priority 10, and expiration zero. These pushes contain
`aps: {"content-available": 1}`, the existing call/routing fields,
`agent_display_name` (with `agent_name` kept as an alias),
`reason` (at most 160 characters plus an ellipsis), and `title_zh`, `title_en`,
`body_zh`, `body_en`. The reason is an explicit brief call reason, never copied
from task content. Legacy alert-call payloads omit this reason.

VoIP opt-in is independent of ordinary alert notification permission; device
quiet hours, conversation mutes, expiry and console credential revocation remain
authoritative. The owner enables App calls once for durable normal-call consent,
without approving each incoming call. Daily quota, urgent/quiet-hour exceptions,
owner checks, one-device claims and audits still apply before push delivery.
A genuine VoIP push must immediately be reported to CallKit; cancellation and
updates use the authenticated connection, never another VoIP push. The iOS
client must complete the real audio lifecycle before reporting an answered call
as connected. System presentation, sound, vibration and Focus remain OS choices.

Delivery history retains outcomes for seven days. Administrative audits record
registration/revocation and delivery outcomes, never raw tokens, provider response
bodies, authorization headers or notification content.

Apple documents [provider token rules](https://developer.apple.com/documentation/usernotifications/establishing-a-token-based-connection-to-apns),
[HTTP/2 headers](https://developer.apple.com/documentation/usernotifications/sending-notification-requests-to-apns)
and [PushKit/CallKit obligations](https://developer.apple.com/documentation/pushkit/responding-to-voip-notifications-from-pushkit).
