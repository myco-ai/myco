import Foundation

/// What a computer allows and has, as its machine node says when asked
/// (`SpawnRequest.info`): where sessions may start, the highest access,
/// its AIs and its recent sessions. Computers older than v0.20.14 cannot
/// say.
public struct MachineInfo: Codable, Sendable, Hashable {
    /// The folders sessions may start in, as configured ("~/code/x");
    /// ["~"] when it does not limit them.
    public var dirs: [String]
    /// Where a new conversation's folder goes when none is given (a
    /// missing folder directly inside it is made), "~/myco" when allowed.
    public var newDir: String?
    /// The highest access a session there may get: readonly, workspace or full.
    public var maxAccess: String?
    @LossyList public var ais: [MachineAI]
    @LossyList public var sessions: [MachineSession]
    /// Its home folder ("/Users/me"), to tell "~/x" from a full path.
    public var home: String?

    public init(
        dirs: [String] = ["~"], newDir: String? = "~/myco", maxAccess: String? = "workspace", ais: [MachineAI] = [],
        sessions: [MachineSession] = [], home: String? = nil
    ) {
        self.dirs = dirs
        self.newDir = newDir
        self.maxAccess = maxAccess
        self.ais = ais
        self.sessions = sessions
        self.home = home
    }

    public init(from decoder: any Decoder) throws {
        let c = try decoder.container(keyedBy: CodingKeys.self)
        dirs = (try? c.decodeIfPresent([String].self, forKey: .dirs)) ?? ["~"]
        newDir = try? c.decodeIfPresent(String.self, forKey: .newDir)
        maxAccess = try? c.decodeIfPresent(String.self, forKey: .maxAccess)
        _ais = (try? c.decodeIfPresent(LossyList<MachineAI>.self, forKey: .ais)) ?? LossyList(wrappedValue: [])
        _sessions = (try? c.decodeIfPresent(LossyList<MachineSession>.self, forKey: .sessions)) ?? LossyList(wrappedValue: [])
        home = try? c.decodeIfPresent(String.self, forKey: .home)
    }
}

/// An agent CLI on a computer.
public struct MachineAI: Codable, Sendable, Hashable {
    public var cli: String
    public var name: String
    /// missing, signed_out, ready, or unknown (installed; signed in or not
    /// cannot be told).
    public var state: String
    public var version: String?
    /// Commands to run on that computer.
    public var install: String?
    public var login: String?

    public init(cli: String, name: String, state: String, version: String? = nil, install: String? = nil, login: String? = nil) {
        self.cli = cli
        self.name = name
        self.state = state
        self.version = version
        self.install = install
        self.login = login
    }
}

/// A recent Claude Code or Codex session on a computer: a copy of it joins
/// with a spawn request (`forkFrom`: its id, `dir`: its folder).
public struct MachineSession: Codable, Sendable, Hashable, Identifiable {
    public var cli: String
    public var sessionId: String
    public var workdir: String
    public var lastActive: Date?
    /// Its first words.
    public var title: String?
    /// The agent it already is in this workspace.
    public var joined: String?
    /// It joined another workspace.
    public var joinedElsewhere: Bool?
    /// A program ran it (claude -p, codex exec, myco), not a person.
    public var auto: Bool?

    public var id: String { cli + ":" + sessionId }

    public init(
        cli: String, sessionId: String, workdir: String, lastActive: Date? = nil, title: String? = nil, joined: String? = nil,
        joinedElsewhere: Bool? = nil, auto: Bool? = nil
    ) {
        self.cli = cli
        self.sessionId = sessionId
        self.workdir = workdir
        self.lastActive = lastActive
        self.title = title
        self.joined = joined
        self.joinedElsewhere = joinedElsewhere
        self.auto = auto
    }
}
