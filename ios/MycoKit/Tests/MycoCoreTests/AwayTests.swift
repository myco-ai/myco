import Foundation
import Testing
import MycoAPI
@testable import MycoCore

/// A task whose session left `myco inbox wait` a while ago, the task quiet
/// as long: it may be waiting for me in that session, or busy with
/// something else. Pointed to, never taken for stuck (the desktop app's
/// `awayInSession`).
struct AwayTests {
    let now = Date(timeIntervalSince1970: 1_800_000_000)

    func at(_ offset: TimeInterval) -> Date { now.addingTimeInterval(offset) }

    func task(_ status: String = "acked", quietFor seconds: TimeInterval, asking: String? = nil) -> Message {
        var m = Message(id: "t1", from: "me", to: "lead", body: "ship it", status: status,
                        createdAt: at(-seconds - 10), updatedAt: at(-seconds), activeAt: at(-seconds))
        m.asking = asking
        return m
    }

    func lead(wait: String? = "closed", leftFor seconds: TimeInterval = 15 * 60, state: String = "working",
              receiving: String = "session", harness: String? = "claude-cloud", session: String? = "session_01AbC9") -> AgentStatus {
        AgentStatus(
            agent: Agent(id: "a", name: "lead", binding: Binding(harness: harness, sessionId: session)),
            state: state, receiving: receiving, inboxWait: wait, inboxWaitAt: wait == nil ? nil : at(-seconds))
    }

    @Test func aQuietTaskOfASessionOutOfItsInboxIsAway() {
        #expect(RunState.of(task(quietFor: 15 * 60), recipient: lead(), now: now) == .away(since: at(-15 * 60)))
        // Delivered and not taken up yet: the same.
        #expect(RunState.of(task("delivered", quietFor: 15 * 60), recipient: lead(), now: now) == .away(since: at(-15 * 60)))
        // Not after an hour of quiet either: it reads as away, not stuck.
        #expect(RunState.of(task(quietFor: 3_600), recipient: lead(leftFor: 3_600), now: now) == .away(since: at(-3_600)))
    }

    @Test func notAwayWhileAnyConditionIsMissing() {
        // Out of its inbox for five minutes only, or the task moved lately.
        #expect(!RunState.of(task(quietFor: 15 * 60), recipient: lead(leftFor: 5 * 60), now: now).isAway)
        #expect(!RunState.of(task(quietFor: 5 * 60), recipient: lead(), now: now).isAway)
        // In its inbox, or a hub that does not say.
        #expect(!RunState.of(task(quietFor: 15 * 60), recipient: lead(wait: "open"), now: now).isAway)
        #expect(!RunState.of(task(quietFor: 15 * 60), recipient: lead(wait: nil), now: now).isAway)
        // A question to me: it waits for my answer, said elsewhere.
        #expect(!RunState.of(task(quietFor: 15 * 60, asking: "q1"), recipient: lead(), now: now).isAway)
        // Offline: the offline and stuck rule stays.
        guard case .maybeStuck = RunState.of(task(quietFor: 15 * 60), recipient: lead(state: "offline"), now: now) else {
            Issue.record("an offline node's task may be stuck, not away")
            return
        }
        // A node a runner wakes does not wait in a session of its own.
        let runner = lead(receiving: "runner", harness: "claude", session: nil)
        #expect(!RunState.of(task(quietFor: 15 * 60), recipient: runner, now: now).isAway)
        // Held, or closed: never.
        #expect(!RunState.of(task("held", quietFor: 15 * 60), recipient: lead(), now: now).isAway)
        #expect(RunState.of(task("done", quietFor: 15 * 60), recipient: lead(), now: now) == .done)
    }

    @Test func theLineUnderTheTaskPointsToTheSessionAndNoReceipt() {
        func items(_ m: Message, _ status: AgentStatus) -> [ConversationItem] {
            ConversationBuilder.items(me: "me", agent: "lead", messages: [m], status: { _ in status }, now: now)
        }
        let line = items(task(quietFor: 15 * 60), lead()).first { $0.id == "t1.status" }?.kind
        #expect(line == .status(.away(since: at(-15 * 60)), taskID: "t1"))
        // Even where the hub counts it as stale.
        var stale = lead()
        stale.staleTasks = ["t1"]
        #expect(items(task(quietFor: 15 * 60), stale).first { $0.id == "t1.status" }?.kind == .status(.away(since: at(-15 * 60)), taskID: "t1"))
        // Not taken up yet: the line, not a receipt.
        let delivered = items(task("delivered", quietFor: 15 * 60), lead())
        #expect(delivered.first { $0.id == "t1" }?.receipt == nil)
        #expect(delivered.first { $0.id == "t1.status" }?.kind == .status(.away(since: at(-15 * 60)), taskID: "t1"))
        // Still open: what I type goes to it.
        #expect(ConversationBuilder.openTask(me: "me", messages: [task(quietFor: 15 * 60)])?.id == "t1")
    }

    @Test func aCloudSessionHasALinkToItsPage() {
        #expect(RunState.sessionLink(lead().agent)?.absoluteString == "https://claude.ai/code/session_01AbC9")
        // Only a claude.ai cloud session, with a well-formed id.
        #expect(RunState.sessionLink(lead(harness: "claude").agent) == nil)
        #expect(RunState.sessionLink(lead(session: "session_").agent) == nil)
        #expect(RunState.sessionLink(lead(session: "session_ab/../x").agent) == nil)
        #expect(RunState.sessionLink(lead(session: nil).agent) == nil)
        // On a computer: not a cloud session.
        var local = lead().agent
        local.machineId = "mach_1"
        #expect(RunState.sessionLink(local) == nil)
    }
}
