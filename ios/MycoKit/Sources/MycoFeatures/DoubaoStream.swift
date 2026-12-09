import Foundation
import os
import MycoCore

/// One Doubao streaming recognition (a websocket): the call's audio goes
/// out, what was heard comes back. Everything it says comes on the queue
/// it is given, the call audio's own. The protocol is in MycoCore
/// (`DoubaoRecognition`); the desktop app's, internal/console/doubao_asr.go.
///
/// The key goes in a header and nowhere else: never in a log or an error.
final class DoubaoStream: NSObject, @unchecked Sendable, URLSessionWebSocketDelegate {
    enum Event {
        /// The service answered: audio can go.
        case ready
        case answer(DoubaoRecognition.Answer)
        /// The socket closed: `status` is the HTTP status when it never
        /// opened (403: the service is not on for this key).
        case closed(status: Int, error: Bool)
    }

    private let queue: DispatchQueue
    private let key: String
    private let hotwords: [String]
    private let resource: String
    private let onEvent: (DoubaoStream, Event) -> Void
    private var session: URLSession?
    private var task: URLSessionWebSocketTask?
    private var ready = false
    private var done = false
    /// Pieces sent and not yet taken by the socket.
    private(set) var inFlight = 0
    let opened = Date()

    private static let log = Logger(subsystem: "dev.myco.ios", category: "voice")

    init(key: String, hotwords: [String], resource: String, queue: DispatchQueue, onEvent: @escaping (DoubaoStream, Event) -> Void) {
        self.key = key
        self.hotwords = hotwords
        self.resource = resource
        self.queue = queue
        self.onEvent = onEvent
    }

    var isReady: Bool { ready && !done }
    /// The service answered at least once (it opened).
    var answered: Bool { ready }

    /// Connects and says what is coming; `ready` once the service answers.
    /// Call on the queue.
    func open() {
        let delegates = OperationQueue()
        delegates.underlyingQueue = queue
        delegates.maxConcurrentOperationCount = 1
        let configuration = URLSessionConfiguration.ephemeral
        configuration.timeoutIntervalForRequest = 8
        let session = URLSession(configuration: configuration, delegate: self, delegateQueue: delegates)
        var request = URLRequest(url: DoubaoRecognition.url)
        request.setValue(key, forHTTPHeaderField: "X-Api-Key")
        request.setValue(resource, forHTTPHeaderField: "X-Api-Resource-Id")
        request.setValue(UUID().uuidString.lowercased(), forHTTPHeaderField: "X-Api-Connect-Id")
        let task = session.webSocketTask(with: request)
        task.maximumMessageSize = 4 << 20
        self.session = session
        self.task = task
        task.resume()
        // What is coming, then a moment of silence: the first answer says
        // the stream works (the desktop app's prime).
        write(DoubaoRecognition.start(hotwords: hotwords))
        write(DoubaoRecognition.audio(Data(count: DoubaoRecognition.chunkBytes)))
        receive()
        queue.asyncAfter(deadline: .now() + 5) { [weak self] in
            guard let self, !self.ready, !self.done else { return }
            Self.log.notice("doubao: no answer in time")
            self.finish(.closed(status: 0, error: true))
        }
    }

    /// A piece of audio (16 kHz mono 16-bit PCM). Call on the queue.
    func send(_ pcm: Data) {
        guard !done else { return }
        write(DoubaoRecognition.audio(pcm))
    }

    private func write(_ frame: Data) {
        guard let task else { return }
        inFlight += 1
        task.send(.data(frame)) { [weak self] error in
            guard let self else { return }
            self.queue.async {
                self.inFlight -= 1
                if error != nil, !self.done {
                    Self.log.notice("doubao: send failed")
                    self.finish(.closed(status: self.status, error: true))
                }
            }
        }
    }

    private func receive() {
        task?.receive { [weak self] result in
            guard let self else { return }
            self.queue.async {
                guard !self.done else { return }
                switch result {
                case .failure:
                    self.finish(.closed(status: self.status, error: true))
                case .success(let message):
                    guard case .data(let frame) = message else {
                        self.receive()
                        return
                    }
                    let answer: DoubaoRecognition.Answer
                    do {
                        answer = try DoubaoRecognition.parse(frame)
                    } catch {
                        Self.log.notice("doubao: unreadable frame")
                        self.finish(.closed(status: 0, error: true))
                        return
                    }
                    if !self.ready, case .result = answer {
                        self.ready = true
                        self.onEvent(self, .ready)
                    }
                    switch answer {
                    case .result(_, let last) where last:
                        self.onEvent(self, .answer(answer))
                        self.close()
                    case .silence, .failed:
                        self.onEvent(self, .answer(answer))
                        self.close()
                    default:
                        self.onEvent(self, .answer(answer))
                        self.receive()
                    }
                }
            }
        }
    }

    private var status: Int {
        (task?.response as? HTTPURLResponse)?.statusCode ?? 0
    }

    private func finish(_ event: Event) {
        guard !done else { return }
        close()
        onEvent(self, event)
    }

    /// Lets go of the socket; nothing more is said. Call on the queue.
    func close() {
        guard !done else { return }
        done = true
        task?.cancel(with: .normalClosure, reason: nil)
        task = nil
        session?.invalidateAndCancel()
        session = nil
    }

    func urlSession(_ session: URLSession, task: URLSessionTask, didCompleteWithError error: Error?) {
        guard !done else { return }
        let status = (task.response as? HTTPURLResponse)?.statusCode ?? 0
        finish(.closed(status: status, error: error != nil))
    }
}
