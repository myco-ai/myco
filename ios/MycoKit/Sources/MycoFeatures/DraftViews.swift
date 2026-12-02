import SwiftUI
import PhotosUI
import UniformTypeIdentifiers
import MycoAPI
import MycoCore
import MycoUI

/// A new conversation before it exists (the desktop app's draft): the
/// input is ready, where it runs is picked already (a chip each for the
/// computer, the AI and the folder, a tap to change), and the first
/// message starts it. What was sent shows at once while the session is
/// made; then its conversation takes this page's place.
struct DraftConversationScreen: View {
    let project: String?
    @Environment(WorkspaceSession.self) private var session

    var body: some View {
        DraftBody(model: session.draft(in: project), project: project)
    }
}

private struct DraftBody: View {
    @Bindable var model: DraftConversationModel
    let project: String?
    @Environment(WorkspaceSession.self) private var session
    @Environment(Router.self) private var router
    @State private var picking = FilePicking()
    @State private var typingFolder = false
    @State private var typed = ""

    private var job: DraftConversationModel.Job? { model.job }
    /// What was sent stands on the page: the session is being made, or
    /// it was and only the rest is to be tried again.
    private var showsSent: Bool { job.map { model.locked || $0.done } ?? false }
    private var composing: Bool { !(job?.busy ?? false) && !(job?.done ?? false) && !model.locked }

    var body: some View {
        ScrollView {
            VStack(alignment: .leading, spacing: Space.l) {
                if let job, showsSent {
                    sent(job)
                } else {
                    empty
                }
            }
            .padding(.horizontal, Space.page)
            .padding(.top, Space.l)
            .padding(.bottom, Space.xl)
        }
        .scrollDismissesKeyboard(.interactively)
        .background(MycoColor.bg)
        .safeAreaInset(edge: .bottom, spacing: 0) {
            if composing { bottom }
        }
        .navigationBarTitleDisplayMode(.inline)
        .solidTopBar()
        .toolbar {
            ToolbarItem(placement: .principal) {
                BarTitle(job?.title ?? L("新会话", "New conversation"), subtitle: subtitle)
            }
            ToolbarItem(placement: .topBarTrailing) {
                Button {
                    router.sheet = .importSession(project: project)
                } label: {
                    Image(systemName: "square.and.arrow.down")
                }
                .accessibilityLabel(L("导入已有会话", "Bring in a session"))
                .accessibilityIdentifier("draft.import")
            }
        }
        .modifier(FilePickers(picking: $picking, add: { data, name, type in await model.attach(data, name: name, contentType: type) },
                              couldNotRead: { model.couldNotRead($0) }))
        .alert(L("填一个文件夹", "Type a folder"), isPresented: $typingFolder) {
            TextField(L("比如 ~/code/我的项目", "e.g. ~/code/my-project"), text: $typed)
                .textInputAutocapitalization(.never)
                .autocorrectionDisabled()
            Button(L("好", "OK")) {
                let dir = typed.trimmingCharacters(in: .whitespacesAndNewlines)
                if !dir.isEmpty { model.pickedFolder = dir }
            }
            Button(L("取消", "Cancel"), role: .cancel) {}
        } message: {
            if let info = model.info, info.dirs != ["~"] {
                Text(L("只允许在这里开工：\(info.dirs.joined(separator: "、"))", "Only in: \(info.dirs.joined(separator: ", "))"))
            }
        }
        // What the computer allows and has, asked once it is on screen
        // (and again for another computer).
        .task(id: model.machine?.id) { await model.loadInfo() }
        // A start that ended while the page was away is not shown again:
        // the next one starts empty.
        .onAppear {
            if model.job?.done == true { model.clear() }
        }
        // Started: its conversation takes this page's place.
        .onChange(of: job?.done) { _, done in
            guard done == true, let agent = job?.agent else { return }
            let leads = project.flatMap { session.project($0) }.flatMap { session.coordinator(of: $0) } == agent
            model.clear()
            router.started(agent, leads: leads)
        }
        .sensoryFeedback(.success, trigger: job?.message != nil) { _, now in now }
    }

    private var subtitle: String {
        if job?.busy == true || job?.done == true { return L("处理中", "Working") }
        if let project, let found = session.project(project) {
            let title = found.title.isEmpty ? found.name : found.title
            return L("在「\(title)」里", "In “\(title)”")
        }
        return L("发出第一条消息时开始", "Starts with your first message")
    }

    // MARK: Before the first message

    private var empty: some View {
        VStack(alignment: .leading, spacing: Space.m) {
            VStack(alignment: .leading, spacing: 6) {
                Text(L("想让它做什么？", "What should it do?")).font(.title3.weight(.semibold)).foregroundStyle(MycoColor.fg)
                Text(L("一句话就行。电脑、AI 和文件夹已经选好，在下面点一下能改。",
                       "A sentence is enough. Its computer, AI and folder are picked below; tap one to change it."))
                    .font(.subheadline).foregroundStyle(MycoColor.muted)
                    .fixedSize(horizontal: false, vertical: true)
            }
            .padding(.top, Space.xl)
            // Other ways in, as quiet cards: sessions on a computer, and
            // AIs in the cloud (one sentence and they join).
            VStack(spacing: Space.s) {
                TipCard(
                    symbol: "laptopcomputer", title: L("接入电脑上已有的会话", "Bring in a session on a computer"),
                    note: recentCount > 0
                        ? L("最近有 \(recentWords) 个 Claude Code、Codex 会话还没接进来", "\(recentWords) recent Claude Code and Codex sessions aren't in yet")
                        : L("Claude Code、Codex 里已经在聊的，接进来接着用", "Claude Code and Codex sessions you already have, brought in as they are"),
                    id: "draft.recent"
                ) { router.sheet = .importSession(project: project) }
                TipCard(
                    symbol: "cloud", title: L("把云端的 AI 也拉进来", "Bring in AIs from the cloud"),
                    note: L("claude.ai、Grok、Muse…发一句话就自己加入", "claude.ai, Grok, Muse… one sentence and they join"),
                    id: "draft.cloud"
                ) { router.sheet = project.map { SheetRoute.invite(project: $0) } ?? .addAgent }
            }
            if let failure = job?.failure, !model.locked {
                FailureLine(failure: failure)
                    .padding(.top, Space.s)
                    .accessibilityIdentifier("draft.failure")
            }
        }
    }

    private var recentCount: Int {
        model.info?.sessions.filter { $0.joined == nil && $0.joinedElsewhere != true && $0.auto != true }.count ?? 0
    }

    private var recentWords: String { recentCount > 99 ? "99+" : String(recentCount) }

    // MARK: Once sent

    @ViewBuilder
    private func sent(_ job: DraftConversationModel.Job) -> some View {
        VStack(alignment: .trailing, spacing: 6) {
            if !job.body.isEmpty {
                MyBubble(job.body)
            }
            ForEach(job.files) { file in
                Label(file.name, systemImage: "paperclip")
                    .font(.footnote).foregroundStyle(MycoColor.fg2).lineLimit(1)
                    .padding(.horizontal, 12).padding(.vertical, 7)
                    .background(MycoColor.pill, in: Capsule())
            }
            if job.busy {
                TimelineView(.periodic(from: job.startedAt, by: 1)) { context in
                    let seconds = max(0, Int(context.date.timeIntervalSince(job.startedAt)))
                    HStack(spacing: 6) {
                        ProgressView().controlSize(.mini)
                        Text(stepWords(job.step) + (seconds >= 3 ? " · " + L("\(seconds) 秒", "\(seconds)s") : ""))
                    }
                    .font(.footnote).foregroundStyle(MycoColor.muted)
                }
                .accessibilityIdentifier("draft.working")
            }
        }
        .frame(maxWidth: .infinity, alignment: .trailing)
        .accessibilityIdentifier("draft.sent")
        if let failure = job.failure, !job.busy {
            VStack(alignment: .leading, spacing: Space.s) {
                if job.uncertain {
                    Text(L("不确定这条发出去没有。再试只会发这一条，不会重复。",
                           "It may or may not have gone. Trying again sends this one only, never twice."))
                        .font(.footnote).foregroundStyle(MycoColor.muted)
                        .fixedSize(horizontal: false, vertical: true)
                }
                FailureLine(failure: failure, id: "draft.failure") { model.send() }
                if let agent = job.agent {
                    // The session is there: it can be talked to as it is.
                    Button(L("先打开这个会话", "Open the conversation")) {
                        model.clear()
                        router.started(agent, leads: false)
                    }
                    .buttonStyle(QuietButtonStyle())
                    .accessibilityIdentifier("draft.open")
                }
            }
        }
    }

    private func stepWords(_ step: DraftConversationModel.Job.Step) -> String {
        switch step {
        case .starting: return L("正在那台电脑上开会话", "Starting the session on that computer")
        case .joiningProject: return L("正在加入项目", "Joining the project")
        case .sending: return L("正在发出第一条消息", "Sending the first message")
        }
    }

    // MARK: The input

    private var bottom: some View {
        VStack(alignment: .leading, spacing: Space.s) {
            notes
            chips
            ComposerView(
                text: $model.text,
                placeholder: L("说说要做什么…", "Say what to do…"),
                mode: .send, enabled: model.canSend, submitLabel: L("发送并开始", "Send and start"),
                queueTitle: L("发送并开始", "Send and start"),
                files: trayFiles, fileNote: fileNote,
                attachLabel: L("加图片或文件", "Add pictures or files"), removeLabel: L("不发这个", "Remove"), retryLabel: L("再传一次", "Try again"),
                attachChoices: $picking.choices,
                onSubmit: {
                    ConversationBody.dismissKeyboard()
                    model.send()
                },
                onQueue: { model.send() },
                onRemoveFile: { model.removePending($0) },
                onRetryFile: { id in Task { await model.retryPending(id) } })
        }
        .padding(.top, Space.s)
        .background(MycoColor.bg)
    }

    /// Why it cannot go yet, and an AI that is not ready there.
    @ViewBuilder
    private var notes: some View {
        // (what is wrong with the folder is said once something is typed)
        let block = model.block.flatMap { blockAlways($0) || !model.text.isEmpty ? $0 : nil }
        let lines = VStack(alignment: .leading, spacing: 6) {
            if let block {
                Text(block.words).font(.footnote).foregroundStyle(MycoColor.fg2)
                    .fixedSize(horizontal: false, vertical: true)
                    .accessibilityIdentifier("draft.block")
            }
            if let note = model.aiNote {
                Text(note.words).font(.footnote).foregroundStyle(MycoColor.fg2)
                if let command = note.command, !command.isEmpty {
                    CopyCommand(command)
                }
            }
            if let problem = model.readProblem {
                Text(problem.words).font(.footnote).foregroundStyle(MycoColor.red)
            }
        }
        if block != nil || model.aiNote != nil || model.readProblem != nil {
            lines
                .padding(12)
                .frame(maxWidth: .infinity, alignment: .leading)
                .background(MycoColor.pill, in: RoundedRectangle(cornerRadius: 12, style: .continuous))
                .padding(.horizontal, 12)
        }
    }

    /// Said before anything is typed: the computer itself is the problem.
    private func blockAlways(_ block: DraftBlock) -> Bool {
        switch block {
        case .noComputer, .away, .cannotStart: return true
        case .outside, .pickFolder: return false
        }
    }

    // MARK: Where it runs

    private var chips: some View {
        ScrollView(.horizontal, showsIndicators: false) {
            HStack(spacing: 6) {
                machineChip
                aiChip
                folderChip
            }
            .padding(.horizontal, 12)
        }
    }

    private var machineChip: some View {
        Menu {
            Section(L("在哪台电脑上跑", "Which computer it runs on")) {
                ForEach(model.machines) { machine in
                    Button {
                        model.pickedMachine = machine.id
                    } label: {
                        if machine.id == model.machine?.id {
                            Label(machine.name, systemImage: "checkmark")
                        } else if !machine.online {
                            Text(machine.name + " · " + L("不在线", "Away"))
                        } else {
                            Text(machine.name)
                        }
                    }
                }
            }
            Section(L("也可以", "Or")) {
                Button(L("导入已有会话…", "Bring in a session…"), systemImage: "square.and.arrow.down") {
                    router.sheet = .importSession(project: project)
                }
                Button(L("连一台电脑…", "Connect a computer…"), systemImage: "plus") {
                    router.sheet = .addComputer(project: project)
                }
                Button(L("云端或别处的 AI…", "An AI in the cloud or elsewhere…"), systemImage: "cloud") {
                    router.sheet = project.map { SheetRoute.invite(project: $0) } ?? .addAgent
                }
            }
        } label: {
            Chip(symbol: "desktopcomputer", text: model.machine?.name ?? L("没有电脑", "No computer"),
                 dim: model.machine.map { !$0.online } ?? true)
        }
        .accessibilityLabel(L("在哪台电脑上跑：\(model.machine?.name ?? "")", "Computer: \(model.machine?.name ?? "")"))
        .accessibilityIdentifier("draft.machine")
    }

    private var aiChip: some View {
        let short = NewConversation.shortList(picked: model.cli, info: model.info)
        let rest = NewConversation.clis.map(\.cli).filter { !short.contains($0) }
        return Menu {
            Section(L("用哪个 AI", "Which AI")) {
                ForEach(short, id: \.self) { cli in aiButton(cli) }
            }
            if !rest.isEmpty {
                Menu(L("更多", "More")) {
                    ForEach(rest, id: \.self) { cli in aiButton(cli) }
                }
            }
        } label: {
            Chip(symbol: "sparkles", text: NewConversation.label(of: model.cli), dim: false)
        }
        .accessibilityLabel(L("用哪个 AI：\(NewConversation.label(of: model.cli))", "AI: \(NewConversation.label(of: model.cli))"))
        .accessibilityIdentifier("draft.ai")
    }

    private func aiButton(_ cli: String) -> some View {
        let state = model.info?.ais.first { $0.cli == cli }?.state
        let label = NewConversation.label(of: cli) + (state == "missing" ? " · " + L("没装", "Not installed")
            : state == "signed_out" ? " · " + L("没登录", "Signed out") : "")
        return Button {
            model.cli = cli
        } label: {
            if cli == model.cli { Label(label, systemImage: "checkmark") } else { Text(label) }
        }
    }

    private var folderChip: some View {
        let folder = model.folder
        let text = folder.isEmpty
            ? (model.makesFolder ? L("新文件夹", "New folder") : L("选文件夹", "Pick a folder"))
            : NewConversation.shortFolder(folder)
        return Menu {
            Section(L("在哪个文件夹干活", "Which folder it works in")) {
                if model.makesFolder {
                    Button {
                        model.pickedFolder = ""
                    } label: {
                        let words = L("新建一个文件夹", "A new folder") + "  " + NewConversation.shortFolder(model.newFolder)
                        if folder.isEmpty { Label(words, systemImage: "checkmark") } else { Text(words) }
                    }
                }
                ForEach(folderChoices, id: \.self) { dir in
                    Button {
                        model.pickedFolder = dir
                    } label: {
                        if dir == folder {
                            Label(NewConversation.shortFolder(dir), systemImage: "checkmark")
                        } else {
                            Text(NewConversation.shortFolder(dir))
                        }
                    }
                }
                Button(L("填一个文件夹…", "Type a folder…"), systemImage: "pencil") {
                    typed = folder
                    typingFolder = true
                }
            }
        } label: {
            Chip(symbol: "folder", text: text, dim: false)
        }
        .accessibilityLabel(L("在哪个文件夹：\(text)", "Folder: \(text)"))
        .accessibilityIdentifier("draft.folder")
    }

    /// The folder in use, the ones other conversations work in there,
    /// each once.
    private var folderChoices: [String] {
        var all: [String] = []
        for dir in [model.folder] + model.usedFolders where !dir.isEmpty && !all.contains(dir) {
            all.append(dir)
        }
        return all
    }

    // MARK: Files

    private var trayFiles: [TrayFile] {
        model.pending.map { file in
            let state: TrayFile.State
            switch file.state {
            case .uploading: state = .uploading
            case .ready: state = .ready
            case .failed: state = .failed
            }
            return TrayFile(id: file.id, name: file.name, preview: file.preview, state: state)
        }
    }

    private var fileNote: String? {
        for file in model.pending {
            if case .failed(let reason) = file.state { return reason }
        }
        return nil
    }
}

/// A small rounded button under the input that says one choice and
/// opens the others.
private struct Chip: View {
    let symbol: String
    let text: String
    let dim: Bool

    var body: some View {
        HStack(spacing: 5) {
            Image(systemName: symbol).font(.caption.weight(.semibold))
            Text(text).font(.footnote.weight(.medium)).lineLimit(1)
            Image(systemName: "chevron.up.chevron.down").font(.system(size: 9, weight: .semibold)).opacity(0.6)
        }
        .foregroundStyle(dim ? MycoColor.muted : MycoColor.fg2)
        .padding(.horizontal, 11)
        .frame(height: 32)
        .background(MycoColor.pill, in: Capsule())
        .contentShape(Capsule())
    }
}

/// Another way in, as a quiet card: a symbol, what it is, a line on it.
struct TipCard: View {
    let symbol: String
    let title: String
    let note: String
    let id: String
    let action: () -> Void

    var body: some View {
        Button(action: action) {
            HStack(spacing: 12) {
                Image(systemName: symbol).font(.body).foregroundStyle(MycoColor.fg2).frame(width: 26)
                VStack(alignment: .leading, spacing: 2) {
                    Text(title).font(.subheadline.weight(.medium)).foregroundStyle(MycoColor.fg)
                    Text(note).font(.footnote).foregroundStyle(MycoColor.muted).lineLimit(2)
                        .fixedSize(horizontal: false, vertical: true)
                }
                Spacer(minLength: 0)
                Image(systemName: "chevron.right").font(.footnote.weight(.semibold)).foregroundStyle(MycoColor.faint)
            }
            .padding(14)
            .frame(maxWidth: .infinity, alignment: .leading)
            .background(MycoColor.card, in: RoundedRectangle(cornerRadius: 14, style: .continuous))
            .overlay { RoundedRectangle(cornerRadius: 14, style: .continuous).stroke(MycoColor.line, lineWidth: 1) }
            .contentShape(Rectangle())
        }
        .buttonStyle(PressScaleStyle())
        .accessibilityIdentifier(id)
    }
}

/// A command to run on a computer, with a button that copies it.
struct CopyCommand: View {
    let command: String
    @State private var copied = false

    init(_ command: String) {
        self.command = command
    }

    var body: some View {
        HStack(spacing: 8) {
            Text(command).font(.caption.monospaced()).foregroundStyle(MycoColor.fg).lineLimit(2)
                .textSelection(.enabled)
            Spacer(minLength: 0)
            Button {
                UIPasteboard.general.string = command
                copied = true
            } label: {
                Image(systemName: copied ? "checkmark" : "square.on.square").font(.footnote)
                    .foregroundStyle(copied ? MycoColor.green : MycoColor.muted)
                    .frame(width: 30, height: 30)
                    .contentShape(Rectangle())
            }
            .buttonStyle(.plain)
            .accessibilityLabel(L("复制命令", "Copy the command"))
        }
        .padding(.leading, 10)
        .background(MycoColor.card, in: RoundedRectangle(cornerRadius: 8, style: .continuous))
        .sensoryFeedback(.success, trigger: copied) { _, now in now }
    }
}

// MARK: Picking files

/// Which picker is up: the photo library, Files, or the camera.
struct FilePicking {
    var photos = false
    var files = false
    var camera = false
}

extension SwiftUI.Binding where Value == FilePicking {
    /// What a plus button offers, each opening its picker.
    @MainActor
    var choices: [AttachChoice] {
        var all = [AttachChoice(id: "photos", title: L("照片图库", "Photo Library"), systemImage: "photo.on.rectangle") { wrappedValue.photos = true }]
        if UIImagePickerController.isSourceTypeAvailable(.camera) {
            all.append(AttachChoice(id: "camera", title: L("拍照", "Take Photo"), systemImage: "camera") { wrappedValue.camera = true })
        }
        all.append(AttachChoice(id: "files", title: L("选文件", "Choose Files"), systemImage: "folder") { wrappedValue.files = true })
        return all
    }
}

/// The three pickers, each handing what was picked over read: pictures
/// as something every agent can read (a phone's own format and its
/// largest photos made into a JPEG of sensible size), files as they are.
struct FilePickers: ViewModifier {
    @SwiftUI.Binding var picking: FilePicking
    let add: @MainActor (Data, String, String) async -> Void
    let couldNotRead: @MainActor (String) -> Void
    @State private var picked: [PhotosPickerItem] = []

    func body(content: Content) -> some View {
        content
            .photosPicker(isPresented: $picking.photos, selection: $picked, maxSelectionCount: 9, matching: .images, preferredItemEncoding: .compatible)
            .onChange(of: picked) { _, items in
                guard !items.isEmpty else { return }
                picked = []
                Task { await addPhotos(items) }
            }
            .fileImporter(isPresented: $picking.files, allowedContentTypes: [.item], allowsMultipleSelection: true) { result in
                guard case .success(let urls) = result else { return }
                for url in urls { Task { await addFile(url) } }
            }
            .fullScreenCover(isPresented: $picking.camera) {
                CameraPicker { image in
                    guard let data = image.jpegData(compressionQuality: 0.9) else { return }
                    Task { await addPicture(data, name: ConversationBody.pictureName(L("照片", "photo"), at: Date(), index: 0)) }
                }
                .ignoresSafeArea()
            }
    }

    private func addPhotos(_ items: [PhotosPickerItem]) async {
        let now = Date()
        for (index, item) in items.enumerated() {
            let name = ConversationBody.pictureName(L("照片", "photo"), at: now, index: index)
            guard let data = try? await item.loadTransferable(type: Data.self) else {
                couldNotRead(name)
                continue
            }
            await addPicture(data, name: name)
        }
    }

    private func addPicture(_ data: Data, name: String) async {
        guard let prepared = await Task.detached(operation: { Pictures.prepared(data) }).value else {
            couldNotRead(name)
            return
        }
        let add = add
        Task { await add(prepared.data, name + "." + prepared.fileExtension, prepared.contentType) }
    }

    private func addFile(_ url: URL) async {
        let name = url.lastPathComponent
        let read = await Task.detached { () -> Data? in
            let scoped = url.startAccessingSecurityScopedResource()
            defer { if scoped { url.stopAccessingSecurityScopedResource() } }
            return try? Data(contentsOf: url, options: .mappedIfSafe)
        }.value
        guard let read else {
            couldNotRead(name)
            return
        }
        let type = UTType(filenameExtension: url.pathExtension)?.preferredMIMEType ?? "application/octet-stream"
        await add(read, name, type)
    }
}
