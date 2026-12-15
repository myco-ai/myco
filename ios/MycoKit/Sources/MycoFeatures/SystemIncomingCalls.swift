@preconcurrency import CallKit
@preconcurrency import PushKit
import AVFAudio
import Foundation
import UIKit
import MycoCore

/// CallKit owns ringing, vibration, lock-screen presentation and audio focus.
/// PushKit is reserved for actual calls, never ordinary message notifications.
@MainActor
public final class SystemIncomingCalls: NSObject, SystemCallPresentation {
    public static let shared = SystemIncomingCalls()
    private let provider: CXProvider
    private var registry: PKPushRegistry?
    private lazy var flow = SystemCallLifecycle(presentation: self)
    public private(set) var token: String?
    public var tokenChanged: (() -> Void)?
    public var current: SystemCallOffer? { flow.current }
    public var connected: Bool { flow.connected }

    public override init() {
        let config = CXProviderConfiguration()
        config.supportsVideo = false
        config.maximumCallsPerCallGroup = 1
        config.maximumCallGroups = 1
        config.supportedHandleTypes = [.generic]
        config.includesCallsInRecents = false
        provider = CXProvider(configuration: config)
        super.init()
        provider.setDelegate(self, queue: .main)
    }

    public func configure(_ hooks: SystemCallLifecycle.Hooks) { flow.configure(hooks) }
    /// The app asks for a VoIP token at every launch, whatever this phone's
    /// call setting: the token alone rings nothing (the Hub rings a phone
    /// only once it registers with call_mode voip), and having it at once
    /// means an updated or reinstalled app is reachable as soon as it opens.
    public func register(enabled: Bool) {
        if registry == nil {
            let registry = PKPushRegistry(queue: .main)
            registry.delegate = self
            self.registry = registry
        }
        registry?.desiredPushTypes = enabled ? [.voIP] : []
        if !enabled, token != nil { token = nil; tokenChanged?() }
    }
    public func receive(_ offer: SystemCallOffer, completion: @escaping @MainActor () -> Void = {}) { flow.receive(offer, completion: completion) }
    public func end(failed: Bool = false) { if let uuid = current?.uuid { flow.end(uuid, failed: failed) } }

    public func report(_ offer: SystemCallOffer, completion: @escaping @MainActor (Bool) -> Void) {
        let update = CXCallUpdate()
        update.hasVideo = false
        update.supportsHolding = false
        update.supportsGrouping = false
        update.supportsUngrouping = false
        update.supportsDTMF = false
        update.localizedCallerName = offer.reason.isEmpty ? offer.name : offer.name + " · " + String(offer.reason.prefix(100))
        update.remoteHandle = CXHandle(type: .generic, value: offer.name)
        provider.reportNewIncomingCall(with: offer.uuid, update: update) { error in
            Task { @MainActor in completion(error == nil) }
        }
    }
    public func ended(_ uuid: UUID, failed: Bool) {
        provider.reportCall(with: uuid, endedAt: Date(), reason: failed ? .failed : .remoteEnded)
    }
}

extension SystemIncomingCalls: PKPushRegistryDelegate {
    public nonisolated func pushRegistry(_ registry: PKPushRegistry, didUpdate pushCredentials: PKPushCredentials, for type: PKPushType) {
        guard type == .voIP else { return }
        let token = pushCredentials.token.map { String(format: "%02x", $0) }.joined()
        MainActor.assumeIsolated { self.token = token; self.tokenChanged?() }
    }
    public nonisolated func pushRegistry(_ registry: PKPushRegistry, didInvalidatePushTokenFor type: PKPushType) {
        guard type == .voIP else { return }
        MainActor.assumeIsolated { self.token = nil; self.tokenChanged?() }
    }
    public nonisolated func pushRegistry(_ registry: PKPushRegistry, didReceiveIncomingPushWith payload: PKPushPayload, for type: PKPushType, completion: @escaping @Sendable () -> Void) {
        // This delegate always runs on the registry's main queue. Report in
        // the callback, before awaiting restoration, credentials or any HTTP.
        MainActor.assumeIsolated {
            let fields = payload.dictionaryPayload.reduce(into: [String: String]()) { result, pair in
                if let key = pair.key as? String, let value = pair.value as? String { result[key] = value }
            }
            guard type == .voIP, let offer = SystemCallOffer(fields: fields) else {
                let rejected = SystemCallOffer(uuid: UUID(), workspace: "", callID: "", agent: "", name: L("myco 来电", "myco call"), reason: "")
                report(rejected) { _ in self.ended(rejected.uuid, failed: true); completion() }
                return
            }
            receive(offer, completion: completion)
        }
    }
}

extension SystemIncomingCalls: CXProviderDelegate {
    public nonisolated func providerDidReset(_ provider: CXProvider) { MainActor.assumeIsolated { flow.reset() } }
    public nonisolated func provider(_ provider: CXProvider, perform action: CXAnswerCallAction) {
        MainActor.assumeIsolated {
            // Set up for talking before the system activates the session,
            // which it does as soon as the answer is fulfilled.
            try? AVAudioSession.sharedInstance().setCategory(.playAndRecord, mode: .voiceChat, options: [.defaultToSpeaker, .allowBluetooth])
            flow.answer(action.callUUID) { success in success ? action.fulfill() : action.fail() }
        }
    }
    public nonisolated func provider(_ provider: CXProvider, perform action: CXEndCallAction) {
        MainActor.assumeIsolated { flow.end(action.callUUID, report: false); action.fulfill() }
    }
    public nonisolated func provider(_ provider: CXProvider, perform action: CXSetMutedCallAction) {
        MainActor.assumeIsolated { guard flow.current?.uuid == action.callUUID else { action.fail(); return }; flow.setMuted(action.isMuted); action.fulfill() }
    }
    public nonisolated func provider(_ provider: CXProvider, timedOutPerforming action: CXAction) {
        MainActor.assumeIsolated { if let call = action as? CXCallAction, flow.current?.uuid == call.callUUID { flow.end(call.callUUID, failed: true) }; action.fail() }
    }
    public nonisolated func provider(_ provider: CXProvider, didActivate audioSession: AVAudioSession) { MainActor.assumeIsolated { flow.audioActivated() } }
    public nonisolated func provider(_ provider: CXProvider, didDeactivate audioSession: AVAudioSession) { MainActor.assumeIsolated { flow.audioDeactivated() } }
}
