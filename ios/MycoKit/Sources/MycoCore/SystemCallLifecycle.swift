import Foundation
import CryptoKit

/// Routing hints are not authorization. The joined workspace must verify them
/// before an answer can prepare audio. No credential ever comes from a push.
public struct SystemCallOffer: Sendable, Hashable {
    public var uuid: UUID
    public var workspace: String
    public var callID: String
    public var agent: String
    public var name: String
    public var reason: String

    public init(uuid: UUID, workspace: String, callID: String, agent: String, name: String, reason: String) {
        self.uuid = uuid; self.workspace = workspace; self.callID = callID
        self.agent = agent; self.name = name; self.reason = reason
    }

    /// Matches the Hub's existing SHA256-derived RFC 4122 call UUID.
    public static func uuid(for callID: String) -> UUID {
        var bytes = Array(SHA256.hash(data: Data(callID.utf8)).prefix(16))
        bytes[6] = bytes[6] & 0x0f | 0x50
        bytes[8] = bytes[8] & 0x3f | 0x80
        return UUID(uuid: (bytes[0],bytes[1],bytes[2],bytes[3],bytes[4],bytes[5],bytes[6],bytes[7],bytes[8],bytes[9],bytes[10],bytes[11],bytes[12],bytes[13],bytes[14],bytes[15]))
    }

    public init?(fields: [String: String]) {
        guard let uuid = fields["call_uuid"].flatMap(UUID.init(uuidString:)),
              let workspace = fields["workspace_id"], !workspace.isEmpty,
              let call = fields["call_id"], !call.isEmpty,
              let agent = fields["agent"], !agent.isEmpty else { return nil }
        self.init(uuid: uuid, workspace: workspace, callID: call, agent: agent,
                  name: fields["agent_display_name"].flatMap { $0.isEmpty ? nil : $0 } ?? agent,
                  reason: fields["reason"] ?? "")
    }
}

@MainActor
public protocol SystemCallPresentation: AnyObject {
    /// Must report immediately, including a duplicate or invalid push; PushKit
    /// completion runs from this callback, never after a network request.
    func report(_ offer: SystemCallOffer, completion: @escaping @MainActor (Bool) -> Void)
    func ended(_ uuid: UUID, failed: Bool)
}

/// The transport-independent ordering of a system incoming call. Answering is
/// confirmed to CallKit at once, so the system screen connects and activates
/// audio without waiting for the network; the microphone starts only after
/// both authenticated preparation and CallKit audio activation.
@MainActor
public final class SystemCallLifecycle {
    public struct Hooks {
        public var verify: (SystemCallOffer) async -> Bool
        public var prepare: (SystemCallOffer) async -> Bool
        public var activate: (SystemCallOffer) -> Void
        public var stop: (SystemCallOffer) -> Void
        public var mute: (Bool) -> Void
        public init(verify: @escaping (SystemCallOffer) async -> Bool, prepare: @escaping (SystemCallOffer) async -> Bool,
                    activate: @escaping (SystemCallOffer) -> Void, stop: @escaping (SystemCallOffer) -> Void, mute: @escaping (Bool) -> Void) {
            self.verify = verify; self.prepare = prepare; self.activate = activate; self.stop = stop; self.mute = mute
        }
    }

    private final class Entry {
        let offer: SystemCallOffer
        var reported = false
        var verified = false
        var answered = false
        var preparing = false
        var prepared = false
        var activated = false
        var started = false
        var checking: Task<Void, Never>?
        var preparingTask: Task<Void, Never>?
        var expiry: Task<Void, Never>?
        init(_ offer: SystemCallOffer) { self.offer = offer }
    }
    private let presentation: any SystemCallPresentation
    private var hooks: Hooks?
    private var entry: Entry?
    public var current: SystemCallOffer? { entry?.offer }
    public var connected: Bool { entry?.prepared == true }

    public init(presentation: any SystemCallPresentation) { self.presentation = presentation }

    public func configure(_ hooks: Hooks) {
        self.hooks = hooks
        if let entry, entry.reported { check(entry) }
    }

    public func receive(_ offer: SystemCallOffer, completion: @escaping @MainActor () -> Void = {}) {
        // Even duplicate VoIP deliveries must be reported to the system. They
        // must not replace the live entry or create a second microphone.
        if let current = entry {
            presentation.report(offer) { [weak self] _ in
                completion()
                if current.offer.uuid != offer.uuid { self?.presentation.ended(offer.uuid, failed: false) }
            }
            return
        }
        let next = Entry(offer)
        entry = next
        next.expiry = Task { [weak self, weak next] in
            try? await Task.sleep(for: .seconds(50))
            guard !Task.isCancelled, let self, let next, self.entry === next, !next.answered else { return }
            self.end(offer.uuid, failed: false)
        }
        presentation.report(offer) { [weak self, weak next] accepted in
            completion()
            guard let self, let next, self.entry === next else { return }
            guard accepted else { self.end(offer.uuid, failed: true); return }
            next.reported = true
            self.check(next)
        }
    }

    private func check(_ next: Entry) {
        guard next.checking == nil, let hooks else { return }
        next.checking = Task { [weak self, weak next] in
            guard let self, let next else { return }
            while !Task.isCancelled, self.entry === next {
                let valid = await hooks.verify(next.offer)
                guard !Task.isCancelled, self.entry === next else { return }
                guard valid else { self.end(next.offer.uuid, failed: true); return }
                next.verified = true
                self.prepareIfAnswered(next)
                try? await Task.sleep(for: .seconds(5))
            }
        }
    }

    /// Confirms the answer at once (CallKit times out an answer it waits on),
    /// then prepares: the Hub's acceptance, the voice and its keys. If that
    /// fails, or the call has not started within `connecting`, it ends.
    public func answer(_ uuid: UUID, completion: @escaping @MainActor (Bool) -> Void) {
        guard let next = entry, next.offer.uuid == uuid else { completion(false); return }
        completion(true)
        guard !next.answered else { return }
        next.answered = true
        next.expiry?.cancel()
        next.expiry = Task { [weak self, weak next] in
            try? await Task.sleep(for: Self.connecting)
            guard !Task.isCancelled, let self, let next, self.entry === next, !next.started else { return }
            self.end(next.offer.uuid, failed: true)
        }
        prepareIfAnswered(next)
    }

    /// How long an answered call may take to connect.
    public static let connecting: Duration = .seconds(30)

    private func prepareIfAnswered(_ next: Entry) {
        guard next.reported, next.verified, next.answered, !next.preparing, !next.prepared, let hooks else { return }
        next.preparing = true
        next.preparingTask = Task { [weak self, weak next] in
            guard let self, let next else { return }
            let prepared = await hooks.prepare(next.offer)
            guard !Task.isCancelled, self.entry === next else { return }
            guard prepared else { self.end(next.offer.uuid, failed: true); return }
            next.prepared = true
            // No microphone starts here: it waits for CallKit's audio too.
            self.activateIfReady(next)
        }
    }

    public func audioActivated() {
        guard let next = entry else { return }
        next.activated = true
        activateIfReady(next)
    }
    private func activateIfReady(_ next: Entry) {
        guard next.prepared, next.activated, !next.started else { return }
        next.started = true
        next.expiry?.cancel()
        hooks?.activate(next.offer)
    }
    public func audioDeactivated() {
        guard let next = entry, next.started else { return }
        end(next.offer.uuid, failed: true)
    }
    public func setMuted(_ on: Bool) { guard entry?.prepared == true else { return }; hooks?.mute(on) }

    public func end(_ uuid: UUID, failed: Bool = false, report: Bool = true) {
        guard let next = entry, next.offer.uuid == uuid else { return }
        entry = nil
        next.checking?.cancel(); next.preparingTask?.cancel(); next.expiry?.cancel()
        hooks?.stop(next.offer)
        if report { presentation.ended(uuid, failed: failed) }
    }
    public func reset() { if let uuid = entry?.offer.uuid { end(uuid, failed: true, report: false) } }
}
