import Foundation
import UserNotifications
import MycoCore

/// The system's notifications: a banner, a sound, the number on the icon.
/// Shown while the app is in front too (what is on screen is never sent
/// here), and a tap on one leads to its conversation.
@MainActor
public final class SystemNotifier: NSObject, Notifier, UNUserNotificationCenterDelegate {
    /// A notification was tapped: which workspace, and which page of it
    /// (as `Router.open(spec:)` reads it: "agent:<name>", "project:<name>").
    public var onOpen: (@MainActor (_ workspace: String, _ page: String) -> Void)?

    public var onRemote: (@MainActor (RemoteNoticeRoute) async -> Bool)?

    /// An answer was typed into a question's notification.
    public var onReply: (@MainActor (NotificationReply) async -> Void)?

    public override init() {
        super.init()
        // Set at launch, so a tap that starts the app is not missed.
        UNUserNotificationCenter.current().delegate = self
        UNUserNotificationCenter.current().setNotificationCategories([Self.askCategory])
    }

    /// A question's notification: answer it there. Unlocking comes first,
    /// so nobody answers for the person from a locked phone.
    static var askCategory: UNNotificationCategory {
        let reply = UNTextInputNotificationAction(
            identifier: NotificationReply.action, title: L("回复", "Reply"), options: [.authenticationRequired],
            textInputButtonTitle: L("发送", "Send"), textInputPlaceholder: L("你的回答", "Your answer"))
        return UNNotificationCategory(identifier: NotificationReply.category, actions: [reply], intentIdentifiers: [], options: [])
    }

    /// Tells the person how an answer sent from a notification went, when
    /// it did not go.
    public func tell(_ words: (title: String, body: String), workspace: String) async {
        let content = UNMutableNotificationContent()
        content.title = words.title
        content.body = words.body
        content.sound = .default
        content.userInfo = ["workspace": workspace]
        try? await UNUserNotificationCenter.current().add(UNNotificationRequest(identifier: "reply-" + UUID().uuidString, content: content, trigger: nil))
    }

    public func authorized(asking: Bool) async -> Bool {
        let center = UNUserNotificationCenter.current()
        switch await center.notificationSettings().authorizationStatus {
        case .authorized, .provisional, .ephemeral:
            return true
        case .notDetermined:
            guard asking else { return false }
            return (try? await center.requestAuthorization(options: [.alert, .sound, .badge])) ?? false
        default:
            return false
        }
    }

    public func post(_ notice: Notice, workspaceName: String?) async {
        let content = UNMutableNotificationContent()
        content.title = notice.title
        if let workspaceName { content.subtitle = workspaceName }
        content.body = Self.words(for: notice)
        content.sound = .default
        // One conversation's notifications stack together.
        content.threadIdentifier = notice.workspace + "|" + notice.party
        var info = ["workspace": notice.workspace, "page": Self.page(of: notice.target)]
        if let task = notice.taskId, let question = notice.questionId {
            content.categoryIdentifier = NotificationReply.category
            info["task_id"] = task
            info["question_id"] = question
        }
        content.userInfo = info
        try? await UNUserNotificationCenter.current().add(UNNotificationRequest(identifier: notice.id, content: content, trigger: nil))
    }

    public func setBadge(_ count: Int) async {
        try? await UNUserNotificationCenter.current().setBadgeCount(count)
    }

    /// What a notification says: the message's first line, with what kind
    /// of news it is when that is not an answer.
    static func words(for notice: Notice) -> String {
        switch notice.kind {
        case .failed:
            return FailureWords.line(notice.body)
        case .asking:
            return L("在问你：\(notice.body)", "Asks you: \(notice.body)")
        case .answered, .said, .progress:
            return notice.body
        }
    }

    static func page(of target: ChatRow.Target) -> String {
        switch target {
        case .project(let name): return "project:" + name
        case .agent(let name): return "agent:" + name
        }
    }

    nonisolated static func remoteRoute(_ info: [AnyHashable: Any]) -> RemoteNoticeRoute? {
        let source = (info["myco"] as? [String: Any]) ?? Dictionary(uniqueKeysWithValues: info.compactMap { key, value in
            (key as? String).map { ($0, value) }
        })
        var fields = source.compactMapValues { $0 as? String }
        if fields["workspace"] == nil { fields["workspace"] = fields["workspace_id"] }
        if fields["notice_id"] == nil, let call = fields["call_id"] { fields["notice_id"] = "call:" + call }
        return RemoteNoticeRoute(fields: fields)
    }

    // The system calls these off the main actor.

    public nonisolated func userNotificationCenter(
        _ center: UNUserNotificationCenter, willPresent notification: UNNotification
    ) async -> UNNotificationPresentationOptions {
        if let route = Self.remoteRoute(notification.request.content.userInfo) {
            let show = await self.onRemote?(route) ?? false
            return show ? [.banner, .sound, .list] : []
        }
        if notification.request.trigger is UNPushNotificationTrigger { return [] }
        return [.banner, .sound, .list]
    }

    public nonisolated func userNotificationCenter(_ center: UNUserNotificationCenter, didReceive response: UNNotificationResponse) async {
        let info = response.notification.request.content.userInfo
        if response.actionIdentifier == NotificationReply.action {
            // Answered in the notification: sent from here, the app stays
            // where it was.
            let text = (response as? UNTextInputNotificationResponse)?.userText ?? ""
            if let reply = NotificationReply.of(info, text: text, install: NotificationReply.install()) {
                await onReply?(reply)
            }
            return
        }
        if let route = Self.remoteRoute(info) {
            _ = await onRemote?(route)
            await MainActor.run { self.onOpen?(route.workspace, route.page) }
            return
        }
        if response.notification.request.trigger is UNPushNotificationTrigger { return }
        guard let workspace = info["workspace"] as? String, let page = info["page"] as? String else { return }
        await MainActor.run { self.onOpen?(workspace, page) }
    }
}
