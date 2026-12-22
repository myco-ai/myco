import Foundation
import SwiftUI

/// Agents' own names (cloud-7-claude-rmv6, pm-codex…) in what people and
/// agents write: shown as the agent's name for people, a link that opens
/// its chat. The desktop's `lib/agentNames.ts`, with the same rules: only a
/// name that cannot be an ordinary word, not in code or a link, not part
/// of a path, an address or a file name.
public final class AgentNames: @unchecked Sendable, Equatable {
    /// By own name, the name for people.
    public let names: [String: String]
    /// Short names people write (cloud-7 for cloud-7-claude-rmv6): by
    /// short name, the own name.
    public let short: [String: String]
    private let pattern: NSRegularExpression?

    public static let scheme = "myco-agent"

    public init(_ names: [String: String]) {
        self.names = names
        short = Self.shortNames(names)
        let list = (Array(names.keys) + Array(short.keys)).filter(Self.linkable).sorted { $0.count > $1.count }
        guard !list.isEmpty else {
            pattern = nil
            return
        }
        let alternatives = list.map(NSRegularExpression.escapedPattern(for:)).joined(separator: "|")
        // (not inside a word, a path, an address or @console:x; a full stop
        // after it ends the sentence, ".md" after it is a file)
        pattern = try? NSRegularExpression(
            pattern: "(?<![A-Za-z0-9_\\-/.:@])@?(\(alternatives))(?![A-Za-z0-9_\\-/]|\\.[A-Za-z0-9])")
    }

    public static func == (a: AgentNames, b: AgentNames) -> Bool { a.names == b.names }

    /// Only a name that cannot be an ordinary word: three or more
    /// characters, with a digit, a dash or an underscore in it.
    public static func linkable(_ name: String) -> Bool {
        name.count >= 3
            && name.rangeOfCharacter(from: CharacterSet(charactersIn: "-_0123456789")) != nil
            && name.range(of: "^[A-Za-z0-9][A-Za-z0-9_.-]*$", options: .regularExpression) != nil
    }

    /// A prefix of an agent's name cut at a dash, with a digit in it, that
    /// is no other agent's name and starts no other agent's name.
    static func shortNames(_ names: [String: String]) -> [String: String] {
        var owners: [String: [String]] = [:]
        for name in names.keys {
            let parts = name.split(separator: "-", omittingEmptySubsequences: false)
            guard parts.count > 2 else { continue }
            for k in 2..<parts.count {
                owners[parts[0..<k].joined(separator: "-"), default: []].append(name)
            }
        }
        var out: [String: String] = [:]
        for (prefix, list) in owners where list.count == 1 && names[prefix] == nil
            && prefix.rangeOfCharacter(from: .decimalDigits) != nil && linkable(prefix) {
            out[prefix] = list[0]
        }
        return out
    }

    /// The own name a written name stands for.
    public func agent(named written: String) -> String? {
        names[written] != nil ? written : short[written]
    }

    public func url(for agent: String) -> URL? {
        var parts = URLComponents()
        parts.scheme = Self.scheme
        parts.host = "agent"
        parts.path = "/" + agent
        return parts.url
    }

    /// The agent a link from `url(for:)` opens.
    public static func agent(in url: URL) -> String? {
        guard url.scheme == scheme else { return nil }
        let name = url.lastPathComponent
        return name.isEmpty || name == "/" ? nil : name
    }

    /// The text with each agent name in it (not in code or a link) as the
    /// name for people, linked to its chat.
    public func link(_ text: AttributedString) -> AttributedString {
        guard let pattern else { return text }
        let whole = String(text.characters)
        guard names.keys.contains(where: whole.contains) || short.keys.contains(where: whole.contains) else { return text }
        var out = AttributedString()
        var changed = false
        for run in text.runs {
            let piece = AttributedString(text[run.range])
            let string = String(piece.characters)
            let code = run.inlinePresentationIntent?.contains(.code) == true
            let matches = run.link != nil || code ? [] : pattern.matches(in: string, range: NSRange(string.startIndex..., in: string))
            guard !matches.isEmpty else {
                out += piece
                continue
            }
            changed = true
            var at = string.startIndex
            for match in matches {
                guard let whole = Range(match.range, in: string), let nameRange = Range(match.range(at: 1), in: string),
                      let agent = agent(named: String(string[nameRange])) else { continue }
                if whole.lowerBound > at { out += AttributedString(String(string[at..<whole.lowerBound]), attributes: run.attributes) }
                var name = AttributedString(names[agent].flatMap { $0.isEmpty ? nil : $0 } ?? agent, attributes: run.attributes)
                name.link = url(for: agent)
                // (in the text's ink like any link: bold, as a name one can tap)
                name.inlinePresentationIntent = (run.inlinePresentationIntent ?? []).union(.stronglyEmphasized)
                out += name
                at = whole.upperBound
            }
            if at < string.endIndex { out += AttributedString(String(string[at...]), attributes: run.attributes) }
        }
        return changed ? out : text
    }

    public func link(_ text: String) -> AttributedString {
        link(AttributedString(text))
    }
}

private struct AgentNamesKey: EnvironmentKey {
    static let defaultValue: AgentNames? = nil
}

public extension EnvironmentValues {
    /// The current workspace's agents, for their names in messages.
    var agentNames: AgentNames? {
        get { self[AgentNamesKey.self] }
        set { self[AgentNamesKey.self] = newValue }
    }
}
