import MycoAPI
import MycoCore
import MycoUI
import SwiftUI

/// An agent's question to me (`myco message ask`), in its conversation:
/// the question and its choices in a box. While it waits for me a choice
/// answers it (as typing the answer below would).
struct QuestionBox: View {
    let text: String
    let at: Date
    let live: Bool
    /// A choice goes as a new message: nothing waits on it any more (true),
    /// or it was asked on the agent's own wakeup (false).
    var late: Bool? = nil
    /// What I chose, sent as a new message.
    var answeredLate: String? = nil
    /// A choice of it is on its way: no second one meanwhile.
    var sending = false
    let answer: (String) -> Void

    /// A choice of one nothing waits on, to send once said so (a tap while
    /// scrolling past an old question sends nothing).
    @State private var confirming: String?

    /// The question on one line, as a late answer quotes it.
    static func quoted(_ text: String) -> String {
        let line = AskText.parse(text).question.replacingOccurrences(of: "\\s+", with: " ", options: .regularExpression)
            .trimmingCharacters(in: .whitespaces)
        return line.count > 160 ? String(line.prefix(160)) + "…" : line
    }

    var body: some View {
        let ask = AskText.parse(text)
        let choosing = (live || late != nil) && answeredLate == nil
        AskBox(title: choosing && late != true ? L("需要你决定", "Needs your decision") : L("问过你", "Asked you"), time: at, live: choosing) {
            Text(ask.question.isEmpty ? text : ask.question)
                .font(.subheadline).foregroundStyle(MycoColor.fg)
                .fixedSize(horizontal: false, vertical: true)
                .textSelection(.enabled)
            if !ask.options.isEmpty {
                // (each choice a full-width row at least 44 points high,
                // the size of a finger)
                VStack(alignment: .leading, spacing: 8) {
                    ForEach(Array(ask.options.enumerated()), id: \.offset) { index, option in
                        let chosen = answeredLate == option.label
                        Button {
                            if late == true { confirming = option.label } else { answer(option.label) }
                        } label: {
                            HStack(alignment: .firstTextBaseline, spacing: 10) {
                                Text("\(index + 1)").font(.footnote.monospacedDigit()).foregroundStyle(MycoColor.muted)
                                VStack(alignment: .leading, spacing: 2) {
                                    Text(option.label).font(.subheadline.weight(.medium)).foregroundStyle(choosing || chosen ? MycoColor.fg : MycoColor.muted)
                                    if !option.detail.isEmpty {
                                        Text(option.detail).font(.footnote).foregroundStyle(MycoColor.muted)
                                    }
                                }
                                .multilineTextAlignment(.leading)
                                Spacer(minLength: 0)
                                if chosen {
                                    Image(systemName: "checkmark").font(.footnote.weight(.semibold)).foregroundStyle(MycoColor.accent)
                                }
                            }
                            .padding(.vertical, 12).padding(.horizontal, 12)
                            .frame(minHeight: 44)
                            .background(MycoColor.pill, in: RoundedRectangle(cornerRadius: 8, style: .continuous))
                            .contentShape(Rectangle())
                        }
                        .buttonStyle(.plain)
                        .disabled(!choosing || sending)
                        .accessibilityAddTraits(chosen ? .isSelected : [])
                        .accessibilityIdentifier("ask.option")
                    }
                }
            }
            if let answeredLate {
                Text(L("你选了「\(answeredLate)」，作为新消息发给了它。", "You chose “\(answeredLate)”, sent as a new message."))
                    .font(.caption).foregroundStyle(MycoColor.muted)
                    .accessibilityIdentifier("ask.lateSent")
            } else if let late, !ask.options.isEmpty {
                Text(late ? L("它已经没在等这个回答了。现在选，会作为新消息发给它。", "It is no longer waiting on this. Choosing now sends it as a new message.")
                     : L("选一个，会作为新消息发给它。", "Choosing one sends it as a new message."))
                    .font(.caption).foregroundStyle(MycoColor.muted)
                    .accessibilityIdentifier("ask.late")
            } else if live {
                Text(L("也可以在下面直接回答。", "Or answer in words below."))
                    .font(.caption).foregroundStyle(MycoColor.muted)
            }
        }
        .accessibilityElement(children: .contain)
        .accessibilityIdentifier("ask")
        .confirmationDialog(
            L("把「\(confirming ?? "")」作为新消息发给它？", "Send “\(confirming ?? "")” as a new message?"),
            isPresented: SwiftUI.Binding(get: { confirming != nil }, set: { if !$0 { confirming = nil } }),
            titleVisibility: .visible, presenting: confirming
        ) { label in
            Button(L("发送", "Send")) { answer(label) }
                .accessibilityIdentifier("ask.late.send")
            Button(L("取消", "Cancel"), role: .cancel) {}
        } message: { _ in
            Text(L("它已经没在等这个回答了，会注明回答的是哪个问题。", "It is no longer waiting on this; the message says which question it answers."))
        }
    }
}

/// The secret requests and command approvals of an agent (nil: everyone's),
/// as boxes like its questions: waiting ones to act on, settled ones as a
/// receipt in their place. Asked again now and then while it is shown.
struct SecretBoxes: View {
    let agent: String?
    @Environment(WorkspaceSession.self) private var session

    var body: some View {
        let model = session.superagent
        let list = model.secretApprovals(of: agent)
        VStack(alignment: .leading, spacing: Space.l) {
            ForEach(list) { approval in
                let who = session.displayName(of: approval.agent)
                if case .done(let receipt) = model.secretBoxes[approval.id] {
                    AskReceipt(receipt.words, time: receipt.at, allowed: receipt.allowed)
                } else if approval.kind == "secret_request" {
                    SecretRequestBox(model: model, approval: approval, who: who)
                } else {
                    SecretCommandBox(model: model, approval: approval, who: who)
                }
            }
        }
        .padding(.top, list.isEmpty || agent == nil ? 0 : Space.l)
        .task(id: agent) {
            // (in a conversation: a new request shows without waiting for
            // the app's own minute)
            guard agent != nil else { return }
            while !Task.isCancelled {
                try? await Task.sleep(for: .seconds(30))
                await model.load()
            }
        }
    }
}

/// While a box goes: a turn and words, or why it did not go.
private struct SecretBoxState: View {
    let state: SecretBox?

    var body: some View {
        switch state {
        case .sending(let words):
            HStack(spacing: 6) {
                ProgressView().controlSize(.small)
                Text(words).font(.footnote).foregroundStyle(MycoColor.fg2)
            }
            .accessibilityElement(children: .combine)
            .accessibilityIdentifier("secret.state")
        case .checking:
            HStack(spacing: 6) {
                ProgressView().controlSize(.small)
                Text(L("正在核对", "Checking")).font(.footnote).foregroundStyle(MycoColor.fg2)
            }
            .accessibilityElement(children: .combine)
            .accessibilityIdentifier("secret.checking")
        case .failed(let failure):
            FailureLine(failure: failure)
        case .done, nil:
            EmptyView()
        }
    }
}

extension SecretBox {
    /// This box is going: it takes nothing more until it is answered.
    var locked: Bool {
        switch self {
        case .sending, .checking, .done: return true
        case .failed: return false
        }
    }
}

/// An agent asks me for a secret's value (`myco secret request`): who asks,
/// the secret's name, why, the commands it may be used with (fewer can be
/// kept) and the computer it goes to, then the value and 保存 / 拒绝. What
/// I type stays in this box: the field is emptied before it is sent, the
/// value sealed here for the agent's receiving key and only the sealed form
/// leaves the phone. It is never put in a draft, and not put back after a
/// failure.
struct SecretRequestBox: View {
    let model: SuperagentModel
    let approval: Approval
    let who: String
    @Environment(WorkspaceSession.self) private var session
    @State private var value = ""
    @State private var kept: Set<String>?
    @FocusState private var typing: Bool

    private var asked: [String] { SecretEntry.asked(approval) }
    private var keeping: Set<String> { kept ?? Set(asked) }
    private var name: String { approval.secret?.name ?? "" }
    private var state: SecretBox? { model.secretBoxes[approval.id] }
    /// The computer the agent is on (nil: a session in the cloud, or not known).
    private var computer: String? {
        guard let id = session.agent(approval.agent)?.machineId else { return nil }
        return session.machines.first { $0.id == id }?.name
    }

    var body: some View {
        let locked = state?.locked ?? false
        AskBox(title: L("需要你填入密钥", "Needs a secret from you"), time: approval.createdAt, live: true) {
            VStack(alignment: .leading, spacing: 8) {
                Text(L("\(who) 请求使用密钥", "\(who) asks for a secret")).font(.footnote).foregroundStyle(MycoColor.fg2)
                Text(name).font(.body.monospaced().weight(.semibold)).foregroundStyle(MycoColor.fg)
                    .textSelection(.enabled)
                    .accessibilityIdentifier("secret.name")
                if let reason = approval.reason, !reason.isEmpty {
                    Text(reason).font(.subheadline).foregroundStyle(MycoColor.fg).fixedSize(horizontal: false, vertical: true)
                        .accessibilityIdentifier("secret.reason")
                }
                commands
                row(L("目标电脑", "Goes to"), computer ?? L("\(who) 所在的电脑", "\(who)'s computer"), id: "secret.computer")
                SecureField(L("粘贴或输入密钥的值", "Paste or type the value"), text: $value)
                    .textInputAutocapitalization(.never)
                    .autocorrectionDisabled()
                    .privacySensitive()
                    .focused($typing)
                    .submitLabel(.done)
                    .font(.body.monospaced())
                    .padding(.horizontal, 10).padding(.vertical, 8)
                    .background(MycoColor.bg, in: RoundedRectangle(cornerRadius: 8, style: .continuous))
                    .overlay { RoundedRectangle(cornerRadius: 8, style: .continuous).strokeBorder(MycoColor.line) }
                    .accessibilityLabel(L("密钥的值", "The secret's value"))
                    .accessibilityIdentifier("secret.value")
                VStack(alignment: .leading, spacing: 2) {
                    Text(L("在这台手机上加密后，只发往 \(who) 所在的电脑：工作区看不到它，\(who) 也读不到原文。",
                           "Encrypted on this phone and sent only to \(who)'s computer: the workspace cannot see it, and \(who) cannot read it."))
                    if let fingerprint = approval.secret?.fingerprint, !fingerprint.isEmpty {
                        Text(L("接收密钥指纹 \(fingerprint)", "Receiving key fingerprint \(fingerprint)"))
                            .font(.caption2.monospaced())
                            .accessibilityIdentifier("secret.fingerprint")
                    }
                }
                .font(.caption).foregroundStyle(MycoColor.muted).fixedSize(horizontal: false, vertical: true)
                SecretBoxState(state: state)
                HStack(spacing: 10) {
                    Button {
                        typing = false
                        // Emptied before it goes: not kept here, not put back.
                        let typed = value
                        value = ""
                        let keeping = keeping
                        Task { await model.enterSecret(approval, value: typed, kept: keeping) }
                    } label: {
                        Text(L("保存", "Save"))
                    }
                    .buttonStyle(.borderedProminent).tint(MycoColor.button).foregroundStyle(MycoColor.buttonText)
                    .disabled(value.isEmpty || keeping.isEmpty)
                    .accessibilityIdentifier("secret.save")
                    Button(L("拒绝", "Refuse")) {
                        value = ""
                        Task { await model.refuseSecret(approval) }
                    }
                    .buttonStyle(.bordered).tint(MycoColor.fg2)
                    .accessibilityIdentifier("secret.refuse")
                    Spacer(minLength: 0)
                    Text(SuperagentModel.left(approval)).font(.caption).foregroundStyle(MycoColor.muted).lineLimit(1)
                }
                .font(.footnote.weight(.medium))
            }
            .disabled(locked)
        }
        .accessibilityElement(children: .contain)
        .accessibilityIdentifier("secret.box")
        // (the value goes with the box: never kept for later)
        .onDisappear { value = "" }
    }

    @ViewBuilder private var commands: some View {
        if asked.count > 1 {
            VStack(alignment: .leading, spacing: 4) {
                Text(L("可用于这些命令（取消勾选可收窄）", "Usable with these commands (untick to narrow)"))
                    .font(.caption).foregroundStyle(MycoColor.fg2)
                ForEach(asked, id: \.self) { command in
                    let on = keeping.contains(command)
                    Button {
                        var next = keeping
                        if on { next.remove(command) } else { next.insert(command) }
                        kept = next
                    } label: {
                        HStack(alignment: .firstTextBaseline, spacing: 8) {
                            Image(systemName: on ? "checkmark.square.fill" : "square")
                                .foregroundStyle(on ? MycoColor.accent : MycoColor.muted)
                            Text(command).font(.footnote.monospaced()).foregroundStyle(MycoColor.fg)
                                .multilineTextAlignment(.leading).fixedSize(horizontal: false, vertical: true)
                            Spacer(minLength: 0)
                        }
                        .contentShape(Rectangle())
                    }
                    .buttonStyle(.plain)
                    .accessibilityAddTraits(on ? .isSelected : [])
                    .accessibilityIdentifier("secret.command")
                }
                if keeping.isEmpty {
                    Text(L("至少留一条命令", "Keep at least one command")).font(.caption).foregroundStyle(MycoColor.red)
                }
            }
        } else if let only = asked.first {
            row(L("只能用于", "Only with"), only, id: "secret.command", mono: true)
        }
    }

    private func row(_ label: String, _ text: String, id: String, mono: Bool = false) -> some View {
        HStack(alignment: .firstTextBaseline, spacing: 8) {
            Text(label).font(.caption).foregroundStyle(MycoColor.fg2)
            Text(text).font(mono ? .footnote.monospaced() : .footnote).foregroundStyle(MycoColor.fg)
                .fixedSize(horizontal: false, vertical: true)
        }
        .accessibilityElement(children: .combine)
        .accessibilityIdentifier(id)
    }
}

/// An agent wants to use secrets with a command they are not allowed with
/// yet: 不同意, 仅这一次, or 一直允许 (the command is added to what they may
/// be used with).
struct SecretCommandBox: View {
    let model: SuperagentModel
    let approval: Approval
    let who: String

    var body: some View {
        let names = (approval.secret?.names ?? []).joined(separator: "、")
        let state = model.secretBoxes[approval.id]
        AskBox(title: L("需要你决定", "Needs your decision"), time: approval.createdAt, live: true) {
            VStack(alignment: .leading, spacing: 8) {
                Text(L("\(who) 想用密钥「\(names)」运行这条命令", "\(who) wants to run this with the secret \(names)"))
                    .font(.subheadline).foregroundStyle(MycoColor.fg).fixedSize(horizontal: false, vertical: true)
                Text(approval.secret?.command ?? approval.what)
                    .font(.footnote.monospaced()).foregroundStyle(MycoColor.fg)
                    .fixedSize(horizontal: false, vertical: true)
                    .textSelection(.enabled)
                    .padding(.horizontal, 10).padding(.vertical, 8)
                    .frame(maxWidth: .infinity, alignment: .leading)
                    .background(MycoColor.pill, in: RoundedRectangle(cornerRadius: 8, style: .continuous))
                    .accessibilityIdentifier("secret.command")
                Text(L("这条命令不在这个密钥允许的命令里。同意前想一想：它能把密钥发到哪里。",
                       "This command is not among those the secret is allowed with. Before allowing it, think about where it could send the secret."))
                    .font(.caption).foregroundStyle(MycoColor.muted).fixedSize(horizontal: false, vertical: true)
                SecretBoxState(state: state)
                HStack(spacing: 8) {
                    Button(L("不同意", "Deny")) { Task { await model.refuseSecret(approval) } }
                        .buttonStyle(.bordered).tint(MycoColor.fg2)
                        .accessibilityIdentifier("secret.deny")
                    Button(L("仅这一次", "Just once")) { Task { await model.allowCommand(approval, remember: false) } }
                        .buttonStyle(.bordered).tint(MycoColor.accent)
                        .accessibilityIdentifier("secret.once")
                    Button(L("一直允许", "Always")) { Task { await model.allowCommand(approval, remember: true) } }
                        .buttonStyle(.borderedProminent).tint(MycoColor.button).foregroundStyle(MycoColor.buttonText)
                        .accessibilityIdentifier("secret.always")
                    Spacer(minLength: 0)
                }
                .font(.footnote.weight(.medium))
                Text(SuperagentModel.left(approval)).font(.caption).foregroundStyle(MycoColor.muted)
            }
            .disabled(state?.locked ?? false)
        }
        .accessibilityElement(children: .contain)
        .accessibilityIdentifier("secret.box")
    }
}
