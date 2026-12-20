import SwiftUI
import WidgetKit
import MycoCore
import MycoUI

/// The widgets' faces, shared by the widget extension and the app (which
/// shows them all with `-myco-widgets`, to see and test them). Plain values
/// in: a `WidgetSnapshot`, the size, and the moment to write times from.
public enum WidgetKind: String, CaseIterable, Sendable {
    /// 等你处理: how many things wait for me, and the newest.
    case waiting = "MycoWaiting"
    /// 正在干活: which agents are at work, and on what.
    case working = "MycoWorking"
    /// 额度: what is left of the tightest limits, and when they reset.
    case quota = "MycoQuota"

    public var title: String {
        switch self {
        case .waiting: return L("等你处理", "Waiting for you")
        case .working: return L("正在干活", "At work")
        case .quota: return L("额度", "Quota")
        }
    }

    public var about: String {
        switch self {
        case .waiting: return L("有几件事在等你回答或批准，最近一件是什么。", "What waits for your answer or approval, and the newest one.")
        case .working: return L("哪些 agent 在忙，各自在做什么。", "Which agents are busy, and on what.")
        case .quota: return L("剩余额度和重置时间。", "Quota left and when it resets.")
        }
    }

    public var families: [WidgetFamily] {
        switch self {
        case .waiting: return [.systemSmall, .systemMedium, .accessoryCircular, .accessoryRectangular, .accessoryInline]
        case .working: return [.systemSmall, .systemMedium, .accessoryRectangular]
        case .quota: return [.systemSmall, .systemMedium, .accessoryCircular, .accessoryRectangular]
        }
    }
}

/// One widget's face, whichever it is.
public struct MycoWidgetView: View {
    let kind: WidgetKind
    let snapshot: WidgetSnapshot
    let family: WidgetFamily
    let now: Date

    public init(kind: WidgetKind, snapshot: WidgetSnapshot, family: WidgetFamily, now: Date = Date()) {
        self.kind = kind
        self.snapshot = snapshot
        self.family = family
        self.now = now
    }

    public var body: some View {
        Group {
            if snapshot.problem == .signedOut {
                SignedOutFace(family: family)
            } else {
                switch kind {
                case .waiting: WaitingFace(snapshot: snapshot, family: family, now: now)
                case .working: WorkingFace(snapshot: snapshot, family: family, now: now)
                case .quota: QuotaFace(snapshot: snapshot, family: family, now: now)
                }
            }
        }
        .widgetURL(link?.url)
        .containerBackground(for: .widget) { family.isAccessory ? Color.clear : MycoColor.card }
    }

    /// Where a tap on the whole widget leads (rows may lead elsewhere).
    var link: WidgetLink? {
        guard !snapshot.workspace.isEmpty else { return nil }
        switch kind {
        case .waiting:
            guard let newest = snapshot.waiting.items.first else { return WidgetLink(workspace: snapshot.workspace, page: "tab:chats") }
            return WidgetLink(workspace: snapshot.workspace, page: "agent:" + newest.agent, focus: newest.taskId)
        case .working:
            if snapshot.working.count == 1, let one = snapshot.working.first {
                return WidgetLink(workspace: snapshot.workspace, page: "agent:" + one.name)
            }
            return WidgetLink(workspace: snapshot.workspace, page: "tab:chats")
        case .quota:
            return WidgetLink(workspace: snapshot.workspace, page: "tab:chats")
        }
    }
}

extension WidgetFamily {
    var isAccessory: Bool {
        switch self {
        case .accessoryCircular, .accessoryRectangular, .accessoryInline: return true
        default: return false
        }
    }
}

// MARK: Pieces

/// The small grey line at the top: what it is, and how fresh.
struct Header: View {
    let title: String
    let symbol: String
    let snapshot: WidgetSnapshot
    let now: Date

    var body: some View {
        HStack(spacing: 4) {
            Image(systemName: symbol).font(.system(size: 11, weight: .semibold))
            Text(title).font(.system(size: 12, weight: .semibold)).lineLimit(1)
            Spacer(minLength: 2)
            if snapshot.problem == .unreachable {
                Image(systemName: "wifi.slash").font(.system(size: 10, weight: .semibold))
                    .accessibilityLabel(L("没连上，显示的是上次的", "Offline: showing the last read"))
            }
        }
        .foregroundStyle(MycoColor.muted)
    }
}

/// Why nothing is shown: an older workspace, or the app not set up.
struct Note: View {
    let text: String
    let detail: String?

    var body: some View {
        VStack(alignment: .leading, spacing: 3) {
            Text(text).font(.system(size: 14, weight: .semibold)).foregroundStyle(MycoColor.fg)
            if let detail { Text(detail).font(.system(size: 12)).foregroundStyle(MycoColor.muted) }
        }
        .frame(maxWidth: .infinity, maxHeight: .infinity, alignment: .bottomLeading)
    }
}

struct SignedOutFace: View {
    let family: WidgetFamily

    var body: some View {
        switch family {
        case .accessoryInline:
            Text(L("myco 未登录", "myco: not signed in"))
        case .accessoryCircular:
            Image(systemName: "person.crop.circle.badge.questionmark").font(.title2)
        case .accessoryRectangular:
            VStack(alignment: .leading) {
                Text("myco").font(.headline)
                Text(L("打开 App 加入工作区", "Open the app to join a workspace")).font(.caption)
            }
            .frame(maxWidth: .infinity, alignment: .leading)
        default:
            VStack(alignment: .leading) {
                Text("myco").font(.system(size: 13, weight: .semibold)).foregroundStyle(MycoColor.muted)
                Note(text: L("还没有工作区", "No workspace yet"), detail: L("打开 myco 加入一个", "Open myco to join one"))
            }
        }
    }
}

/// "7 分钟": how long something has waited.
func waited(_ since: Date, now: Date) -> String {
    RelativeTime.elapsed(since: since, now: now)
}

// MARK: 等你处理

struct WaitingFace: View {
    let snapshot: WidgetSnapshot
    let family: WidgetFamily
    let now: Date

    var waiting: WidgetSnapshot.Waiting { snapshot.waiting }
    var count: String { waiting.more ? "\(waiting.count)+" : "\(waiting.count)" }
    static var upgrade: String { L("需要升级 hub", "Hub upgrade needed") }

    var body: some View {
        switch family {
        case .accessoryInline:
            if waiting.needsNewerHub {
                Text(Self.upgrade)
            } else {
                Label(L("\(count) 件等你处理", "\(count) waiting for you"), systemImage: "hand.raised")
            }
        case .accessoryCircular:
            ZStack {
                AccessoryWidgetBackground()
                VStack(spacing: 0) {
                    Image(systemName: "hand.raised.fill").font(.system(size: 11))
                    Text(waiting.needsNewerHub ? "—" : count).font(.system(size: 20, weight: .semibold, design: .rounded))
                        .minimumScaleFactor(0.6)
                }
            }
            .accessibilityLabel(waiting.needsNewerHub ? Self.upgrade : L("\(count) 件等你处理", "\(count) waiting for you"))
        case .accessoryRectangular:
            VStack(alignment: .leading, spacing: 1) {
                Text(L("等你处理 \(waiting.needsNewerHub ? "—" : count)", "Waiting for you: \(waiting.needsNewerHub ? "—" : count)"))
                    .font(.headline).widgetAccentable()
                if waiting.needsNewerHub {
                    Text(Self.upgrade).font(.caption)
                } else if let newest = waiting.items.first {
                    Text("\(newest.agentName) · \(waited(newest.since, now: now))").font(.caption).lineLimit(1)
                    if let summary = newest.summary { Text(summary).font(.caption).lineLimit(1) }
                } else {
                    Text(L("没有在等你的", "Nothing waits")).font(.caption)
                }
            }
            .frame(maxWidth: .infinity, alignment: .leading)
        case .systemMedium, .systemLarge:
            VStack(alignment: .leading, spacing: 6) {
                HStack(alignment: .firstTextBaseline) {
                    Header(title: WidgetKind.waiting.title, symbol: "hand.raised.fill", snapshot: snapshot, now: now)
                }
                if waiting.needsNewerHub {
                    Note(text: Self.upgrade, detail: L("这个工作区的 hub 还不支持；升级后这里显示等你处理的事。", "This workspace's hub is too old; upgrade it to see what waits."))
                } else if waiting.items.isEmpty {
                    BigCount(count: "0", caption: L("没有在等你的", "Nothing waits for you"))
                } else {
                    HStack(alignment: .top, spacing: 12) {
                        BigCount(count: count, caption: L("件等你", "waiting")).frame(width: 64, alignment: .leading)
                        VStack(alignment: .leading, spacing: 6) {
                            ForEach(waiting.items.prefix(family == .systemLarge ? 3 : 2)) { item in
                                Link(destination: WidgetLink(workspace: snapshot.workspace, page: "agent:" + item.agent, focus: item.taskId).url) {
                                    WaitRow(item: item, now: now)
                                }
                            }
                        }
                        .frame(maxWidth: .infinity, alignment: .leading)
                    }
                    .frame(maxHeight: .infinity, alignment: .top)
                }
            }
        default:
            VStack(alignment: .leading, spacing: 4) {
                Header(title: WidgetKind.waiting.title, symbol: "hand.raised.fill", snapshot: snapshot, now: now)
                if waiting.needsNewerHub {
                    Note(text: Self.upgrade, detail: nil)
                } else {
                    Text(count).font(.system(size: 34, weight: .semibold, design: .rounded))
                        .foregroundStyle(waiting.count > 0 ? MycoColor.amber : MycoColor.fg)
                    Spacer(minLength: 0)
                    if let newest = waiting.items.first {
                        Text("\(newest.agentName) · \(waited(newest.since, now: now))")
                            .font(.system(size: 12, weight: .semibold)).foregroundStyle(MycoColor.fg).lineLimit(1)
                        Text(newest.summary ?? kindWords(newest.kind))
                            .font(.system(size: 12)).foregroundStyle(MycoColor.fg2).lineLimit(2)
                    } else {
                        Text(L("没有在等你的", "Nothing waits for you")).font(.system(size: 12)).foregroundStyle(MycoColor.muted)
                    }
                }
            }
            .frame(maxWidth: .infinity, maxHeight: .infinity, alignment: .topLeading)
        }
    }
}

/// What a wait asks for, when its words are not shown.
func kindWords(_ kind: String) -> String {
    switch kind {
    case "approval": return L("等你批准", "Needs your approval")
    case "secret": return L("等你填密钥", "Needs a secret")
    default: return L("在问你", "Has a question")
    }
}

struct BigCount: View {
    let count: String
    let caption: String
    var tint: Color = MycoColor.amber

    var body: some View {
        VStack(alignment: .leading, spacing: 0) {
            Text(count).font(.system(size: 34, weight: .semibold, design: .rounded))
                .foregroundStyle(count == "0" ? MycoColor.fg : tint)
            Text(caption).font(.system(size: 12)).foregroundStyle(MycoColor.muted)
        }
    }
}

struct WaitRow: View {
    let item: WidgetSnapshot.Wait
    let now: Date

    var body: some View {
        VStack(alignment: .leading, spacing: 1) {
            HStack(spacing: 4) {
                Text(item.agentName).font(.system(size: 13, weight: .semibold)).foregroundStyle(MycoColor.fg).lineLimit(1)
                Spacer(minLength: 4)
                Text(waited(item.since, now: now)).font(.system(size: 11)).foregroundStyle(MycoColor.muted)
            }
            Text(item.summary ?? kindWords(item.kind)).font(.system(size: 12)).foregroundStyle(MycoColor.fg2).lineLimit(1)
        }
    }
}

// MARK: 正在干活

struct WorkingFace: View {
    let snapshot: WidgetSnapshot
    let family: WidgetFamily
    let now: Date

    var body: some View {
        switch family {
        case .accessoryRectangular:
            VStack(alignment: .leading, spacing: 1) {
                Text(L("\(snapshot.workingCount) 个在干活", "\(snapshot.workingCount) at work")).font(.headline).widgetAccentable()
                ForEach(snapshot.working.prefix(2)) { one in
                    Text(one.line.map { "\(one.displayName)：\($0)" } ?? one.displayName).font(.caption).lineLimit(1)
                }
            }
            .frame(maxWidth: .infinity, alignment: .leading)
        case .systemMedium, .systemLarge:
            VStack(alignment: .leading, spacing: 6) {
                Header(title: WidgetKind.working.title, symbol: "bolt.fill", snapshot: snapshot, now: now)
                if snapshot.working.isEmpty {
                    BigCount(count: "0", caption: L("没有 agent 在忙", "No agent is busy"))
                } else {
                    HStack(alignment: .top, spacing: 12) {
                        BigCount(count: "\(snapshot.workingCount)", caption: L("个在忙", "busy"), tint: MycoColor.green).frame(width: 64, alignment: .leading)
                        VStack(alignment: .leading, spacing: 5) {
                            ForEach(snapshot.working.prefix(family == .systemLarge ? 4 : 3)) { one in
                                Link(destination: WidgetLink(workspace: snapshot.workspace, page: "agent:" + one.name).url) {
                                    WorkerRow(worker: one)
                                }
                            }
                        }
                        .frame(maxWidth: .infinity, alignment: .leading)
                    }
                    .frame(maxHeight: .infinity, alignment: .top)
                }
            }
        default:
            VStack(alignment: .leading, spacing: 4) {
                Header(title: WidgetKind.working.title, symbol: "bolt.fill", snapshot: snapshot, now: now)
                Text("\(snapshot.workingCount)").font(.system(size: 34, weight: .semibold, design: .rounded))
                    .foregroundStyle(snapshot.workingCount > 0 ? MycoColor.green : MycoColor.fg)
                Spacer(minLength: 0)
                if snapshot.working.isEmpty {
                    Text(L("没有 agent 在忙", "No agent is busy")).font(.system(size: 12)).foregroundStyle(MycoColor.muted)
                } else {
                    ForEach(snapshot.working.prefix(2)) { one in
                        Text(one.displayName).font(.system(size: 12, weight: .semibold)).foregroundStyle(MycoColor.fg).lineLimit(1)
                    }
                }
            }
            .frame(maxWidth: .infinity, maxHeight: .infinity, alignment: .topLeading)
        }
    }
}

struct WorkerRow: View {
    let worker: WidgetSnapshot.Worker

    var body: some View {
        HStack(alignment: .firstTextBaseline, spacing: 6) {
            Circle().fill(MycoColor.green).frame(width: 6, height: 6).alignmentGuide(.firstTextBaseline) { $0[.bottom] }
            VStack(alignment: .leading, spacing: 0) {
                Text(worker.displayName).font(.system(size: 13, weight: .semibold)).foregroundStyle(MycoColor.fg).lineLimit(1)
                if let line = worker.line {
                    Text(line).font(.system(size: 12)).foregroundStyle(MycoColor.fg2).lineLimit(1)
                }
            }
        }
    }
}

// MARK: 额度

struct QuotaFace: View {
    let snapshot: WidgetSnapshot
    let family: WidgetFamily
    let now: Date

    static func tint(_ line: WidgetSnapshot.QuotaLine) -> Color {
        switch line.level {
        case "out": return MycoColor.red
        case "low": return MycoColor.amber
        default: return MycoColor.green
        }
    }

    static func leftWords(_ line: WidgetSnapshot.QuotaLine) -> String {
        line.spent ? L("用完", "out") : "\(line.left)%"
    }

    var body: some View {
        let worst = snapshot.quota.first
        switch family {
        case .accessoryCircular:
            if let worst {
                Gauge(value: Double(worst.left), in: 0...100) {
                    Text(worst.window)
                } currentValueLabel: {
                    Text(worst.spent ? "0" : "\(worst.left)")
                }
                .gaugeStyle(.accessoryCircularCapacity)
                .accessibilityLabel(L("\(worst.title) \(worst.window) 剩 \(worst.left)%", "\(worst.title) \(worst.window) \(worst.left)% left"))
            } else {
                ZStack {
                    AccessoryWidgetBackground()
                    Text("—").font(.title3)
                }
            }
        case .accessoryRectangular:
            VStack(alignment: .leading, spacing: 1) {
                Text(WidgetKind.quota.title).font(.headline).widgetAccentable()
                if snapshot.quota.isEmpty {
                    Text(L("还没有额度数据", "No quota yet")).font(.caption)
                }
                ForEach(snapshot.quota.prefix(2)) { line in
                    Text("\(line.title) \(line.window) \(Self.leftWords(line))").font(.caption).lineLimit(1)
                }
            }
            .frame(maxWidth: .infinity, alignment: .leading)
        case .systemMedium, .systemLarge:
            VStack(alignment: .leading, spacing: 8) {
                Header(title: WidgetKind.quota.title, symbol: "gauge.with.dots.needle.50percent", snapshot: snapshot, now: now)
                if snapshot.quota.isEmpty {
                    Note(text: L("还没有额度数据", "No quota yet"), detail: L("agent 报告用量后显示在这里。", "Shows once an agent reports its usage."))
                } else {
                    ForEach(snapshot.quota.prefix(3)) { line in QuotaRow(line: line, now: now) }
                    Spacer(minLength: 0)
                }
            }
        default:
            VStack(alignment: .leading, spacing: 4) {
                Header(title: WidgetKind.quota.title, symbol: "gauge.with.dots.needle.50percent", snapshot: snapshot, now: now)
                if let worst {
                    Text(Self.leftWords(worst)).font(.system(size: 34, weight: .semibold, design: .rounded))
                        .foregroundStyle(Self.tint(worst))
                    Text(L("\(worst.window) 剩余", "\(worst.window) left")).font(.system(size: 12)).foregroundStyle(MycoColor.muted)
                    Spacer(minLength: 0)
                    Text(worst.title).font(.system(size: 12, weight: .semibold)).foregroundStyle(MycoColor.fg).lineLimit(1)
                    Text(QuotaWords.resetIn(worst.resetsAt, now: now)).font(.system(size: 12)).foregroundStyle(MycoColor.fg2).lineLimit(1)
                } else {
                    Note(text: L("还没有额度数据", "No quota yet"), detail: nil)
                }
            }
            .frame(maxWidth: .infinity, maxHeight: .infinity, alignment: .topLeading)
        }
    }
}

struct QuotaRow: View {
    let line: WidgetSnapshot.QuotaLine
    let now: Date

    var body: some View {
        VStack(alignment: .leading, spacing: 3) {
            HStack(spacing: 4) {
                Text(line.title).font(.system(size: 13, weight: .semibold)).foregroundStyle(MycoColor.fg).lineLimit(1)
                Spacer(minLength: 4)
                Text("\(line.window) \(QuotaFace.leftWords(line))").font(.system(size: 12, weight: .semibold))
                    .foregroundStyle(QuotaFace.tint(line))
            }
            GeometryReader { box in
                ZStack(alignment: .leading) {
                    Capsule().fill(MycoColor.pill)
                    Capsule().fill(QuotaFace.tint(line)).frame(width: box.size.width * CGFloat(line.left) / 100)
                }
            }
            .frame(height: 4)
            Text(QuotaWords.resetIn(line.resetsAt, now: now)).font(.system(size: 11)).foregroundStyle(MycoColor.muted)
        }
    }
}
