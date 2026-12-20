import SwiftUI
import MycoCore
import MycoFake
import MycoWidgets

/// `-myco-widgets YES`: every widget at every size, read from the demo
/// workspace as the widget extension reads a real one (`WidgetFeed`), with
/// previews on and off, a hub too old for what waits, and none joined.
/// Only for seeing and testing them; nothing is shared with the widgets.
struct WidgetGalleryScreen: View {
    @State private var cases: [WidgetGallery.Case] = []
    @AppStorage("myco-appearance") private var appearance = "system"
    @AppStorage(AppLanguage.defaultsKey) private var language = "system"
    /// `-myco-widgets-case <id>`: only that case (for one screenshot each).
    private let only = UserDefaults.standard.string(forKey: "myco-widgets-case")

    var body: some View {
        Group {
            if cases.isEmpty {
                ProgressView()
            } else {
                WidgetGallery(cases: cases.filter { only == nil || $0.id == only })
            }
        }
        .preferredColorScheme(appearance == "dark" ? .dark : appearance == "light" ? .light : nil)
        .id(language)
        .task { cases = await Self.read() }
    }

    static func read() async -> [WidgetGallery.Case] {
        let now = Date()
        let hub = FakeHub(scenario: .team, now: now)
        await hub.seedWidgetDemo(now: now)
        let old = FakeHub(scenario: .team, now: now)
        await old.seedWidgetDemo(now: now)
        await old.setTooOldForWaiting(true)
        let name = L("演示工作区", "Demo workspace")
        var cases: [WidgetGallery.Case] = []
        if let full = try? await WidgetFeed.load(hub, workspace: "demo", name: name, showsPreview: true, now: now) {
            cases.append(.init(id: "preview", title: L("显示内容预览", "Previews on"), snapshot: full))
        }
        if let bare = try? await WidgetFeed.load(hub, workspace: "demo", name: name, showsPreview: false, now: now) {
            cases.append(.init(id: "private", title: L("不显示内容预览", "Previews off"), snapshot: bare))
        }
        if let older = try? await WidgetFeed.load(old, workspace: "demo", name: name, showsPreview: true, now: now) {
            cases.append(.init(id: "oldhub", title: L("旧 hub", "Older hub"), snapshot: older))
        }
        cases.append(.init(id: "signedout", title: L("还没加入工作区", "No workspace joined"), snapshot: .signedOut(at: now)))
        return cases
    }
}
