# Shared MCP tools

In the App, MCP services are called **Connectors** (连接器), available between Apps and Computers in the sidebar.

Configure a workspace's MCP definitions once. Each computer keeps its own credentials; agents using Claude Code, Codex or ACP receive the applicable tools on every turn, including continuations. Existing CLI configuration files are never changed.

## Definitions

Workspace owner/admin:

```sh
myco mcp add --file tracker.json
myco mcp list
myco mcp disable tracker --dry-run
myco mcp disable tracker
myco mcp enable tracker
myco mcp remove tracker
```

A public definition (no token, header value or environment value):

```json
{"name":"tracker","title":"Issue tracker","transport":"http","url":"https://example.com/mcp","auth":"oauth","enabled":true}
```

Transport is `http` (streamable HTTP) or `stdio`. Authentication is `none`, `oauth`, `header` (HTTP; add a `header` name), or `env` (stdio; add an `env` array of variable names). HTTP requires HTTPS or plain HTTP on localhost/127.0.0.1/::1. URLs cannot contain credentials, query parameters or fragments. Only workspace owner/admin can add or change a stdio executable. A project coordinator can toggle tools and add HTTP definitions:

```sh
myco mcp disable tracker --project demo
myco mcp enable tracker --project demo
myco mcp add --project demo --file project-tool.json
myco mcp remove tracker --project demo
```

Removing a project override restores workspace inheritance. `--admin-token-file` explicitly selects a member/admin credential; otherwise project commands use the current agent's project permissions. `--machine` chooses the target for status/login/logout/test; definitions remain scoped to the workspace or project. All commands accept `--dry-run`. Read-only list has no side effects even without that flag. Older Hubs returning 404 are treated as no definitions/status; adding definitions and controlling a machine require an upgraded Hub and runner.

## Sign in on a computer

```sh
myco mcp login tracker --machine demo-mac
myco mcp list --machine demo-mac
myco mcp test tracker --machine demo-mac
myco mcp logout tracker --machine demo-mac
```

Machine operations require that computer's owner credential. The target runner performs OAuth protected-resource discovery, authorization-server discovery, dynamic public-client registration, and authorization code exchange with PKCE S256. Open the returned `authorization_url` in a browser. On the same computer the loopback callback completes automatically. If the browser is elsewhere, copy its final full redirect URL into a local file and submit it, without putting the code in argv:

```sh
myco mcp login tracker --machine demo-mac --flow-id FLOW --redirect-file redirect.txt
```

The state is bound to the workspace, definition and one login attempt, valid for ten minutes and usable once. Restarting the target runner cancels pending login attempts. OAuth services must expose compatible discovery metadata and S256. Without a pre-registered client they must also support dynamic public-client registration. Services without dynamic registration can use a pre-registered client as described below. No client secret is ever stored on the Hub.

For header/env authentication run this **on the target computer**, using a private file or stdin:

```sh
myco mcp login tracker --file key.json
```

`key.json` is `{"header":"YOUR_HEADER_VALUE"}` for header authentication, or `{"env":{"DEMO_TOKEN":"YOUR_VALUE"}}` for env authentication. Never place these values in public definitions, shell arguments or messages. `--file` cannot be combined with `--machine`: remote key synchronization is reserved for a later encrypted flow.

## Bring your own OAuth client

For a service without dynamic registration, register your app with that service and
save its public client ID in the definition. These fields are optional additions;
definitions without them keep using dynamic public-client registration:

```json
{
  "name": "slack",
  "title": "Slack",
  "transport": "http",
  "url": "https://mcp.slack.com/mcp",
  "auth": "oauth",
  "client_id": "YOUR_PUBLIC_CLIENT_ID",
  "client_id_required": true,
  "client_secret_required": true,
  "oauth_scopes": ["search:read.public"],
  "oauth_redirect_uri": "http://localhost:17643/oauth/callback"
}
```

`client_id_required` and `client_secret_required` are input hints, so a preset may
omit the ID until its owner fills it in. Providing an ID, or either required flag,
skips dynamic registration. An ID is required before authorization can start.
`oauth_scopes` limits the scopes requested; when omitted, resource metadata supplies
them. `oauth_redirect_uri` must be an HTTP loopback URL with an explicit nonzero
port and path. Register that exact callback with your provider. Choose a free port;
if another service occupies it, login fails instead of silently choosing another callback.
Retrying the same sign-in releases its previous listener first.
Without this field, login still listens on a random loopback port.

On the **target computer**, save the client secret using a private file or stdin:

```sh
myco mcp add --file slack.json
myco mcp login slack --file client.json
myco mcp login slack --machine demo-mac
```

`client.json` contains only `{"client_secret":"YOUR_CLIENT_SECRET"}`. The first
login command saves it locally and returns `needs_sign_in`; the second starts
OAuth. `--file -` reads stdin, `--dry-run` never saves it, and `--machine` is not
allowed with a secret file. The protected desktop-local credential handler can
call `Manager.SetOAuthClient`; it must retain its enrolled-machine and owner checks.
Never send this JSON to a Hub endpoint or put its value in arguments. Re-saving the
secret discards old access/refresh tokens. Pending sign-ins reject changed local
client credentials before exchange and before saving a response. Logout deletes the
client secret along with its tokens.

PKCE S256 remains enabled. Metadata selects `client_secret_post` or
`client_secret_basic` for code exchange, refresh and revocation. The secret is never
included in the browser URL or injected into a harness; only the access token is.
A pre-registered public client can omit the secret if its server supports `none`.
Changing the client ID, callback or requested scopes invalidates the local binding
and requires saving its client secret/signing in again. Older Hubs do not accept
these new definition fields: upgrade before adding this kind of server.

### Slack setup notes

Verified against the [Slack MCP overview](https://docs.slack.dev/ai/slack-mcp-server/)
and its public [resource metadata](https://mcp.slack.com/.well-known/oauth-protected-resource)
and [authorization metadata](https://mcp.slack.com/.well-known/oauth-authorization-server):

- Streamable HTTP endpoint: `https://mcp.slack.com/mcp`; no dynamic registration.
  Slack requires an internal or Marketplace app; unlisted apps cannot use MCP.
- The resource identifier is `https://mcp.slack.com`. Authorization uses
  `https://slack.com/oauth/v2_user/authorize`; token exchange uses
  `https://slack.com/api/oauth.v2.user.access`, advertising S256 and
  `client_secret_post`. Slack's documented `token_type: "user"` response is accepted
  only from this exact token endpoint, then injected as a bearer token.
- Select user scopes for the intended tools: `search:read.public` for public
  message/channel search; add `channels:history` for reading public channel history,
  and `chat:write` only if sending messages is needed. Private-channel/DM search and
  other tools need the additional user scopes listed in the overview. Do not default
  to all advertised scopes or bot scopes.
- [Standard Slack OAuth](https://docs.slack.dev/authentication/installing-with-oauth/)
  requires HTTPS callbacks. The [desktop PKCE guide](https://docs.slack.dev/authentication/using-pkce/)
  describes a localhost HTTP exception for apps opted into PKCE. Configure a fixed
  localhost callback accepted by your app; arbitrary ports are not assumed to be
  registered. Myco's first phase supports local callbacks, not a hosted HTTPS relay.
  Enabling Slack's public-client PKCE setting is a one-way app change; Myco never
  changes that setting for you.

Slack's general public-client PKCE guide says to omit client secrets, while its MCP
metadata currently advertises confidential `client_secret_post` with S256. Myco
follows the selected MCP server's metadata and never silently disables PKCE or client
authentication. Real Slack-app authorization still needs acceptance with your app's
settings; fake-server protocol tests are not a real-account acceptance result.

## Storage, injection and limitations

- macOS uses Keychain, Windows uses Credential Manager; neither falls back to plaintext. Linux/WSL uses private files under `~/.myco/secrets/mcp/<workspace-hash>/`, directories 0700 and files 0600. Native entries are chunked to support long OAuth responses without passing values in process arguments. The logical key is workspace URL plus server name. Credentials are also bound to the exact public destination/command/auth declaration; changing it requires signing in or filling the key again.
- Access tokens with less than five minutes remaining are refreshed before injection. Refresh failure marks the service `expired` and skips it; the agent never receives refresh tokens. Logout deletes local credentials first and attempts revocation when supported.
- Claude receives a per-turn 0600 JSON overlay via `--mcp-config`, deleted when the turn ends. It does not use `--strict-mcp-config`. Injected services get scoped `mcp__NAME` rules except at readonly access.
- Codex receives `-c mcp_servers...` overrides. Bearer tokens, custom header values and stdio env values travel in the child environment through references, never literal arguments. Conflicting stdio environment variable values require distinct variable names.
- ACP receives stdio/HTTP definitions through the protocol pipe on session creation/continuation. HTTP is sent only when `mcpCapabilities.http` is advertised; otherwise it is skipped with a warning/status. Tool approval remains governed by the agent's access policy.
- Name collisions discovered in the agent's own configuration favor that configuration, including disabled entries. Inventory covers Claude/Codex and the standard Gemini, Qwen, Cursor, Kiro, Antigravity and OpenCode configuration locations. ACP agents with custom/managed configuration sources must use distinct server names; those sources are not universally discoverable by the client protocol.
- Pi, template, shell and execution nodes do not receive unified tools in this phase. A tool's status is an observation on one computer, not proof of authorization to invoke it. The connection test only initializes and lists tools.

Configuration references: [Gemini MCP](https://geminicli.com/docs/tools/mcp-server/), [Qwen MCP](https://github.com/QwenLM/qwen-code/blob/main/docs/users/features/mcp.md), [Cursor MCP](https://cursor.com/docs/mcp), [Kiro configuration scopes](https://kiro.dev/docs/cli/chat/configuration/), and [OpenCode MCP](https://opencode.ai/docs/mcp-servers/). [Antigravity MCP](https://antigravity.google/docs/cli/mcp/) uses `~/.gemini/config/mcp_config.json` and `<workspace>/.agents/mcp_config.json`, separate from its CLI preferences. Custom configuration sources can differ from these standard locations.
