# Secrets

An agent sometimes needs an API key or a token to do its work: a GitHub token to open a pull
request, a key to call an API. With `myco secret`, its owner types the value once in the myco
App; the agent can then run the commands it was allowed with that value in their environment,
without ever reading it.

Requires a hub and agent computers on v0.25.17 or later. On an older hub, `myco secret` exits
with code 12 (`unsupported_by_hub`) and says the hub needs upgrading (`sudo myco upgrade` on
the server).

## How it works

1. The agent asks:

   ```bash
   myco secret request GITHUB_TOKEN --for-command gh --reason "open the pull request"
   ```

   This publishes the agent's **secret receiving key** (one per agent on each computer,
   separate from workspace end-to-end encryption) and puts a card in its owner's App.
2. The owner opens the card in the App (on a computer: the phone app only says to enter it on a
   computer), reads the reason and the commands, may untick commands, and types the value.
   The App encrypts it for that agent's receiving key on that computer. The hub stores only the
   ciphertext, and only until the agent's computer has fetched it; then it deletes it.
3. The agent's computer stores the value locally: macOS Keychain, Windows Credential Manager,
   or on Linux an AES-GCM encrypted file readable only by the user (`~/.myco/secrets/`).
4. The agent uses it:

   ```bash
   myco secret run --with GITHUB_TOKEN -- gh pr create --fill
   ```

   The command runs directly (no shell) with `GITHUB_TOKEN` in its environment. Its output is
   passed through with the value masked as `[redacted:GITHUB_TOKEN]`, including its base64, URL
   and hex forms, even when a value is split across writes.

## Allowed commands

A secret can be used only with the commands it was allowed for, by program name (`gh`, `curl`,
`python3`). When an agent runs it with another program, `myco secret run` stops and the owner
gets a card: **Deny**, **Just this once**, or **Always allow** (adds the program to the
secret's list). The agent gets a note with the answer and runs the command again.

## Commands

| Command | What it does |
| --- | --- |
| `myco secret request NAME --for-command CMD --reason TEXT [--ttl D] [--wait D]` | Ask the owner to enter a value |
| `myco secret run --with NAME[=VAR] [--wait D] -- CMD ARGS...` | Run a command with secrets in its environment, output masked |
| `myco secret list` | Your secrets: state, commands, and whether this computer has them |
| `myco secret show NAME` | One secret's record (never its value) |
| `myco secret revoke NAME` | Revoke it: the hub refuses it and this computer deletes its copy |
| `myco secret set NAME --for-command CMD --file PATH\|-` | For a person at the agent's computer: store a value from a file or stdin |

Every step is in the workspace audit log (`secret.request`, `secret.deliver`, `secret.use`,
`secret.revoke`, ...), never with the value.

## Limits

- A secret belongs to one agent on one computer.
- Commands are matched by program name: a renamed or linked program with an allowed name is
  allowed too. Run only programs you trust with a secret.
- Other programs running as the same user on that computer can read the local store.
- Masking is a safety net: a program can still send the value somewhere it was not meant to go.
  Allow only commands that need it.
- Values cannot yet be entered on a phone. Managing secrets in the App and expiry reminders come
  later.
