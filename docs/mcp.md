# Shared MCP tools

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

The state is bound to the workspace, definition and one login attempt, valid for ten minutes and usable once. Restarting the target runner cancels pending login attempts. OAuth services must expose compatible discovery metadata, S256 and dynamic public-client registration. Unsupported services fail with a sign-in error; no static client secret is requested or stored on the Hub.

For header/env authentication run this **on the target computer**, using a private file or stdin:

```sh
myco mcp login tracker --file key.json
```

`key.json` is `{"header":"YOUR_HEADER_VALUE"}` for header authentication, or `{"env":{"DEMO_TOKEN":"YOUR_VALUE"}}` for env authentication. Never place these values in public definitions, shell arguments or messages. `--file` cannot be combined with `--machine`: remote key synchronization is reserved for a later encrypted flow.

## Storage, injection and limitations

- macOS uses Keychain, Windows uses Credential Manager; neither falls back to plaintext. Linux/WSL uses private files under `~/.myco/secrets/mcp/<workspace-hash>/`, directories 0700 and files 0600. Native entries are chunked to support long OAuth responses without passing values in process arguments. The logical key is workspace URL plus server name. Credentials are also bound to the exact public destination/command/auth declaration; changing it requires signing in or filling the key again.
- Access tokens with less than five minutes remaining are refreshed before injection. Refresh failure marks the service `expired` and skips it; the agent never receives refresh tokens. Logout deletes local credentials first and attempts revocation when supported.
- Claude receives a per-turn 0600 JSON overlay via `--mcp-config`, deleted when the turn ends. It does not use `--strict-mcp-config`. Injected services get scoped `mcp__NAME` rules except at readonly access.
- Codex receives `-c mcp_servers...` overrides. Bearer tokens, custom header values and stdio env values travel in the child environment through references, never literal arguments. Conflicting stdio environment variable values require distinct variable names.
- ACP receives stdio/HTTP definitions through the protocol pipe on session creation/continuation. HTTP is sent only when `mcpCapabilities.http` is advertised; otherwise it is skipped with a warning/status. Tool approval remains governed by the agent's access policy.
- Name collisions discovered in the agent's own configuration favor that configuration, including disabled entries. Inventory covers Claude/Codex and the standard Gemini, Qwen, Cursor, Kiro, Antigravity and OpenCode configuration locations. ACP agents with custom/managed configuration sources must use distinct server names; those sources are not universally discoverable by the client protocol.
- Pi, template, shell and execution nodes do not receive unified tools in this phase. A tool's status is an observation on one computer, not proof of authorization to invoke it. The connection test only initializes and lists tools.

Configuration references: [Gemini MCP](https://geminicli.com/docs/tools/mcp-server/), [Qwen MCP](https://github.com/QwenLM/qwen-code/blob/main/docs/users/features/mcp.md), [Cursor MCP](https://cursor.com/docs/mcp), [Kiro configuration scopes](https://kiro.dev/docs/cli/chat/configuration/), and [OpenCode MCP](https://opencode.ai/docs/mcp-servers/). [Antigravity MCP](https://antigravity.google/docs/cli/mcp/) uses `~/.gemini/config/mcp_config.json` and `<workspace>/.agents/mcp_config.json`, separate from its CLI preferences. Custom configuration sources can differ from these standard locations.
