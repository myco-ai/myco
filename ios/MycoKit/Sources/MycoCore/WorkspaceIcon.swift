import Foundation

/// How a workspace is drawn on this device: a colour and a mark (its first
/// letter, or a symbol), or a photo. Chosen in the workspace panel, kept on
/// this device only, as its name there is.
public struct WorkspaceIcon: Hashable, Sendable {
    /// How many colours there are to choose from.
    public static let tintCount = 8
    /// The symbols offered besides the first letter (SF Symbols).
    public static let marks = [
        "leaf.fill", "bolt.fill", "star.fill", "flame.fill", "sparkles", "globe.asia.australia.fill",
        "hammer.fill", "cube.fill", "briefcase.fill", "house.fill", "heart.fill",
    ]

    /// Which colour, 0 ..< tintCount.
    public var tint: Int
    /// A symbol from `marks`; nil draws the first letter of the name.
    public var mark: String?
    /// A photo chosen on this device is drawn instead.
    public var photo: Bool

    public init(tint: Int, mark: String? = nil, photo: Bool = false) {
        self.tint = ((tint % Self.tintCount) + Self.tintCount) % Self.tintCount
        self.mark = mark.flatMap { Self.marks.contains($0) ? $0 : nil }
        self.photo = photo
    }

    /// What a workspace looks like before anyone chose: a colour of its
    /// own, the same on every launch (from its id, so renaming keeps it).
    public static func standard(for id: String) -> WorkspaceIcon {
        // FNV-1a: stable across launches, unlike `hashValue`.
        var hash: UInt64 = 0xcbf2_9ce4_8422_2325
        for byte in id.utf8 {
            hash ^= UInt64(byte)
            hash = hash &* 0x0000_0100_0000_01b3
        }
        return WorkspaceIcon(tint: Int(hash % UInt64(tintCount)))
    }

    /// Kept as a short line, e.g. `tint=3;mark=leaf.fill` or `tint=3;photo`.
    public var encoded: String {
        var parts = ["tint=\(tint)"]
        if let mark { parts.append("mark=\(mark)") }
        if photo { parts.append("photo") }
        return parts.joined(separator: ";")
    }

    /// Reads `encoded`; nil for anything else (nothing chosen, or a line
    /// from a later version this one cannot read).
    public init?(encoded: String) {
        var tint: Int?
        var mark: String?
        var photo = false
        for part in encoded.split(separator: ";") {
            let pair = part.split(separator: "=", maxSplits: 1).map(String.init)
            switch pair.first {
            case "tint": tint = pair.count == 2 ? Int(pair[1]) : nil
            case "mark": mark = pair.count == 2 ? pair[1] : nil
            case "photo": photo = true
            default: continue
            }
        }
        guard let tint, (0..<Self.tintCount).contains(tint) else { return nil }
        self.init(tint: tint, mark: mark, photo: photo)
    }

    /// The letter drawn without a symbol: the name's first character.
    public static func letter(of name: String) -> String {
        name.trimmingCharacters(in: .whitespacesAndNewlines).first.map { String($0).uppercased() } ?? "?"
    }
}
