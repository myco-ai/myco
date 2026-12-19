import SwiftUI

/// The box an agent's question sits in, in its conversation (the desktop
/// app's `.ask`): neutral, a question mark, a title and the time on top.
/// While it waits for me its edge is darker; once answered it is a thin line.
/// Secret requests and command approvals use the same box.
public struct AskBox<Content: View>: View {
    let title: String
    let time: Date?
    let live: Bool
    let content: Content

    public init(title: String, time: Date?, live: Bool, @ViewBuilder content: () -> Content) {
        self.title = title
        self.time = time
        self.live = live
        self.content = content()
    }

    public var body: some View {
        VStack(alignment: .leading, spacing: 8) {
            HStack(spacing: 6) {
                Image(systemName: "questionmark.circle").font(.caption)
                Text(title).font(.caption.weight(.medium))
                Spacer(minLength: 8)
                if let time {
                    Text(time.formatted(date: .omitted, time: .shortened))
                        .font(.caption2).monospacedDigit().foregroundStyle(MycoColor.muted)
                }
            }
            .foregroundStyle(MycoColor.fg2)
            .accessibilityElement(children: .combine)
            .accessibilityIdentifier("ask.head")
            content
        }
        .padding(.vertical, 10).padding(.horizontal, 12)
        .frame(maxWidth: .infinity, alignment: .leading)
        .background(MycoColor.card, in: RoundedRectangle(cornerRadius: 10, style: .continuous))
        .overlay {
            RoundedRectangle(cornerRadius: 10, style: .continuous)
                .strokeBorder(live ? MycoColor.fg2 : MycoColor.line, lineWidth: live ? 1.5 : 1)
        }
    }
}

/// What a box becomes once it is settled: one faint line, with a mark, the
/// words and the time.
public struct AskReceipt: View {
    let text: String
    let time: Date
    let allowed: Bool

    public init(_ text: String, time: Date, allowed: Bool) {
        self.text = text
        self.time = time
        self.allowed = allowed
    }

    public var body: some View {
        HStack(alignment: .firstTextBaseline, spacing: 8) {
            Image(systemName: allowed ? "checkmark.circle" : "xmark.circle")
                .font(.footnote)
                .foregroundStyle(allowed ? MycoColor.green : MycoColor.muted)
            Text(text).font(.footnote).foregroundStyle(MycoColor.fg2)
                .fixedSize(horizontal: false, vertical: true)
            Spacer(minLength: 8)
            Text(time.formatted(date: .omitted, time: .shortened))
                .font(.caption2).monospacedDigit().foregroundStyle(MycoColor.muted)
        }
        .padding(.vertical, 8).padding(.horizontal, 12)
        .frame(maxWidth: .infinity, alignment: .leading)
        .background(MycoColor.pill.opacity(0.6), in: RoundedRectangle(cornerRadius: 10, style: .continuous))
        .accessibilityElement(children: .combine)
        .accessibilityIdentifier("ask.receipt")
    }
}

/// An agent's question, as `myco message ask` writes it: the words, then a
/// numbered list of choices ("label — detail").
public enum AskText {
    public struct Option: Hashable, Sendable {
        public var label: String
        public var detail: String
    }

    public static func parse(_ body: String) -> (question: String, options: [Option]) {
        var lines = body.replacingOccurrences(of: "\\s+$", with: "", options: .regularExpression)
            .components(separatedBy: "\n")
        var options: [Option] = []
        let numbered = try? NSRegularExpression(pattern: "^\\s*\\d+\\.\\s+")
        while let last = lines.last,
              let match = numbered?.firstMatch(in: last, range: NSRange(last.startIndex..., in: last)),
              let range = Range(match.range, in: last) {
            let text = String(last[range.upperBound...]).trimmingCharacters(in: .whitespaces)
            if let dash = text.range(of: " — "), dash.lowerBound > text.startIndex {
                options.insert(Option(label: String(text[..<dash.lowerBound]).trimmingCharacters(in: .whitespaces),
                                      detail: String(text[dash.upperBound...]).trimmingCharacters(in: .whitespaces)), at: 0)
            } else {
                options.insert(Option(label: text, detail: ""), at: 0)
            }
            lines.removeLast()
        }
        return (lines.joined(separator: "\n").trimmingCharacters(in: .whitespacesAndNewlines), options)
    }
}
