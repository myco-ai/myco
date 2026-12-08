# Terminals

A terminal lets agents run commands on a computer, starting in a folder you choose; open it and you watch, and you can type commands there yourself. Open one when you want agents to run tests, builds or deployments, or when you just want to run a few commands on a server without logging in to it.

## Where terminals are

A terminal is a way of looking at a computer; the sidebar does not list them on their own:

- The **Terminal** tab on each [computer's](#help/computers) page: type commands right there; when the computer starts in more than one folder, switch between them at the top.
- "Computers" in a project's right column lists the computers the project's agents can use, one row each; click one to open its terminal.
- A green dot next to **Computers** in the sidebar means a terminal is running a command; amber means it may be stuck, and a ring means a command was left open.

## Opening a terminal

There are two ways in, both to the same dialog:

- **+** next to Computers in a project's right column (let the project use a computer; it joins that project right away);
- **+** in the Terminal tab of a computer's page, or, with no computers yet, **Open a computer to agents** on the Computers page.

Then:

1. **On which computer**: pick a connected computer. One that does not let agents run commands yet is marked "Not allowed yet"; one the project already uses is marked "In use".
2. Click **Add**. There is no folder to pick: commands start in the home folder. To start somewhere else, open **Starting folder (optional)** and type one; folders used before on that computer fill in with a click.

If the workspace already has a terminal on that computer, it is used rather than a second one made. If you opened it from a project, every agent in the project can use it at once, including agents that join later; you can even open one before the project has any agents, and the first one to join can use it. Opened outside a project, only you can use it at first.

### A computer that is not connected yet

Choose **A computer not connected yet…** and the App gives you one command (one version for Mac / Linux / WSL, one for Windows). On that computer, open a terminal and run the line (your home folder is fine; commands start there). It also connects the computer to the workspace, and this side ticks itself once it has run. The command works once, for 24 hours.

Running that command is the computer's consent: agents may run commands as you on that computer (starting in the folder you ran it in). So a terminal opened this way does not need the "allow" step below.

### Letting agents run commands

Whether agents may run commands on a computer is up to that computer; the App cannot switch it on from afar:

- The computer you are on: the dialog has **Allow on this computer**; click it and confirm.
- Another computer: run `myco machine shell-access --allow` on it, or click "Allow" in its own myco App. This side updates by itself and **Add** becomes clickable.

Think before you allow it: agents running commands there is just like you sitting at that computer. You can turn it off again in the same place.

![When that computer has not allowed it yet, Access shows the command to run](shot:computer-permission)

## Typing commands

Open a terminal and the whole dark panel is it. The last line is where you type, after the current folder in blue.

- **Enter** runs it; **Shift+Enter** adds a new line, for multi-line commands.
- **↑ / ↓** bring back commands sent in this terminal.
- While a command runs, the bottom line reads "Running · Ctrl+C to stop". With nothing typed, press **Ctrl+C**, or click that line, to stop it.
- Type `clear` or press **Ctrl+L** to clear the screen. Nothing is lost: a line at the top, "Cleared · show what was here", brings it back. The clear is kept on this computer, even after the App restarts.
- Each command is one line, with its output right below. When the previous command failed, the next prompt turns red.
- A long command is folded; click the command to expand it, and again to fold it.
- Hover over a command to see who sent it, when, how long it took and its exit code.

These keys are the same on Mac and Windows: Ctrl, not ⌘.

## How agents use a terminal

Once a computer is in a [project](#help/projects) ("Computers" in its right column), every agent in the project can run commands on it. Tell the coordinator "run the tests and see", and it hands the commands to the terminal itself.

- To see what agents ran, click the computer under Computers in the project's right column, and its terminal opens in a column next to the coordinator. Work an agent hands to the terminal shows as handoff cards in that agent's chat; open one to see the record between them: who ran which command, when, and what it printed. A record is view-only; you cannot type in it.
- A terminal can be in several projects at once. Take it out of a project and that project's agents can no longer use it.

### Commands that may be stuck

When commands that other agents sent to this computer have been quiet for a long time, an amber strip at the top of the terminal says so: "N commands on this computer may be stuck (from …)".

- Click **Show** to list them: the command, who sent it, and how long it has been quiet.
- When you can manage this computer, each has **Stop**, and the strip has **Stop all**.

When a command you sent yourself may be stuck, the command says "May be stuck" right there, with **Stop** and **Resend**.

![A terminal, with the amber strip about commands that may be stuck](shot:computer-stuck)

## Terminal settings

Open a terminal's settings with the settings button in its top bar, or **Settings** on its row in the Access tab of its computer's page:

- **Name**: give it a name you will recognise, then click **Rename**.
- **Who can run commands here**: one tick per agent in the workspace; click **Save** when done. Tick some and only they can use it; save with none ticked and only you can use it, in its terminal. Those ticked can run commands as you on that computer, not only in this folder. "Any agent can use it now" above the list means it is still open to every agent.
- **In which projects**: × on a tag takes it out of that project; **Put it in a project…** adds it to another, whose agents can then use it.
- **Open the terminal**: go to the Terminal tab of its computer's page.
- **Remove this terminal**: removes it after you confirm. Agents can no longer run commands there; nothing in the folder is touched, and conversations are kept.

![Terminal settings: name, who may use it, which projects](shot:computer-settings)

## Safety

- Commands run as the user that runs myco on that computer, so they can do as much as you could at that computer. Only give terminals to agents you trust, and narrow it with "Who can run commands here".
- The folder is only where commands start, not a boundary: a command can `cd` out of it and read or change any file your account can. To really narrow it, run myco as a separate system user, or set a command allowlist in the runner's configuration (`runner.exec.allow`, see INSTALL).
- To stop all agents from running commands on a computer: for this computer, click **Stop allowing** in the Access tab of its page; on another, run `myco machine shell-access --deny` there.

## Questions

**Add is greyed out.** That computer does not let agents run commands yet; follow "Letting agents run commands" above.

**A command never finishes.** The computer may be away, or the command may be waiting for input (a terminal cannot answer interactive prompts such as a password). Stop it with Ctrl+C and use a form that needs no input.
