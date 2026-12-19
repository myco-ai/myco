import Foundation
import MycoAPI

/// What a member's card says about where it runs and on what: a port of
/// `cloudLabel()`, `cliName()` and `sessionLink()` in web/src/app/nodes.ts
/// and the card's 它是谁 rows in Members.tsx, so both apps say the same.
public enum AgentFacts {
    /// A session in the cloud (claude.ai, Codex), on no computer of anyone's.
    public static func isCloud(_ agent: Agent) -> Bool {
        (agent.machineId ?? "").isEmpty && Naming.cli(of: agent).hasSuffix("-cloud")
    }

    /// The service a cloud session runs on.
    public static func service(of agent: Agent) -> String? {
        let cli = Naming.cli(of: agent)
        if cli.hasPrefix("claude") { return "claude.ai" }
        if cli.hasPrefix("codex") { return "Codex" }
        return nil
    }

    /// The account it runs on, when the workspace says (to its owner and
    /// admins only).
    public static func account(of agent: Agent) -> String? {
        let account = agent.runtime?.account?.trimmingCharacters(in: .whitespacesAndNewlines) ?? ""
        return account.isEmpty ? nil : account
    }

    /// Where it runs: "云端（claude.ai · someone@example.com）", or its
    /// computer, folder and account ("Studio Mac · ~/code/myco").
    public static func place(of agent: Agent, machines: [Machine]) -> String {
        if isCloud(agent) {
            let detail = [service(of: agent), account(of: agent)].compactMap { $0 }.joined(separator: " · ")
            return detail.isEmpty ? L("云端", "Cloud") : L("云端（\(detail)）", "Cloud (\(detail))")
        }
        let machine = machines.first { $0.id == agent.machineId }?.name
        let dir = (agent.binding.workdir ?? "").isEmpty ? nil : NewConversation.shortFolder(agent.binding.workdir ?? "")
        let parts = [machine, dir, account(of: agent)].compactMap { $0 }
        return parts.isEmpty ? "—" : parts.joined(separator: " · ")
    }

    /// The CLI it runs, by name: "Claude Code" (in the cloud as well).
    public static func cliName(of agent: Agent) -> String {
        let cli = Naming.cli(of: agent)
        guard !cli.isEmpty else { return L("未上报", "Not reported") }
        let base = cli.hasSuffix("-cloud") ? String(cli.dropLast("-cloud".count)) : cli
        if base == "inbox" { return L("会话收件", "Inbox") }
        return NewConversation.label(of: base)
    }

    /// What it runs: "Claude Code · its model".
    public static func runs(_ agent: Agent) -> String {
        [cliName(of: agent), agent.runtime?.model].compactMap { $0 }.filter { !$0.isEmpty }.joined(separator: " · ")
    }

    /// The CLI with its version: "Claude Code 2.1.3".
    public static func cliWithVersion(_ agent: Agent) -> String {
        [cliName(of: agent), agent.runtime?.cliVersion].compactMap { $0 }.filter { !$0.isEmpty }.joined(separator: " ")
    }

    /// It receives only while its own session waits on its inbox.
    public static func isInbox(_ agent: Agent) -> Bool {
        Naming.cli(of: agent) == "inbox"
    }

    /// A claude.ai cloud session's page, when the node says which it is.
    public static func sessionLink(_ agent: Agent) -> URL? {
        guard isCloud(agent), Naming.cli(of: agent) == "claude-cloud", let id = agent.binding.sessionId,
              id.range(of: #"^session_[A-Za-z0-9]+$"#, options: .regularExpression) != nil
        else { return nil }
        return URL(string: "https://claude.ai/code/\(id)")
    }
}
