import SwiftUI
import WidgetKit
import MycoCore
import MycoWidgets

/// The app's Home and Lock Screen widgets. They read the workspace the app
/// has on screen, with the token the app shares in the keychain group, and
/// keep what they read last in the App Group (MycoCore `WidgetShelf`).
@main
struct MycoWidgetBundle: WidgetBundle {
    var body: some Widget {
        WaitingWidget()
        WorkingWidget()
        QuotaWidget()
    }
}

// (the system makes each widget with `init()`: one type per kind)
struct WaitingWidget: Widget {
    var body: some WidgetConfiguration { configuration(.waiting) }
}

struct WorkingWidget: Widget {
    var body: some WidgetConfiguration { configuration(.working) }
}

struct QuotaWidget: Widget {
    var body: some WidgetConfiguration { configuration(.quota) }
}

func configuration(_ kind: WidgetKind) -> some WidgetConfiguration {
    StaticConfiguration(kind: kind.rawValue, provider: Provider()) { entry in
        MycoWidgetView(kind: kind, snapshot: entry.snapshot, family: entry.family, now: entry.date)
    }
    .configurationDisplayName(kind.title)
    .description(kind.about)
    .supportedFamilies(kind.families)
}

struct Entry: TimelineEntry {
    var date: Date
    var snapshot: WidgetSnapshot
    var family: WidgetFamily
}

/// Reads the workspace when the system asks. A timeline is a reading and
/// the same reading a few minutes on (so "7 分钟" moves); the next reading
/// is asked for twenty minutes later, inside the system's daily budget.
/// The app asks for one sooner when something changes (a push, leaving
/// the app, another workspace or setting).
struct Provider: TimelineProvider {
    static let refresh: TimeInterval = 20 * 60

    func placeholder(in context: Context) -> Entry {
        Entry(date: Date(), snapshot: WidgetSamples.preview(), family: context.family)
    }

    func getSnapshot(in context: Context, completion: @escaping (Entry) -> Void) {
        if context.isPreview {
            completion(placeholder(in: context))
            return
        }
        Task {
            let snapshot = await Self.read()
            completion(Entry(date: Date(), snapshot: snapshot, family: context.family))
        }
    }

    func getTimeline(in context: Context, completion: @escaping (Timeline<Entry>) -> Void) {
        Task {
            let now = Date()
            let snapshot = await Self.read(now: now)
            let entries = stride(from: 0, to: Self.refresh, by: 5 * 60).map {
                Entry(date: now.addingTimeInterval($0), snapshot: snapshot, family: context.family)
            }
            completion(Timeline(entries: entries, policy: .after(now.addingTimeInterval(Self.refresh))))
        }
    }

    /// The shared workspace now, in the language the app is in.
    static func read(now: Date = Date()) async -> WidgetSnapshot {
        if let source = WidgetShelf.source() {
            UserDefaults.standard.set(source.language, forKey: AppLanguage.defaultsKey)
        }
        return await WidgetShelf.current(now: now)
    }
}
