import Foundation
import Testing
import MycoAPI
import MycoStore
import MycoFake
@testable import MycoCore

/// What the Home and Lock Screen widgets read (MYC-371): what waits for me
/// from `/v1/tasks/waiting`, who is at work, quota; previews off keep only
/// numbers; an older hub needs upgrading rather than a pieced-together count.
struct WidgetFeedTests {
    private let now = Date(timeIntervalSince1970: 1_800_000_000)

    private func demo(old: Bool = false) async -> FakeHub {
        let hub = FakeHub(scenario: .team, now: now)
        await hub.seedWidgetDemo(now: now)
        if old { await hub.setTooOldForWaiting(true) }
        return hub
    }

    @Test func whatWaitsIsCountedWithTheNewestFirst() async throws {
        try await AppLanguage.$forced.withValue(.zh) {
            let snapshot = try await WidgetFeed.load(await demo(), workspace: "w1", name: "团队", showsPreview: true, now: now)
            #expect(snapshot.waiting.needsNewerHub == false)
            #expect(snapshot.waiting.count == 2)
            let newest = try #require(snapshot.waiting.items.first)
            #expect(newest.agent == "studio-claude-2b9c")
            #expect(newest.agentName == "前端工程师")
            #expect(newest.taskId == "msg_wq_nav")
            #expect(newest.summary == "导航栏放底部还是顶部？")
            #expect(now.timeIntervalSince(newest.since) == 7 * 60)
            #expect(snapshot.waiting.items.map(\.agent) == ["studio-claude-2b9c", "studio-codex-7f3a"])
        }
    }

    @Test func busyAgentsSayWhatTheyDoAndQuotaIsTightestFirst() async throws {
        try await AppLanguage.$forced.withValue(.zh) {
            let snapshot = try await WidgetFeed.load(await demo(), workspace: "w1", name: "团队", showsPreview: true, now: now)
            #expect(snapshot.workingCount == 2)
            #expect(snapshot.working.map(\.name).sorted() == ["studio-codex-7f3a", "vps-codex-90aa"])
            #expect(snapshot.working.first { $0.name == "studio-codex-7f3a" }?.line == "在改推送接口的测试")
            #expect(snapshot.quota.count == 2)
            let tightest = try #require(snapshot.quota.first)
            #expect(tightest.title == "Codex · 后端工程师")
            #expect(tightest.window == "5h")
            #expect(tightest.left == 14)
            #expect(tightest.level == "low")
            #expect(tightest.resetsAt == now.addingTimeInterval(55 * 60))
            #expect(snapshot.quota[1].title == "Claude · 协调者")
            #expect(snapshot.quota[1].left == 38)
        }
    }

    @Test func previewsOffKeepOnlyNumbersAndNames() async throws {
        let snapshot = try await WidgetFeed.load(await demo(), workspace: "w1", name: "团队", showsPreview: false, now: now)
        #expect(snapshot.waiting.count == 2)
        #expect(snapshot.waiting.items.allSatisfy { $0.summary == nil })
        #expect(snapshot.working.allSatisfy { $0.line == nil })
        #expect(snapshot.workingCount == 2)
        // (what was read with previews on loses its words the same way)
        let full = try await WidgetFeed.load(await demo(), workspace: "w1", name: "团队", showsPreview: true, now: now)
        #expect(full.withoutPreview.waiting.items.allSatisfy { $0.summary == nil })
        #expect(full.withoutPreview.working.allSatisfy { $0.line == nil })
    }

    @Test func anOlderHubNeedsUpgradingAndTheRestStillShows() async throws {
        let snapshot = try await WidgetFeed.load(await demo(old: true), workspace: "w1", name: "团队", showsPreview: true, now: now)
        #expect(snapshot.waiting.needsNewerHub)
        #expect(snapshot.waiting.count == 0)
        #expect(snapshot.waiting.items.isEmpty)
        #expect(snapshot.workingCount == 2)
        #expect(!snapshot.quota.isEmpty)
    }

    @Test func aMissingRouteIsTold() {
        #expect(HubError(error: "not_found", message: "no route for GET /v1/tasks/waiting", status: 404).needsNewerHub)
        #expect(HubError(error: "http_404", message: "The workspace answered 404.", status: 404).needsNewerHub)
        #expect(HubError(error: "http_405", message: "The workspace answered 405.", status: 405).needsNewerHub)
        #expect(HubError(error: "unsupported", message: "task board and alerts are not enabled on this Hub", status: 501).needsNewerHub)
        #expect(!HubError(error: "not_found", message: "project acme not found", status: 404).needsNewerHub)
        #expect(!HubError(error: "permission_denied", message: "no", status: 403).needsNewerHub)
        #expect(!HubError.unreachable("offline").needsNewerHub)
    }

    @Test func aWorkspaceThatDoesNotAnswerFails() async throws {
        let hub = await demo()
        await hub.setUnreachable(true)
        await #expect(throws: HubError.self) {
            _ = try await WidgetFeed.load(hub, workspace: "w1", name: "团队", showsPreview: true, now: now)
        }
    }

    @Test func aWidgetsLinkNamesOnlyAConversationOrATab() throws {
        let link = WidgetLink(workspace: "w 1", page: "agent:studio-claude-2b9c", focus: "msg_wq_nav")
        #expect(WidgetLink(link.url) == link)
        #expect(WidgetLink(WidgetLink(workspace: "w1", page: "tab:chats").url)?.focus == nil)
        #expect(WidgetLink(try #require(URL(string: "myco://open?workspace=w1&page=project:myco-ios"))) != nil)
        #expect(WidgetLink(try #require(URL(string: "myco://open?workspace=w1&page=settings:x"))) == nil)
        #expect(WidgetLink(try #require(URL(string: "myco://open?page=agent:x"))) == nil)
        #expect(WidgetLink(try #require(URL(string: "myco://add-hub?link=x"))) == nil)
        #expect(WidgetLink(try #require(URL(string: "https://open?workspace=w1&page=agent:x"))) == nil)
    }

    @Test func theAppSharesOneWorkspaceWithoutSecretsInFiles() async throws {
        let folder = FileManager.default.temporaryDirectory.appending(path: "widgets-\(UUID().uuidString)")
        defer { try? FileManager.default.removeItem(at: folder) }
        let secrets = MemoryStore()
        let url = try #require(URL(string: "https://hub.example.com"))
        let source = WidgetSource(id: "w1", name: "团队", showsPreview: true, language: "zh")
        await WidgetShelf.publish(source, url: url, token: "myco_console_secret", folder: folder, secrets: secrets)
        #expect(WidgetShelf.source(folder: folder) == source)
        #expect(await WidgetShelf.hub(for: source, secrets: secrets) != nil)
        // The token is only in the keychain, never in the App Group's files.
        let files = (try? FileManager.default.subpathsOfDirectory(atPath: folder.path)) ?? []
        #expect(!files.isEmpty)
        for path in files {
            let text = (try? String(contentsOf: folder.appending(path: path), encoding: .utf8)) ?? ""
            #expect(!text.contains("myco_console_secret"), "\(path)")
        }
        // Another workspace's token does not open this one.
        #expect(await WidgetShelf.hub(for: WidgetSource(id: "w2", name: "x", showsPreview: true, language: "zh"), secrets: secrets) == nil)

        // What was read with previews on loses its words when they go off,
        // and goes when another workspace is shared or none.
        let read = try await WidgetFeed.load(await demo(), workspace: "w1", name: "团队", showsPreview: true, now: now)
        WidgetShelf.saveSnapshot(read, folder: folder)
        #expect(WidgetShelf.lastSnapshot(folder: folder)?.waiting.items.first?.summary != nil)
        var off = source
        off.showsPreview = false
        await WidgetShelf.publish(off, url: url, token: "myco_console_secret", folder: folder, secrets: secrets)
        #expect(WidgetShelf.lastSnapshot(folder: folder)?.waiting.count == 2)
        #expect(WidgetShelf.lastSnapshot(folder: folder)?.waiting.items.allSatisfy { $0.summary == nil } == true)
        await WidgetShelf.publish(nil, url: nil, token: nil, folder: folder, secrets: secrets)
        #expect(WidgetShelf.source(folder: folder) == nil)
        #expect(WidgetShelf.lastSnapshot(folder: folder) == nil)
        #expect(await secrets.secret(for: "widget.workspace") == nil)
    }

    @Test func nothingSharedReadsAsSignedOut() async {
        let folder = FileManager.default.temporaryDirectory.appending(path: "widgets-\(UUID().uuidString)")
        let snapshot = await WidgetShelf.current(now: now, folder: folder, secrets: MemoryStore())
        #expect(snapshot.problem == .signedOut)
    }
}
