import SwiftUI
import Observation

public enum AppTab: String, Hashable, Sendable {
    /// 工作台: apps, automations and workflows.
    case chats, projects, workbench
}

/// A page pushed inside a tab.
public enum Route: Hashable, Sendable {
    /// A project: the conversation with its coordinator.
    case project(String)
    /// An agent's conversation; `focus` is a task to land on.
    case agent(String, focus: String?)
    /// What two agents said to each other, to read: `agent` did the work
    /// (its steps show), `with` is the one that gave it. `focus` is a
    /// message to land on. Opened from a handoff card.
    case exchange(agent: String, with: String, focus: String?)
    case projectInfo(String)
    /// What is sent for me on a schedule, or when something calls.
    case automations
    /// Everyone here, like a phone's contacts (from the chats page).
    case members
    /// 应用: ready-made pages to use with agents, and the ones made.
    case apps
    /// 工作流: decisions waiting for me, workflows and their runs.
    case workflows
    /// A workflow: what it does, run it, its runs.
    case workflow(String)
    /// A run of a workflow: its steps.
    case workflowRun(String)
    /// A new conversation, before its first message (in a project, or in none).
    case draft(project: String?)
}

/// Something that rises from the bottom, over any tab.
public enum SheetRoute: Hashable, Identifiable, Sendable {
    case workspace
    case memberCard(String)
    case addAgent
    /// The sentence that brings an AI from elsewhere into a project.
    case invite(project: String)
    /// A new project: its name, what it is for, its files.
    case newProject
    /// Conversations brought into a project: mine already here, a new
    /// one, or one from a computer or the cloud.
    case addToProject(String)
    /// A session already on a computer, brought in (into a project, or none).
    case importSession(project: String?)
    /// A command that makes a folder on a computer one agents can use;
    /// `project`: the project it is added from, if any.
    case addComputer(project: String?)
    /// Naming my superagent, or starting one.
    case superagent
    /// My superagent's conversation, over the page (as Siri comes up).
    case superagentChat(String)
    /// Writing a conversation out as a file: with this agent, in this
    /// project's page or its own.
    case export(agent: String, project: String?)
    /// Another session takes this agent over; `back`: a handover to undo.
    case handover(agent: String, back: String?)
    /// A conversation's pictures and files on one page.
    case files(agent: String, project: String?)
    /// An address to pin above a conversation.
    case pinAddress(agent: String)
    /// A conversation's background (nil key: the default for all).
    case background(key: String?)
    /// Setting a goal on an agent.
    case goal(agent: String, project: String?)
    /// An agent's wakeups: the list, adding, changing, each one's runs.
    case wakes(agent: String)

    public var id: String {
        switch self {
        case .workspace: return "workspace"
        case .memberCard(let name): return "member:" + name
        case .addAgent: return "add"
        case .invite(let project): return "invite:" + project
        case .newProject: return "newProject"
        case .addToProject(let project): return "addTo:" + project
        case .importSession(let project): return "import:" + (project ?? "")
        case .addComputer(let project): return "computer:" + (project ?? "")
        case .export(let agent, let project): return "export:" + agent + ":" + (project ?? "")
        case .handover(let agent, let back): return "handover:" + agent + ":" + (back ?? "")
        case .files(let agent, let project): return "files:" + agent + ":" + (project ?? "")
        case .pinAddress(let agent): return "pin:" + agent
        case .background(let key): return "background:" + (key ?? "")
        case .goal(let agent, let project): return "goal:" + agent + ":" + (project ?? "")
        case .wakes(let agent): return "wakes:" + agent
        case .superagent: return "superagent"
        case .superagentChat(let name): return "superagent:" + name
        }
    }
}

/// Where the app is. The only place navigation state lives: a tap, a
/// notification and a link all end up here, so they take the same road.
@MainActor
@Observable
public final class Router {
    public var tab: AppTab = .chats
    public var chatsPath: [Route] = []
    public var projectsPath: [Route] = []
    public var workbenchPath: [Route] = []
    public var sheet: SheetRoute?
    /// A conversation opened from a search: it opens finding those words,
    /// on that message.
    public var findOnOpen: (message: String, query: String)?
    /// A web page an agent published, open over the whole screen. (Opened
    /// with `open(page:)`, which waits for a sheet to go.)
    public var page: PageRoute?
    /// A page asked for over a sheet: opened once the sheet has gone.
    @ObservationIgnored private var pageAfterSheet: PageRoute?

    public init() {}

    /// Opens a page of the workspace over the whole screen. It cannot come
    /// over a sheet (Shroom's, a conversation's files): the sheet makes way,
    /// and the page opens once it has gone (`sheetGone()`).
    public func open(page route: PageRoute) {
        guard sheet != nil else {
            page = route
            return
        }
        pageAfterSheet = route
        sheet = nil
    }

    /// The sheet has gone, closed by `open(page:)` or by the person: a page
    /// waiting for it opens now.
    public func sheetGone() {
        guard let route = pageAfterSheet else { return }
        pageAfterSheet = nil
        page = route
    }

    /// Pushes a page in the tab on screen.
    public func push(_ route: Route) {
        switch tab {
        case .chats: chatsPath.append(route)
        case .projects: projectsPath.append(route)
        case .workbench: workbenchPath.append(route)
        }
    }

    /// Goes to a tab with exactly these pages on it (from a notification or
    /// a link): back then leads to the tab's list.
    public func show(_ routes: [Route], in tab: AppTab) {
        sheet = nil
        self.tab = tab
        switch tab {
        case .chats: chatsPath = routes
        case .projects: projectsPath = routes
        case .workbench: workbenchPath = routes
        }
    }

    /// Selecting the tab already on screen goes back to its list.
    public func select(_ tab: AppTab) {
        if self.tab == tab { show([], in: tab) } else { self.tab = tab }
    }

    /// Closes any sheet and opens the agent's conversation where the person is.
    /// The page in front, in the tab on screen; nil on a tab's own list.
    public var front: Route? {
        switch tab {
        case .chats: return chatsPath.last
        case .projects: return projectsPath.last
        case .workbench: return workbenchPath.last
        }
    }

    public func chat(with agent: String) {
        sheet = nil
        push(.agent(agent, focus: nil))
    }

    /// A new conversation was started from a draft: the draft makes way
    /// for it (in a project led by it, the project's own page is it).
    public func started(_ agent: String, leads: Bool) {
        replaceFront(leads ? nil : .agent(agent, focus: nil))
    }

    /// Takes the page in front away, putting another in its place.
    private func replaceFront(_ route: Route?) {
        switch tab {
        case .chats: chatsPath = Array(chatsPath.dropLast()) + (route.map { [$0] } ?? [])
        case .projects: projectsPath = Array(projectsPath.dropLast()) + (route.map { [$0] } ?? [])
        case .workbench: workbenchPath = Array(workbenchPath.dropLast()) + (route.map { [$0] } ?? [])
        }
    }

    public func reset() {
        sheet = nil
        tab = .chats
        chatsPath = []
        projectsPath = []
        workbenchPath = []
    }

    /// Opens a place named in words, for UI tests and screenshots
    /// (`-myco-route project:myco-ios`): `tab:<name>`, `project:<name>`,
    /// `info:<project>`, `agent:<name>` (`agent:<name>#<task>` at a task), `member:<name>`, `sheet:workspace`,
    /// `sheet:add`, `sheet:computer`, `sheet:newProject`, `sheet:import`, `addTo:<project>`,
    /// `draft:` (`draft:<project>` in one), `page:automations`, `page:apps`. Returns false for anything else.
    @discardableResult
    public func open(spec: String) -> Bool {
        let parts = spec.split(separator: ":", maxSplits: 1, omittingEmptySubsequences: false).map(String.init)
        guard parts.count == 2 else { return false }
        let (what, name) = (parts[0], parts[1])
        switch what {
        case "tab":
            // (members: the page that was a tab, now in chats)
            if name == "members" { show([.members], in: .chats); return true }
            guard let tab = AppTab(rawValue: name) else { return false }
            show([], in: tab)
        case "project": show([.project(name)], in: .projects)
        case "info": show([.project(name), .projectInfo(name)], in: .projects)
        case "agent":
            // (`agent:<name>#<task>`: landed on that task)
            let parts = name.split(separator: "#", maxSplits: 1).map(String.init)
            guard let agent = parts.first, !agent.isEmpty else { return false }
            show([.agent(agent, focus: parts.count > 1 ? parts[1] : nil)], in: .chats)
        case "draft":
            if name.isEmpty { show([.draft(project: nil)], in: .chats) } else { show([.project(name), .draft(project: name)], in: .projects) }
        case "addTo":
            show([.project(name)], in: .projects)
            sheet = .addToProject(name)
        case "member":
            show([.members], in: .chats)
            sheet = .memberCard(name)
        case "page":
            switch name {
            case "automations": show([.automations], in: .workbench)
            case "apps": show([.apps], in: .workbench)
            case "workflows": show([.workflows], in: .workbench)
            case "members": show([.members], in: .chats)
            default:
                guard name.hasPrefix("pg_") else { return false }
                // (`page:pg_x#where`: opened at that place in it)
                let parts = name.split(separator: "#", maxSplits: 1).map(String.init)
                page = PageRoute(id: parts[0], fragment: parts.count > 1 ? parts[1] : nil)
            }
        case "sheet":
            switch name {
            case "workspace": sheet = .workspace
            case "add": sheet = .addAgent
            case "computer": sheet = .addComputer(project: nil)
            case "newProject": sheet = .newProject
            case "import": sheet = .importSession(project: nil)
            default:
                // (`sheet:superagent:<name>`: Shroom's conversation, over the chats)
                guard name.hasPrefix("superagent:"), name.count > "superagent:".count else { return false }
                show([], in: .chats)
                sheet = .superagentChat(String(name.dropFirst("superagent:".count)))
            }
        default: return false
        }
        return true
    }
}
