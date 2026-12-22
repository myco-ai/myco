import SwiftUI
import MycoAPI
import MycoCore
import MycoUI

/// Chats: everything I talk to directly, most recent first.
struct ChatsScreen: View {
    @Environment(WorkspaceSession.self) private var session
    @Environment(Router.self) private var router
    @Environment(AppModel.self) private var app
    @State private var query = ""
    /// The row just tapped, lit until its conversation is come back from.
    @State private var opening: String?

    var body: some View {
        // (my superagent is not one of the chats: it is the orb in the tab bar)
        let rows = session.chatRows.filter { $0.party != session.superagent.agent }
            .filter { query.isEmpty || $0.title.localizedCaseInsensitiveContains(query) }
        Group {
            if query.trimmingCharacters(in: .whitespaces).isEmpty {
                list(rows)
            } else {
                SearchResults(query: query, chats: rows)
            }
        }
        .workspaceChrome(title: L("聊天", "Chats"), add: true, members: true)
        .searchable(text: $query, placement: .navigationBarDrawer(displayMode: .automatic), prompt: L("搜索会话、项目和消息", "Search conversations, projects and messages"))
        // (the workspace is asked a moment after typing stops)
        .task(id: query) {
            try? await Task.sleep(for: .milliseconds(300))
            guard !Task.isCancelled else { return }
            await session.search.search(query)
        }
    }

    private func list(_ rows: [ChatRow]) -> some View {
        let pins = app.pinnedChats(in: session.id)
        let pinned = Set(pins)
        return List(ChatPins.ordered(rows, pinned: pins)) { row in
            let isPinned = pinned.contains(row.id)
            Button {
                // The row stays lit while its conversation opens, and fades
                // when it is come back to: the tap is seen, however quick.
                opening = row.id
                CallTimeline.beginOpening()
                switch row.target {
                case .project(let name): router.push(.project(name))
                case .agent(let name):
                    session.conversation(with: name).prime()
                    router.push(.agent(name, focus: nil))
                }
            } label: {
                PersonRow(
                    face: row.face.map(AvatarView.Face.of) ?? .computer,
                    title: row.title, subtitle: row.subtitle,
                    trailing: row.updatedAt.map { RelativeTime.short($0) },
                    tone: StatusTone.of(row.state), away: row.away, unread: row.unread,
                    muted: app.isMuted(row.party, in: session.id),
                    pinned: isPinned,
                    // A project's row is its coordinator's conversation:
                    // said, so it is not taken for an agent's own.
                    tag: row.isProject ? L("项目", "Project") : nil)
            }
            .buttonStyle(RowButtonStyle())
            .listRowInsets(EdgeInsets(top: 9, leading: 16, bottom: 9, trailing: 16))
            .listRowBackground(opening == row.id ? MycoColor.pill : MycoColor.bg)
            .listRowSeparator(.hidden)
            .swipeActions(edge: .leading, allowsFullSwipe: true) {
                Button {
                    withAnimation { app.setPinned(!isPinned, chat: row.id, in: session.id) }
                } label: {
                    Label(isPinned ? L("取消置顶", "Unpin") : L("置顶", "Pin"), systemImage: isPinned ? "pin.slash" : "pin")
                }
                .tint(MycoColor.accent)
            }
            .swipeActions(edge: .trailing, allowsFullSwipe: false) {
                let muted = app.isMuted(row.party, in: session.id)
                Button {
                    app.setMuted(!muted, row.party, in: session.id)
                } label: {
                    Label(muted ? L("恢复通知", "Unmute") : L("免打扰", "Mute"), systemImage: muted ? "bell" : "bell.slash")
                }
                .tint(MycoColor.muted)
            }
            .contextMenu {
                Button(isPinned ? L("取消置顶", "Unpin") : L("置顶", "Pin to the top"), systemImage: isPinned ? "pin.slash" : "pin") {
                    withAnimation { app.setPinned(!isPinned, chat: row.id, in: session.id) }
                }
                if case .agent(let name) = row.target {
                    Button(L("看资料", "About"), systemImage: "person.crop.circle") { router.sheet = .memberCard(name) }
                }
                // Nothing from this one is announced; its dot still shows.
                if app.isMuted(row.party, in: session.id) {
                    Button(L("恢复通知", "Unmute"), systemImage: "bell") { app.setMuted(false, row.party, in: session.id) }
                } else {
                    Button(L("免打扰", "Mute"), systemImage: "bell.slash") { app.setMuted(true, row.party, in: session.id) }
                }
                Button(L("复制名字", "Copy name"), systemImage: "doc.on.doc") { UIPasteboard.general.string = row.title }
            }
            .accessibilityIdentifier("chat." + row.id)
        }
        // Back from the conversation: its row's light fades.
        .onChange(of: router.chatsPath.isEmpty) { _, back in
            guard back, opening != nil else { return }
            withAnimation(.easeOut(duration: 0.4).delay(0.2)) { opening = nil }
        }
        .listStyle(.plain)
        .scrollContentBackground(.hidden)
        .background(MycoColor.bg)
        .overlay {
            if session.loadedAt != nil, rows.isEmpty {
                if query.isEmpty {
                    EmptyState(
                        face: .mushroom(MushroomLook(seed: session.name)), title: L("新建一个会话，直接聊", "Start a conversation and talk"),
                        note: L("把一句话发给任何一个 AI 会话，它就会加入。", "Send one sentence to any AI session and it joins."),
                        buttonTitle: L("新建会话", "New conversation")) { router.push(.draft(project: nil)) }
                } else {
                    EmptyState(symbol: "magnifyingglass", title: L("没有匹配的聊天", "No matching chats"))
                }
            }
        }
    }
}

/// What the chats page's search finds (the desktop app's ⌘K): the chats
/// whose names say it, members, projects, and the messages of my
/// conversations that say it, each opening where it was said.
private struct SearchResults: View {
    let query: String
    let chats: [ChatRow]
    @Environment(WorkspaceSession.self) private var session
    @Environment(Router.self) private var router

    var body: some View {
        let search = session.search
        let names = Set(chats.compactMap { row -> String? in if case .agent(let name) = row.target { return name } else { return nil } })
        let members = search.members(query).filter { !names.contains($0.agent.name) }.prefix(6)
        let projects = search.projects(query).prefix(6)
        let found = search.query == query.trimmingCharacters(in: .whitespacesAndNewlines) ? search.messages : []
        List {
            if !chats.isEmpty {
                Section {
                    ForEach(chats.prefix(6)) { row in
                        Button {
                            switch row.target {
                            case .project(let name): router.push(.project(name))
                            case .agent(let name): router.push(.agent(name, focus: nil))
                            }
                        } label: {
                            PersonRow(face: row.face.map(AvatarView.Face.of) ?? .computer, title: row.title, subtitle: row.subtitle)
                        }
                        .buttonStyle(RowButtonStyle()).modifier(ResultRow())
                    }
                } header: { header(L("聊天", "Chats")) }
            }
            if !members.isEmpty {
                Section {
                    ForEach(members) { status in
                        Button {
                            router.push(.agent(status.agent.name, focus: nil))
                        } label: {
                            PersonRow(face: AvatarView.Face.of(status.agent), title: session.displayName(of: status.agent.name), subtitle: status.agent.description)
                        }
                        .buttonStyle(RowButtonStyle()).modifier(ResultRow())
                        .accessibilityIdentifier("search.member")
                    }
                } header: { header(L("会话", "Conversations")) }
            }
            if !projects.isEmpty {
                Section {
                    ForEach(projects) { project in
                        Button {
                            router.push(.project(project.name))
                        } label: {
                            PersonRow(face: .mushroom(MushroomLook(seed: project.name)), title: project.title.isEmpty ? project.name : project.title, subtitle: project.goal ?? "")
                        }
                        .buttonStyle(RowButtonStyle()).modifier(ResultRow())
                        .accessibilityIdentifier("search.project")
                    }
                } header: { header(L("项目", "Projects")) }
            }
            Section {
                if query.trimmingCharacters(in: .whitespaces).count < 2 {
                    Text(L("再多打一个字，就会搜消息", "One more letter and messages are searched too"))
                        .font(.footnote).foregroundStyle(MycoColor.muted).modifier(ResultRow())
                } else if search.searching && found.isEmpty {
                    HStack(spacing: 8) {
                        ProgressView().controlSize(.small)
                        Text(L("正在搜消息…", "Searching messages…")).font(.footnote).foregroundStyle(MycoColor.muted)
                    }
                    .modifier(ResultRow())
                } else if let failure = search.failure {
                    FailureLine(failure: failure, onRetry: { Task { await search.search(query) } }).modifier(ResultRow())
                } else if found.isEmpty {
                    Text(L("消息里没有搜到", "No messages say it")).font(.footnote).foregroundStyle(MycoColor.muted).modifier(ResultRow())
                }
                ForEach(found) { hit in
                    Button {
                        router.findOnOpen = (message: hit.id, query: query.trimmingCharacters(in: .whitespacesAndNewlines))
                        router.push(.agent(hit.party, focus: hit.id))
                    } label: {
                        HStack(alignment: .top, spacing: 12) {
                            AvatarView(session.agent(hit.party).map(AvatarView.Face.of) ?? .computer, size: 36)
                            VStack(alignment: .leading, spacing: 3) {
                                HStack {
                                    Text(session.displayName(of: hit.party)).font(.subheadline.weight(.medium)).foregroundStyle(MycoColor.fg)
                                    Spacer(minLength: 0)
                                    Text(RelativeTime.short(hit.at)).font(.caption).foregroundStyle(MycoColor.faint)
                                }
                                Highlighted(text: (hit.from == session.me ? L("我：", "Me: ") : "") + hit.snippet, query: query)
                                    .font(.footnote).foregroundStyle(MycoColor.fg2).lineLimit(3)
                            }
                        }
                        .contentShape(Rectangle())
                    }
                    .buttonStyle(RowButtonStyle()).modifier(ResultRow())
                    .accessibilityIdentifier("search.message")
                }
            } header: { header(L("消息", "Messages")) }
        }
        .listStyle(.plain)
        .scrollContentBackground(.hidden)
        .background(MycoColor.bg)
        .accessibilityIdentifier("search.results")
    }

    private func header(_ text: String) -> some View {
        Text(text).font(.footnote).foregroundStyle(MycoColor.muted)
    }
}

private struct ResultRow: ViewModifier {
    func body(content: Content) -> some View {
        content
            .listRowInsets(EdgeInsets(top: 8, leading: 16, bottom: 8, trailing: 16))
            .listRowBackground(MycoColor.bg)
            .listRowSeparator(.hidden)
    }
}

/// Text with every place it says what was looked for in bold, in the
/// accent colour.
struct Highlighted: View {
    let text: String
    let query: String

    var body: some View {
        Text(attributed)
    }

    private var attributed: AttributedString {
        var string = AttributedString(text)
        let wanted = query.trimmingCharacters(in: .whitespacesAndNewlines)
        guard !wanted.isEmpty else { return string }
        var from = string.startIndex
        while let range = string[from...].range(of: wanted, options: [.caseInsensitive, .diacriticInsensitive]) {
            string[range].font = .footnote.weight(.semibold)
            string[range].foregroundColor = MycoColor.accent
            from = range.upperBound
        }
        return string
    }
}

/// Projects: each thing being done, and who is at work on it.
struct ProjectsScreen: View {
    @Environment(WorkspaceSession.self) private var session
    @Environment(Router.self) private var router

    var body: some View {
        List(session.projects) { project in
            let members = session.memberStatuses(of: project)
            let working = members.filter { $0.state == "working" }.count
            Button {
                router.push(.project(project.name))
            } label: {
                HStack(spacing: 12) {
                    VStack(alignment: .leading, spacing: 4) {
                        Text(project.title.isEmpty ? project.name : project.title)
                            .font(.body.weight(.medium)).foregroundStyle(MycoColor.fg).lineLimit(1)
                        if let goal = project.goal, !goal.isEmpty {
                            Text(goal).font(.subheadline).foregroundStyle(MycoColor.muted).lineLimit(1)
                        }
                        HStack(spacing: 8) {
                            AvatarStack(members.map { AvatarView.Face.of($0.agent) }, size: 22)
                            if working > 0 {
                                StatusDot(.working, size: 6)
                                Text(L("\(working) 个在干活", "\(working) at work")).font(.footnote).foregroundStyle(MycoColor.muted)
                            }
                        }
                        .padding(.top, 2)
                    }
                    Spacer(minLength: 8)
                    Image(systemName: "chevron.right").font(.footnote.weight(.semibold)).foregroundStyle(MycoColor.faint)
                }
                .padding(.vertical, 6)
                .contentShape(Rectangle())
            }
            .buttonStyle(RowButtonStyle())
            .listRowInsets(EdgeInsets(top: 9, leading: 16, bottom: 9, trailing: 16))
            .listRowBackground(MycoColor.bg)
            .listRowSeparator(.hidden)
            .accessibilityIdentifier("project." + project.name)
        }
        .listStyle(.plain)
        .scrollContentBackground(.hidden)
        .background(MycoColor.bg)
        .overlay {
            if session.loadedAt != nil, session.projects.isEmpty {
                EmptyState(
                    symbol: "square.stack.3d.up", title: L("还没有项目", "No projects yet"),
                    note: L("要几个 agent 一起做成一件事时，建一个项目，把它们拉进来。", "When several agents should get one thing done together, create a project and bring them in."),
                    buttonTitle: L("新建项目", "New project")) { router.sheet = .newProject }
            }
        }
        .workspaceChrome(title: L("项目", "Projects"), add: true)
    }
}

/// 工作台: what agents do with me besides talking, at a glance: what waits
/// for me (decisions, requests to approve), the workflows going and one
/// tap to run another, the pages made from apps and the apps to make one
/// from, the automations with when they run next. Each part leads to its
/// whole page. Members are on the chats page.
struct WorkbenchScreen: View {
    @Environment(WorkspaceSession.self) private var session
    @Environment(Router.self) private var router
    @Environment(\.scenePhase) private var scenePhase
    /// An app a page is being made from.
    @State private var using: AppTemplate?

    var body: some View {
        let front = scenePhase != .background
        ScrollView {
            VStack(alignment: .leading, spacing: 26) {
                waiting
                workflows
                apps
                automations
                usage
            }
            .padding(.horizontal, Space.page)
            .padding(.top, Space.m)
            .padding(.bottom, 28)
        }
        .background(MycoColor.bg)
        .workspaceChrome(title: L("工作台", "Workbench"), add: false)
        // Read now, and again now and then while it is in front.
        .task(id: front) {
            guard front else { return }
            while !Task.isCancelled {
                async let a: Void = session.automations.load()
                async let b: Void = session.apps.load()
                async let c: Void = session.workflows.load()
                async let d: Void = session.waiting.load()
                async let e: Void = session.usage.load()
                _ = await (a, b, c, d, e)
                try? await Task.sleep(for: .seconds(20))
            }
        }
        .sheet(item: $using) { app in
            UseAppSheet(app: app) { page in
                using = nil
                Task {
                    try? await Task.sleep(for: .milliseconds(500))
                    router.open(page: PageRoute(id: page.id))
                }
            }
        }
    }

    // MARK: Parts

    /// What waits for me: an agent asking, a task that failed, a
    /// workflow's decision, a request to approve.
    @ViewBuilder private var waiting: some View {
        let decisions = session.workflows.decisions
        let approvals = session.superagent.approvals
        let notices = session.waiting.waiting
        if !decisions.isEmpty || !approvals.isEmpty || !notices.isEmpty {
            VStack(alignment: .leading, spacing: 10) {
                head(L("等你处理", "Waiting for you"), count: decisions.count + approvals.count + notices.count)
                if !notices.isEmpty {
                    VStack(spacing: 0) {
                        ForEach(notices) { notice in
                            Button { open(notice) } label: { noticeLine(notice) }
                                .buttonStyle(RowButtonStyle())
                                .accessibilityIdentifier("workbench.notice")
                            if notice.id != notices.last?.id { Divider().overlay(MycoColor.line).padding(.leading, 30) }
                        }
                    }
                    .padding(.horizontal, 12)
                    .background(MycoColor.card, in: RoundedRectangle(cornerRadius: 14, style: .continuous))
                }
                ForEach(decisions) { decision in
                    DecisionCard(decision: decision, model: session.workflows, showRun: true)
                }
                if !approvals.isEmpty {
                    ApprovalStrip(model: session.superagent, agent: nil, name: "")
                }
            }
        }
    }

    private func noticeLine(_ notice: HubNotice) -> some View {
        HStack(alignment: .top, spacing: 10) {
            Image(systemName: notice.kind == "asking" ? "questionmark.bubble.fill" : notice.kind == "stuck" ? "hourglass" : "exclamationmark.circle.fill")
                .font(.subheadline)
                .foregroundStyle(notice.kind == "asking" ? MycoColor.amber : MycoColor.red)
                .frame(width: 20)
                .padding(.top, 2)
            VStack(alignment: .leading, spacing: 2) {
                Text(NoticesModel.words(notice) { session.displayName(of: $0) })
                    .font(.subheadline.weight(.medium)).foregroundStyle(MycoColor.fg).lineLimit(1)
                Text([notice.subject, notice.project, RelativeTime.short(notice.createdAt)].compactMap { $0 }.joined(separator: " · "))
                    .font(.caption).foregroundStyle(MycoColor.muted).lineLimit(1)
            }
            Spacer(minLength: 0)
            Image(systemName: "chevron.right").font(.caption.weight(.semibold)).foregroundStyle(MycoColor.faint).padding(.top, 6)
        }
        .padding(.vertical, 10)
        .contentShape(Rectangle())
    }

    /// Where a notice leads; opened, it is read.
    private func open(_ notice: HubNotice) {
        let target = notice.target ?? ""
        let parts = target.split(separator: ":", maxSplits: 1).map(String.init)
        let what = parts.first ?? "", name = parts.count > 1 ? parts[1] : ""
        switch what {
        case "agent": router.push(.agent(name, focus: notice.messageId))
        case "project": router.push(.project(name))
        case "workflow":
            let id = String(name.split(separator: "?").first ?? "")
            if let run = URLComponents(string: "x://y/?" + (name.split(separator: "?", maxSplits: 1).dropFirst().first.map(String.init) ?? ""))?
                .queryItems?.first(where: { $0.name == "run" })?.value {
                router.push(.workflowRun(run))
            } else if !id.isEmpty {
                router.push(.workflow(id))
            }
        case "superagent":
            if let agent = session.superagent.agent { router.sheet = .superagentChat(agent) }
        default: break
        }
        Task { await session.waiting.read(notice) }
    }

    /// The workflows: the runs going, step by step; one tap to run another.
    @ViewBuilder private var workflows: some View {
        let model = session.workflows
        if !model.unsupported {
            VStack(alignment: .leading, spacing: 10) {
                head(L("工作流", "Workflows"), more: .workflows, id: "workbench.workflows")
                let going = model.runs.filter(\.isGoing)
                if !going.isEmpty {
                    VStack(spacing: 0) {
                        ForEach(going.prefix(4)) { run in
                            Button { router.push(.workflowRun(run.id)) } label: { runLine(run) }
                                .buttonStyle(RowButtonStyle())
                            if run.id != going.prefix(4).last?.id { Divider().overlay(MycoColor.line).padding(.leading, 30) }
                        }
                    }
                    .padding(.horizontal, 12)
                    .background(MycoColor.card, in: RoundedRectangle(cornerRadius: 14, style: .continuous))
                }
                let list = model.list ?? []
                if list.isEmpty {
                    note(model.list == nil ? L("正在读…", "Reading…") : L("还没有工作流。在电脑上的「工作流」里挑一个现成的，或者让 agent 用 myco workflow 做一个。",
                                                                       "No workflows yet. Pick a ready-made one on the desktop, or ask an agent to make one with myco workflow."))
                } else {
                    ScrollView(.horizontal, showsIndicators: false) {
                        HStack(spacing: 8) {
                            ForEach(list) { workflow in
                                Button { router.push(.workflow(workflow.id)) } label: {
                                    HStack(spacing: 6) {
                                        Image(systemName: "play.fill").font(.system(size: 10, weight: .bold))
                                        Text(workflow.shownName).font(.subheadline.weight(.medium)).lineLimit(1)
                                        if let run = workflow.lastRun {
                                            StatusDot(run.status == "failed" ? .failed : run.isGoing ? .working : .idle, size: 6)
                                        }
                                    }
                                    .foregroundStyle(workflow.enabled ? MycoColor.fg : MycoColor.muted)
                                    .padding(.horizontal, 12).frame(minHeight: 34)
                                    .background(MycoColor.card, in: Capsule())
                                    .overlay(Capsule().strokeBorder(MycoColor.line))
                                }
                                .buttonStyle(PressScaleStyle())
                                .accessibilityIdentifier("workbench.workflow")
                            }
                        }
                    }
                    .scrollClipDisabled()
                }
            }
        }
    }

    private func runLine(_ run: WorkflowRun) -> some View {
        HStack(alignment: .top, spacing: 10) {
            StatusDot(run.status == "waiting" ? .attention : .working, size: 8).padding(.top, 6)
            VStack(alignment: .leading, spacing: 2) {
                Text(run.name).font(.subheadline.weight(.medium)).foregroundStyle(MycoColor.fg)
                let decisions = session.workflows.decisions.filter { $0.run.id == run.id }
                let at = (run.current ?? []).map { id in
                    run.steps?.first { $0.step == id }?.shownName ?? decisions.first { $0.step.step == id }?.step.shownName ?? id
                }.joined(separator: "、")
                Text([WorkflowsModel.words(of: run.status), at.isEmpty ? nil : L("在「\(at)」", "at \(at)"), RelativeTime.short(run.createdAt)]
                    .compactMap { $0 }.joined(separator: " · "))
                    .font(.caption).foregroundStyle(MycoColor.muted)
                if let asked = WorkflowRunScreen.asked(run) {
                    Text(asked).font(.footnote).foregroundStyle(MycoColor.fg2).lineLimit(1)
                }
            }
            Spacer(minLength: 0)
            Image(systemName: "chevron.right").font(.caption.weight(.semibold)).foregroundStyle(MycoColor.faint).padding(.top, 6)
        }
        .padding(.vertical, 10)
        .contentShape(Rectangle())
    }

    /// The pages made from apps, to open; the apps, to make one.
    @ViewBuilder private var apps: some View {
        let model = session.apps
        if !model.unsupported {
            VStack(alignment: .leading, spacing: 10) {
                head(L("应用", "Apps"), more: .apps, id: "workbench.apps")
                if !model.made.isEmpty {
                    ScrollView(.horizontal, showsIndicators: false) {
                        HStack(spacing: 10) {
                            ForEach(model.made.prefix(8)) { page in
                                Button { router.open(page: PageRoute(id: page.id)) } label: {
                                    VStack(alignment: .leading, spacing: 8) {
                                        AppIcon(app: model.app(of: page), size: 34)
                                        Text(page.name).font(.subheadline.weight(.medium)).foregroundStyle(MycoColor.fg).lineLimit(1)
                                        Text([page.template?.name ?? model.app(of: page)?.name, (page.updatedAt ?? page.createdAt).map { RelativeTime.short($0) }]
                                            .compactMap { $0 }.joined(separator: " · "))
                                            .font(.caption).foregroundStyle(MycoColor.muted).lineLimit(1)
                                    }
                                    .frame(width: 128, alignment: .leading)
                                    .padding(12)
                                    .background(MycoColor.card, in: RoundedRectangle(cornerRadius: 14, style: .continuous))
                                }
                                .buttonStyle(PressScaleStyle())
                                .accessibilityIdentifier("workbench.page")
                            }
                        }
                    }
                    .scrollClipDisabled()
                }
                let official = model.official
                if !official.isEmpty {
                    LazyVGrid(columns: [GridItem(.adaptive(minimum: 150), spacing: 8)], spacing: 8) {
                        ForEach(official.prefix(6)) { app in
                            Button { using = app } label: {
                                HStack(spacing: 10) {
                                    AppIcon(app: app, size: 30)
                                    VStack(alignment: .leading, spacing: 1) {
                                        Text(app.name).font(.subheadline).foregroundStyle(MycoColor.fg).lineLimit(1)
                                        Text(L("新建一份", "Make one")).font(.caption).foregroundStyle(MycoColor.accent)
                                    }
                                    Spacer(minLength: 0)
                                }
                                .padding(10)
                                .background(MycoColor.card, in: RoundedRectangle(cornerRadius: 12, style: .continuous))
                            }
                            .buttonStyle(PressScaleStyle())
                            .accessibilityIdentifier("workbench.app")
                        }
                    }
                } else if model.made.isEmpty {
                    note(L("还没有应用。", "No apps yet."))
                }
            }
        }
    }

    /// The automations: when each runs next, how the last went, on or off.
    @ViewBuilder private var automations: some View {
        let model = session.automations
        if !model.unsupported {
            VStack(alignment: .leading, spacing: 10) {
                head(L("自动化", "Automations"), more: .automations, id: "workbench.automations")
                let list = model.list ?? []
                if list.isEmpty {
                    note(L("让 agent 按时自己干活：比如每天早上汇总 issue、CI 失败时看日志。点「全部」从模板建一个。",
                           "Let agents work on their own schedule: a morning summary of issues, a look at the log when CI fails. Tap All to start from a template."))
                } else {
                    VStack(spacing: 0) {
                        ForEach(list.prefix(5)) { automation in
                            automationLine(automation, model)
                            if automation.id != list.prefix(5).last?.id { Divider().overlay(MycoColor.line).padding(.leading, 46) }
                        }
                    }
                    .padding(.horizontal, 12)
                    .background(MycoColor.card, in: RoundedRectangle(cornerRadius: 14, style: .continuous))
                }
            }
        }
    }

    private func automationLine(_ automation: Automation, _ model: AutomationsModel) -> some View {
        HStack(spacing: 12) {
            AutomationIcon(symbol: automation.webhook && automation.schedule == nil ? "bolt" : "clock", hook: nil)
                .opacity(automation.enabled ? 1 : 0.5)
            VStack(alignment: .leading, spacing: 2) {
                Text(automation.name).font(.subheadline.weight(.medium)).foregroundStyle(MycoColor.fg).lineLimit(1)
                Text([AutomationWords.standing(automation, now: Date()), automation.lastRun.map(AutomationWords.outcome)]
                    .compactMap { $0 }.joined(separator: " · "))
                    .font(.caption).foregroundStyle(MycoColor.muted).lineLimit(1)
            }
            Spacer(minLength: 0)
            Toggle("", isOn: SwiftUI.Binding(get: { automation.enabled }, set: { on in Task { await model.setEnabled(automation, on) } }))
                .labelsHidden().tint(MycoColor.accent)
                .accessibilityLabel(automation.name)
                .accessibilityIdentifier("workbench.automation.switch")
        }
        .padding(.vertical, 10)
        .contentShape(Rectangle())
        .onTapGesture { router.push(.automations) }
    }

    /// Where the workspace's tokens go: in total, a bar a day, who most.
    @ViewBuilder private var usage: some View {
        let model = session.usage
        if model.loaded, !model.unsupported {
            VStack(alignment: .leading, spacing: 10) {
                HStack(alignment: .firstTextBaseline) {
                    Text(L("用量", "Usage")).font(.title3.weight(.semibold)).foregroundStyle(MycoColor.fg)
                    Spacer(minLength: 0)
                    Picker("", selection: SwiftUI.Binding(get: { model.days }, set: { days in Task { await model.load(days: days) } })) {
                        Text(L("7 天", "7 d")).tag(7)
                        Text(L("30 天", "30 d")).tag(30)
                        Text(L("90 天", "90 d")).tag(90)
                    }
                    .pickerStyle(.segmented)
                    .frame(width: 170)
                    .accessibilityIdentifier("workbench.usage.days")
                }
                VStack(alignment: .leading, spacing: 12) {
                    HStack(alignment: .firstTextBaseline, spacing: 16) {
                        VStack(alignment: .leading, spacing: 2) {
                            Text(L("总 token", "Total tokens")).font(.caption).foregroundStyle(MycoColor.muted)
                            Text(UsageModel.compact(model.total.total)).font(.title2.weight(.semibold)).foregroundStyle(MycoColor.fg)
                                .accessibilityIdentifier("workbench.usage.total")
                        }
                        VStack(alignment: .leading, spacing: 2) {
                            Text(L("输出", "Output")).font(.caption).foregroundStyle(MycoColor.muted)
                            Text(UsageModel.compact(model.total.output)).font(.headline).foregroundStyle(MycoColor.fg2)
                        }
                        if model.total.cost > 0 {
                            VStack(alignment: .leading, spacing: 2) {
                                Text(L("费用（自报）", "Cost (reported)")).font(.caption).foregroundStyle(MycoColor.muted)
                                Text(String(format: "$%.2f", model.total.cost)).font(.headline).foregroundStyle(MycoColor.fg2)
                            }
                        }
                    }
                    if model.total.total == 0 {
                        Text(L("这段时间还没有会话报告用量（需要较新的 runner）。", "No conversation reported usage in this period (it needs a recent runner)."))
                            .font(.footnote).foregroundStyle(MycoColor.muted)
                    } else {
                        // A bar a day.
                        let peak = max(1, model.byDay.map(\.total).max() ?? 1)
                        HStack(alignment: .bottom, spacing: model.byDay.count > 31 ? 1 : 3) {
                            ForEach(model.byDay, id: \.day) { day in
                                RoundedRectangle(cornerRadius: 2, style: .continuous)
                                    .fill(MycoColor.accent.opacity(day.total == 0 ? 0.15 : 0.85))
                                    .frame(height: max(2, 56 * CGFloat(day.total) / CGFloat(peak)))
                                    .frame(maxWidth: .infinity)
                            }
                        }
                        .frame(height: 56, alignment: .bottom)
                        .accessibilityHidden(true)
                        // Who used most.
                        VStack(spacing: 6) {
                            ForEach(model.agents.prefix(3), id: \.name) { one in
                                HStack(spacing: 8) {
                                    Text(session.displayName(of: one.name)).font(.subheadline).foregroundStyle(MycoColor.fg).lineLimit(1)
                                    Spacer(minLength: 8)
                                    Text(UsageModel.compact(one.total)).font(.subheadline.monospacedDigit()).foregroundStyle(MycoColor.muted)
                                    Text(String(format: "%.0f%%", Double(one.total) / Double(max(1, model.total.total)) * 100))
                                        .font(.caption.monospacedDigit()).foregroundStyle(MycoColor.faint).frame(width: 36, alignment: .trailing)
                                }
                                .accessibilityElement(children: .combine)
                                .accessibilityIdentifier("workbench.usage.member")
                            }
                        }
                        if let model = model.models.first, !model.name.isEmpty {
                            Text(L("用得最多的模型：", "Most used model: ") + model.name).font(.caption).foregroundStyle(MycoColor.muted)
                        }
                    }
                }
                .padding(12)
                .background(MycoColor.card, in: RoundedRectangle(cornerRadius: 14, style: .continuous))
            }
            .accessibilityElement(children: .contain)
            .accessibilityIdentifier("workbench.usage")
        }
    }

    private func head(_ title: String, count: Int? = nil, more: Route? = nil, id: String? = nil) -> some View {
        HStack(alignment: .firstTextBaseline) {
            Text(title).font(.title3.weight(.semibold)).foregroundStyle(MycoColor.fg)
            if let count, count > 0 {
                Text("\(count)").font(.caption.weight(.semibold)).foregroundStyle(.white)
                    .padding(.horizontal, 7).frame(minHeight: 20).background(MycoColor.amber, in: Capsule())
            }
            Spacer(minLength: 0)
            if let more {
                Button { router.push(more) } label: {
                    HStack(spacing: 2) {
                        Text(L("全部", "All"))
                        Image(systemName: "chevron.right").font(.caption.weight(.semibold))
                    }
                    .font(.subheadline).foregroundStyle(MycoColor.muted)
                }
                .accessibilityIdentifier(id ?? "")
            }
        }
    }

    private func note(_ text: String) -> some View {
        Text(text).font(.footnote).foregroundStyle(MycoColor.muted)
            .fixedSize(horizontal: false, vertical: true)
            .frame(maxWidth: .infinity, alignment: .leading)
            .padding(12)
            .background(MycoColor.card, in: RoundedRectangle(cornerRadius: 14, style: .continuous))
    }
}

/// Every conversation here, like a phone's contacts: by default under a
/// heading per state (needs your input, working, may be stuck, queued,
/// idle, offline), or one list; in the order picked (⇅). The desktop's
/// sidebar list.
struct MembersScreen: View {
    @Environment(WorkspaceSession.self) private var session
    @Environment(Router.self) private var router
    @State private var query = ""
    @State private var arrange = MemberArrange.load(all: true)

    var body: some View {
        let all = session.members.filter { status in
            status.agent.name != session.superagent.agent
        }.filter { status in
            query.isEmpty || session.displayName(of: status.agent.name).localizedCaseInsensitiveContains(query)
                || status.agent.description.localizedCaseInsensitiveContains(query)
        }
        let grouping = arrange.group(hasCustom: false)
        let sorted = MemberOrder.sorted(all, by: arrange.sort) { session.displayName(of: $0.agent.name) }
        let groups: [(state: StateGroup?, members: [AgentStatus])] = grouping == .state
            ? StateGroup.groups(sorted, isMe: { $0 == session.me }).map { ($0.state, $0.rows) }
            : (sorted.isEmpty ? [] : [(nil, sorted)])
        List {
            ForEach(groups, id: \.state) { state, members in
                Section {
                    ForEach(members) { status in
                        Button {
                            router.sheet = .memberCard(status.agent.name)
                        } label: {
                            PersonRow(
                                face: AvatarView.Face.of(status.agent),
                                title: session.displayName(of: status.agent.name),
                                subtitle: status.state == "working" ? Words.member(status) : status.agent.description,
                                tone: StatusTone.of(member: status), away: status.state == "offline")
                        }
                        .buttonStyle(RowButtonStyle())
                        .listRowInsets(EdgeInsets(top: 9, leading: 16, bottom: 9, trailing: 16))
                        .listRowBackground(MycoColor.bg)
                        .listRowSeparator(.hidden)
                        .accessibilityIdentifier("member." + status.agent.name)
                    }
                } header: {
                    if let state {
                        StateHeading(state: state, count: members.count)
                    }
                }
            }
        }
        .listStyle(.plain)
        .scrollContentBackground(.hidden)
        .background(MycoColor.bg)
        .overlay {
            if session.loadedAt != nil, all.isEmpty {
                EmptyState(symbol: "person.2", title: query.isEmpty ? L("还没有会话", "No conversations yet") : L("没有匹配的会话", "No matching conversations"))
            }
        }
        .navigationTitle(L("所有会话", "All conversations"))
        .navigationBarTitleDisplayMode(.inline)
        .solidTopBar()
        .toolbar {
            ToolbarItem(placement: .topBarTrailing) {
                ArrangeMenu(arrange: $arrange, groups: [.plain, .state], current: grouping, all: true)
            }
            ToolbarItem(placement: .topBarTrailing) {
                Button { router.push(.draft(project: nil)) } label: { Image(systemName: "person.badge.plus") }
                    .accessibilityLabel(L("新建会话", "New conversation"))
                    .accessibilityIdentifier("members.add")
            }
        }
        .searchable(text: $query, placement: .navigationBarDrawer(displayMode: .automatic), prompt: L("搜索名字和分工", "Search names and roles"))
    }
}

extension View {
    /// What every tab's list has: its title, the workspace at the top left,
    /// "add an agent" at the top right, and the strip that says the
    /// workspace cannot be reached.
    func workspaceChrome(title: String, add: Bool, members: Bool = false) -> some View {
        modifier(WorkspaceChrome(title: title, add: add, members: members))
    }
}

private struct WorkspaceChrome: ViewModifier {
    @Environment(WorkspaceSession.self) private var session
    @Environment(Router.self) private var router
    @Environment(\.isSearching) private var isSearching
    let title: String
    let add: Bool
    /// Everyone here, one tap away (the chats page).
    var members = false

    func body(content: Content) -> some View {
        content
            // Rows are compact: more of the list fits on a screen.
            .environment(\.defaultMinListRowHeight, 0)
            // Waiting for the first answer: rows in the shape of what comes.
            .overlay {
                if session.loadedAt == nil, session.problem == nil { SkeletonRows().transition(.opacity) }
            }
            // The list fades in over them when it comes.
            .animation(.easeOut(duration: 0.22), value: session.loadedAt == nil)
            .safeAreaInset(edge: .top, spacing: 0) {
                if let problem = session.problem { StaleBanner(staleText(problem), details: .of(session.problemDetail)) }
            }
            // The app's own tab bar, one row across; the keyboard covers it
            // while searching.
            .safeAreaInset(edge: .bottom, spacing: 0) {
                if !isSearching { AppTabBar() }
            }
            .toolbar(.hidden, for: .tabBar)
            // Pulling down asks the workspace again, now. The spinner stays
            // long enough to be seen, however quick the answer.
            .refreshable {
                // In a task of its own: SwiftUI gives this one up as soon
                // as the list is drawn again, which the first answer does;
                // the refresh then ended half done and the system's
                // spinner never showed.
                let session = session
                await Task { await session.refreshByHand() }.value
            }
            .navigationTitle(title)
            // A small title in the bar: the list starts right under it.
            .navigationBarTitleDisplayMode(.inline)
            .toolbar {
                ToolbarItem(placement: .topBarLeading) { WorkspaceButton() }
                // My superagent, called up as Siri is (not on workspaces from before them).
                if session.superagent.loaded, !session.superagent.unsupported {
                    ToolbarItem(placement: .topBarTrailing) { SuperagentButton() }
                }
                if members {
                    ToolbarItem(placement: .topBarTrailing) {
                        Button { router.push(.members) } label: { Image(systemName: "person.2") }
                            .accessibilityLabel(L("所有会话", "All conversations"))
                            .accessibilityIdentifier("chrome.members")
                    }
                }
                if add {
                    ToolbarItem(placement: .topBarTrailing) {
                        // An agent to talk to, or a computer for agents to work on.
                        Menu {
                            Button(L("新建会话", "New conversation"), systemImage: "plus.bubble") { router.push(.draft(project: nil)) }
                                .accessibilityIdentifier("chrome.add.conversation")
                            Button(L("新建项目", "New project"), systemImage: "square.stack.3d.up") { router.sheet = .newProject }
                                .accessibilityIdentifier("chrome.add.project")
                            Button(L("接入电脑上已有的会话", "Bring in a session on a computer"), systemImage: "square.and.arrow.down") {
                                router.sheet = .importSession(project: nil)
                            }
                            Button(L("把云端的 AI 拉进来", "Bring in an AI from the cloud"), systemImage: "cloud") { router.sheet = .addAgent }
                            Button(L("加一台电脑", "Add a computer"), systemImage: "desktopcomputer") { router.sheet = .addComputer(project: nil) }
                        } label: {
                            Image(systemName: "plus")
                        }
                        .accessibilityLabel(L("添加", "Add"))
                        .accessibilityIdentifier("chrome.add")
                    }
                }
            }
    }

    private func staleText(_ problem: String) -> String {
        guard let at = session.loadedAt else { return L("连不上工作区", "Cannot reach the workspace") }
        return L("连不上工作区，这是 \(RelativeTime.short(at)) 的内容", "Cannot reach the workspace. This is from \(RelativeTime.short(at)).")
    }
}

/// The three tabs, one row across the bottom of each tab's first page.
struct AppTabBar: View {
    @Environment(Router.self) private var router
    @Environment(AppModel.self) private var app
    @Environment(WorkspaceSession.self) private var session

    var body: some View {
        let assistant = session.superagent.agent
        MycoTabBar(
            items: [
                .init(id: AppTab.chats, title: L("聊天", "Chats"), symbol: "bubble.left.and.bubble.right",
                      unread: session.chatRows.contains { $0.unread && $0.party != assistant }, accessibilityID: "tab.chats"),
                .init(id: AppTab.projects, title: L("项目", "Projects"), symbol: "square.stack.3d.up", tone: projectsTone, accessibilityID: "tab.projects"),
                .init(id: AppTab.workbench, title: L("工作台", "Workbench"), symbol: "square.grid.2x2",
                      tone: session.workflows.decisions.isEmpty ? nil : .attention, accessibilityID: "tab.workbench"),
            ],
            selection: router.tab,
            // Switching workspaces where the thumb is (with more than one).
            leading: app.workspaces.count > 1 ? AnyView(WorkspaceSwitcher()) : nil
        ) { router.select($0) }
    }

    /// Someone in a project is at work (green), or all who are may be stuck (amber).
    private var projectsTone: StatusTone? {
        let inProjects = Set(session.projects.flatMap { $0.members.map(\.name) })
        let states = session.members.filter { inProjects.contains($0.agent.name) }.map { MemberState.of($0) }
        if states.contains(where: { if case .working = $0 { return true } else { return false } }) { return .working }
        return states.contains(.possiblyStuck) ? .attention : nil
    }
}
