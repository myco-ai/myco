import Foundation
import MycoAPI

/// The workspace calls that start a conversation on a computer and put it
/// in a project, as the desktop app makes them. Only the workspace's
/// protocol: the pages' models put them together.
public enum ConversationStart {
    /// Why a computer would not start a session, in words.
    public struct Refused: Error, Sendable {
        public var words: String
        public var detail: String?
    }

    /// Asks a computer what it allows and has. Computers too old to say
    /// answer `workspaceTooOld`.
    public static func info(of machine: String, hub: any HubAPI) async throws -> MachineInfo {
        let result: SpawnResult
        do {
            result = try await hub.spawn(on: machine, .info)
        } catch let error as HubError where error.message.contains("cannot spawn \"info\"") {
            throw tooOld
        }
        if let info = result.info { return info }
        // A hub older than `info` passes the answer on as text.
        if let reply = result.reply, let data = reply.data(using: .utf8),
           let info = try? HubJSON.decoder().decode(MachineInfo.self, from: data) {
            return info
        }
        if result.denied == true || result.error != nil { throw refused(result) }
        throw tooOld
    }

    private static var tooOld: Refused {
        Refused(
            words: L("那台电脑上的 myco 太旧，说不出它有什么。在那台电脑上运行 myco upgrade。",
                     "That computer's myco is too old to say what it has. Run myco upgrade on it."))
    }

    /// Starts a session on a computer: answers the node it joined as.
    public static func session(on machine: String, _ request: SpawnRequest, hub: any HubAPI) async throws -> String {
        let result = try await hub.spawn(on: machine, request)
        if result.denied == true || result.error != nil { throw refused(result) }
        guard let agent = result.agent, !agent.isEmpty else {
            throw Refused(words: L("那台电脑没有开出会话。", "That computer did not start a session."), detail: result.reply)
        }
        return agent
    }

    static func refused(_ result: SpawnResult) -> Refused {
        let raw = result.error ?? ""
        if raw.contains("above this machine's limit") {
            return Refused(words: L("那台电脑不允许这么高的权限。", "That computer does not allow this much access."), detail: raw)
        }
        if raw.contains("not allowed") || raw.contains("outside") {
            return Refused(words: L("那台电脑不允许在这个文件夹开工。", "That computer does not allow this folder."), detail: raw)
        }
        return Refused(words: raw.isEmpty ? L("那台电脑拒绝了。", "That computer refused.") : raw, detail: raw.isEmpty ? nil : raw)
    }

    /// Puts a node in a project. The project's first agent becomes its
    /// coordinator (there is always one), and the project's computers let
    /// it send them commands. Only being in the project is waited for: the
    /// rest runs on in the task answered, which says what did not work.
    /// - Parameters:
    ///   - isAgent: whether a member is an AI agent (not a computer or a person).
    ///   - computers: the project's computers (shell nodes) that are mine.
    public static func join(
        _ agent: String, project: String, hub: any HubAPI, isAgent: @escaping @Sendable (String) -> Bool, computers: [String]
    ) async throws -> Task<Void, any Error> {
        let added = try await hub.setProjectMember(agent, in: project, role: nil)
        let needsLead = !added.members.contains { $0.role == "coordinator" && $0.name != agent && isAgent($0.name) }
            && added.members.first(where: { $0.name == agent })?.role != "coordinator"
        return Task {
            if needsLead {
                // (another may have become its coordinator meanwhile: then nothing changes)
                _ = try? await hub.setProjectMember(agent, in: project, role: "coordinator")
            }
            for computer in computers {
                try await hub.allowSenders([agent], to: computer)
            }
        }
    }
}
