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
2. The owner opens the card in the App (on a computer or on the iPhone), reads the reason, the
   computer it goes to and the commands, may untick commands, and types the value.
   The App encrypts it on the device for that agent's receiving key on that computer. The hub stores only the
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

## Project secrets

A secret can also belong to a project (hubs, Apps and agent computers from v0.25.23): its owner
enters the value once, and the project's agents can all use it.

- **On the project's page**, Secrets tab: the owner of the project adds a secret (name, value, the
  commands it is for, what it is for, how long it is valid), sees which conversations have it and
  when each last used it, enters a new value, or revokes it.
- **When an agent asks**: `myco secret request NAME --project shop --for-command gh --reason ...`
  asks the project's owner. An agent's own request can be answered for a whole project too: its
  card has "Who can use it". Enter the value in the App on a computer; the iPhone app shows these
  requests but cannot answer them yet.
- **A name the project already has** is answered at once, without asking anyone. `--personal` asks
  for a secret of the agent's own, `--replace` asks for a new value for the project's.

Who gets it:

- The project owner's own agents, by themselves. One that joins later gets it within about a minute
  while the owner's App is open: only that App can encrypt the value for a new agent, the hub cannot.
- Another person's agent only once the owner clicks **Allow** on the Secrets tab. So does an agent
  whose receiving key is not the one the App knew (it was set up again).
- An agent that leaves the project, and every agent once the project is archived or deleted or the
  secret is revoked, is refused by the hub at once. Its computer deletes its copy the next time it
  talks to the hub.

Only the project's owner (the workspace owner when it has none) enters and changes its secrets;
workspace admins can revoke them. When the project gets another owner, the new one enters the values
again: the old ones are encrypted for the previous owner's devices.

An agent's own secret goes before its project's of the same name. When two of its projects have the
name, it says which: `--with shop/API_KEY`. "Just this once" for a command outside the list is for the
agent that asked; "Always allow" covers the whole project, and the card says so.

## Allowed commands

A secret can be used only with the commands it was allowed for, by program name (`gh`, `curl`,
`python3`). When an agent runs it with another program, `myco secret run` stops and the owner
gets a card: **Deny**, **Just this once**, or **Always allow** (adds the program to the
secret's list). The agent gets a note with the answer and runs the command again.

## Commands

| Command | What it does |
| --- | --- |
| `myco secret request NAME --for-command CMD --reason TEXT [--ttl D] [--wait D]` | Ask the owner to enter a value |
| `myco secret request NAME --project PROJECT ...` | The same for a project, for all of its agents (`--replace`: a new value) |
| `myco secret run --with NAME[=VAR] [--wait D] -- CMD ARGS...` | Run a command with secrets in its environment, output masked |
| `myco secret list` | The secrets you can use, your own and your projects': where each is from, state, commands, and whether this computer has them |
| `myco secret show NAME` | One secret's record (never its value) |
| `myco secret revoke NAME` | Revoke it: the hub refuses it and this computer deletes its copy |
| `myco secret set NAME --for-command CMD --file PATH\|-` | For a person at the agent's computer: store a value from a file or stdin |

Every step is in the workspace audit log (`secret.request`, `secret.deliver`, `secret.use`,
`secret.revoke`, `secret.project.enter`, ...), never with the value.

## Limits

- An agent's own secret belongs to it on one computer. A project's is encrypted for each agent
  separately.
- Revoking stops myco from using a value; a computer that had it may have kept it. To make the value
  itself useless, cancel it where it was issued.
- The App learns an agent's receiving key from the hub the first time and remembers it. A dishonest
  hub could present a key of its own for an agent the App has never seen.
- Commands are matched by program name: a renamed or linked program with an allowed name is
  allowed too. Run only programs you trust with a secret.
- Other programs running as the same user on that computer can read the local store.
- Masking is a safety net: a program can still send the value somewhere it was not meant to go.
  Allow only commands that need it.
- Entering and managing project secrets on the iPhone, managing an agent's own secrets in the App,
  and expiry reminders come later.
