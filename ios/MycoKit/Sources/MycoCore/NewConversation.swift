import Foundation
import MycoAPI

/// The rules of starting a conversation on a computer, as the desktop
/// app's draft (DraftConversation, AddToProject) has them: which AIs, what
/// a folder is called, where one may be, what the conversation is named.
public enum NewConversation {
    /// The AIs a new session can be started with, in the desktop app's order.
    public static let clis: [(cli: String, label: String)] = [
        ("claude", "Claude Code"), ("codex", "Codex"), ("gemini", "Gemini CLI"), ("cursor", "Cursor"),
        ("opencode", "OpenCode"), ("kiro", "Kiro"), ("pi", "Pi"), ("qoder", "Qoder CLI"), ("qwen", "Qwen Code"),
        ("kimi", "Kimi Code"), ("goose", "goose"), ("copilot", "GitHub Copilot"), ("auggie", "Auggie"),
        ("codebuddy", "CodeBuddy Code"), ("kilo", "Kilo Code"), ("cline", "Cline"), ("grok", "Grok"),
        ("antigravity", "Antigravity"), ("atomcode", "AtomCode"),
    ]

    /// The ones shown at once; the rest wait behind "更多" unless the
    /// computer has them (or one is picked).
    public static let common = ["claude", "codex", "gemini", "cursor"]

    public static func label(of cli: String) -> String {
        clis.first { $0.cli == cli }?.label ?? cli
    }

    /// The AIs listed before "更多": the common ones, the one picked, and
    /// those the computer has.
    public static func shortList(picked: String, info: MachineInfo?) -> [String] {
        clis.map(\.cli).filter { cli in
            common.contains(cli) || cli == picked
                || (info?.ais.first { $0.cli == cli }.map { $0.state != "missing" } ?? false)
        }
    }

    /// A conversation's name from its first message: its first line, short.
    public static func name(fromMessage text: String) -> String? {
        let line = text.split(separator: "\n").map { $0.trimmingCharacters(in: .whitespaces) }.first { !$0.isEmpty } ?? ""
        let folded = line.split(whereSeparator: \.isWhitespace).joined(separator: " ")
        guard !folded.isEmpty else { return nil }
        return folded.count > 18 ? String(folded.prefix(18)).trimmingCharacters(in: .whitespaces) + "…" : folded
    }

    /// A session brought in, named after its first words.
    public static func name(ofSession title: String?) -> String? {
        var t = (title ?? "").split(whereSeparator: \.isWhitespace).joined(separator: " ")
        if t.hasSuffix("…") { t.removeLast() }
        guard !t.isEmpty else { return nil }
        return t.count > 24 ? String(t.prefix(24)).trimmingCharacters(in: .whitespaces) + "…" : t
    }

    /// The folder made for a conversation when none is picked: its AI and
    /// when it started, inside the computer's place for new ones.
    public static func autoFolder(cli: String, base: String?, now: Date = Date(), calendar: Calendar = .current) -> String {
        var root = base?.isEmpty == false ? base! : "~/myco"
        while root.hasSuffix("/") || root.hasSuffix("\\") { root.removeLast() }
        let c = calendar.dateComponents([.month, .day, .hour, .minute], from: now)
        let two = { (n: Int?) in String(format: "%02d", n ?? 0) }
        return "\(root)/\(cli)-\(two(c.month))\(two(c.day))-\(two(c.hour))\(two(c.minute))"
    }

    /// A folder as a chip shows it: the home folder as ~, a deep one as its
    /// last two folders (~/…/acme/demo-service).
    public static func shortFolder(_ dir: String) -> String {
        var d = dir
        if let r = d.range(of: #"^(/Users/[^/]+|/home/[^/]+|/root|[A-Za-z]:\\Users\\[^\\]+)(?=$|[\\/])"#, options: .regularExpression) {
            d.replaceSubrange(r, with: "~")
        }
        let sep: Character = d.contains("\\") && !d.contains("/") ? "\\" : "/"
        let parts = d.split(separator: sep, omittingEmptySubsequences: false).map(String.init)
        guard parts.count > 4 else { return d }
        return ([parts[0], "…"] + parts.suffix(2)).joined(separator: String(sep))
    }

    /// The same folder written from the home folder ("~/x").
    static func tilde(_ dir: String, home: String?) -> String {
        var d = dir
        while d.count > 1 && d.hasSuffix("/") { d.removeLast() }
        if let home, !home.isEmpty {
            if d == home { return "~" }
            if d.hasPrefix(home + "/") { return "~" + d.dropFirst(home.count) }
        }
        return d
    }

    /// Whether a computer lets sessions start in a folder (inside one of
    /// its allowed folders). A full path on a computer that did not say
    /// its home cannot be told: the computer decides.
    public static func inside(_ dir: String, _ info: MachineInfo) -> Bool {
        let d = tilde(dir, home: info.home)
        if !d.hasPrefix("~") && (info.home ?? "").isEmpty { return true }
        return info.dirs.contains { allowed in
            let root = tilde(allowed, home: info.home)
            if root == "~" { return d == "~" || d.hasPrefix("~/") }
            return d == root || d.hasPrefix(root + "/")
        }
    }

    /// Folders agents already work in on a computer, one per label as the
    /// chips show them.
    public static func usedFolders(_ agents: [Agent], machine: String) -> [String] {
        var seen: [String] = []
        var labels: Set<String> = []
        for agent in agents where agent.machineId == machine {
            guard let dir = agent.binding.workdir, !dir.isEmpty, !labels.contains(shortFolder(dir)) else { continue }
            labels.insert(shortFolder(dir))
            seen.append(dir)
        }
        return Array(seen.prefix(6))
    }

    /// The access a new conversation gets: workspace, unless the computer
    /// allows less.
    public static func access(_ info: MachineInfo?) -> String {
        info?.maxAccess == "readonly" ? "readonly" : "workspace"
    }

    /// Whether a computer's myco is at least this version. A build from
    /// main after a release reports "v0.20.13-4-gabc1234": it counts as
    /// that release here, and `orBuildAfter` lets it pass for the next.
    public static func atLeast(_ version: String?, _ want: [Int], orBuildAfter previous: [Int]? = nil) -> Bool {
        guard let version, !version.isEmpty else { return false }
        func parts(_ s: String) -> [Int] {
            s.trimmingCharacters(in: CharacterSet(charactersIn: "vV"))
                .split(whereSeparator: { $0 == "." || $0 == "-" || $0 == "+" }).map { Int($0) ?? 0 }
        }
        func reaches(_ want: [Int]) -> Bool {
            let have = parts(version)
            for i in 0..<max(have.count, want.count) {
                let a = i < have.count ? have[i] : 0
                let b = i < want.count ? want[i] : 0
                if a != b { return a > b }
            }
            return true
        }
        if reaches(want) { return true }
        guard let previous else { return false }
        return version.range(of: "-g[0-9a-f]{4,}$", options: [.regularExpression, .caseInsensitive]) != nil && reaches(previous)
    }

    /// The computer says what it allows and has (v0.20.14, or a build after v0.20.13).
    public static func tellsInfo(_ version: String?) -> Bool {
        atLeast(version, [0, 20, 14], orBuildAfter: [0, 20, 13])
    }

    /// The computer makes a missing folder in its place for new ones
    /// (v0.20.12, or a build after v0.20.11): a conversation can go
    /// without a folder picked.
    public static func makesFolders(_ version: String?) -> Bool {
        atLeast(version, [0, 20, 12], orBuildAfter: [0, 20, 11])
    }

    /// A project's short address from its name: lowercase letters, digits
    /// and dashes, then four random characters so two of the same name
    /// do not collide.
    public static func projectAddress(title: String, random: String = randomSuffix()) -> String {
        let lowered = title.lowercased()
        var slug = ""
        var dash = false
        for ch in lowered {
            if ch.isASCII && (ch.isLetter || ch.isNumber || ch == "_" || ch == "-") {
                slug.append(ch)
                dash = false
            } else if !dash {
                slug.append("-")
                dash = true
            }
        }
        slug = slug.trimmingCharacters(in: CharacterSet(charactersIn: "-"))
        slug = String(slug.prefix(32)).trimmingCharacters(in: CharacterSet(charactersIn: "-"))
        return (slug.isEmpty ? "p" : slug) + "-" + random
    }

    public static func randomSuffix() -> String {
        let alphabet = Array("abcdefghijklmnopqrstuvwxyz0123456789")
        return String((0..<4).map { _ in alphabet.randomElement()! })
    }

    /// The largest file a project takes.
    public static let maxProjectFile = 20 << 20
}

/// What a conversation being started is waiting on, said to the person.
public enum DraftBlock: Equatable, Sendable {
    case noComputer
    case away(String)
    case cannotStart(String)
    case outside(String, folder: String)
    case pickFolder

    public var words: String {
        switch self {
        case .noComputer:
            return L("这个工作区还没有能开会话的电脑。在电脑上的 myco 里连一台，或者把云端的 AI 拉进来。",
                     "This workspace has no computer to start a session on yet. Connect one in myco on a computer, or bring in an AI from the cloud.")
        case .away(let name): return L("「\(name)」现在不在线。", "“\(name)” is away.")
        case .cannotStart(let name): return L("「\(name)」还不能开新会话。", "“\(name)” cannot start sessions yet.")
        case .outside(let name, let folder): return L("「\(name)」不允许在 \(folder) 开工。", "“\(name)” does not allow \(folder).")
        case .pickFolder: return L("选一个文件夹再发。", "Pick a folder to send.")
        }
    }
}
