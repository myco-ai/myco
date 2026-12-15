import Foundation
import Testing
@testable import MycoCore

@MainActor
private final class CallSignal {
    private var signaled = false
    private var waiters: [CheckedContinuation<Void, Never>] = []
    func fire() { signaled = true; let pending = waiters; waiters = []; pending.forEach { $0.resume() } }
    func wait() async { if signaled { return }; await withCheckedContinuation { waiters.append($0) } }
}

@MainActor
private final class CallGate {
    let entered = CallSignal()
    private var continuation: CheckedContinuation<Bool, Never>?
    func wait() async -> Bool { await withCheckedContinuation { continuation = $0; entered.fire() } }
    func release(_ value: Bool) { continuation?.resume(returning: value); continuation = nil }
}

@MainActor
private final class CallScreen: SystemCallPresentation {
    var reports: [SystemCallOffer] = []
    var completions: [@MainActor (Bool) -> Void] = []
    var ends: [UUID] = []
    func report(_ offer: SystemCallOffer, completion: @escaping @MainActor (Bool) -> Void) { reports.append(offer); completions.append(completion) }
    func ended(_ uuid: UUID, failed: Bool) { ends.append(uuid) }
    func complete(_ index: Int = 0, accepted: Bool = true) { completions[index](accepted) }
}

@MainActor
struct SystemCallLifecycleTests {
    func offer() -> SystemCallOffer {
        SystemCallOffer(uuid: UUID(), workspace: "joined", callID: "call-one", agent: "release-agent", name: "发布助手", reason: "需要你选择发布版本")
    }

    @Test func reportsBeforeNetworkingConfirmsTheAnswerAtOnceAndStartsAfterAuthenticationAndAudio() async {
        let screen = CallScreen(), gate = CallGate(), started = CallSignal()
        let flow = SystemCallLifecycle(presentation: screen)
        let request = offer()
        var verified = 0, activated = 0, stopped = 0, answer: Bool?
        flow.configure(.init(verify: { _ in verified += 1; return true }, prepare: { _ in await gate.wait() },
                             activate: { _ in activated += 1; started.fire() }, stop: { _ in stopped += 1 }, mute: { _ in }))
        var pushCompleted = false
        flow.receive(request) { pushCompleted = true }
        #expect(screen.reports == [request])
        #expect(verified == 0 && !pushCompleted, "CallKit report precedes any network request")
        flow.audioDeactivated()
        #expect(flow.current == request, "an old audio deactivation cannot end a new ringing call")
        flow.answer(request.uuid) { answer = $0 }
        #expect(answer == true, "the answer is confirmed at once, before any network request")
        #expect(activated == 0)
        screen.complete()
        await gate.entered.wait()
        #expect(pushCompleted && verified == 1)
        flow.audioActivated()
        #expect(activated == 0, "audio activation alone is not authorization")
        gate.release(true)
        await started.wait()
        #expect(activated == 1)
        var repeatedAnswer: Bool?
        flow.answer(request.uuid) { repeatedAnswer = $0 }
        #expect(repeatedAnswer == true, "duplicate answer is idempotent")
        flow.audioActivated()
        #expect(activated == 1, "duplicate callbacks never start a second microphone")
        flow.end(request.uuid)
        #expect(stopped == 1 && screen.ends == [request.uuid])
    }

    @Test func coldStartCanReceiveAndAnswerBeforeTheAppAttachesThenCancelDuringPreparation() async {
        let screen = CallScreen(), gate = CallGate()
        let flow = SystemCallLifecycle(presentation: screen)
        let request = offer()
        var activated = 0, stops = 0, outcomes: [Bool] = []
        flow.receive(request)
        screen.complete()
        flow.answer(request.uuid) { outcomes.append($0) }
        #expect(outcomes == [true])
        flow.configure(.init(verify: { _ in true }, prepare: { _ in await gate.wait() }, activate: { _ in activated += 1 }, stop: { _ in stops += 1 }, mute: { _ in }))
        await gate.entered.wait()
        flow.end(request.uuid)
        gate.release(true)
        await Task.yield()
        flow.audioActivated()
        #expect(outcomes == [true] && activated == 0 && stops == 1 && flow.current == nil)
    }

    @Test func anAnsweredCallThatCannotBePreparedEndsAsFailed() async {
        let screen = CallScreen(), gate = CallGate(), stopped = CallSignal()
        let flow = SystemCallLifecycle(presentation: screen)
        let request = offer()
        var activated = 0, stops = 0
        flow.configure(.init(verify: { _ in true }, prepare: { _ in await gate.wait() }, activate: { _ in activated += 1 },
                             stop: { _ in stops += 1; stopped.fire() }, mute: { _ in }))
        flow.receive(request)
        screen.complete()
        flow.answer(request.uuid) { _ in }
        await gate.entered.wait()
        flow.audioActivated()
        gate.release(false)
        await stopped.wait()
        #expect(activated == 0 && stops == 1 && flow.current == nil && screen.ends == [request.uuid])
    }

    @Test func anAnswerForAnotherCallIsRefused() {
        let screen = CallScreen()
        let flow = SystemCallLifecycle(presentation: screen)
        var outcome: Bool?
        flow.answer(UUID()) { outcome = $0 }
        #expect(outcome == false)
    }

    @Test func duplicatesAndLateVerificationCannotReplaceOrRestartACall() async {
        let screen = CallScreen(), gate = CallGate(), checked = CallSignal()
        let flow = SystemCallLifecycle(presentation: screen)
        let request = offer()
        var starts = 0, stops = 0
        flow.configure(.init(verify: { _ in let valid = await gate.wait(); checked.fire(); return valid }, prepare: { _ in starts += 1; return true }, activate: { _ in starts += 1 }, stop: { _ in stops += 1 }, mute: { _ in }))
        flow.receive(request); screen.complete()
        await gate.entered.wait()
        flow.receive(request); screen.complete(1, accepted: false)
        #expect(flow.current == request && stops == 0, "an already-reported UUID must not end the live call")
        flow.end(request.uuid)
        gate.release(true)
        await checked.wait()
        await Task.yield()
        flow.audioActivated()
        #expect(starts == 0 && stops == 1 && flow.current == nil)
    }

    @Test func payloadNeedsAStableUUIDAndOriginalWorkspaceIdentity() {
        let request = offer()
        let fields = ["workspace_id":request.workspace,"call_id":request.callID,"call_uuid":request.uuid.uuidString,"agent":request.agent,"agent_display_name":request.name,"reason":request.reason]
        #expect(SystemCallOffer(fields: fields) == request)
        #expect(SystemCallOffer(fields: fields.filter { $0.key != "call_uuid" }) == nil)
        #expect(SystemCallOffer(fields: fields.filter { $0.key != "workspace_id" }) == nil)
        #expect(SystemCallOffer.uuid(for: request.callID) == SystemCallOffer.uuid(for: request.callID))
    }
}
