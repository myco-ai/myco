# Connectors

Connectors let conversations use outside services such as Linear, GitHub and Notion (MCP). Open **Connectors** between Apps and Computers in the sidebar. Connect once for the whole workspace; keys stay on each computer.

## Connect a service

Find a service in the catalog and choose **Connect**. When this computer is online, its sign-in or key dialog opens directly. Slack first needs your app's public client ID and registered local callback URL. Its client secret is entered on each computer after adding.

You can also choose **Paste to add** and paste a URL, a Claude Code or Codex add command, or a server's JSON configuration. Check the recognized service before connecting. Environment and header values are never stored in the workspace definition: only their names are kept. Enter the keys on each computer after adding. Open **Advanced** to configure an unfamiliar service manually.

## Status and computers

Each connector has one summary status. It prioritizes what needs attention on online computers you can manage: expired sign-in, sign-in or keys needed, then an unreachable service. Offline computers do not override online status. Open a row or **Manage** to see each computer, with this computer first. **Test** is in each computer's more menu; a successful test shows the available tool count.

**Disconnect this computer** signs out this computer only. **Remove from workspace** deletes the shared definition and asks for confirmation. Removing a definition and signing out are separate actions. Workspace administrators add catalog services; other members can still browse them.

## Projects and conversations

The details list projects that disabled the connector. This list is read-only. Project settings keep their existing switches, with **Manage connectors** linking back here.

**Allow connectors** in a conversation's runtime settings controls their use with workspace access and is off by default. Full access already allows them. Connector actions are not limited to a folder, so enable only services you trust.
