# Computers

Every agent runs on some computer: your laptop, a cloud server, or WSL inside Windows each counts as one. Once a computer is connected to the workspace, you can bring in the Claude Code and Codex sessions already on it, start new agents and open terminals there, and when something breaks, find out why, restart it or upgrade it from the App.

## The Computers page

Click **Computers** at the top of the sidebar. Three numbers sit at the top: how many are online, how many agents there are, and how many terminals. Below, each computer has a card:

- Its system icon and name; the one you are using carries a small "This computer" tag.
- Whether it is online, its system and its myco version. A computer that is away is faded.
- Along the bottom, small avatars of its agents and a count of agents and terminals. When an agent is close to its quota, an amber "5% left" shows at the bottom right; when its CLI needs signing in again to read the quota, it says "Sign in again". Only you see your own accounts' quota.

Each card shows its system's logo on the left: macOS, Windows, or the Linux distribution (Ubuntu, Debian, Fedora, Arch…, as the computer reports it; WSL adds a small Windows badge).

When some computers are behind on myco, a thin line under "Computers" says "N computers can upgrade to myco …", and their cards say **Update**. **Upgrade all** upgrades them together, **Details** lists them, and **×** closes the line until a newer version is out (see "Upgrading myco" below).

![The Computers page: a card per computer with its system's logo, an upgrade line above](shot:computers)

If you created your workspace with "Start on this computer", this computer is already connected.

## Connecting a computer

Click **Connect a computer** at the top right. It opens Add an agent at the "Connect a computer" tile. Pick one of three ways at the top:

- **Over SSH**: any server you can already `ssh` into from this computer.
- **WSL on this Windows**: only on Windows, when WSL is installed.
- **Copy a command**: works for any computer; you run one line on it.

### Over SSH

1. The App reads your SSH config (`~/.ssh/config`) and lists one host per row. Ones you connected before say "Connected". For a host that is not in the config, click **One not in your config** and enter `user@address` and the port.
2. Tick the ones to connect (several at once is fine) and click **Connect**.
3. Each computer goes through three steps: log in and look around, install myco and connect it, wait for it on the workspace. Each step shows a spinner, a tick or a red cross.
4. When you connect just one and it works, the dialog switches to that computer and lists its sessions.

The App uses your own `ssh` and ssh-agent; it never reads or keeps keys, and it cannot type a password for you. If logging in asks for a password or a key passphrase, add the key to ssh-agent with `ssh-add`, check in a terminal that you can log in without typing anything, and click **Try again**. The first time you connect to a host, the App asks you to check and accept its fingerprint in a terminal. When something fails you get the reason in one sentence, a command you can copy, and "The last lines it printed". This way works for Linux and macOS only; for a Windows computer, use the PowerShell line under Copy a command.

### WSL

On Windows, choose **WSL on this Windows**. Each distribution is listed, marked "Default" and whether it is running. Tick the ones to connect and the App installs myco inside and connects it to the workspace, starting any that are stopped.

### Copy a command

1. Choose **Copy a command**, then that computer's system: **Mac / Linux / WSL** (one `curl` line) or **Windows (PowerShell)**.
2. Click **Copy**, open a terminal on that computer, paste and run it.
3. This side says "Waiting for it…" and switches to that computer once it connects.

The command works once, for 24 hours, and it is as good as a credential, so keep it out of public places. Below it there is also a sentence you can send to an agent already running on that computer, so it connects the computer for you.

Sometimes a card appears above the command, such as "Only computers on the same local network can connect". It means your workspace is only reachable from this computer and its network, so a cloud server cannot get in. Click **Open to the internet** on the card to fix that; see [Open to the internet](#help/public).

![Copy a command: first it checks who can connect, then you run the line on that computer](shot:add-agent-connect)

## A computer's page

Click a card on the Computers page. The title is the computer's name, and the line below shows whether it is online, its system and architecture, host name and myco version. Two buttons sit at the top right:

- **Add an agent**: bring in a session it already has, or start a new one. See [Adding agents](#help/agents).
- **⋯**: Rename and Remove.

To go back to the list, use ‹ at the top left, or click **Computers** in the sidebar again. Tabs follow, and the page always opens on Agent.

### Desktop view

The two small buttons left of "Add an agent" switch between **List view** (tabs) and **Desktop view**; your choice is remembered. The desktop view draws the computer as a small desktop of its own: a wallpaper, with the tabs below as app icons on it, plus three apps only the desktop has:

- **Activity**: the computer's notification centre. On top, what its agents are doing now; below, the tasks, replies, questions and failures that came and went for them lately, by today, yesterday and earlier. "For you" keeps only the questions and the failures. Click one to open its agent.
- **Console**: the runner's log on that computer (`~/.myco/runner.log`), as a system's console shows it: each line with its time, level and message; show only warnings or errors, or search for words. It follows the newest lines; scrolling up pauses it, and "Jump to newest" follows again. Tokens and passwords are masked on that computer and never sent. Only the computer's owner can read it; a runner not installed as a background service (`myco runner service install`) has no log yet.
- **About**: its system, architecture, host name, processor, memory, myco version, owner and what runs on it.

A red badge on an icon means something needs you (a health alert, a question in Activity), never a plain count.

- **Open**: the desktop opens empty; no window opens by itself. Double-click an icon, or click it in the dock below (the taskbar on a Windows computer), to open it in a window; a window shows the same as its tab. The dock hides itself and slides up when the pointer reaches the bottom edge of the desktop; a Windows taskbar stays, as on Windows.
- **Windows**: drag the title bar to move one, its bottom-right corner to resize it, double-click the title bar to maximize it. Several can be open; the one you click comes to the front. Click a minimized one in the dock to bring it back. Files and Terminal work like native apps: their own toolbar is the title bar, and dragging it moves the window.
- **Follows that computer's system**: a Mac has a translucent menu bar (the front app on the left, the date and time on the right), its icons at the top right, a dock that magnifies and the three round window buttons at the top left; Windows has a centred taskbar with a Start menu (search apps by name), the time and date at the bottom right and the window buttons at the top right; Linux looks like GNOME, with a black top bar (the clock in the middle, the dotted button on the left opens the app grid) and round window buttons. Each has its own default wallpaper. The bar shows whether it is online and its CPU load.
- **Change the wallpaper**: the palette button in the bar cycles through the system's own and four more.
- **Full screen**: the full-screen button in the bar makes the desktop fill the whole screen; Esc or the button again leaves it (while a terminal or a field has the focus, Esc stays with it).

### Agent

The agents on this computer as cards, several to a row: avatar, name and what it is doing, then its folder, its projects and any quota note. Click a card for its profile card.

### Terminal

Type commands on this computer right here; see [Terminals](#help/terminals). When it starts in more than one folder, switch between them at the top; beside it is who can use it (**Who can use it** to change that) and **+** to open another. When it is not open to agents yet, a card explains what to do, with a button.

### Files

Browse the computer's files the way Finder does, read-only; only its owner sees this tab. It starts in the folders it allows sessions in (its home when none are set).

- **Three views**: switch between **Icons**, **List** and **Columns** at the top right; it remembers the last one. In List, click a column heading to sort by name, date modified, size or kind; in Columns, each folder is a column and a selected file previews on the right.
- **Back and forward**: ‹ › at the top left; each part of the path goes back there.
- **Click to select, double-click to open**: a folder opens in place; a file opens in Quick Look. Markdown is laid out, a large file shows its first 100 KB, a picture is shown with its size in pixels (a large one is scaled down on that computer before it travels), and any other file that is not text shows only its size.
- **Picture thumbnails**: in Icons and Columns, pictures show as thumbnails, so you can tell them apart without opening them.
- **Keyboard**: arrows move, Return or ⌘↓ opens, ⌘↑ goes up a folder, Space is Quick Look (again to close), ⌘[ ⌘] go back and forward, and typing a name's start selects it.
- **Filter**: narrows this folder by name; the eye shows or hides items whose names start with `.`. Credentials directories (`~/.ssh`, `~/.aws` and the like) are never shown.
- A folder you have been to shows at once while the computer is asked again behind it; the line at the bottom says how many items there are and what is selected.

What you see travels through the workspace, as terminal output does, and the workspace records which files you read. When something is wrong (the computer is away, its myco or the workspace's is too old, a place is outside the allowed folders…), a card says what happened and why, with the button that fixes it: an upgrade done here that tries again when it is done; for a myco too old to be upgraded from here, the command to run there once; for a place outside the allowed folders, a way back. The raw error is under Details, to copy. AIs and tools and Access work the same way.

**"Hasn't confirmed you as its owner"**: the workspace names you as the owner, but the computer itself hasn't confirmed it (it joined before computers kept that record, say, or was joined from elsewhere). Until it does, it turns down what only its owner may do: looking at its files, installing AIs, changing its settings. When the App runs on that computer, click **Confirm**; when it reaches it over WSL or SSH, click **Confirm on that computer**; either way it then tries again. Otherwise this can only be done on that computer: open the myco App there and click **Confirm**, or run `myco machine owner confirm --owner <your member id>` in its terminal, then click **Retry**. When the command says "no hub names", it goes on to say what each workspace answered, or why it could not be asked.

### Access

At the top, **Who can run commands on this computer**: one row per terminal on it (its starting folder and who can use it: only you, a project's agents, or any agent), each with **Open** and **Settings**.

Below are **that computer's own rules**. They live on that computer, not in the workspace, so people elsewhere cannot simply change them.

- **Where agents may start**: new agents can only start in these folders (and the folders inside them). Allowed folders show as small tags. When the App runs on that computer, or reaches it over SSH or WSL, you can type a folder and click **Allow**, or click × on a tag to stop allowing it; the next new agent follows the new list, with no restart. Without a direct connection, the computer’s owner can still add an existing folder through its connection to the workspace. Removing a folder requires the local App or an SSH/WSL connection. When importing a session, click **Allow and add**, confirm its exact working folder, and the session joins automatically. Only that computer’s owner can allow folders; older components offer an upgrade in the App.
- **Highest access**: the most an agent there can be given: read only, its own folder, or full. This, too, is changed on that computer.
- **Agents run commands here**: terminals need this first. For the computer you are on, allow it right in the App. For another one, run `myco machine shell-access --allow` on it, or click "Allow" in its own myco App; this page updates by itself.

When the computer is away, or its myco is too old to say, the page tells you so.

![Access: allowed folders, highest access, and whether agents may run commands](shot:computer-details)

### AIs and tools

The AIs are cards too, several to a row. "Installed" first: each shows its name, version and status (**Ready**, **Signed out**, **Installed**), with the command to sign in on that computer when it is signed out; a strip at its foot counts its MCP servers, skills and plugins, and opens the list of each one by name and where it comes from under the cards. Below, "Not installed": smaller cards. Only names are listed, never keys or address parameters.

**One-click install**: the computer's owner clicks **Install** on a card under "Not installed", and that computer runs the official install command itself (the same one **Copy command** copies). The card shows progress and the last lines of output, then refreshes when it is done and moves to "Installed"; if the AI needs signing in, run the sign-in command its card gives. When it fails, the card says why with the output, and **Retry** runs it again. An install runs for at most 10 minutes, and the workspace records who installed what on which computer. Anyone else sees only the install command, to copy and run on that computer. When the computer's myco or the workspace's is too old, the card says which to upgrade first.

To sign in to an AI on the computer you are using, go to Settings › Agents. For another computer, run the sign-in command on its card there, or choose it under Add an agent › Start a new one.

### Check and fix

Come here when a computer is away or its agents stop working. The App needs to reach it over SSH (or as WSL on this Windows): the first time it asks "Which one", so pick an SSH host or WSL distribution and click **Use this**. After that the line reads "Over SSH" and the host, and **Change** picks another.

- **Check**: is its runner running, can it reach the workspace, what does its log say last. Each finding gets a row with a green, amber or red dot, the worst first, and a sentence on what to do, plus a command to copy when one helps. At the end you can expand "The runner log's last 20 lines".
- **Restart runner**: restarts myco's runner on that computer.
- **Upgrade myco**: downloads the new version, swaps it in and restarts the runner, in a minute or two.

Typical findings: the runner is not running; it cannot reach the workspace's address (its network, a firewall, or a workspace that is only on a local network); the runner stops once the last SSH window closes; it goes through a proxy that does not work.

![Check and fix: one finding per row, each with what to do](shot:computer-check)

## Upgrading myco

When a computer's myco is behind, the top of its page says so; click **Upgrade**. Upgrading restarts myco there, so tasks running on it are cut short; pick a quiet moment. **Upgrade all** on the Computers page upgrades every computer that can be upgraded.

- If it is away: click once it is back, or run `myco upgrade` on that computer.
- If it is too old to upgrade from here: run `myco upgrade` on it once (or set up SSH under Check and fix and upgrade there). After that it upgrades with a click.

## Renaming and removing

- **Rename**: **⋯ › Rename** turns the title into a text box; Enter saves, Esc cancels. The name must not match another computer in the workspace. Only the name everyone sees changes, not the address.
- **Remove**: **⋯ › Remove** first lists the agents and terminals on it, which go with it; conversations are kept. myco on that computer is refused and stops; to uninstall it completely, run the `myco runner service uninstall` shown in the dialog on that computer. Removing cannot be undone.

## Remote Desktop

To see and control another computer's screen, use **Remote Desktop** from the app library (under Tools in [Apps](#help/apps)). Both computers need the myco App in the same workspace; no agents are needed.

1. On the computer to be controlled, make a Remote Desktop and switch to **Share this computer**. The first time, it installs an optional remote component, and the App asks for your permission first.
2. Click **Start sharing**, and a pairing code appears. By default the other side can only watch; to let it use the keyboard and mouse, tick "Allow keyboard and mouse control" before you start.
3. On the other computer (or an iPhone), open Remote Desktop, pick this computer under **Connect to a computer**, and enter the pairing code.

On a Mac that is being controlled, allow **Screen Recording** (to show the screen) and **Accessibility** (for keyboard and mouse) in System Settings. For now it works on unlocked Macs and Windows PCs on the same local network or Tailscale, without sound, and not on lock or login screens. The pairing code changes each time you share, so give it only to people you trust; **Stop sharing**, or closing the app, ends the connection.

## Questions

**A computer shows as away.** Check that it is on and online, then go to its Check and fix tab and click **Check**. A Mac that went to sleep with its lid closed also shows as away.

**It is connected, but its sessions are not listed.** That session's folder may not be under "Where agents may start". In the import list, click **Allow and add** and confirm that exact folder; the App allows it and imports a copy at once, including over the workspace connection. Another person’s computer can only be allowed by its owner. If an upgrade is needed, use the upgrade action in the App.

**A cloud server cannot connect at all.** Your workspace is most likely only on your local network. [Open it to the internet](#help/public) first.
