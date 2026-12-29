import SwiftUI
import MycoAPI
import MycoCore
import MycoUI

/// 推进中 (`myco track`): above the chat, one line: how many things the agent
/// pushes forward and where each stands, what waits for my OK in amber. A
/// tap opens them: each one's steps, and where my OK is needed, 通过 and
/// 要改. Steps that go on at the same time stand in one frame. One that
/// ended stays a day, or until closed; one still going can be put away
/// (it carries on, and is back when it needs my OK). The desktop app's bar.
struct TrackBar: View {
    let model: TracksModel
    let project: String?
    /// I may stop them (the agent is mine, or I run the workspace).
    let mayEnd: Bool
    let name: (String) -> String
    /// A message it points at: shown in the chat.
    let jump: (String) -> Void

    @State private var open = false
    @State private var closing: Track?

    var body: some View {
        let rows = model.rows(project: project)
        if !rows.isEmpty {
            let going = rows.filter(\.isActive)
            let waits = going.contains(where: model.yours)
            HStack(spacing: 4) {
                Button {
                    open = true
                } label: {
                    // (one line: the chat keeps the room)
                    HStack(spacing: 8) {
                        Image(systemName: "point.topleft.down.curvedto.point.bottomright.up").font(.subheadline)
                            .foregroundStyle(waits ? MycoColor.amber : MycoColor.accent)
                        (Text(going.isEmpty ? L("都做完了", "All finished") : L("推进中 \(going.count) 件", "\(going.count) in progress"))
                            .font(.subheadline.weight(.medium)).foregroundStyle(MycoColor.fg)
                            + Text("  " + (going.isEmpty ? rows : going).map { "\($0.title) · \(TrackRules.whereItStands($0, me: model.me, name: name))" }
                                .joined(separator: L("；", "; ")))
                            .font(.footnote).foregroundStyle(waits ? MycoColor.amber : MycoColor.muted))
                            .lineLimit(1)
                            .frame(maxWidth: .infinity, alignment: .leading)
                        Image(systemName: "chevron.right").font(.caption.weight(.semibold)).foregroundStyle(MycoColor.faint)
                    }
                    .frame(minHeight: 44)
                    .contentShape(Rectangle())
                }
                .buttonStyle(.plain)
                .accessibilityElement(children: .combine)
                .accessibilityHint(L("看每件事到哪了", "See where each stands"))
                .accessibilityIdentifier("tracks.bar")
                if going.isEmpty || rows.count == 1 {
                    Button {
                        if going.isEmpty { model.hide(rows.map(\.id)) } else { close(rows[0]) }
                    } label: {
                        Image(systemName: "xmark").font(.footnote.weight(.semibold)).foregroundStyle(MycoColor.muted)
                            .frame(width: 36, height: 36).contentShape(Rectangle())
                    }
                    .buttonStyle(.plain)
                    .accessibilityLabel(going.isEmpty ? L("收走", "Put away") : L("关掉", "Close"))
                    .accessibilityIdentifier("tracks.close")
                }
            }
            .padding(.horizontal, Space.page)
            .background(MycoColor.card)
            .overlay(alignment: .bottom) { Rectangle().fill(MycoColor.line).frame(height: 0.5) }
            .sheet(isPresented: $open) {
                TrackSheet(model: model, project: project, mayEnd: mayEnd, name: name, jump: { id in
                    open = false
                    jump(id)
                })
            }
            .trackClosing($closing, model: model, name: name)
        }
    }

    /// × on one: one that ended goes; one still going, I say which I mean
    /// (when it is not mine to stop, it can only be put away).
    private func close(_ t: Track) {
        if !t.isActive { model.hide([t.id]) } else if mayEnd { closing = t } else { model.putAway(t) }
    }
}

private extension View {
    /// Put away, or stopped? (for one still going)
    func trackClosing(_ closing: SwiftUI.Binding<Track?>, model: TracksModel, name: @escaping (String) -> String) -> some View {
        let t = closing.wrappedValue
        return confirmationDialog(
            L("关掉「\(t?.title ?? "")」？", "Close “\(t?.title ?? "")”?"),
            isPresented: SwiftUI.Binding(get: { closing.wrappedValue != nil }, set: { if !$0 { closing.wrappedValue = nil } }),
            titleVisibility: .visible, presenting: t
        ) { t in
            Button(L("只收走", "Put away")) { model.putAway(t) }
                .accessibilityIdentifier("track.putAway")
            Button(L("不推进了", "Stop this"), role: .destructive) { Task { await model.drop(t) } }
                .accessibilityIdentifier("track.stop.confirm")
            Button(L("取消", "Cancel"), role: .cancel) {}
        } message: { t in
            Text(L("只收走：\(name(t.agent)) 照常推进，下次要你审批时再出现。\n不推进了：给它发一条消息，做到哪算哪。",
                   "Put away: \(name(t.agent)) carries on, and this shows again the next time it needs your OK.\nStop this: it gets a message, and what is done stays done."))
        }
    }
}

/// Each one it pushes forward: a row (its steps as dots, where it stands,
/// since when), and under the one picked its steps and what I can do.
struct TrackSheet: View {
    let model: TracksModel
    let project: String?
    let mayEnd: Bool
    let name: (String) -> String
    let jump: (String) -> Void

    @Environment(\.dismiss) private var dismiss
    /// Which one's steps are open: "" none, nil not chosen yet (the one
    /// that waits for me, or the only one).
    @State private var picked: String?
    @State private var closing: Track?
    @State private var detent: PresentationDetent = .medium

    var body: some View {
        NavigationStack {
            TimelineView(.periodic(from: .now, by: 30)) { context in
                let rows = model.rows(project: project, now: context.date)
                let away = model.putAway(project: project, now: context.date)
                let chosen = picked ?? ((rows.count == 1 || rows.first.map(model.yours) == true) ? rows.first?.id ?? "" : "")
                ScrollView {
                    VStack(alignment: .leading, spacing: 12) {
                        ForEach(rows) { t in
                            VStack(alignment: .leading, spacing: 0) {
                                row(t, open: chosen == t.id, now: context.date)
                                if chosen == t.id {
                                    Divider().overlay(MycoColor.line)
                                    TrackFlow(model: model, track: t, mayEnd: mayEnd, name: name, now: context.date, jump: jump,
                                              writing: { detent = .large })
                                }
                            }
                            .background(MycoColor.card, in: RoundedRectangle(cornerRadius: 12, style: .continuous))
                            .overlay(RoundedRectangle(cornerRadius: 12, style: .continuous)
                                .stroke(model.yours(t) ? MycoColor.amber.opacity(0.5) : MycoColor.line, lineWidth: 0.5))
                        }
                        if !away.isEmpty {
                            HStack {
                                Text(L("收走了 \(away.count) 件，还在推进", "\(away.count) put away, still going"))
                                    .font(.footnote).foregroundStyle(MycoColor.muted)
                                Spacer()
                                Button(L("放回来", "Put back")) { model.putBack(away) }
                                    .font(.footnote.weight(.medium))
                                    .accessibilityIdentifier("track.putBack")
                            }
                            .padding(.horizontal, 4)
                        }
                        if rows.isEmpty && away.isEmpty {
                            Text(L("没有在推进的事了。", "Nothing in progress."))
                                .font(.subheadline).foregroundStyle(MycoColor.muted)
                                .frame(maxWidth: .infinity).padding(.top, 40)
                        }
                    }
                    .padding(Space.page)
                }
                .background(MycoColor.bg)
            }
            // (chosen when it opens: approving one does not fold it away)
            .onAppear {
                guard picked == nil else { return }
                let rows = model.rows(project: project)
                picked = (rows.count == 1 || rows.first.map(model.yours) == true) ? rows.first?.id ?? "" : ""
            }
            .navigationTitle(L("推进中", "In progress"))
            .navigationBarTitleDisplayMode(.inline)
            .toolbar {
                ToolbarItem(placement: .topBarTrailing) {
                    Button(L("完成", "Done")) { dismiss() }
                }
            }
            .trackClosing($closing, model: model, name: name)
        }
        // (full height while what to change is written: the keyboard
        // leaves it in sight)
        .presentationDetents([.medium, .large], selection: $detent)
        .accessibilityIdentifier("tracks.sheet")
    }

    private func row(_ t: Track, open: Bool, now: Date) -> some View {
        HStack(alignment: .top, spacing: 8) {
            Button {
                withAnimation(.easeOut(duration: 0.18)) { picked = open ? "" : t.id }
            } label: {
                VStack(alignment: .leading, spacing: 6) {
                    HStack(alignment: .firstTextBaseline, spacing: 8) {
                        Text(t.title).font(.subheadline.weight(.semibold)).foregroundStyle(t.isActive ? MycoColor.fg : MycoColor.muted)
                            .lineLimit(open ? nil : 1)
                        Spacer(minLength: 4)
                        Text(TrackRules.since(TrackRules.stands(t, me: model.me), now: now)).font(.caption.monospacedDigit()).foregroundStyle(MycoColor.faint)
                    }
                    TrackDots(track: t, me: model.me)
                    Text(TrackRules.whereItStands(t, me: model.me, name: name)).font(.footnote)
                        .foregroundStyle(model.yours(t) ? MycoColor.amber : MycoColor.fg2)
                        .fixedSize(horizontal: false, vertical: true)
                    if let note = TrackRules.note(t) {
                        Text(note).font(.caption).foregroundStyle(MycoColor.muted)
                    }
                }
                .frame(maxWidth: .infinity, alignment: .leading)
                .contentShape(Rectangle())
            }
            .buttonStyle(.plain)
            .accessibilityElement(children: .combine)
            .accessibilityAddTraits(open ? .isSelected : [])
            .accessibilityIdentifier("track.row")
            Menu {
                if t.isActive {
                    Button(L("只收走", "Put away"), systemImage: "tray.and.arrow.down") { model.putAway(t) }
                        .accessibilityIdentifier("track.putAway")
                    if mayEnd {
                        Button(L("不推进了", "Stop this"), systemImage: "stop", role: .destructive) { closing = t }
                            .accessibilityIdentifier("track.stop")
                    }
                } else {
                    Button(L("收走", "Put away"), systemImage: "xmark") { model.hide([t.id]) }
                        .accessibilityIdentifier("track.hide")
                }
            } label: {
                Image(systemName: "ellipsis").font(.subheadline).foregroundStyle(MycoColor.muted).frame(width: 36, height: 30)
            }
            .accessibilityLabel(L("更多", "More"))
            .accessibilityIdentifier("track.more")
        }
        .padding(12)
    }
}

/// A track's steps as dots: done, in hand (mine in amber), still to do;
/// those that go on together one above the other. Many steps (30 at most):
/// each gets narrower, so that they stay within the row.
struct TrackDots: View {
    let track: Track
    let me: String

    var body: some View {
        let mine = Set(TrackRules.mine(track, me: me).map(\.id))
        let groups = TrackRules.groups(track.steps)
        HStack(alignment: .center, spacing: groups.count > 12 ? 2 : 4) {
            ForEach(groups, id: \.first?.id) { group in
                VStack(spacing: 2) {
                    ForEach(group) { s in dot(s, mine: mine.contains(s.id)) }
                }
            }
        }
        .accessibilityElement()
        .accessibilityLabel(L("\(track.steps.filter(\.isOver).count)/\(track.steps.count) 步", "\(track.steps.filter(\.isOver).count) of \(track.steps.count) steps"))
    }

    private func dot(_ s: TrackStep, mine: Bool) -> some View {
        let fill: Color = switch s.state {
        case "done": MycoColor.green
        case "skipped": MycoColor.faint
        case "doing": mine ? MycoColor.amber : MycoColor.accent
        default: .clear
        }
        return Capsule().fill(fill)
            .overlay(Capsule().stroke(s.state == "todo" ? MycoColor.faint : .clear, lineWidth: 1))
            .frame(minWidth: 2, maxWidth: 14).frame(height: 5)
    }
}

/// One's steps in order, and under them the one picked (by default the one
/// that waits for me, or else the one in hand): what it says, what to look
/// at, and where my OK is needed, 通过 and 要改.
struct TrackFlow: View {
    let model: TracksModel
    let track: Track
    let mayEnd: Bool
    let name: (String) -> String
    let now: Date
    let jump: (String) -> Void
    /// What to change is being written.
    var writing: () -> Void = {}

    @Environment(\.openURL) private var openURL
    @State private var picked = ""
    /// What to change, written for one version of one step.
    @State private var draft = (of: "", open: false, text: "")
    @State private var ending = false

    var body: some View {
        let t = track
        let current = TrackRules.inHand(t)
        let step = t.steps.first(where: { $0.id == picked }) ?? current.first(where: yours) ?? current.first ?? t.steps.last
        VStack(alignment: .leading, spacing: 10) {
            VStack(alignment: .leading, spacing: 2) {
                ForEach(TrackRules.groups(t.steps), id: \.first?.id) { group in
                    if group.count == 1, let s = group.first {
                        stepRow(s, picked: s.id == step?.id)
                    } else {
                        VStack(alignment: .leading, spacing: 2) {
                            Text(L("同时进行 \(group.filter(\.isOver).count)/\(group.count)", "At the same time \(group.filter(\.isOver).count)/\(group.count)"))
                                .font(.caption2.weight(.medium)).foregroundStyle(MycoColor.muted).padding(.leading, 8).padding(.top, 4)
                            ForEach(group) { s in stepRow(s, picked: s.id == step?.id) }
                        }
                        .background(MycoColor.pill.opacity(0.6), in: RoundedRectangle(cornerRadius: 8, style: .continuous))
                    }
                }
            }
            if let step, yours(step) || step.note != nil || step.link != nil || step.returned != nil {
                panel(step, several: current.count > 1)
            }
            if let failure = model.failure {
                FailureLine(failure: failure, id: "track.failure")
            }
            if mayEnd && t.isActive {
                Button(L("不推进了", "Stop this")) { ending = true }
                    .font(.footnote).foregroundStyle(MycoColor.red)
                    .frame(minHeight: 32)
                    .accessibilityIdentifier("track.stop")
            }
        }
        .padding(12)
        .onChange(of: current.map { TrackRules.version($0) + ($0.returned == nil ? "" : "r") }) {
            // It moved on: back to the step in hand, unless the one looked
            // at still waits for me.
            if let s = t.steps.first(where: { $0.id == picked }), yours(s) { return }
            picked = ""
        }
        .confirmationDialog(L("不推进这件事了？", "Stop pushing this forward?"), isPresented: $ending, titleVisibility: .visible) {
            Button(L("不推进了", "Stop this"), role: .destructive) { Task { await model.drop(t) } }
                .accessibilityIdentifier("track.stop.confirm")
        } message: {
            Text(L("「\(t.title)」从这里收走，\(name(t.agent)) 会收到一条消息，做到哪算哪。",
                   "“\(t.title)” goes away here, and \(name(t.agent)) gets a message. What is done stays done."))
        }
    }

    private func yours(_ s: TrackStep) -> Bool { TrackRules.waitsFor(track, s) == model.me && !model.me.isEmpty }

    private func stepRow(_ s: TrackStep, picked isPicked: Bool) -> some View {
        Button {
            picked = s.id
        } label: {
            HStack(alignment: .firstTextBaseline, spacing: 10) {
                mark(s).frame(width: 16)
                VStack(alignment: .leading, spacing: 1) {
                    Text(s.title).font(.subheadline.weight(s.state == "doing" ? .semibold : .regular))
                        .foregroundStyle(s.isOver ? MycoColor.muted : MycoColor.fg)
                    Text(TrackRules.small(s, of: track, me: model.me, name: name, now: now)).font(.caption)
                        .foregroundStyle(yours(s) ? MycoColor.amber : MycoColor.muted)
                }
                Spacer(minLength: 0)
            }
            .padding(.vertical, 6).padding(.horizontal, 8)
            .background(isPicked ? MycoColor.pill : .clear, in: RoundedRectangle(cornerRadius: 8, style: .continuous))
            .contentShape(Rectangle())
        }
        .buttonStyle(.plain)
        .accessibilityElement(children: .combine)
        .accessibilityAddTraits(isPicked ? .isSelected : [])
        .accessibilityIdentifier("track.step")
    }

    @ViewBuilder private func mark(_ s: TrackStep) -> some View {
        switch s.state {
        case "done": Image(systemName: "checkmark.circle.fill").font(.footnote).foregroundStyle(MycoColor.green)
        case "skipped": Image(systemName: "minus.circle").font(.footnote).foregroundStyle(MycoColor.faint)
        case "doing": Image(systemName: "circle.inset.filled").font(.footnote).foregroundStyle(yours(s) ? MycoColor.amber : MycoColor.accent)
        default: Image(systemName: "circle").font(.footnote).foregroundStyle(MycoColor.faint)
        }
    }

    @ViewBuilder private func panel(_ step: TrackStep, several: Bool) -> some View {
        let asks = yours(step)
        let version = TrackRules.version(step)
        let written = draft.of == version
        let changing = written && draft.open
        let busy = model.busy != nil
        VStack(alignment: .leading, spacing: 8) {
            if several { Text(step.title).font(.footnote.weight(.semibold)).foregroundStyle(MycoColor.fg) }
            if let back = step.returned {
                Text(L("\(name(back.by))要改：\(back.note)", "\(name(back.by)) wants changes: \(back.note)"))
                    .font(.footnote).italic().foregroundStyle(MycoColor.fg2)
            }
            let words = step.note ?? (step.returned == nil && asks ? L("看过没问题就通过，要改就写一句改什么。", "Approve it if it looks right, or say what to change.") : nil)
            if let words, !words.isEmpty {
                Text(words).font(.footnote).foregroundStyle(MycoColor.fg2).fixedSize(horizontal: false, vertical: true)
            }
            HStack(spacing: 8) {
                if let link = step.link, !link.isEmpty {
                    Button {
                        if link.hasPrefix("msg_") { jump(link) } else if let url = URL(string: link) { openURL(url) }
                    } label: {
                        Label(L("看内容", "Look at it"), systemImage: "arrow.up.right.square")
                    }
                    .buttonStyle(.bordered).controlSize(.small)
                    .accessibilityIdentifier("track.link")
                }
                Spacer(minLength: 0)
                if asks && !changing {
                    Button(L("要改", "Ask for changes")) {
                        draft = (version, true, written ? draft.text : "")
                        writing()
                    }
                        .buttonStyle(.bordered).controlSize(.small).disabled(busy)
                        .accessibilityIdentifier("track.change")
                    Button {
                        Task { if await model.approve(step, of: track) { draft = ("", false, "") } }
                    } label: {
                        HStack(spacing: 4) {
                            if model.busy == "ok:\(step.id)" { ProgressView().controlSize(.mini) }
                            Text(L("通过", "Approve"))
                        }
                    }
                    .buttonStyle(.borderedProminent).controlSize(.small).disabled(busy)
                    .accessibilityIdentifier("track.approve")
                }
            }
            if asks && changing {
                TextField(L("改什么", "What to change"), text: SwiftUI.Binding(get: { draft.text }, set: { draft = (version, true, String($0.prefix(500))) }), axis: .vertical)
                    .textFieldStyle(.roundedBorder).font(.footnote).lineLimit(1...4)
                    .accessibilityIdentifier("track.change.note")
                HStack(spacing: 8) {
                    Spacer(minLength: 0)
                    Button(L("取消", "Cancel")) { draft = (version, false, draft.text) }
                        .buttonStyle(.bordered).controlSize(.small).disabled(busy)
                    Button {
                        Task { if await model.sendBack(step, of: track, note: draft.text) { draft = ("", false, "") } }
                    } label: {
                        HStack(spacing: 4) {
                            if model.busy == "no:\(step.id)" { ProgressView().controlSize(.mini) }
                            Text(L("发给它", "Send"))
                        }
                    }
                    .buttonStyle(.borderedProminent).controlSize(.small)
                    .disabled(busy || draft.text.trimmingCharacters(in: .whitespacesAndNewlines).isEmpty)
                    .accessibilityIdentifier("track.change.send")
                }
            }
        }
        .padding(10)
        .background(asks ? MycoColor.amberSoft : MycoColor.pill, in: RoundedRectangle(cornerRadius: 10, style: .continuous))
        .accessibilityElement(children: .contain)
        .accessibilityIdentifier("track.panel")
    }
}
