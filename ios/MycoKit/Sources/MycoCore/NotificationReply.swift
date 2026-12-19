import Foundation
import MycoAPI

/// An answer typed into a question's notification: which workspace, task
/// and question, what was typed, and the key that sends it once.
public struct NotificationReply: Hashable, Sendable {
    public var workspace: String
    public var task: String
    public var question: String
    public var text: String
    /// The same reply sent again (a retry) is the same answer; another
    /// device's reply to the same question is not.
    public var key: String

    /// The notification category of a question that can be answered there,
    /// and its reply action.
    public static let category = "MYCO_ASK"
    public static let action = "MYCO_REPLY"

    /// What a remote (`task_id`, `question_id`, `workspace_id`) or local
    /// (`workspace`) question notification carries; nil for any other, or
    /// for nothing typed.
    public static func of(_ info: [AnyHashable: Any], text: String, install: String) -> NotificationReply? {
        let fields = Dictionary(uniqueKeysWithValues: info.compactMap { key, value in
            (key as? String).flatMap { k in (value as? String).map { (k, $0) } }
        })
        let workspace = fields["workspace_id"] ?? fields["workspace"] ?? ""
        let task = fields["task_id"] ?? ""
        let question = fields["question_id"] ?? ""
        let text = text.trimmingCharacters(in: .whitespacesAndNewlines)
        guard !workspace.isEmpty, !task.isEmpty, !question.isEmpty, !text.isEmpty else { return nil }
        return NotificationReply(workspace: workspace, task: task, question: question, text: text, key: "notif:\(install):\(question)")
    }

    /// How sending it went, as the person is told.
    public enum Outcome: Hashable, Sendable {
        case sent
        /// The task no longer waits on it: answered elsewhere, or over.
        case answeredElsewhere
        /// Not sent: the workspace could not be reached, or refused.
        case failed
    }

    public static func outcome(of error: (any Error)?) -> Outcome {
        guard let error else { return .sent }
        if let hub = error as? HubError, hub.error == "conflict" || hub.error == "invalid_state" { return .answeredElsewhere }
        return .failed
    }

    /// What the person is told when it was not sent (nothing when it was).
    public static func words(_ outcome: Outcome) -> (title: String, body: String)? {
        switch outcome {
        case .sent:
            return nil
        case .answeredElsewhere:
            return (L("这个问题已经回答过了", "Already answered"),
                    L("它已在别处得到回答，这条回复没有再提交。", "It was answered elsewhere, so this reply was not sent again."))
        case .failed:
            return (L("回复没有发出去", "Reply not sent"),
                    L("连不上工作区。打开 myco 再回答一次。", "The workspace could not be reached. Open myco to answer again."))
        }
    }

    /// This install's id in reply keys, made once.
    public static func install(_ defaults: UserDefaults = .standard) -> String {
        let key = "myco-reply-install"
        if let id = defaults.string(forKey: key), !id.isEmpty { return id }
        let id = UUID().uuidString.lowercased()
        defaults.set(id, forKey: key)
        return id
    }
}
