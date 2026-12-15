import Foundation

/// Untrusted notification metadata can select only an already-joined workspace.
public struct RemoteNoticeRoute: Sendable, Hashable {
    public var workspace: String
    public var page: String
    public var noticeId: String
    public var messageId: String?
    public var callId: String?
    public var kind: String?
    public var actor: String?

    public init?(fields: [String: String]) {
        func safe(_ text: String?) -> String? {
            guard let text, !text.isEmpty, text.utf8.count <= 512,
                  !text.unicodeScalars.contains(where: { CharacterSet.controlCharacters.contains($0) }) else { return nil }
            return text
        }
        guard let workspace = safe(fields["workspace"]), let page = safe(fields["page"]),
              let notice = safe(fields["notice_id"]),
              (page.hasPrefix("agent:") && page.count > 6 || page.hasPrefix("project:") && page.count > 8) else { return nil }
        self.workspace = workspace
        self.page = page
        noticeId = notice
        messageId = safe(fields["message_id"])
        callId = safe(fields["call_id"])
        kind = safe(fields["kind"])
        actor = safe(fields["actor"])
    }

    public var party: String? { actor ?? (page.hasPrefix("agent:") ? String(page.dropFirst(6)) : nil) }
}
