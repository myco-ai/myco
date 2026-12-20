import SwiftUI
import WidgetKit
import MycoCore
import MycoUI

/// Every widget at every size, as the Home and Lock Screens would show it,
/// on one page of the app (`-myco-widgets`): to see and test them where the
/// system's widget gallery cannot be driven. Each case is a snapshot read
/// from the demo workspace.
public struct WidgetGallery: View {
    public struct Case: Identifiable, Sendable {
        public var id: String
        public var title: String
        public var snapshot: WidgetSnapshot

        public init(id: String, title: String, snapshot: WidgetSnapshot) {
            self.id = id
            self.title = title
            self.snapshot = snapshot
        }
    }

    let cases: [Case]
    let now: Date

    public init(cases: [Case], now: Date = Date()) {
        self.cases = cases
        self.now = now
    }

    /// The points each size takes on a 6.1" iPhone.
    static func size(_ family: WidgetFamily) -> CGSize {
        switch family {
        case .systemSmall: return CGSize(width: 158, height: 158)
        case .systemMedium: return CGSize(width: 338, height: 158)
        case .accessoryCircular: return CGSize(width: 72, height: 72)
        case .accessoryRectangular: return CGSize(width: 160, height: 72)
        case .accessoryInline: return CGSize(width: 240, height: 22)
        default: return CGSize(width: 338, height: 354)
        }
    }

    public var body: some View {
        ScrollView {
            VStack(alignment: .leading, spacing: 18) {
                ForEach(cases) { one in
                    VStack(alignment: .leading, spacing: 10) {
                        Text(one.title).font(.system(size: 15, weight: .semibold)).foregroundStyle(MycoColor.fg)
                        ForEach(WidgetKind.allCases, id: \.self) { kind in
                            Text(kind.title).font(.system(size: 12)).foregroundStyle(MycoColor.muted)
                            let home = kind.families.filter { !$0.isAccessory }
                            let lock = kind.families.filter(\.isAccessory)
                            // (one under another: a phone is narrower than a
                            // small and a medium widget side by side)
                            ForEach(home, id: \.self) { family in
                                HomeTile(kind: kind, snapshot: one.snapshot, family: family, now: now)
                            }
                            HStack(alignment: .center, spacing: 10) {
                                ForEach(lock.filter { $0 != .accessoryInline }, id: \.self) { family in
                                    LockTile(kind: kind, snapshot: one.snapshot, family: family, now: now)
                                }
                            }
                            if lock.contains(.accessoryInline) {
                                LockTile(kind: kind, snapshot: one.snapshot, family: .accessoryInline, now: now)
                            }
                        }
                    }
                    .accessibilityElement(children: .contain)
                    .accessibilityIdentifier("widgets." + one.id)
                }
            }
            .padding(16)
        }
        .background(MycoColor.bg)
    }
}

/// A Home Screen widget: a rounded card at the size the system gives it.
struct HomeTile: View {
    let kind: WidgetKind
    let snapshot: WidgetSnapshot
    let family: WidgetFamily
    let now: Date

    var body: some View {
        let size = WidgetGallery.size(family)
        MycoWidgetView(kind: kind, snapshot: snapshot, family: family, now: now)
            .padding(14)
            .frame(width: size.width, height: size.height)
            .background(MycoColor.card, in: RoundedRectangle(cornerRadius: 22, style: .continuous))
            .overlay(RoundedRectangle(cornerRadius: 22, style: .continuous).stroke(MycoColor.line))
    }
}

/// A Lock Screen widget: white on a dark wallpaper, as the system tints them.
struct LockTile: View {
    let kind: WidgetKind
    let snapshot: WidgetSnapshot
    let family: WidgetFamily
    let now: Date

    var body: some View {
        let size = WidgetGallery.size(family)
        MycoWidgetView(kind: kind, snapshot: snapshot, family: family, now: now)
            .foregroundStyle(.white)
            .frame(width: size.width, height: size.height)
            .background(family == .accessoryCircular ? Color.white.opacity(0.18) : .clear, in: Circle())
            .padding(6)
            .background(Color(white: 0.16), in: RoundedRectangle(cornerRadius: 12, style: .continuous))
            .environment(\.colorScheme, .dark)
    }
}
