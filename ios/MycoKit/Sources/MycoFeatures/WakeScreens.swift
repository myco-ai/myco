import SwiftUI
import MycoAPI
import MycoCore
import MycoUI

/// An agent's wakeups, the desktop's `WakeDialog`: each with where it
/// stands, how often it wakes and how it last went; run one now, pause or
/// resume it, change it, see its runs, or remove it; add one. Below them
/// the automations that send it tasks, and whether it may set its own.
struct WakesSheet: View {
    let agent: String
    @Environment(WorkspaceSession.self) private var session
    @Environment(Router.self) private var router
    @Environment(\.dismiss) private var dismiss
    @State private var panel: Panel?
    @State private var removing: Wake?

    /// What opens over the list: one editor, or one wakeup's runs.
    enum Panel: Identifiable {
        case edit(WakeDraft)
        case runs(Wake)

        var id: String {
            switch self {
            case .edit(let draft): return "edit:" + (draft.editing?.id ?? "new")
            case .runs(let wake): return "runs:" + wake.id
            }
        }
    }

    var body: some View {
        let model = session.wakes(of: agent)
        NavigationStack {
            TimelineView(.periodic(from: .now, by: 30)) { context in
                list(model, now: context.date)
            }
            .navigationTitle(L("定时唤醒", "Wakeups"))
            .navigationBarTitleDisplayMode(.inline)
            .toolbar {
                ToolbarItem(placement: .cancellationAction) {
                    Button(L("关闭", "Close")) { dismiss() }
                        .accessibilityIdentifier("wakes.close")
                }
                ToolbarItem(placement: .confirmationAction) {
                    Button(L("添加", "Add")) { panel = .edit(WakeDraft()) }
                        .fontWeight(.semibold)
                        .disabled(model.unsupported)
                        .accessibilityIdentifier("wakes.add")
                }
            }
            .sheet(item: $panel) { panel in
                switch panel {
                case .edit(let draft):
                    WakeEditor(model: model, draft: draft)
                case .runs(let wake):
                    WakeRunsSheet(model: model, wake: model.list?.first { $0.id == wake.id } ?? wake) {
                        let current = model.list?.first { $0.id == wake.id } ?? wake
                        self.panel = .edit(WakeDraft(current))
                    }
                }
            }
            .confirmationDialog(L("移除定时唤醒？", "Remove this wakeup?"), isPresented: SwiftUI.Binding(get: { removing != nil }, set: { if !$0 { removing = nil } }),
                                titleVisibility: .visible, presenting: removing) { wake in
                Button(L("移除", "Remove"), role: .destructive) { Task { await model.remove(wake) } }
                    .accessibilityIdentifier("wakes.remove.confirm")
                Button(L("取消", "Cancel"), role: .cancel) {}
            } message: { wake in
                Text(wake.name)
            }
        }
        .task { await model.run() }
        .task { await model.loadPolicy() }
        .task {
            if session.automations.list == nil { await session.automations.load() }
        }
    }

    @ViewBuilder private func list(_ model: WakesModel, now: Date) -> some View {
        let automations = (session.automations.list ?? []).filter { $0.to == agent }
        List {
            if model.unsupported {
                Section {
                    Text(L("这个工作区的 Hub 还不支持定时唤醒，请让管理员升级 Hub。", "This workspace's Hub does not support wakeups yet; ask an administrator to upgrade it."))
                        .font(.subheadline).foregroundStyle(MycoColor.muted)
                        .accessibilityIdentifier("wakes.unsupported")
                }
            } else if let wakes = model.list {
                Section {
                    if wakes.isEmpty {
                        Text(L("还没有定时唤醒。", "No wakeups yet."))
                            .font(.subheadline).foregroundStyle(MycoColor.muted)
                            .accessibilityIdentifier("wakes.empty")
                    }
                    ForEach(wakes) { wake in
                        row(wake, model: model, now: now)
                    }
                } footer: {
                    if !wakes.isEmpty {
                        Text(L("到时间它会收到一条任务，像你发给它的消息。左滑暂停或移除，轻点看运行记录。",
                               "When it is time it gets a task, like a message from you. Swipe to pause or remove; tap for its runs."))
                    }
                }
            } else {
                Section { ProgressView().frame(maxWidth: .infinity) }
            }
            if !automations.isEmpty {
                Section(L("发任务给它的自动化", "Automations that send it tasks")) {
                    ForEach(automations) { automation in
                        Button {
                            router.sheet = nil
                            router.push(.automations)
                        } label: {
                            automationRow(automation, now: now)
                        }
                        .buttonStyle(.plain)
                        .accessibilityIdentifier("wakes.automation")
                    }
                }
            }
            if let failure = model.failure {
                Section { FailureLine(failure: failure, id: "wakes.failure") }
            }
            if let policy = model.policy, !model.unsupported {
                Section {
                    Picker(L("可以给自己定唤醒", "May schedule its own wakeups"), selection: SwiftUI.Binding(
                        get: { policy },
                        set: { value in Task { await model.setPolicy(value) } })) {
                        Text(L("允许", "Allow")).tag("allow")
                        Text(L("每次问我", "Ask each time")).tag("ask")
                        Text(L("关闭", "Off")).tag("off")
                    }
                    .pickerStyle(.segmented)
                    .disabled(model.savingPolicy)
                    .accessibilityIdentifier("wakes.policy")
                } header: {
                    Text(L("可以给自己定唤醒", "May schedule its own wakeups"))
                } footer: {
                    Text(policy == "off"
                         ? L("关闭后它不能再定唤醒，已有的也不会再唤醒它。", "When off, it cannot set wakeups, and the ones there are do not wake it.")
                         : policy == "ask"
                         ? L("它要给自己定唤醒时，先来问你。", "When it wants to set a wakeup, it asks you first.")
                         : L("它可以自己定唤醒，到点接着做事。", "It may set its own wakeups, to go on with its work later."))
                }
            }
        }
        .refreshable { await model.load() }
    }

    private func row(_ wake: Wake, model: WakesModel, now: Date) -> some View {
        let busy = model.busy.contains(wake.id)
        return HStack(alignment: .top, spacing: 10) {
            Image(systemName: wake.cmd?.isEmpty == false ? "bolt.badge.clock" : "clock")
                .font(.subheadline)
                .foregroundStyle(wake.enabled ? MycoColor.green : MycoColor.muted)
                .padding(.top, 2)
            VStack(alignment: .leading, spacing: 2) {
                Text(wake.name.isEmpty ? L("定时唤醒", "Wakeup") : wake.name)
                    .font(.body.weight(.medium)).foregroundStyle(MycoColor.fg)
                    .lineLimit(2)
                Text(WakeWords.state(wake, now: now))
                    .font(.subheadline).foregroundStyle(wake.enabled ? MycoColor.fg2 : MycoColor.muted)
                    .accessibilityIdentifier("wake.state")
                Text([WakeWords.schedule(wake, now: now), WakeWords.last(wake, now: now) ?? ""].filter { !$0.isEmpty }.joined(separator: " · "))
                    .font(.footnote).foregroundStyle(MycoColor.muted)
                    .fixedSize(horizontal: false, vertical: true)
                if let by = WakeWords.setBy(wake, me: session.me, name: { session.displayName(of: $0) }) {
                    Text(by).font(.footnote).foregroundStyle(MycoColor.muted)
                }
                if let cmd = wake.cmd, !cmd.isEmpty {
                    Text(cmd).font(.caption.monospaced()).foregroundStyle(MycoColor.fg2).lineLimit(1).truncationMode(.middle)
                    if let check = WakeWords.check(wake, now: now) {
                        Text(check).font(.caption).foregroundStyle(MycoColor.muted).lineLimit(2)
                    }
                }
            }
            .frame(maxWidth: .infinity, alignment: .leading)
            .contentShape(Rectangle())
            .onTapGesture { panel = .runs(wake) }
            VStack(spacing: 6) {
                Button(L("运行", "Run")) { Task { await model.runNow(wake) } }
                    .buttonStyle(.bordered).controlSize(.small)
                    .disabled(busy)
                    .accessibilityIdentifier("wake.run")
                Menu {
                    actions(wake, model: model)
                } label: {
                    Image(systemName: "ellipsis.circle").font(.body).foregroundStyle(MycoColor.fg2)
                        .frame(width: 32, height: 28)
                }
                .disabled(busy)
                .accessibilityLabel(L("唤醒操作", "Wakeup actions"))
                .accessibilityIdentifier("wake.menu")
            }
            .buttonStyle(.borderless)
        }
        .padding(.vertical, 2)
        .opacity(busy ? 0.6 : 1)
        .accessibilityElement(children: .contain)
        .accessibilityIdentifier("wakes.row")
        .contextMenu { actions(wake, model: model) }
        .swipeActions(edge: .trailing) {
            Button(role: .destructive) { removing = wake } label: { Label(L("移除", "Remove"), systemImage: "trash") }
            Button { Task { await model.setEnabled(wake, !wake.enabled) } } label: {
                Label(wake.enabled ? L("暂停", "Pause") : L("继续", "Resume"), systemImage: wake.enabled ? "pause" : "play")
            }
            .tint(MycoColor.amber)
        }
    }

    @ViewBuilder private func actions(_ wake: Wake, model: WakesModel) -> some View {
        Button(L("立即运行", "Run now"), systemImage: "play.circle") { Task { await model.runNow(wake) } }
        Button(wake.enabled ? L("暂停", "Pause") : L("继续", "Resume"), systemImage: wake.enabled ? "pause" : "play") {
            Task { await model.setEnabled(wake, !wake.enabled) }
        }
        .accessibilityIdentifier("wake.toggle")
        Button(L("编辑", "Edit"), systemImage: "pencil") { panel = .edit(WakeDraft(wake)) }
            .accessibilityIdentifier("wake.edit")
        Button(L("运行记录", "Run history"), systemImage: "clock.arrow.circlepath") { panel = .runs(wake) }
            .accessibilityIdentifier("wake.history")
        Button(L("移除", "Remove"), systemImage: "trash", role: .destructive) { removing = wake }
            .accessibilityIdentifier("wake.remove")
    }

    private func automationRow(_ automation: Automation, now: Date) -> some View {
        HStack(alignment: .top, spacing: 10) {
            Image(systemName: "bolt").font(.subheadline).foregroundStyle(MycoColor.amber).padding(.top, 2)
            VStack(alignment: .leading, spacing: 2) {
                Text(automation.name.isEmpty ? L("自动化", "Automation") : automation.name)
                    .font(.body.weight(.medium)).foregroundStyle(MycoColor.fg)
                Text(AutomationWords.standing(automation, now: now) ?? L("已启用", "Enabled"))
                    .font(.subheadline).foregroundStyle(MycoColor.fg2)
                let last = automation.lastRun.map { L("上次", "Last") + " " + Every.soon($0.at, now: now) + " · " + AutomationWords.outcome($0) } ?? ""
                Text([AutomationWords.when(automation), last].filter { !$0.isEmpty }.joined(separator: " · "))
                    .font(.footnote).foregroundStyle(MycoColor.muted)
            }
            .frame(maxWidth: .infinity, alignment: .leading)
            Image(systemName: "chevron.right").font(.caption.weight(.semibold)).foregroundStyle(MycoColor.muted).padding(.top, 4)
        }
        .contentShape(Rectangle())
    }
}

/// Adding a wakeup, or changing one: what to call it, when it wakes, what
/// happens while it is busy, and what it gets. The desktop's form.
struct WakeEditor: View {
    let model: WakesModel
    @State var draft: WakeDraft
    @Environment(\.dismiss) private var dismiss
    @State private var saving = false
    @State private var failure: Failure?
    /// The agent asks its owner first: added once they say yes.
    @State private var pending = false

    var body: some View {
        NavigationStack {
            TimelineView(.periodic(from: .now, by: 15)) { context in
                form(now: context.date)
            }
            .navigationTitle(draft.editing == nil ? L("添加定时唤醒", "Add a wakeup") : L("编辑定时唤醒", "Edit wakeup"))
            .navigationBarTitleDisplayMode(.inline)
            .toolbar {
                ToolbarItem(placement: .cancellationAction) {
                    Button(L("取消", "Cancel")) { dismiss() }.disabled(saving)
                }
                ToolbarItem(placement: .confirmationAction) {
                    Button(draft.editing == nil ? L("添加", "Add") : L("保存", "Save")) { save() }
                        .fontWeight(.semibold)
                        .disabled(saving || draft.missing(now: Date()) != nil)
                        .accessibilityIdentifier("wake.save")
                }
            }
        }
        .interactiveDismissDisabled(saving)
    }

    private func form(now: Date) -> some View {
        Form {
            Section {
                TextField(L("例如：每天早上看一下邮件", "e.g. Check the inbox every morning"), text: $draft.name)
                    .onChange(of: draft.name) { _, name in
                        if name.count > WakeDraft.nameLimit { draft.name = String(name.prefix(WakeDraft.nameLimit)) }
                    }
                    .accessibilityIdentifier("wake.name")
            } header: {
                Text(L("名称", "Name"))
            }
            Section {
                if draft.modes.count > 1 {
                    Picker(L("什么时候", "When"), selection: $draft.mode) {
                        ForEach(draft.modes, id: \.self) { mode in Text(Self.words(mode)).tag(mode) }
                    }
                    .pickerStyle(.segmented)
                    .accessibilityIdentifier("wake.mode")
                }
                when(now: now)
            } header: {
                Text(L("什么时候", "When"))
            } footer: {
                footer(now: now)
            }
            Section {
                Picker(L("它正忙时", "If it is busy"), selection: $draft.busy) {
                    Text(L("排队", "Queue")).tag("queue")
                    Text(L("插入当前任务", "Add to its task")).tag("steer")
                    Text(L("推迟", "Put off")).tag("skip")
                }
                .pickerStyle(.segmented)
                .accessibilityIdentifier("wake.busy")
            } header: {
                Text(L("它正忙时", "If it is busy"))
            } footer: {
                Text(WakeWords.busyHint(draft.busy)).accessibilityIdentifier("wake.busy.hint")
            }
            Section {
                TextField(L("到时间它会收到这段话，像你发给它的一条消息。", "It gets this when it wakes, like a message from you."), text: $draft.note, axis: .vertical)
                    .lineLimit(4...12)
                    .onChange(of: draft.note) { _, note in
                        if note.count > WakeDraft.noteLimit { draft.note = String(note.prefix(WakeDraft.noteLimit)) }
                    }
                    .accessibilityIdentifier("wake.note")
            } header: {
                Text(L("唤醒内容", "Wakeup prompt"))
            }
            if pending {
                Section {
                    Text(L("已提交，等它的主人批准后生效。", "Sent: it takes effect once its owner approves."))
                        .font(.footnote).foregroundStyle(MycoColor.fg2)
                }
            }
            if let failure {
                Section { FailureLine(failure: failure, id: "wake.failure") }
            }
        }
        .disabled(saving)
        .safeAreaInset(edge: .bottom, spacing: 0) {
            if let missing = draft.missing(now: now), !draft.note.isEmpty || draft.mode == .condition {
                Text(missing).font(.footnote).foregroundStyle(MycoColor.muted)
                    .frame(maxWidth: .infinity)
                    .padding(.vertical, 8).padding(.horizontal, 16)
                    .background(.bar)
                    .accessibilityIdentifier("wake.missing")
            }
        }
    }

    static func words(_ mode: WakeDraft.Mode) -> String {
        switch mode {
        case .later: return L("一会儿后", "In a while")
        case .at: return L("指定时间", "At a time")
        case .recurring: return L("重复", "Repeat")
        case .condition: return L("条件", "Condition")
        }
    }

    @ViewBuilder private func when(now: Date) -> some View {
        switch draft.mode {
        case .later:
            Picker(L("多久以后", "How long from now"), selection: $draft.delay) {
                ForEach(WakeDraft.delays, id: \.self) { delay in Text(WakeWords.delay(delay)).tag(delay) }
            }
            .accessibilityIdentifier("wake.delay")
            if draft.delay == .custom {
                LabeledContent(L("多少分钟后", "Minutes from now")) {
                    TextField("45", value: $draft.customMinutes, format: .number)
                        .keyboardType(.numberPad).multilineTextAlignment(.trailing)
                        .accessibilityIdentifier("wake.custom")
                }
            }
        case .at:
            DatePicker(L("本机时间", "Local time"), selection: $draft.at,
                       in: now.addingTimeInterval(60)...now.addingTimeInterval(90 * 86_400))
                .accessibilityIdentifier("wake.at")
        case .recurring:
            ScheduleFields(draft: $draft.schedule, id: "wake")
        case .condition:
            Group {
                TextField("gh pr checks 42 --json state -q '.[].state'", text: $draft.command, axis: .vertical)
                    .font(.body.monospaced())
                    .textInputAutocapitalization(.never).autocorrectionDisabled()
                    .accessibilityIdentifier("wake.command")
                if !draft.conditionLocked || !draft.match.isEmpty {
                    LabeledContent(L("匹配输出", "Match output")) {
                        TextField(L("可选，如 ^failure$", "optional, e.g. ^failure$"), text: $draft.match)
                            .font(.body.monospaced()).multilineTextAlignment(.trailing)
                            .textInputAutocapitalization(.never).autocorrectionDisabled()
                            .accessibilityIdentifier("wake.match")
                    }
                }
                LabeledContent(L("检查间隔（分钟）", "Check every (min)")) {
                    TextField("5", value: $draft.interval, format: .number)
                        .keyboardType(.decimalPad).multilineTextAlignment(.trailing)
                        .accessibilityIdentifier("wake.interval")
                }
                if !draft.each {
                    LabeledContent(L("冷却时间（分钟）", "Cooldown (min)")) {
                        TextField("30", value: $draft.cooldown, format: .number)
                            .keyboardType(.decimalPad).multilineTextAlignment(.trailing)
                            .accessibilityIdentifier("wake.cooldown")
                    }
                }
                Toggle(isOn: $draft.each) {
                    VStack(alignment: .leading, spacing: 1) {
                        Text(L("每次符合都唤醒", "Wake on every match"))
                        Text(L("默认只在从不符合变成符合时唤醒一次。", "By default it wakes once, when the result starts to match."))
                            .font(.footnote).foregroundStyle(MycoColor.muted)
                    }
                }
                .tint(MycoColor.accent)
            }
            .disabled(draft.conditionLocked)
        }
    }

    @ViewBuilder private func footer(now: Date) -> some View {
        switch draft.mode {
        case .later, .at:
            if let time = draft.when(now: now), time > now {
                Text(L("将在 \(Every.soon(time, now: now)) 唤醒", "Wakes \(Every.soon(time, now: now))"))
                    .accessibilityIdentifier("wake.soon")
            }
        case .recurring:
            EmptyView()
        case .condition:
            Text(draft.conditionLocked
                 ? L("条件不能改：要换命令、间隔或匹配方式，请新建一个定时唤醒，再移除这个。名称和唤醒内容可以改。",
                     "A condition cannot change: to use another command, interval or match, add a new wakeup and remove this one. The name and prompt can change.")
                 : L("它的 runner 每隔一段时间在它的电脑上跑这条命令；输出符合时唤醒它。", "Its runner runs this command on its computer every so often, and wakes it when the output matches."))
        }
    }

    private func save() {
        guard !saving else { return }
        saving = true
        failure = nil
        Task {
            defer { saving = false }
            do {
                let result = try await model.save(draft)
                if result.status == "pending" {
                    pending = true
                } else {
                    dismiss()
                }
            } catch let invalid as WakeDraft.Invalid {
                failure = Failure(invalid.words)
            } catch {
                failure = Failure.of(error)
            }
        }
    }
}

/// Every time a wakeup ran (the hub keeps its last 200; the latest 50 are
/// shown): when, why, how it went.
struct WakeRunsSheet: View {
    let model: WakesModel
    let wake: Wake
    var edit: () -> Void
    @Environment(\.dismiss) private var dismiss
    @State private var runs: [AutomationRun]?
    @State private var failure: String?

    var body: some View {
        NavigationStack {
            TimelineView(.periodic(from: .now, by: 30)) { context in
                List {
                    Section {
                        Text([WakeWords.schedule(wake, now: context.date), WakeWords.state(wake, now: context.date)].filter { !$0.isEmpty }.joined(separator: " · "))
                            .font(.subheadline).foregroundStyle(MycoColor.fg2)
                            .accessibilityIdentifier("wake.runs.summary")
                        if !wake.note.isEmpty {
                            Text(wake.note).font(.footnote).foregroundStyle(MycoColor.muted).lineLimit(4)
                        }
                    }
                    Section {
                        if let failure {
                            Text(failure).font(.footnote).foregroundStyle(MycoColor.red)
                        } else if let runs {
                            if runs.isEmpty {
                                Text(L("还没有运行过。", "It has not run yet.")).font(.subheadline).foregroundStyle(MycoColor.muted)
                            }
                            ForEach(runs) { run in
                                HStack(alignment: .firstTextBaseline, spacing: 8) {
                                    StatusDot(run.outcome == "sent" ? .working : run.outcome == "failed" ? .failed : .idle, size: 6)
                                    VStack(alignment: .leading, spacing: 2) {
                                        Text(WakeWords.run(run)).font(.subheadline).foregroundStyle(MycoColor.fg)
                                        Text(Every.soon(run.at, now: context.date) + " · " + SystemTexts.wakeTriggerWords(run.trigger))
                                            .font(.footnote).foregroundStyle(MycoColor.muted)
                                    }
                                    Spacer(minLength: 0)
                                }
                                .accessibilityElement(children: .combine)
                                .accessibilityIdentifier("wake.run.row")
                            }
                        } else {
                            ProgressView().frame(maxWidth: .infinity)
                        }
                    } header: {
                        Text(L("运行记录", "Run history"))
                    } footer: {
                        if let runs, runs.count >= 50 { Text(L("显示最近 50 次", "Showing the latest 50")) }
                    }
                }
            }
            .navigationTitle(wake.name.isEmpty ? L("定时唤醒", "Wakeup") : wake.name)
            .navigationBarTitleDisplayMode(.inline)
            .toolbar {
                ToolbarItem(placement: .cancellationAction) {
                    Button(L("关闭", "Close")) { dismiss() }
                }
                ToolbarItem(placement: .primaryAction) {
                    Button(L("编辑", "Edit"), action: edit)
                        .accessibilityIdentifier("wake.runs.edit")
                }
            }
        }
        .presentationDetents([.medium, .large])
        .task(id: wake.lastRun?.id ?? "") { await load() }
    }

    private func load() async {
        do {
            runs = try await model.runs(of: wake.id)
            failure = nil
        } catch let error as HubError where Failure.isTooOld(error) || error.error == "unsupported" || error.status == 501 {
            failure = L("这个 Hub 还不能查看运行记录，请让管理员升级 Hub。", "This Hub cannot show run history yet; ask an administrator to upgrade the Hub.")
        } catch is CancellationError {
        } catch {
            failure = Failure.of(error).words
        }
    }
}
