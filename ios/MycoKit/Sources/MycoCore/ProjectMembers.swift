import Foundation
import MycoAPI

extension WorkspaceSession {
    /// Puts one of the workspace's conversations in a project, as the
    /// desktop app does (the first one leads it; the project's computers
    /// let it in). Answers why it could not, if it could not.
    public func bringIn(_ agent: String, to project: String) async -> Failure? {
        do {
            let rest = try await ConversationStart.join(
                agent, project: project, hub: hub, isAgent: isAgentCheck(also: agent), computers: myComputers(in: project))
            _ = try? await rest.value
            await refresh()
            return nil
        } catch {
            return Failure.of(error)
        }
    }

    /// Starts a copy of a session that is on a computer, as a new
    /// conversation here (in the project, when one is given): answers it.
    public func bringIn(_ found: MachineSession, on machine: String, to project: String?) async throws -> String {
        let agent = try await ConversationStart.session(
            on: machine,
            SpawnRequest(
                cli: found.cli, dir: found.workdir, displayName: NewConversation.name(ofSession: found.title), forkFrom: found.sessionId),
            hub: hub)
        if let project {
            let rest = try await ConversationStart.join(
                agent, project: project, hub: hub, isAgent: isAgentCheck(also: agent), computers: myComputers(in: project))
            _ = try? await rest.value
        }
        await refresh()
        return agent
    }

    /// The conversations of mine that are not in a project yet, by name.
    public func outside(_ project: Project) -> [Agent] {
        let inIt = Set(project.members.map(\.name))
        return agentsByName.filter { !inIt.contains($0.name) && manages($0) }
    }

    /// Whether a node is an AI agent; the new one counts before the lists know it.
    func isAgentCheck(also agent: String) -> @Sendable (String) -> Bool {
        let statuses = statuses
        return { name in
            name == agent || statuses.first { $0.agent.name == name }.map { Naming.kind(of: $0.agent) == .agent } ?? false
        }
    }

    /// The project's computers that are mine: they let its new agents in.
    func myComputers(in project: String) -> [String] {
        guard let members = self.project(project)?.members else { return [] }
        return members.compactMap { m in
            guard let node = agent(m.name), Naming.kind(of: node) == .shell, manages(node) else { return nil }
            return node.name
        }
    }
}
