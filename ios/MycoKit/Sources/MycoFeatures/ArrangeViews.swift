import SwiftUI
import MycoCore
import MycoUI

/// The ⇅ menu over a list of conversations: how to group it and in which
/// order, kept on this device (`MemberArrange`). The desktop's.
struct ArrangeMenu: View {
    @Binding var arrange: MemberArrange
    /// The groupings offered ("custom" only when the project has groups).
    let groups: [MemberArrange.Group]
    /// What "nothing picked" means here.
    let current: MemberArrange.Group
    let all: Bool

    var body: some View {
        Menu {
            Section(L("分组", "Group")) {
                Picker(L("分组", "Group"), selection: Binding(get: { current }, set: { set(group: $0) })) {
                    ForEach(groups, id: \.self) { Text(MemberArrange.groupWords($0)).tag($0) }
                }
            }
            Section(L("排序", "Order")) {
                Picker(L("排序", "Order"), selection: Binding(get: { arrange.sort }, set: { set(sort: $0) })) {
                    ForEach(MemberArrange.Sort.allCases, id: \.self) { Text(MemberArrange.sortWords($0)).tag($0) }
                }
            }
        } label: {
            Image(systemName: "arrow.up.arrow.down")
                .font(.footnote.weight(.semibold))
                .foregroundStyle(MycoColor.muted)
                .frame(minWidth: 28, minHeight: 28)
                .contentShape(Rectangle())
        }
        .accessibilityLabel(L("分组和排序", "Group and order"))
        .accessibilityIdentifier("members.arrange")
    }

    private func set(group: MemberArrange.Group) {
        arrange.group = group
        arrange.save(all: all)
    }

    private func set(sort: MemberArrange.Sort) {
        arrange.sort = sort
        arrange.save(all: all)
    }
}

/// A state's heading: its dot in its colour, its name, how many.
struct StateHeading: View {
    let state: StateGroup
    let count: Int

    var body: some View {
        HStack(spacing: 6) {
            StateDot(state: state)
            Text(state.words).font(.caption.weight(.semibold)).foregroundStyle(MycoColor.muted)
            Text("\(count)").font(.caption.monospacedDigit()).foregroundStyle(MycoColor.faint)
        }
        .accessibilityElement(children: .combine)
        .accessibilityIdentifier("members.state." + state.rawValue)
    }
}

/// Needs your input amber, working green, may be stuck red, queued the
/// accent, idle grey, offline a ring.
struct StateDot: View {
    let state: StateGroup

    var body: some View {
        Group {
            if state == .offline {
                Circle().stroke(MycoColor.faint, lineWidth: 1.5)
            } else {
                Circle().fill(color)
            }
        }
        .frame(width: 7, height: 7)
    }

    private var color: Color {
        switch state {
        case .asking: return MycoColor.amber
        case .working: return MycoColor.green
        case .stuck: return MycoColor.red
        case .queued: return MycoColor.accent
        case .idle, .offline: return MycoColor.faint
        }
    }
}
