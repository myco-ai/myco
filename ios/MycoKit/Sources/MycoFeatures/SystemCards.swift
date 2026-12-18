import SwiftUI
import MycoAPI
import MycoCore
import MycoUI

/// The workspace's own messages in a chat (a goal's rounds and its end, a
/// workflow's steps and its end), read as cards in the app's language
/// instead of the hub's text: a quiet grey head saying which goal or
/// workflow, then what matters; the instructions for the agent folded.
/// The desktop's `GoalMessages.tsx` and `WorkflowNote.tsx` (`.wfn`).
struct SystemCard<Content: View>: View {
    let head: String
    var symbol: String?
    var testID: String
    @ViewBuilder var content: Content

    var body: some View {
        VStack(alignment: .leading, spacing: 8) {
            HStack(spacing: 6) {
                if let symbol {
                    Image(systemName: symbol).font(.caption).foregroundStyle(MycoColor.muted)
                }
                Text(head).font(.caption).foregroundStyle(MycoColor.muted).lineLimit(1)
            }
            content
        }
        .padding(12)
        .frame(maxWidth: .infinity, alignment: .leading)
        .background(MycoColor.card, in: RoundedRectangle(cornerRadius: 12, style: .continuous))
        .overlay(RoundedRectangle(cornerRadius: 12, style: .continuous).stroke(MycoColor.line, lineWidth: 0.5))
        .accessibilityElement(children: .contain)
        .accessibilityIdentifier(testID)
    }
}

/// Label and value pairs, the empty ones left out.
private struct Facts: View {
    let rows: [(String, String)]

    var body: some View {
        let shown = rows.filter { !$0.1.isEmpty }
        if !shown.isEmpty {
            VStack(alignment: .leading, spacing: 6) {
                ForEach(Array(shown.enumerated()), id: \.offset) { _, row in
                    VStack(alignment: .leading, spacing: 2) {
                        Text(row.0).font(.caption).foregroundStyle(MycoColor.muted)
                        Text(row.1).font(.subheadline).foregroundStyle(MycoColor.fg2)
                            .fixedSize(horizontal: false, vertical: true)
                    }
                }
            }
        }
    }
}

/// A fold: a line that opens what is under it.
private struct Fold: View {
    let title: String
    var testID: String
    let text: String
    @State private var open = false

    var body: some View {
        VStack(alignment: .leading, spacing: 6) {
            Button {
                withAnimation(.snappy(duration: 0.2)) { open.toggle() }
            } label: {
                HStack(spacing: 4) {
                    Image(systemName: "chevron.down").font(.caption2.weight(.semibold))
                        .rotationEffect(.degrees(open ? 0 : -90))
                    Text(title).font(.footnote)
                }
                .foregroundStyle(MycoColor.muted)
            }
            .buttonStyle(.plain)
            .accessibilityIdentifier(testID)
            if open {
                // (as written: the hub's instructions, not Markdown)
                Text(text).font(.footnote).foregroundStyle(MycoColor.fg2)
                    .textSelection(.enabled)
                    .fixedSize(horizontal: false, vertical: true)
            }
        }
    }
}

/// A goal's round, sent to the agent in my name: what the goal is, what
/// done means, where the last round got to.
struct GoalTurnCard: View {
    let turn: SystemTexts.GoalTurn

    var body: some View {
        SystemCard(head: SystemTexts.goalHead(round: turn.round, max: turn.max, deadline: turn.deadline), symbol: "target", testID: "goal.turn") {
            Text(turn.objective).font(.subheadline.weight(.medium)).foregroundStyle(MycoColor.fg)
                .fixedSize(horizontal: false, vertical: true)
            Facts(rows: [
                (L("完成标准", "Done when"), turn.doneWhen),
                (L("上一轮", "Last round"), turn.previous),
                (L("下一步", "Next step"), turn.next),
            ])
            if !turn.rest.isEmpty {
                Fold(title: L("给 agent 的说明", "Instructions for the agent"), testID: "goal.turn.more", text: turn.rest)
            }
        }
    }
}

/// How a goal ended, or that it paused waiting for me.
struct GoalNoteCard: View {
    let note: SystemTexts.GoalNote

    var body: some View {
        let why = note.reason == "round_limit" || note.reason == note.progress ? "" : note.reason
        SystemCard(head: SystemTexts.goalHead(round: note.round, max: note.max), symbol: "target", testID: "goal.note") {
            (Text(SystemTexts.goalOutcome(note)).fontWeight(.semibold).foregroundColor(color)
             + Text(L("：\(note.objective)", ": \(note.objective)")).foregroundColor(MycoColor.fg))
                .font(.subheadline)
                .fixedSize(horizontal: false, vertical: true)
            Facts(rows: [
                (L("进展", "Progress"), note.progress),
                (L("下一步", "Next step"), note.next),
                (L("原因", "Why"), why.isEmpty ? "" : SystemTexts.goalOutcomeWords(why)),
                (L("在等", "Waiting"), note.waiting.isEmpty ? "" : SystemTexts.goalWaitingWords(note.waiting)),
            ])
            if note.state == "paused" {
                Text(L("请决定下一步怎么做，确认后再恢复目标。", "Decide how to go on, then resume the goal."))
                    .font(.footnote).foregroundStyle(MycoColor.amber)
                    .padding(.horizontal, 10).padding(.vertical, 6)
                    .frame(maxWidth: .infinity, alignment: .leading)
                    .background(MycoColor.amberSoft, in: RoundedRectangle(cornerRadius: 8, style: .continuous))
            }
        }
    }

    private var color: Color {
        switch note.state {
        case "achieved": return MycoColor.green
        case "paused": return MycoColor.amber
        default: return MycoColor.fg
        }
    }
}

/// A workflow step given to an agent: what it is to do; the workflow's own
/// instructions, its input and the result's shape folded.
struct WorkflowStepCard: View {
    let step: SystemTexts.WorkflowStep

    var body: some View {
        SystemCard(head: SystemTexts.workflowHead(step), testID: "workflow.step") {
            if !step.prompt.isEmpty {
                ReplyText(step.prompt).font(.subheadline)
            }
            if !step.rest.isEmpty {
                Fold(title: L("这一步的输入和交回格式", "Its input and what to hand back"), testID: "workflow.step.more", text: step.rest)
            }
        }
    }
}

/// A workflow run that ended: how, and each step's line, folded.
struct WorkflowNoteCard: View {
    let note: SystemTexts.WorkflowNote
    @Environment(Router.self) private var router
    @State private var open = false

    var body: some View {
        let bad = note.steps.filter(\.bad).count
        SystemCard(head: L("工作流 · \(note.name)", "Workflow · \(note.name)"), testID: "workflow.note") {
            (Text(L("「\(note.name)」", "“\(note.name)” ")).foregroundColor(MycoColor.fg)
             + Text(SystemTexts.workflowOutcome(note.status)).fontWeight(.semibold)
                .foregroundColor(note.status == .failed ? MycoColor.red : MycoColor.fg)
             + Text(note.why.isEmpty ? "" : L("：\(note.why)", ": \(note.why)")).foregroundColor(MycoColor.fg2))
                .font(.subheadline)
                .fixedSize(horizontal: false, vertical: true)
            if !note.steps.isEmpty {
                Button {
                    withAnimation(.snappy(duration: 0.2)) { open.toggle() }
                } label: {
                    HStack(spacing: 4) {
                        Image(systemName: "chevron.down").font(.caption2.weight(.semibold))
                            .rotationEffect(.degrees(open ? 0 : -90))
                        Text(L("\(note.steps.count) 步", note.steps.count == 1 ? "1 step" : "\(note.steps.count) steps"))
                        if bad > 0 {
                            Text(L(" · \(bad) 步没顺利完成", " · \(bad) did not go well")).foregroundStyle(MycoColor.red)
                        }
                    }
                    .font(.footnote)
                    .foregroundStyle(MycoColor.muted)
                }
                .buttonStyle(.plain)
                .accessibilityIdentifier("workflow.note.steps")
                if open {
                    VStack(alignment: .leading, spacing: 6) {
                        ForEach(Array(note.steps.enumerated()), id: \.offset) { _, step in
                            VStack(alignment: .leading, spacing: 2) {
                                Text("\(step.label) · \(step.target)").font(.caption).foregroundStyle(MycoColor.muted)
                                Text(step.line).font(.footnote).foregroundStyle(step.bad ? MycoColor.red : MycoColor.fg2)
                                    .fixedSize(horizontal: false, vertical: true)
                            }
                        }
                    }
                }
            }
            Button {
                router.push(.workflowRun(note.runID))
            } label: {
                HStack(spacing: 2) {
                    Text(L("打开这次运行", "Open the run"))
                    Image(systemName: "chevron.right").font(.caption2.weight(.semibold))
                }
                .font(.footnote.weight(.medium))
                .foregroundStyle(MycoColor.fg2)
            }
            .buttonStyle(.plain)
            .accessibilityIdentifier("workflow.note.open")
        }
    }
}

/// The card for a message of the workspace's own, when it is one.
struct SystemMessageCard: View {
    let text: String

    static func isOne(_ text: String) -> Bool {
        SystemTexts.goalTurn(text) != nil || SystemTexts.goalNote(text) != nil
            || SystemTexts.workflowStep(text) != nil || SystemTexts.workflowNote(text) != nil
    }

    var body: some View {
        if let turn = SystemTexts.goalTurn(text) {
            GoalTurnCard(turn: turn)
        } else if let note = SystemTexts.goalNote(text) {
            GoalNoteCard(note: note)
        } else if let step = SystemTexts.workflowStep(text) {
            WorkflowStepCard(step: step)
        } else if let note = SystemTexts.workflowNote(text) {
            WorkflowNoteCard(note: note)
        }
    }
}

/// A task a wakeup delivered: which wakeup and why it went off, what it
/// was set to say, when it went off; the hub's footer for the agent
/// folded. The desktop's `WakeTaskCard` (`Wakes.tsx`).
struct WakeTaskCard: View {
    let wake: SystemTexts.WakeTask
    /// Opens the agent's wakeups.
    var manage: (() -> Void)?

    var body: some View {
        SystemCard(head: SystemTexts.wakeHead(wake), symbol: "clock", testID: "wake.task") {
            if wake.unchanged || wake.note.isEmpty {
                Text(L("内容和上次一样。", "Same instructions as last time."))
                    .font(.subheadline).foregroundStyle(MycoColor.fg2)
                    .accessibilityIdentifier("wake.task.unchanged")
            } else {
                ReplyText(wake.note).font(.subheadline)
            }
            let when = [SystemTexts.wakeTriggered(wake), wake.next.map { L("下次 \(Self.time($0))", "Next \(Self.time($0))") }]
                .compactMap { $0 }.joined(separator: " · ")
            if !when.isEmpty {
                Text(when).font(.caption).foregroundStyle(MycoColor.muted)
            }
            if let check = wake.lastCheck {
                Text(L("上次检查：\(check)", "Last check: \(check)")).font(.caption).foregroundStyle(MycoColor.muted)
                    .fixedSize(horizontal: false, vertical: true)
            }
            Fold(title: L("给 agent 的说明", "Instructions for the agent"), testID: "wake.task.more", text: wake.footer)
            if let manage {
                Button(action: manage) {
                    HStack(spacing: 2) {
                        Text(L("管理", "Manage"))
                        Image(systemName: "chevron.right").font(.caption2.weight(.semibold))
                    }
                    .font(.footnote.weight(.medium))
                    .foregroundStyle(MycoColor.fg2)
                }
                .buttonStyle(.plain)
                .accessibilityIdentifier("wake.task.manage")
            }
        }
    }

    private static func time(_ date: Date) -> String {
        let locale = Locale(identifier: AppLanguage.current == .zh ? "zh-Hans" : "en")
        return date.formatted(.dateTime.month(.abbreviated).day().hour(.twoDigits(amPM: .omitted)).minute().locale(locale))
    }
}

/// A task one of my automations sent in my name: which automation and
/// when it sends, what it says, and a way to it. The desktop's
/// `AutomationTaskCard` (`Wakes.tsx`).
struct AutomationTaskCard: View {
    let id: String
    let text: String
    @Environment(WorkspaceSession.self) private var session
    @Environment(Router.self) private var router

    var body: some View {
        let automation = session.automations.list?.first { $0.id == id }
        let head = [L("自动化", "Automation"), automation?.name ?? "", automation.map(AutomationWords.when) ?? ""]
            .filter { !$0.isEmpty }.joined(separator: " · ")
        SystemCard(head: head, symbol: "bolt", testID: "automation.task") {
            ReplyText(text).font(.subheadline)
            if automation != nil {
                Button {
                    router.push(.automations)
                } label: {
                    HStack(spacing: 2) {
                        Text(L("打开", "Open"))
                        Image(systemName: "chevron.right").font(.caption2.weight(.semibold))
                    }
                    .font(.footnote.weight(.medium))
                    .foregroundStyle(MycoColor.fg2)
                }
                .buttonStyle(.plain)
                .accessibilityIdentifier("automation.task.open")
            }
        }
        // Its name comes from the list of automations, read once if no page read it yet.
        .task {
            if session.automations.list == nil { await session.automations.load() }
        }
    }
}
