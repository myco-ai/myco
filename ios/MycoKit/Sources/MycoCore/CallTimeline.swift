import Foundation
import os

/// How long an answered call takes to reach its first words, stage by
/// stage, from the moment it was answered. Only stage names and
/// milliseconds are kept and logged: no words, IDs or keys.
@MainActor
public final class CallTimeline {
    public private(set) var marks: [(stage: String, ms: Int)] = []
    private let began: ContinuousClock.Instant
    private var finished = false
    private static let log = Logger(subsystem: "dev.myco.ios", category: "call")

    public init(began: ContinuousClock.Instant = .now) {
        self.began = began
    }

    /// Notes a stage the first time it is reached.
    public func mark(_ stage: String) {
        guard !finished, !marks.contains(where: { $0.stage == stage }) else { return }
        let elapsed = ContinuousClock.now - began
        marks.append((stage, Int((elapsed / .milliseconds(1)).rounded())))
    }

    /// The first sound reached the speaker: the timeline is logged once,
    /// as one line, and closed.
    public func finish(_ stage: String) {
        guard !finished else { return }
        mark(stage)
        finished = true
        let line = summary
        Self.log.notice("answered call: \(line, privacy: .public)")
    }

    /// "accepted=420ms context=900ms …", in the order reached.
    public var summary: String {
        marks.map { "\($0.stage)=\($0.ms)ms" }.joined(separator: " ")
    }
}
