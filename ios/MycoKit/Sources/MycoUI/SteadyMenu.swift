import SwiftUI

/// A menu drawn again only when `key` changes, not each time what is
/// around it is. A menu rebuilt while it is open can lose a tap on one of
/// its items, and its rows redraw often: a clock ticking in them, steps
/// arriving under a running task. Its actions are those of its last
/// drawing, so `key` holds everything they and its items depend on.
public struct SteadyMenu<Content: View, Label: View>: View, Equatable {
    let key: AnyHashable
    let primaryAction: (() -> Void)?
    let content: () -> Content
    let label: () -> Label

    public init(key: AnyHashable, primaryAction: (() -> Void)? = nil, @ViewBuilder content: @escaping () -> Content, @ViewBuilder label: @escaping () -> Label) {
        self.key = key
        self.primaryAction = primaryAction
        self.content = content
        self.label = label
    }

    nonisolated public static func == (a: Self, b: Self) -> Bool { a.key == b.key }

    public var body: some View {
        if let primaryAction {
            Menu(content: content, label: label, primaryAction: primaryAction)
        } else {
            Menu(content: content, label: label)
        }
    }
}
