import SwiftUI
import UniformTypeIdentifiers
import MycoAPI
import MycoCore
import MycoUI

/// The top of a sheet: its title and a round close button.
struct SheetHeader: View {
    let title: String
    @Environment(\.dismiss) private var dismiss

    var body: some View {
        HStack {
            Text(title).font(.title3.weight(.semibold)).foregroundStyle(MycoColor.fg).lineLimit(2)
            Spacer()
            Button {
                dismiss()
            } label: {
                Image(systemName: "xmark")
                    .font(.system(size: 13, weight: .bold))
                    .foregroundStyle(MycoColor.muted)
                    .frame(width: 30, height: 30)
                    .background(MycoColor.pill, in: Circle())
            }
            .buttonStyle(PressScaleStyle())
            .accessibilityLabel(L("关闭", "Close"))
            .accessibilityIdentifier("sheet.close")
        }
    }
}

// MARK: A new project

/// A new project (the desktop app's NewProjectForm): its name, what it is
/// to get done, and files for its agents to read. Made, then its files go
/// in one after another; those that did not are said, to try again or
/// leave for later.
struct NewProjectSheet: View {
    @Environment(\.dismiss) private var dismiss
    @Environment(WorkspaceSession.self) private var session
    @Environment(Router.self) private var router
    @State private var title = ""
    @State private var goal = ""
    @State private var files: [ProjectFile] = []
    @State private var picking = FilePicking()
    @State private var made: Project?
    @State private var busy = false
    @State private var progress: (at: Int, of: Int)?
    @State private var failure: Failure?
    /// The files that did not go in, once made.
    @State private var left: [ProjectFile] = []
    @State private var unreadable: String?
    @FocusState private var naming: Bool

    private var tooBig: [ProjectFile] { files.filter(\.tooBig) }
    private var canMake: Bool {
        !busy && !title.trimmingCharacters(in: .whitespacesAndNewlines).isEmpty && tooBig.isEmpty
    }

    var body: some View {
        ScrollView {
            VStack(alignment: .leading, spacing: Space.l) {
                SheetHeader(title: L("新建项目", "New project"))
                if let made, !left.isEmpty, !busy {
                    partly(made)
                } else {
                    form
                }
            }
            .padding(.horizontal, 20)
            .padding(.top, 26)
            .padding(.bottom, 20)
        }
        .scrollDismissesKeyboard(.interactively)
        .background(MycoColor.bg)
        .presentationDetents([.large])
        .presentationDragIndicator(.visible)
        .interactiveDismissDisabled(busy)
        .modifier(FilePickers(picking: $picking, add: { data, name, type in
            files.append(ProjectFile(name: name, data: data, contentType: type))
        }, couldNotRead: { unreadable = $0 }))
        .onAppear { naming = true }
    }

    private var form: some View {
        VStack(alignment: .leading, spacing: Space.l) {
            Text(L("几个 agent 一起做成一件事：给它起个名字，说说要做成什么，再放些资料给它们读。",
                   "Several agents getting one thing done together: name it, say what it should achieve, and give them files to read."))
                .font(.subheadline).foregroundStyle(MycoColor.fg2)
                .fixedSize(horizontal: false, vertical: true)
            Field(label: L("名字", "Name")) {
                TextField(L("比如 官网改版", "e.g. Website redesign"), text: $title)
                    .focused($naming)
                    .submitLabel(.next)
                    .accessibilityIdentifier("newProject.name")
            }
            Field(label: L("要做成什么（可以不填）", "What it should achieve (optional)")) {
                TextField(L("比如 11 月底前上线新版官网", "e.g. Ship the new website by the end of November"), text: $goal, axis: .vertical)
                    .lineLimit(2...5)
                    .accessibilityIdentifier("newProject.goal")
            }
            VStack(alignment: .leading, spacing: Space.s) {
                HStack {
                    Text(L("资料", "Files")).font(.footnote.weight(.medium)).foregroundStyle(MycoColor.muted)
                    Spacer()
                    Menu {
                        ForEach($picking.choices, id: \.id) { choice in
                            Button(choice.title, systemImage: choice.systemImage, action: choice.action)
                        }
                    } label: {
                        Label(L("加资料", "Add files"), systemImage: "plus").font(.footnote.weight(.medium))
                    }
                    .disabled(busy)
                    .accessibilityIdentifier("newProject.addFile")
                }
                if files.isEmpty {
                    Text(L("需求文档、截图、数据……每个不超过 20 MB。", "Specs, screenshots, data… up to 20 MB each."))
                        .font(.footnote).foregroundStyle(MycoColor.faint)
                } else {
                    VStack(spacing: 0) {
                        ForEach(files) { file in
                            FileLine(file: file) { files.removeAll { $0.id == file.id } }
                                .disabled(busy)
                            if file.id != files.last?.id { Divider().overlay(MycoColor.line) }
                        }
                    }
                    .padding(.horizontal, 12)
                    .background(MycoColor.card, in: RoundedRectangle(cornerRadius: 12, style: .continuous))
                }
                if !tooBig.isEmpty {
                    Text(L("\(tooBig.map(\.name).joined(separator: "、")) 超过 20 MB，放不进项目。", "\(tooBig.map(\.name).joined(separator: ", ")) is over 20 MB: a project cannot take it."))
                        .font(.footnote).foregroundStyle(MycoColor.red)
                }
                if let unreadable {
                    Text(L("读不了「\(unreadable)」", "Could not read \"\(unreadable)\"")).font(.footnote).foregroundStyle(MycoColor.red)
                }
            }
            if let failure { FailureLine(failure: failure, id: "newProject.failure") }
            Button {
                make()
            } label: {
                HStack(spacing: 8) {
                    if busy { ProgressView().tint(MycoColor.buttonText) }
                    Text(buttonTitle)
                }
            }
            .buttonStyle(PrimaryButtonStyle())
            .disabled(!canMake)
            .opacity(canMake || busy ? 1 : 0.4)
            .accessibilityIdentifier("newProject.make")
        }
    }

    private var buttonTitle: String {
        if busy, let progress { return L("正在上传 \(progress.at)/\(progress.of)", "Uploading \(progress.at) of \(progress.of)") }
        if busy { return L("正在建…", "Creating…") }
        return files.isEmpty ? L("建好了", "Create") : L("建好，并上传 \(files.count) 个资料", "Create and upload \(files.count) files")
    }

    /// Made, but not every file went in.
    private func partly(_ project: Project) -> some View {
        VStack(alignment: .leading, spacing: Space.m) {
            Text(L("项目「\(project.title)」建好了，有 \(left.count) 个资料没传上去：", "“\(project.title)” is ready, but \(left.count) files did not go in:"))
                .font(.subheadline).foregroundStyle(MycoColor.fg)
                .fixedSize(horizontal: false, vertical: true)
            VStack(alignment: .leading, spacing: 4) {
                ForEach(left) { file in
                    Label(file.name, systemImage: "doc").font(.footnote).foregroundStyle(MycoColor.fg2).lineLimit(1)
                }
            }
            if let failure { FailureLine(failure: failure, id: "newProject.failure") }
            Button(L("再传一次", "Try again")) { upload(to: project, left) }
                .buttonStyle(PrimaryButtonStyle())
                .accessibilityIdentifier("newProject.retry")
            Button(L("先进去，稍后再传", "Open it, add them later")) { open(project) }
                .buttonStyle(QuietButtonStyle())
                .frame(maxWidth: .infinity)
                .accessibilityIdentifier("newProject.open")
        }
    }

    private func make() {
        guard canMake else { return }
        busy = true
        failure = nil
        let hub = session.hub
        Task {
            do {
                let project: Project
                if let made {
                    project = made
                } else {
                    project = try await ProjectStart.create(title: title, goal: goal, hub: hub)
                    made = project
                }
                upload(to: project, files)
            } catch {
                failure = Failure.of(error)
                busy = false
            }
        }
    }

    private func upload(to project: Project, _ some: [ProjectFile]) {
        busy = true
        failure = nil
        let hub = session.hub
        Task {
            let result = await ProjectStart.upload(some, to: project.name, hub: hub) { at, of in progress = (at, of) }
            progress = nil
            busy = false
            left = result.failed
            failure = result.why
            if result.failed.isEmpty { open(project) }
        }
    }

    /// Into the project, from the projects tab.
    private func open(_ project: Project) {
        let session = session
        let router = router
        dismiss()
        Task {
            await session.refresh()
            router.show([.project(project.name)], in: .projects)
        }
    }
}

/// A labelled field of a sheet's form.
private struct Field<Content: View>: View {
    let label: String
    @ViewBuilder let content: Content

    var body: some View {
        VStack(alignment: .leading, spacing: 6) {
            Text(label).font(.footnote.weight(.medium)).foregroundStyle(MycoColor.muted)
            content
                .font(.body)
                .padding(.horizontal, 14)
                .padding(.vertical, 12)
                .background(MycoColor.card, in: RoundedRectangle(cornerRadius: 12, style: .continuous))
                .overlay { RoundedRectangle(cornerRadius: 12, style: .continuous).stroke(MycoColor.line, lineWidth: 1) }
        }
    }
}

/// A file about to go in: its name, its size, a button to leave it out.
private struct FileLine: View {
    let file: ProjectFile
    let remove: () -> Void

    var body: some View {
        HStack(spacing: 10) {
            Image(systemName: file.contentType.hasPrefix("image/") ? "photo" : "doc")
                .foregroundStyle(MycoColor.muted).frame(width: 20)
            VStack(alignment: .leading, spacing: 1) {
                Text(file.name).font(.subheadline).foregroundStyle(MycoColor.fg).lineLimit(1)
                Text(ByteCountFormatter.string(fromByteCount: Int64(file.data.count), countStyle: .file))
                    .font(.caption).foregroundStyle(file.tooBig ? MycoColor.red : MycoColor.muted)
            }
            Spacer(minLength: 0)
            Button(action: remove) {
                Image(systemName: "xmark.circle.fill").foregroundStyle(MycoColor.faint).frame(width: 32, height: 32)
            }
            .buttonStyle(.plain)
            .accessibilityLabel(L("不要这个", "Remove"))
        }
        .padding(.vertical, 8)
    }
}

// MARK: Conversations into a project

/// Bringing conversations into a project (the desktop app's AddToProject):
/// a new one, one on a computer, an AI from the cloud, or one of mine
/// already here.
struct AddToProjectSheet: View {
    let project: String
    @Environment(\.dismiss) private var dismiss
    @Environment(WorkspaceSession.self) private var session
    @Environment(Router.self) private var router
    @State private var busy: String?
    @State private var added: Set<String> = []
    @State private var failure: Failure?
    @State private var query = ""

    /// A long list gets a search box above it.
    static let searchFrom = 6

    var body: some View {
        let found = session.project(project)
        let title = found.map { $0.title.isEmpty ? $0.name : $0.title } ?? project
        let all = found.map { session.outside($0) } ?? []
        let wanted = query.trimmingCharacters(in: .whitespacesAndNewlines)
        // By the name it shows, its id and what it does.
        let mine = wanted.isEmpty ? all : all.filter {
            session.displayName(of: $0.name).localizedCaseInsensitiveContains(wanted)
                || $0.name.localizedCaseInsensitiveContains(wanted) || $0.description.localizedCaseInsensitiveContains(wanted)
        }
        ScrollView {
            VStack(alignment: .leading, spacing: Space.l) {
                SheetHeader(title: L("给「\(title)」添加会话", "Add conversations to “\(title)”"))
                VStack(spacing: Space.s) {
                    TipCard(symbol: "plus.bubble", title: L("新建会话", "New conversation"),
                            note: L("在一台电脑上开一个，第一句话就是它的任务", "Start one on a computer: its first message is its task"),
                            id: "addTo.new") {
                        dismiss()
                        router.show([.project(project), .draft(project: project)], in: .projects)
                    }
                    TipCard(symbol: "laptopcomputer", title: L("接入电脑上已有的会话", "Bring in a session on a computer"),
                            note: L("Claude Code、Codex 里已经在聊的，接进来接着用", "Claude Code and Codex sessions you already have, brought in as they are"),
                            id: "addTo.import") { router.sheet = .importSession(project: project) }
                    TipCard(symbol: "cloud", title: L("把云端的 AI 也拉进来", "Bring in AIs from the cloud"),
                            note: L("claude.ai、Grok、Muse…发一句话就自己加入这个项目", "claude.ai, Grok, Muse… one sentence and they join this project"),
                            id: "addTo.cloud") { router.sheet = .invite(project: project) }
                }
                if !all.isEmpty || !added.isEmpty {
                    VStack(alignment: .leading, spacing: Space.s) {
                        Text(L("已有的会话", "Conversations you have")).font(.footnote.weight(.medium)).foregroundStyle(MycoColor.muted)
                        if all.count >= Self.searchFrom {
                            HStack(spacing: 8) {
                                Image(systemName: "magnifyingglass").font(.subheadline).foregroundStyle(MycoColor.muted)
                                TextField(L("搜索名字和分工", "Search names and roles"), text: $query)
                                    .textInputAutocapitalization(.never)
                                    .autocorrectionDisabled()
                                    .submitLabel(.search)
                                    .accessibilityIdentifier("addTo.search")
                                if !query.isEmpty {
                                    Button { query = "" } label: {
                                        Image(systemName: "xmark.circle.fill").foregroundStyle(MycoColor.muted)
                                    }
                                    .buttonStyle(.plain)
                                    .accessibilityLabel(L("清除", "Clear"))
                                }
                            }
                            .padding(.horizontal, 12)
                            .frame(minHeight: 40)
                            .background(MycoColor.card, in: RoundedRectangle(cornerRadius: 12, style: .continuous))
                        }
                        if mine.isEmpty, !wanted.isEmpty {
                            Text(L("没有匹配的会话", "No matching conversations")).font(.footnote).foregroundStyle(MycoColor.muted)
                                .padding(.vertical, 6)
                                .accessibilityIdentifier("addTo.noMatch")
                        }
                        VStack(spacing: 0) {
                            ForEach(mine) { agent in
                                row(agent)
                                if agent.id != mine.last?.id { Divider().overlay(MycoColor.line) }
                            }
                        }
                        .padding(.horizontal, 12)
                        .background(MycoColor.card, in: RoundedRectangle(cornerRadius: 12, style: .continuous))
                        .opacity(mine.isEmpty ? 0 : 1)
                        if !added.isEmpty {
                            Text(L("已加入 \(added.count) 个", "\(added.count) added")).font(.footnote).foregroundStyle(MycoColor.green)
                                .accessibilityIdentifier("addTo.added")
                        }
                    }
                }
                if let failure { FailureLine(failure: failure, id: "addTo.failure") }
            }
            .padding(.horizontal, 20)
            .padding(.top, 26)
            .padding(.bottom, 20)
        }
        .background(MycoColor.bg)
        .presentationDetents([.medium, .large])
        .presentationDragIndicator(.visible)
    }

    private func row(_ agent: Agent) -> some View {
        HStack(spacing: 10) {
            AvatarView(AvatarView.Face.of(agent), size: 32)
            VStack(alignment: .leading, spacing: 1) {
                Text(session.displayName(of: agent.name)).font(.subheadline).foregroundStyle(MycoColor.fg).lineLimit(1)
                if !agent.description.isEmpty {
                    Text(agent.description).font(.caption).foregroundStyle(MycoColor.muted).lineLimit(1)
                }
            }
            Spacer(minLength: 0)
            if busy == agent.name {
                ProgressView().controlSize(.small)
            } else {
                Button(L("加入", "Add")) { add(agent.name) }
                    .buttonStyle(QuietButtonStyle())
                    .disabled(busy != nil)
                    .accessibilityIdentifier("addTo.add." + agent.name)
            }
        }
        .padding(.vertical, 8)
    }

    private func add(_ agent: String) {
        busy = agent
        failure = nil
        Task {
            if let failed = await session.bringIn(agent, to: project) {
                failure = failed
            } else {
                added.insert(agent)
            }
            busy = nil
        }
    }
}

// MARK: Sessions already on a computer

/// Sessions already on a computer (Claude Code, Codex…), brought in as new
/// conversations that go on from where they are (into a project, or none).
struct ImportSessionSheet: View {
    let project: String?
    @Environment(\.dismiss) private var dismiss
    @Environment(WorkspaceSession.self) private var session
    @Environment(Router.self) private var router
    @State private var machine: String?
    @State private var info: MachineInfo?
    @State private var loading = false
    @State private var problem: Failure?
    @State private var busy: String?
    @State private var failure: Failure?
    @State private var attempt = 0

    private var machines: [Machine] { session.machines.filter { $0.canSpawn == true } }
    private var current: Machine? {
        machines.first { $0.id == machine } ?? session.draft(in: project).machine.flatMap { m in machines.first { $0.id == m.id } }
            ?? machines.first { $0.online } ?? machines.first
    }

    /// Those that are in already last, then the ones it started itself
    /// (`auto`), each newest first.
    private var sessions: [MachineSession] {
        (info?.sessions ?? []).sorted { a, b in
            let ra = rank(a), rb = rank(b)
            if ra != rb { return ra < rb }
            return (a.lastActive ?? .distantPast) > (b.lastActive ?? .distantPast)
        }
    }

    private func rank(_ s: MachineSession) -> Int {
        if s.joined != nil || s.joinedElsewhere == true { return 2 }
        return s.auto == true ? 1 : 0
    }

    var body: some View {
        ScrollView {
            VStack(alignment: .leading, spacing: Space.l) {
                SheetHeader(title: L("接入电脑上已有的会话", "Bring in a session on a computer"))
                Text(L("Claude Code、Codex 里已经在聊的会话，接进来后在这里接着聊，原来的不受影响。",
                       "Claude Code and Codex sessions you already have go on here; the originals stay as they are."))
                    .font(.subheadline).foregroundStyle(MycoColor.fg2)
                    .fixedSize(horizontal: false, vertical: true)
                if machines.isEmpty {
                    Text(DraftBlock.noComputer.words).font(.subheadline).foregroundStyle(MycoColor.muted)
                } else {
                    picker
                    list
                }
                if let failure { FailureLine(failure: failure, id: "import.failure") }
            }
            .padding(.horizontal, 20)
            .padding(.top, 26)
            .padding(.bottom, 20)
        }
        .background(MycoColor.bg)
        .presentationDetents([.large])
        .presentationDragIndicator(.visible)
        .task(id: (current?.id ?? "") + "#\(attempt)") { await load() }
    }

    private var picker: some View {
        Menu {
            ForEach(machines) { m in
                Button {
                    machine = m.id
                } label: {
                    if m.id == current?.id { Label(m.name, systemImage: "checkmark") } else { Text(m.online ? m.name : m.name + " · " + L("不在线", "Away")) }
                }
            }
        } label: {
            HStack(spacing: 8) {
                Image(systemName: "desktopcomputer")
                Text(current?.name ?? "").font(.subheadline.weight(.medium)).lineLimit(1)
                Image(systemName: "chevron.up.chevron.down").font(.caption2.weight(.semibold)).opacity(0.6)
            }
            .foregroundStyle(MycoColor.fg)
            .padding(.horizontal, 12).frame(height: 36)
            .background(MycoColor.pill, in: Capsule())
        }
        .accessibilityIdentifier("import.machine")
    }

    @ViewBuilder
    private var list: some View {
        if let current, !current.online {
            Text(DraftBlock.away(current.name).words).font(.subheadline).foregroundStyle(MycoColor.muted)
        } else if let problem {
            FailureLine(failure: problem, id: "import.problem") { attempt += 1 }
        } else if info == nil {
            HStack(spacing: 8) {
                ProgressView().controlSize(.small)
                Text(L("正在问那台电脑…", "Asking that computer…")).font(.subheadline).foregroundStyle(MycoColor.muted)
            }
        } else if sessions.isEmpty {
            Text(L("那台电脑上还没有 Claude Code、Codex 的会话。", "That computer has no Claude Code or Codex sessions yet."))
                .font(.subheadline).foregroundStyle(MycoColor.muted)
        } else {
            VStack(spacing: 0) {
                ForEach(sessions) { found in
                    row(found)
                    if found.id != sessions.last?.id { Divider().overlay(MycoColor.line) }
                }
            }
            .padding(.horizontal, 12)
            .background(MycoColor.card, in: RoundedRectangle(cornerRadius: 12, style: .continuous))
        }
    }

    private func row(_ found: MachineSession) -> some View {
        let joined = found.joined != nil || found.joinedElsewhere == true
        return HStack(alignment: .top, spacing: 10) {
            VStack(alignment: .leading, spacing: 3) {
                Text(NewConversation.name(ofSession: found.title) ?? L("（没有标题）", "(untitled)"))
                    .font(.subheadline).foregroundStyle(joined ? MycoColor.muted : MycoColor.fg).lineLimit(2)
                Text([NewConversation.label(of: found.cli), NewConversation.shortFolder(found.workdir), found.lastActive.map { RelativeTime.short($0) }]
                    .compactMap { $0 }.joined(separator: " · "))
                    .font(.caption).foregroundStyle(MycoColor.muted).lineLimit(1)
            }
            Spacer(minLength: 0)
            if joined {
                Text(L("已接入", "In")).font(.footnote).foregroundStyle(MycoColor.faint).padding(.top, 4)
            } else if busy == found.id {
                ProgressView().controlSize(.small).padding(.top, 4)
            } else {
                Button(L("接入", "Bring in")) { bringIn(found) }
                    .buttonStyle(QuietButtonStyle())
                    .disabled(busy != nil)
                    .accessibilityIdentifier("import.join." + found.sessionId)
            }
        }
        .padding(.vertical, 10)
    }

    private func load() async {
        guard let current, current.online else { return }
        loading = true
        problem = nil
        defer { loading = false }
        do {
            info = try await ConversationStart.info(of: current.id, hub: session.hub)
        } catch is CancellationError {
        } catch {
            info = nil
            problem = Failure.of(error, canRetry: true)
        }
    }

    private func bringIn(_ found: MachineSession) {
        guard let current else { return }
        busy = found.id
        failure = nil
        let router = router
        Task {
            do {
                let agent = try await session.bringIn(found, on: current.id, to: project)
                let leads = project.flatMap { session.project($0) }.flatMap { session.coordinator(of: $0) } == agent
                dismiss()
                if let project {
                    router.show([.project(project)] + (leads ? [] : [.agent(agent, focus: nil)]), in: .projects)
                } else {
                    router.show([.agent(agent, focus: nil)], in: .chats)
                }
            } catch {
                failure = Failure.of(error)
            }
            busy = nil
        }
    }
}
