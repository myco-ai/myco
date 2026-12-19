import Foundation
import Testing
import MycoAPI
@testable import MycoCore

/// The card's facts say what the desktop's card says (nodes.ts cloudLabel,
/// cliName, sessionLink; Members.tsx WhoItIs).
struct AgentFactsTests {
    private func agent(cli: String, machine: String? = nil, dir: String? = nil, account: String? = nil, session: String? = nil, model: String? = nil) -> Agent {
        var runtime = Runtime(cli: cli, model: model)
        runtime.account = account
        return Agent(
            id: "agt_1", name: "n", binding: Binding(harness: cli, sessionId: session, workdir: dir),
            machineId: machine, runtime: runtime)
    }

    private let mac = Machine(id: "mach_1", name: "Studio Mac", online: true)

    @Test func aCloudSessionSaysItsServiceAndAccount() {
        AppLanguage.$forced.withValue(.zh) {
            #expect(AgentFacts.place(of: agent(cli: "claude-cloud", account: "a@example.com"), machines: []) == "云端（claude.ai · a@example.com）")
            #expect(AgentFacts.place(of: agent(cli: "claude-cloud"), machines: []) == "云端（claude.ai）")
            #expect(AgentFacts.place(of: agent(cli: "codex-cloud", account: " b@example.com "), machines: []) == "云端（Codex · b@example.com）")
        }
        AppLanguage.$forced.withValue(.en) {
            #expect(AgentFacts.place(of: agent(cli: "claude-cloud", account: "a@example.com"), machines: []) == "Cloud (claude.ai · a@example.com)")
        }
    }

    @Test func aSessionOnAComputerSaysWhichFolderAndAccount() {
        let here = agent(cli: "claude", machine: "mach_1", dir: "/Users/me/code/acme/demo/service", account: "a@example.com")
        #expect(AgentFacts.place(of: here, machines: [mac]) == "Studio Mac · ~/…/demo/service · a@example.com")
        #expect(AgentFacts.place(of: agent(cli: "codex", machine: "mach_1", dir: "~/code"), machines: [mac]) == "Studio Mac · ~/code")
        #expect(AgentFacts.place(of: agent(cli: "codex", machine: "mach_gone"), machines: [mac]) == "—")
        // A "-cloud" CLI on a computer is on that computer.
        #expect(!AgentFacts.isCloud(agent(cli: "claude-cloud", machine: "mach_1")))
    }

    @Test func itRunsItsCLIByNameAndModel() {
        AppLanguage.$forced.withValue(.en) {
            #expect(AgentFacts.runs(agent(cli: "claude-cloud", model: "m-1")) == "Claude Code · m-1")
            #expect(AgentFacts.runs(agent(cli: "codex")) == "Codex")
            #expect(AgentFacts.runs(agent(cli: "")) == "Not reported")
            #expect(AgentFacts.cliName(of: agent(cli: "gemini")) == "Gemini CLI")
            var versioned = agent(cli: "claude")
            versioned.runtime?.cliVersion = "2.1.3"
            #expect(AgentFacts.cliWithVersion(versioned) == "Claude Code 2.1.3")
        }
    }

    @Test func aCloudClaudeSessionLinksToItsPage() {
        #expect(AgentFacts.sessionLink(agent(cli: "claude-cloud", session: "session_01Ab"))?.absoluteString == "https://claude.ai/code/session_01Ab")
        #expect(AgentFacts.sessionLink(agent(cli: "claude-cloud", session: "sess/../x")) == nil)
        #expect(AgentFacts.sessionLink(agent(cli: "claude", machine: "mach_1", session: "session_01Ab")) == nil)
        #expect(AgentFacts.sessionLink(agent(cli: "codex-cloud", session: "session_01Ab")) == nil)
    }

    @Test func theAccountIsReadFromTheHub() throws {
        let json = #"{"cli":"claude-cloud","account":"a@example.com","account_id_hash":"x"}"#
        let runtime = try HubJSON.decoder().decode(Runtime.self, from: Data(json.utf8))
        #expect(runtime.account == "a@example.com")
        let old = try HubJSON.decoder().decode(Runtime.self, from: Data(#"{"cli":"claude"}"#.utf8))
        #expect(old.account == nil)
    }
}
