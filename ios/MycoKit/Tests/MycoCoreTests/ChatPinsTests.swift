import Foundation
import Testing
import MycoAPI
import MycoFake
@testable import MycoCore

struct ChatPinsTests {
    private func row(_ target: ChatRow.Target) -> ChatRow {
        ChatRow(target: target, title: "", subtitle: "", away: false)
    }

    @Test func pinnedRowsComeFirstNewestPinOnTop() {
        let rows = [row(.agent("a")), row(.project("p")), row(.agent("b")), row(.agent("c"))]
        var pins = ChatPins.setting("agent:c", pinned: true, in: [])
        pins = ChatPins.setting("project:p", pinned: true, in: pins)
        #expect(ChatPins.ordered(rows, pinned: pins).map(\.id) == ["project:p", "agent:c", "agent:a", "agent:b"])
        // Off again, the row goes back to where its time puts it.
        pins = ChatPins.setting("agent:c", pinned: false, in: pins)
        #expect(ChatPins.ordered(rows, pinned: pins).map(\.id) == ["project:p", "agent:a", "agent:b", "agent:c"])
        // A pin whose conversation is gone shows nothing.
        #expect(ChatPins.ordered(rows, pinned: ["agent:gone"]).map(\.id) == rows.map(\.id))
    }

    @Test func pinsAreKeptPerWorkspace() throws {
        let defaults = try #require(UserDefaults(suiteName: "chat-pins-\(UUID().uuidString)"))
        ChatPins.save(["agent:a"], workspace: "w1", to: defaults)
        #expect(ChatPins.load(workspace: "w1", from: defaults) == ["agent:a"])
        #expect(ChatPins.load(workspace: "w2", from: defaults).isEmpty)
    }

    @Test func aProjectsRowSaysSo() {
        #expect(row(.project("p")).isProject)
        #expect(!row(.agent("a")).isProject)
    }

    @Test func otherWorkspacesWithSomethingNewComeFirstThenTheRecent() {
        let ids = ["w1", "w2", "w3", "w4"]
        let recent = ["w1", "w4", "w2"]
        #expect(WorkspaceOrder.others(ids, current: "w1", recent: recent) { _ in false } == ["w4", "w2", "w3"])
        #expect(WorkspaceOrder.others(ids, current: "w1", recent: recent) { $0 == "w3" } == ["w3", "w4", "w2"])
        #expect(WorkspaceOrder.used("w3", in: recent) == ["w3", "w1", "w4", "w2"])
    }

    // What is typed is read by the input alone: the page hears only when it
    // goes from empty to not (it decides the round button).
    @MainActor
    @Test func theDraftSaysOnlyWhetherItIsBlank() async {
        let session = WorkspaceSession(id: "demo", name: "Demo", hub: FakeHub())
        await session.refresh()
        let model = session.conversation(with: "studio-claude-c41f")
        #expect(model.draftBlank)
        model.draft = "   \n"
        #expect(model.draftBlank)
        model.draft = "你好"
        #expect(!model.draftBlank)
        #expect(model.canSubmit)
        model.draft = ""
        #expect(model.draftBlank)
        #expect(!model.canSubmit)
    }
}
