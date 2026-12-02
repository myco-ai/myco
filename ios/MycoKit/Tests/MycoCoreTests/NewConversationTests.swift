import Foundation
import Testing
import MycoAPI
import MycoFake
@testable import MycoCore

/// Starting a conversation on a computer and a project, as the desktop
/// app does: its rules, and the workspace calls.
@MainActor
struct NewConversationTests {
    @Test func aConversationIsNamedAfterItsFirstLine() {
        #expect(NewConversation.name(fromMessage: "\n  把首页的下载按钮  改一下\n第二行") == "把首页的下载按钮 改一下")
        #expect(NewConversation.name(fromMessage: "Write the release notes for v0.24.2 please") == "Write the release…")
        #expect(NewConversation.name(fromMessage: "  \n ") == nil)
        #expect(NewConversation.name(ofSession: "Add rate limits to the public API endpoints…") == "Add rate limits to the p…")
        #expect(NewConversation.name(ofSession: "  ") == nil)
    }

    @Test func foldersAreShownShortAndCheckedAgainstTheComputersRules() {
        #expect(NewConversation.shortFolder("/Users/alice/code/website") == "~/code/website")
        #expect(NewConversation.shortFolder("/home/bob/a/b/c/d") == "~/…/c/d")
        #expect(NewConversation.shortFolder("/srv/myco") == "/srv/myco")
        let limited = MachineInfo(dirs: ["~/code"], home: "/Users/alice")
        #expect(NewConversation.inside("~/code/site", limited))
        #expect(NewConversation.inside("/Users/alice/code/site", limited))
        #expect(!NewConversation.inside("~/codex", limited))
        #expect(!NewConversation.inside("/tmp/x", limited))
        let open = MachineInfo(dirs: ["~"], home: "/Users/alice")
        #expect(NewConversation.inside("~/anything", open))
        #expect(!NewConversation.inside("/etc", open))
        // A full path where the computer did not say its home: it decides.
        #expect(NewConversation.inside("/srv/x", MachineInfo(dirs: ["~"], home: nil)))
        var calendar = Calendar(identifier: .gregorian)
        calendar.timeZone = TimeZone(identifier: "UTC")!
        let when = Date(timeIntervalSince1970: 1_764_656_280) // 2025-12-02 06:18 UTC
        #expect(NewConversation.autoFolder(cli: "codex", base: "~/myco/", now: when, calendar: calendar) == "~/myco/codex-1202-0618")
        #expect(NewConversation.autoFolder(cli: "claude", base: nil, now: when, calendar: calendar) == "~/myco/claude-1202-0618")
    }

    @Test func aComputersVersionSaysWhatItCanDo() {
        #expect(NewConversation.tellsInfo("v0.24.2"))
        #expect(NewConversation.tellsInfo("v0.20.13-4-gabc1234"))
        #expect(!NewConversation.tellsInfo("v0.20.13"))
        #expect(!NewConversation.tellsInfo(nil))
        #expect(NewConversation.makesFolders("v0.20.12"))
        #expect(!NewConversation.makesFolders("v0.19.25"))
    }

    @Test func theAIsListedFirstAreTheCommonOnesAndThoseTheComputerHas() {
        let info = MachineInfo(ais: [MachineAI(cli: "kimi", name: "Kimi Code", state: "ready"), MachineAI(cli: "goose", name: "goose", state: "missing")])
        let list = NewConversation.shortList(picked: "qwen", info: info)
        #expect(list == ["claude", "codex", "gemini", "cursor", "qwen", "kimi"])
        #expect(NewConversation.label(of: "copilot") == "GitHub Copilot")
    }

    @Test func aProjectsAddressComesFromItsName() {
        #expect(NewConversation.projectAddress(title: "Website Redesign!", random: "ab12") == "website-redesign-ab12")
        #expect(NewConversation.projectAddress(title: "官网改版", random: "ab12") == "p-ab12")
        #expect(NewConversation.projectAddress(title: "iOS 2.0 上线", random: "zz99") == "ios-2-0-zz99")
    }

    @Test func aComputerSaysWhatItHasAndStartsASession() async throws {
        let hub = FakeHub()
        let info = try await ConversationStart.info(of: "mach_studio", hub: hub)
        #expect(info.ais.contains { $0.cli == "claude" && $0.state == "ready" })
        #expect(info.sessions.count == 2)
        let agent = try await ConversationStart.session(
            on: "mach_studio", SpawnRequest(cli: "codex", dir: "~/myco/codex-1202-0618", displayName: "改首页", access: "workspace"), hub: hub)
        let made = await hub.spawned.last
        #expect(made?.request.dir == "~/myco/codex-1202-0618")
        #expect(made?.request.displayName == "改首页")
        let overview = try await hub.overview()
        #expect(overview.agents.contains { $0.agent.name == agent })
    }

    @Test func aComputerThatRefusesIsSaidInWords() async throws {
        let hub = FakeHub()
        await hub.refuseSpawns("access full is above this machine's limit (workspace)")
        await AppLanguage.$forced.withValue(.zh) {
            do {
                _ = try await ConversationStart.session(on: "mach_studio", SpawnRequest(cli: "claude", access: "full"), hub: hub)
                Issue.record("it should have been refused")
            } catch {
                #expect(Failure.of(error).words == "那台电脑不允许这么高的权限。")
                #expect(Failure.of(error).detail?.contains("above this machine's limit") == true)
            }
        }
    }

    @Test func theFirstAgentInAProjectLeadsItAndItsComputersLetItIn() async throws {
        let hub = FakeHub()
        let project = try await ProjectStart.create(title: "官网改版", goal: "  11 月底上线 ", hub: hub)
        #expect(project.title == "官网改版")
        #expect(project.goal == "11 月底上线")
        #expect(project.name.hasPrefix("p-"))
        let first = try await ConversationStart.session(on: "mach_studio", SpawnRequest(cli: "claude"), hub: hub)
        let rest = try await ConversationStart.join(first, project: project.name, hub: hub, isAgent: { _ in true }, computers: ["studio-shell"])
        try await rest.value
        var now = try #require(try await hub.projects().first { $0.name == project.name })
        #expect(now.members.first { $0.name == first }?.role == "coordinator")
        #expect(await hub.allowed["studio-shell"] == [first])
        // The second does not take its place.
        let second = try await ConversationStart.session(on: "mach_studio", SpawnRequest(cli: "codex"), hub: hub)
        try await ConversationStart.join(second, project: project.name, hub: hub, isAgent: { _ in true }, computers: []).value
        now = try #require(try await hub.projects().first { $0.name == project.name })
        #expect(now.members.first { $0.name == first }?.role == "coordinator")
        #expect(now.members.first { $0.name == second }?.role == "member")
    }

    @Test func aProjectsFilesGoUpAndThoseThatDidNotAreSaid() async throws {
        let hub = FakeHub()
        let project = try await ProjectStart.create(title: "Docs", goal: "", hub: hub)
        #expect(project.goal == nil)
        await hub.failProjectFiles(1)
        let files = [
            ProjectFile(name: "spec.md", data: Data("# Spec".utf8), contentType: "text/markdown"),
            ProjectFile(name: "shot.png", data: Data([0x89, 0x50]), contentType: "image/png"),
        ]
        var seen: [Int] = []
        let first = await ProjectStart.upload(files, to: project.name, hub: hub) { at, _ in seen.append(at) }
        #expect(seen == [1, 2])
        #expect(first.failed.map(\.name) == ["spec.md"])
        #expect(first.why != nil)
        let again = await ProjectStart.upload(first.failed, to: project.name, hub: hub)
        #expect(again.failed.isEmpty)
        #expect(await hub.projectFiles[project.name] == ["shot.png", "spec.md"])
        #expect(ProjectFile(name: "big", data: Data(count: 21 << 20), contentType: "").tooBig)
    }

    @Test func aMessageSentAgainWithItsKeyIsTheSameMessage() async throws {
        let hub = FakeHub()
        let one = try await hub.send(SendRequest(to: "studio-claude-c41f", body: "hi", idempotencyKey: "k1"))
        let two = try await hub.send(SendRequest(to: "studio-claude-c41f", body: "hi", idempotencyKey: "k1"))
        #expect(one.id == two.id)
    }

    @Test func machineInfoReadsTheHubsJSON() throws {
        let json = """
        {"dirs":["~/code"],"new_dir":"~/myco","max_access":"workspace","ais":[{"cli":"claude","name":"Claude Code","state":"ready","models":[{"id":"x"}]}],
         "sessions":[{"cli":"codex","session_id":"019a","workdir":"/Users/a/x","last_active":"2026-12-02T06:18:47.891234567Z","title":"t","auto":true}],
         "home":"/Users/a"}
        """
        let info = try HubJSON.decoder().decode(MachineInfo.self, from: Data(json.utf8))
        #expect(info.newDir == "~/myco")
        #expect(info.sessions.first?.sessionId == "019a")
        #expect(info.sessions.first?.auto == true)
        #expect(info.ais.first?.state == "ready")
        // An older computer leaves lists out.
        let bare = try HubJSON.decoder().decode(MachineInfo.self, from: Data(#"{"dirs":null}"#.utf8))
        #expect(bare.dirs == ["~"])
        #expect(bare.ais.isEmpty)
        let request = try String(decoding: HubJSON.encoder().encode(SpawnRequest(cli: "claude", dir: "/x", forkFrom: "s1")), as: UTF8.self)
        #expect(request.contains(#""fork_from":"s1""#))
        let send = try String(decoding: HubJSON.encoder().encode(SendRequest(to: "a", body: "b", idempotencyKey: "k")), as: UTF8.self)
        #expect(send.contains(#""idempotency_key":"k""#))
    }
}
