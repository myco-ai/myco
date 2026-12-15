import AVFoundation
import Foundation
import os
import Speech
import MycoCore

/// A voice call's microphone and speaker on the phone. One audio engine
/// does both, with the system's voice processing on (echo cancellation,
/// noise suppression, automatic gain): what the voice says is played
/// through the same engine, so it is taken out of what the microphone
/// hears, and the person can cut in while it talks. What is heard goes to
/// Doubao's streaming recognition when there is a key for it (the
/// desktop app's voice_asr.go), else, and whenever Doubao cannot be used,
/// to Apple's speech recognition (on the phone when the language allows),
/// one session after another for as long as the call is on. The desktop
/// app's, cmd/myco-app/voice_darwin.go.
@MainActor
public final class AppleVoiceAudio: VoiceAudio {
    private var line: CallLine?
    private var muted = false
    private let meter = LevelMeter()
    private let recognitionKey: String?
    private let systemManaged: Bool

    /// - Parameter recognitionKey: Doubao's; nil hears with Apple's alone.
    public init(recognitionKey: String? = nil, systemManaged: Bool = false) {
        self.systemManaged = systemManaged
        self.recognitionKey = recognitionKey
    }

    public var levels: VoiceLevels {
        line == nil ? .unknown : meter.levels
    }

    public func start(language: AppLanguage) -> AsyncThrowingStream<VoiceAudioEvent, Error> {
        line?.close(nil)
        let (stream, continuation) = AsyncThrowingStream<VoiceAudioEvent, Error>.makeStream()
        let line = CallLine(
            locale: Locale(identifier: language == .zh ? "zh-CN" : "en-US"), cloudKey: recognitionKey, systemManaged: systemManaged, continuation: continuation, meter: meter)
        self.line = line
        line.setMuted(muted)
        // Nobody listens any more: let go of the microphone.
        continuation.onTermination = { _ in line.close(nil) }
        line.open()
        return stream
    }

    public func play(_ samples: Data, rate: Int) {
        line?.play(samples, rate: rate)
    }

    public func flush() {
        line?.flush()
    }

    public func newUtterance() {
        line?.startOver()
    }

    public func setMuted(_ muted: Bool) {
        self.muted = muted
        line?.setMuted(muted)
    }

    public func stop() {
        line?.close(nil)
        line = nil
    }
}

/// One call's audio. The system calls back on threads of its own, so
/// nothing here belongs to the main actor: its state is only touched on
/// its queue, and the request the audio thread feeds is behind a lock.
private final class CallLine: @unchecked Sendable {
    private let queue = DispatchQueue(label: "myco.voice")
    private let locale: Locale
    private let continuation: AsyncThrowingStream<VoiceAudioEvent, Error>.Continuation
    private let meter: LevelMeter

    private var engine: AVAudioEngine?
    private var player: AVAudioPlayerNode?
    private var recognizer: SFSpeechRecognizer?
    private var task: SFSpeechRecognitionTask?
    /// The request of the session being heard; the audio thread appends to it.
    private let feeding = NSLock()
    private var request: SFSpeechAudioBufferRecognitionRequest?
    /// What the recognizer gets: the microphone's first channel alone.
    private var heardFormat: AVAudioFormat?
    /// Sessions are numbered: a late answer from an old one is dropped.
    private var session = 0
    private var sessionBegan = Date()
    /// What this session heard: the recognizer may start its text over
    /// after a short pause, and the words before it stay.
    private var words = Utterances()
    /// Sessions in a row that failed at once: after a few, the call ends.
    private var failures = 0
    /// Sound queued and not yet played, and which flush it belongs to (a
    /// flush makes the older ones not count).
    private var pending = 0
    private var generation = 0
    private var observers: [NSObjectProtocol] = []
    private var closed = false
    /// The system's voice processing is on (echo cancellation); off when
    /// this phone would not start the engine with it.
    private var processing = true
    /// When the engine was last built again, and how often in a row: a
    /// system that keeps changing its mind ends the call, not the app.
    private var rebuilt: [Date] = []
    /// A cut-off reply fades out for a few tens of milliseconds before it
    /// stops: stopping mid-wave pops. The fade under way (0: none).
    private var fade = 0
    private var fading = 0

    // Doubao (when there is a key): the microphone's sound, 16 kHz, goes
    // to its streaming recognition instead of Apple's.
    private let cloudKey: String?
    private let systemManaged: Bool
    /// Hearing with Doubao now (false once Apple's took over).
    private var usingCloud = false
    private var cloud: DoubaoStream?
    /// The model to ask for: 2.0, then 1.0 when 2.0 is not on for the key.
    private var cloudResource = 0
    private var cloudHeard = DoubaoRecognition.Utterances()
    private var cloudWords: [String] = []
    private var cloudFixer: SpeechFixer?
    /// Streams in a row that would not open, and that ended at once.
    private var cloudFailures = 0
    private var cloudQuickEnds = 0
    /// Sound waiting while a stream opens (at most two seconds of it).
    private var cloudPending = Data()
    private var muted = false
    /// The audio thread's part, behind `feeding`: it turns the sound into
    /// what Doubao takes and hands it over 200 ms at a time.
    private var cloudCapture = false
    private var converter: AVAudioConverter?
    private var cloudPCM = Data()
    private let cloudFormat = AVAudioFormat(commonFormat: .pcmFormatInt16, sampleRate: DoubaoRecognition.sampleRate, channels: 1, interleaved: true)

    /// What the voice is played at; anything else is left out.
    private static let playRate = 24000.0
    private let playFormat = AVAudioFormat(commonFormat: .pcmFormatFloat32, sampleRate: CallLine.playRate, channels: 1, interleaved: false)
    /// "No speech detected": the person said nothing, which is no error.
    private static let noSpeech = 1110
    /// This many sessions failing at once, in a row, end the call.
    private static let failuresAllowed = 6
    /// What the audio did, step by step, in the system's log (Console,
    /// category "voice"): never what was said.
    private static let log = Logger(subsystem: "dev.myco.ios", category: "voice")

    private func note(_ text: String) {
        Self.log.notice("\(text, privacy: .public)")
    }

    private static func said(_ error: Error) -> String {
        let error = error as NSError
        return "\(error.domain) \(error.code)"
    }

    init(locale: Locale, cloudKey: String?, systemManaged: Bool, continuation: AsyncThrowingStream<VoiceAudioEvent, Error>.Continuation, meter: LevelMeter) {
        self.locale = locale
        self.systemManaged = systemManaged
        self.cloudKey = cloudKey
        self.continuation = continuation
        self.meter = meter
    }

    /// Asks for what it needs (the first time, the system asks the
    /// person), then opens the microphone and the speaker.
    func open() {
        // Doubao hears: Apple's recognition is asked for only if it must take over.
        if cloudKey != nil {
            AVAudioApplication.requestRecordPermission { granted in
                self.queue.async { granted ? self.start() : self.end(.microphoneDenied) }
            }
            return
        }
        SFSpeechRecognizer.requestAuthorization { status in
            guard status == .authorized else {
                self.queue.async { self.end(.speechDenied) }
                return
            }
            AVAudioApplication.requestRecordPermission { granted in
                self.queue.async {
                    if granted {
                        self.start()
                    } else {
                        self.end(.microphoneDenied)
                    }
                }
            }
        }
    }

    func close(_ problem: DictationProblem?) {
        queue.async { self.end(problem) }
    }

    private func start() {
        guard !closed else { return }
        if cloudKey == nil {
            guard let recognizer = SFSpeechRecognizer(locale: locale), recognizer.isAvailable else {
                note("no recognizer for \(locale.identifier)")
                end(.unavailable)
                return
            }
            self.recognizer = recognizer
        }
        do {
            let audio = AVAudioSession.sharedInstance()
            // Talking and listening at once, out of the loudspeaker unless
            // headphones are on.
            if !systemManaged {
                try audio.setCategory(.playAndRecord, mode: .voiceChat, options: [.defaultToSpeaker, .allowBluetooth])
            try audio.setActive(true, options: .notifyOthersOnDeactivation)
            }
            note("session on: \(audio.sampleRate) Hz, in \(audio.currentRoute.inputs.map(\.portType.rawValue)), out \(audio.currentRoute.outputs.map(\.portType.rawValue))")
        } catch {
            note("session failed: \(Self.said(error))")
            end(Self.wouldNotOpen(L("音频会话", "audio session"), error))
            return
        }
        do {
            try build()
        } catch {
            // Some phones and routes will not start the engine with the
            // system's voice processing: without it there is still a call
            // (what the voice says is told apart by its words).
            note("engine failed with voice processing: \(Self.said(error))")
            processing = false
            do {
                try build()
            } catch {
                note("engine failed: \(Self.said(error))")
                end(Self.wouldNotOpen(L("音频引擎", "audio engine"), error))
                return
            }
        }
        watchTheSystem()
        continuation.yield(.ready)
        if cloudKey != nil { listenWithDoubao() } else { hear() }
    }

    /// "The microphone would not open", with what refused and the
    /// system's number for it: something to tell whoever can fix it.
    private static func wouldNotOpen(_ what: String, _ error: Error) -> DictationProblem {
        if let problem = error as? DictationProblem, problem != .microphone { return problem }
        let detail = (error as? DictationProblem) == .microphone ? L("没有可用的输入", "no input to hear with") : said(error)
        return .other(L("麦克风打不开（", "Could not open the microphone (") + what + L("：", ": ") + detail + L("）", ")"))
    }

    /// The engine: the microphone tapped for the recognizer, and a player
    /// for the voice. One engine for the whole call: when the system stops
    /// it, the same one is wired and started again (`restart`).
    private func build() throws {
        let engine = AVAudioEngine()
        // Echo cancellation and noise suppression: before the formats are read.
        if processing {
            do {
                try engine.inputNode.setVoiceProcessingEnabled(true)
            } catch {
                note("voice processing refused: \(Self.said(error))")
                processing = false
            }
        }
        let player = AVAudioPlayerNode()
        engine.attach(player)
        self.engine = engine
        self.player = player
        do {
            try wire()
        } catch {
            engine.stop()
            self.engine = nil
            self.player = nil
            throw error
        }
    }

    /// Taps the microphone as it is now, connects the player and starts
    /// the engine: when it is new, and again each time the system stopped it.
    private func wire() throws {
        guard let engine, let player, let playFormat else { throw DictationProblem.microphone }
        let input = engine.inputNode
        input.removeTap(onBus: 0)
        let format = input.outputFormat(forBus: 0)
        // No microphone to hear with (a simulator without one, or a phone
        // just after its audio changed): a tap on such an input does not
        // fail, it crashes.
        guard format.sampleRate > 0, format.channelCount > 0 else {
            note("no input: \(format.sampleRate) Hz, \(format.channelCount) channels")
            throw DictationProblem.microphone
        }
        // With voice processing on, the microphone may give several
        // channels (the processed voice first); the recognizer hears
        // nothing in that, so it gets the first channel alone.
        heardFormat = AVAudioFormat(commonFormat: .pcmFormatFloat32, sampleRate: format.sampleRate, channels: 1, interleaved: false)
        input.installTap(onBus: 0, bufferSize: 1024, format: format) { buffer, _ in
            self.meter.heard(buffer)
            self.feed(buffer)
        }
        engine.connect(player, to: engine.mainMixerNode, format: playFormat)
        engine.prepare()
        do {
            try engine.start()
        } catch {
            input.removeTap(onBus: 0)
            throw error
        }
        player.play()
        let audio = AVAudioSession.sharedInstance()
        note("engine on: input \(format.sampleRate) Hz, \(format.channelCount) channels, voice processing \(processing ? "on" : "off"), session \(audio.sampleRate) Hz, out \(audio.currentRoute.outputs.map(\.portType.rawValue))")
    }

    private func feed(_ buffer: AVAudioPCMBuffer) {
        feeding.lock()
        defer { feeding.unlock() }
        if cloudCapture {
            collect(buffer)
            return
        }
        guard let request, let mono = mono(buffer) else { return }
        request.append(mono)
    }

    /// The microphone's first channel alone (what recognizers hear).
    private func mono(_ buffer: AVAudioPCMBuffer) -> AVAudioPCMBuffer? {
        if buffer.format.channelCount == 1, buffer.format.commonFormat == .pcmFormatFloat32 { return buffer }
        guard let heardFormat, let source = buffer.floatChannelData,
              let mono = AVAudioPCMBuffer(pcmFormat: heardFormat, frameCapacity: buffer.frameLength), let target = mono.floatChannelData
        else { return nil }
        mono.frameLength = buffer.frameLength
        let stride = buffer.format.isInterleaved ? Int(buffer.format.channelCount) : 1
        for frame in 0..<Int(buffer.frameLength) { target[0][frame] = source[0][frame * stride] }
        return mono
    }

    /// Sound for Doubao: 16 kHz 16-bit, handed to the queue 200 ms at a
    /// time. (Audio thread, behind `feeding`.)
    private func collect(_ buffer: AVAudioPCMBuffer) {
        guard let cloudFormat, let mono = mono(buffer), mono.frameLength > 0 else { return }
        if converter == nil || converter?.inputFormat != mono.format {
            converter = AVAudioConverter(from: mono.format, to: cloudFormat)
        }
        guard let converter else { return }
        let capacity = AVAudioFrameCount(Double(mono.frameLength) * cloudFormat.sampleRate / mono.format.sampleRate) + 64
        guard let out = AVAudioPCMBuffer(pcmFormat: cloudFormat, frameCapacity: capacity) else { return }
        var given = false
        var problem: NSError?
        let status = converter.convert(to: out, error: &problem) { _, state in
            if given {
                state.pointee = .noDataNow
                return nil
            }
            given = true
            state.pointee = .haveData
            return mono
        }
        guard status != .error, out.frameLength > 0, let samples = out.int16ChannelData else { return }
        cloudPCM.append(Data(bytes: samples[0], count: Int(out.frameLength) * 2))
        guard cloudPCM.count >= DoubaoRecognition.chunkBytes else { return }
        let chunk = cloudPCM
        cloudPCM = Data()
        queue.async { self.toDoubao(chunk) }
    }

    /// A phone call or another app takes the audio: the call ends. The
    /// system stops the engine (headphones on or off, another sample
    /// rate): it is built again.
    private func watchTheSystem() {
        let center = NotificationCenter.default
        observers.append(center.addObserver(forName: AVAudioSession.interruptionNotification, object: nil, queue: nil) { note in
            let began = (note.userInfo?[AVAudioSessionInterruptionTypeKey] as? UInt) == AVAudioSession.InterruptionType.began.rawValue
            let reason = note.userInfo?[AVAudioSessionInterruptionReasonKey] as? UInt
            self.queue.async {
                self.note("interruption: began \(began), reason \(reason.map(String.init) ?? "none")")
                guard began else { return }
                self.end(.other(L("别的通话或 App 用了麦克风，语音聊天结束了", "A call or another app took the microphone: the voice chat ended")))
            }
        })
        observers.append(center.addObserver(forName: AVAudioSession.mediaServicesWereResetNotification, object: nil, queue: nil) { _ in
            self.queue.async {
                self.note("media services were reset")
                self.end(.other(L("系统的音频服务重启了，语音聊天结束了", "The system's audio restarted: the voice chat ended")))
            }
        })
        observers.append(center.addObserver(forName: .AVAudioEngineConfigurationChange, object: nil, queue: nil) { note in
            let changed = note.object as AnyObject?
            let which = changed.map(ObjectIdentifier.init)
            self.queue.async {
                guard !self.closed, let engine = self.engine, which == ObjectIdentifier(engine) else { return }
                self.note("configuration change: engine running \(engine.isRunning)")
                // Only an engine the system has stopped needs starting
                // again; a notice for one that runs is an old one.
                guard !engine.isRunning else { return }
                self.restart()
            }
        })
    }

    /// This many restarts within a few seconds: the system will not settle.
    private static let restartsAllowed = 4

    /// The system stopped the engine: its audio changed (headphones on or
    /// off, another sample rate), and on a phone always once just after a
    /// call starts, when voice processing settles in. The same engine is
    /// wired and started again. A new engine instead would begin without
    /// voice processing and turn it on, which is such a change itself:
    /// the phone would stop engine after engine and never settle.
    private func restart(attempt: Int = 0) {
        guard !closed, engine != nil else { return }
        // What was queued went when the engine stopped.
        generation += 1
        if pending > 0 {
            pending = 0
            continuation.yield(.played)
        }
        if attempt == 0 {
            let now = Date()
            rebuilt = rebuilt.filter { now.timeIntervalSince($0) < 5 } + [now]
        }
        guard rebuilt.count <= Self.restartsAllowed else {
            note("restarted \(rebuilt.count) times in a few seconds")
            startWithoutProcessing(.other(L("音频设备一直在变，语音聊天结束了", "The audio route keeps changing: the voice chat ended")))
            return
        }
        do {
            try wire()
        } catch {
            note("restart \(attempt) failed: \(Self.said(error))")
            // Just after a change the microphone may have no format yet: a
            // few more tries, a little later each time.
            guard attempt < 5 else {
                startWithoutProcessing(Self.wouldNotOpen(L("音频引擎", "audio engine"), error))
                return
            }
            queue.asyncAfter(deadline: .now() + 0.2 * Double(attempt + 1)) {
                guard !self.closed, self.engine?.isRunning == false else { return }
                self.restart(attempt: attempt + 1)
            }
            return
        }
        // The microphone may give another format now: a new session hears it.
        hear()
    }

    /// The engine will not stay up with the system's voice processing: a
    /// new one without it, once (what the voice says is then told apart
    /// by its words). If that was tried already, the call ends.
    private func startWithoutProcessing(_ otherwise: DictationProblem) {
        engine?.inputNode.removeTap(onBus: 0)
        engine?.stop()
        engine = nil
        player = nil
        guard processing else {
            end(otherwise)
            return
        }
        note("going on without voice processing")
        processing = false
        rebuilt = []
        do {
            try build()
        } catch {
            note("engine failed: \(Self.said(error))")
            end(Self.wouldNotOpen(L("音频引擎", "audio engine"), error))
            return
        }
        hear()
    }

    // MARK: Hearing

    /// One recognition session on the running microphone; the next starts
    /// when it ends (a pause), while the call is on.
    private func hear() {
        guard !closed, let recognizer else { return }
        let request = SFSpeechAudioBufferRecognitionRequest()
        request.shouldReportPartialResults = true
        request.addsPunctuation = true
        // What is said stays on the phone when the language can be heard there.
        if recognizer.supportsOnDeviceRecognition { request.requiresOnDeviceRecognition = true }
        // The names and words to listen for (agents, projects, Claude,
        // GitHub...); what is heard is corrected for them.
        let vocabulary = SpeechVocabulary.shared.current(language: recognizer.locale.identifier)
        request.contextualStrings = vocabulary.words
        let fixer = vocabulary.fixer
        feeding.lock()
        self.request?.endAudio()
        self.request = request
        feeding.unlock()
        task?.cancel()
        session += 1
        sessionBegan = Date()
        words = Utterances()
        let session = session
        task = recognizer.recognitionTask(with: request) { result, error in
            let text = fixer.fix(result?.bestTranscription.formattedString ?? "")
            let final = result?.isFinal ?? false
            let failure = error.map { ($0 as NSError).code == CallLine.noSpeech ? "" : $0.localizedDescription }
            self.queue.async { self.heard(text, final: final, failure: failure, in: session) }
        }
    }

    private func heard(_ text: String, final: Bool, failure: String?, in session: Int) {
        guard !closed, session == self.session else { return }
        let over = final || failure != nil
        if !text.isEmpty {
            failures = 0
            continuation.yield(.heard(words.add(text, final: final), final: over))
        }
        guard over else { return }
        // A session that fails as soon as it starts, again and again: the
        // recognizer is not working, and asking faster does not help.
        if let failure, !failure.isEmpty, text.isEmpty, Date().timeIntervalSince(sessionBegan) < 1 {
            failures += 1
            guard failures < Self.failuresAllowed else {
                note("recognition keeps failing: \(failure)")
                end(.other(failure))
                return
            }
            queue.asyncAfter(deadline: .now() + 0.6) {
                guard session == self.session else { return }
                self.hear()
            }
            return
        }
        hear()
    }

    /// What was heard has been taken: the next words are a new utterance.
    func startOver() {
        queue.async {
            guard !self.closed else { return }
            if self.usingCloud {
                // The same stream goes on; what it has so far is not heard again.
                self.cloudHeard.retire()
                return
            }
            guard self.engine?.isRunning == true else { return }
            self.hear()
        }
    }

    /// Muted: with Doubao, its stream closes and no sound goes out until
    /// unmuted, when a new one opens. (Apple's hears on the phone.)
    func setMuted(_ on: Bool) {
        queue.async {
            guard !self.closed, self.muted != on else { return }
            self.muted = on
            guard self.usingCloud else { return }
            if on {
                self.capture(false)
                self.cloud?.close()
                self.cloud = nil
                self.cloudPending = Data()
            } else {
                self.capture(true)
                self.openDoubao()
            }
        }
    }

    // MARK: Hearing with Doubao

    private func listenWithDoubao() {
        usingCloud = true
        let vocabulary = SpeechVocabulary.shared.current(language: locale.identifier)
        cloudWords = vocabulary.words
        cloudFixer = vocabulary.fixer
        capture(!muted)
        openDoubao()
    }

    private func capture(_ on: Bool) {
        feeding.lock()
        cloudCapture = on
        cloudPCM = Data()
        if !on { converter = nil }
        feeding.unlock()
    }

    private func openDoubao() {
        guard !closed, usingCloud, !muted, let cloudKey else { return }
        cloud?.close()
        cloudHeard = DoubaoRecognition.Utterances()
        let stream = DoubaoStream(
            key: cloudKey, hotwords: cloudWords, resource: DoubaoRecognition.resources[cloudResource], queue: queue
        ) { [weak self] stream, event in
            self?.doubaoSaid(event, by: stream)
        }
        cloud = stream
        stream.open()
    }

    private func toDoubao(_ chunk: Data) {
        guard !closed, usingCloud, !muted else { return }
        guard let cloud, cloud.isReady else {
            // Opening: kept for when it is open, the newest two seconds.
            cloudPending.append(chunk)
            let most = DoubaoRecognition.chunkBytes * 10
            if cloudPending.count > most { cloudPending = cloudPending.suffix(most) }
            return
        }
        // The network does not keep up (three seconds queued): a new stream.
        if cloud.inFlight > 15 {
            note("doubao: sending stalled")
            cloudFailed(cloud)
            return
        }
        cloud.send(chunk)
    }

    private func doubaoSaid(_ event: DoubaoStream.Event, by stream: DoubaoStream) {
        guard !closed, usingCloud, stream === cloud else { return }
        switch event {
        case .ready:
            note("doubao: listening with \(DoubaoRecognition.resources[cloudResource])")
            cloudFailures = 0
            var waiting = cloudPending
            cloudPending = Data()
            while !waiting.isEmpty {
                let piece = waiting.prefix(DoubaoRecognition.chunkBytes)
                stream.send(Data(piece))
                waiting = waiting.dropFirst(piece.count)
            }
        case .answer(.result(let result, let last)):
            if !muted, let heard = cloudHeard.update(result, last: last) {
                let text = cloudFixer?.fix(heard.text) ?? heard.text
                continuation.yield(.heard(text, final: heard.final))
            }
            if last { doubaoEnded(stream) }
        case .answer(.silence):
            doubaoEnded(stream)
        case .answer(.failed(let code, let message)):
            note("doubao: refused, \(code)")
            if !stream.answered, DoubaoRecognition.notEnabled(status: 0, message: message), nextModel() { return }
            giveUpOnDoubao(DoubaoRecognition.problem(status: 0, code: code, message: message, key: cloudKey ?? ""))
        case .answer(.other):
            break
        case .closed(let status, _):
            note("doubao: closed, HTTP \(status), answered \(stream.answered)")
            if !stream.answered, status == 401 || status == 403 {
                if status == 403, nextModel() { return }
                giveUpOnDoubao(DoubaoRecognition.problem(status: status, code: 0, message: "", key: cloudKey ?? ""))
                return
            }
            cloudFailed(stream)
        }
    }

    /// The service is not on for this model: the older one.
    private func nextModel() -> Bool {
        guard cloudResource + 1 < DoubaoRecognition.resources.count else { return false }
        cloudResource += 1
        openDoubao()
        return true
    }

    /// The service ended a stream (a long pause, or its time is up): a new
    /// one goes on, unless they keep ending at once.
    private func doubaoEnded(_ stream: DoubaoStream) {
        cloudQuickEnds = Date().timeIntervalSince(stream.opened) < 1 ? cloudQuickEnds + 1 : 0
        guard cloudQuickEnds < 3 else {
            giveUpOnDoubao(nil)
            return
        }
        openDoubao()
    }

    /// A stream would not open or broke: tried again a little later, then
    /// Apple's recognition takes over.
    private func cloudFailed(_ stream: DoubaoStream) {
        stream.close()
        cloud = nil
        cloudFailures += 1
        guard cloudFailures < 3 else {
            giveUpOnDoubao(nil)
            return
        }
        queue.asyncAfter(deadline: .now() + 0.3 * Double(cloudFailures)) {
            guard self.cloud == nil else { return }
            self.openDoubao()
        }
    }

    /// Doubao cannot be used on this call: Apple's recognition hears the
    /// rest of it, and the call says so.
    private func giveUpOnDoubao(_ why: String?) {
        guard usingCloud else { return }
        note("doubao: the phone's own recognition takes over")
        usingCloud = false
        cloud?.close()
        cloud = nil
        cloudPending = Data()
        capture(false)
        continuation.yield(.notice(
            (why.map { $0 + L("，", "; ") } ?? L("豆包识别暂不可用，", "Doubao recognition is unavailable; "))
                + L("已改用 iPhone 自带的识别。", "using the iPhone's own recognition.")))
        SFSpeechRecognizer.requestAuthorization { status in
            self.queue.async {
                guard !self.closed else { return }
                guard status == .authorized else {
                    self.end(.speechDenied)
                    return
                }
                guard let recognizer = SFSpeechRecognizer(locale: self.locale), recognizer.isAvailable else {
                    self.end(.unavailable)
                    return
                }
                self.recognizer = recognizer
                self.hear()
            }
        }
    }

    // MARK: Speaking

    func play(_ samples: Data, rate: Int) {
        let count = samples.count / 2
        guard count > 0, Double(rate) == Self.playRate else { return }
        queue.async {
            guard !self.closed, let player = self.player, let format = self.playFormat,
                  let buffer = AVAudioPCMBuffer(pcmFormat: format, frameCapacity: AVAudioFrameCount(count)),
                  let out = buffer.floatChannelData?[0]
            else { return }
            // Stopped by the system and not yet started again: this piece
            // is not heard (a player may not play on a stopped engine).
            guard self.engine?.isRunning == true else {
                if self.pending == 0 { self.continuation.yield(.played) }
                return
            }
            // A new reply: the old one stops now, at full volume again.
            if self.fading != 0 { self.cut() }
            buffer.frameLength = AVAudioFrameCount(count)
            samples.withUnsafeBytes { raw in
                for index in 0..<count {
                    let sample = Int16(littleEndian: raw.loadUnaligned(fromByteOffset: index * 2, as: Int16.self))
                    out[index] = Float(sample) / 32768
                }
            }
            self.meter.queued(out, count: count, rate: Self.playRate)
            let generation = self.generation
            self.pending += 1
            player.scheduleBuffer(buffer, at: nil, options: [], completionCallbackType: .dataPlayedBack) { _ in
                self.queue.async {
                    guard !self.closed, generation == self.generation else { return }
                    self.pending -= 1
                    if self.pending == 0 { self.continuation.yield(.played) }
                }
            }
            if !player.isPlaying { player.play() }
        }
    }

    /// Stops what is playing and drops what is queued (the person cut in).
    func flush() {
        queue.async {
            self.generation += 1
            self.pending = 0
            self.meter.flushed()
            guard let player = self.player, self.engine?.isRunning == true else { return }
            // Faded out over about 45 ms: stopping mid-wave pops.
            self.fade += 1
            let fade = self.fade
            self.fading = fade
            player.volume = 0.4
            self.queue.asyncAfter(deadline: .now() + 0.02) {
                if self.fading == fade { self.player?.volume = 0.1 }
            }
            self.queue.asyncAfter(deadline: .now() + 0.045) {
                if self.fading == fade { self.cut() }
            }
        }
    }

    private func cut() {
        fading = 0
        guard let player, engine?.isRunning == true else { return }
        player.stop()
        player.volume = 1
        player.play()
    }

    private func end(_ problem: DictationProblem?) {
        guard !closed else { return }
        closed = true
        note("ended\(problem.map { ": \($0)" } ?? "")")
        for observer in observers { NotificationCenter.default.removeObserver(observer) }
        observers = []
        generation += 1
        pending = 0
        fading = 0
        meter.flushed()
        cloud?.close()
        cloud = nil
        usingCloud = false
        capture(false)
        player?.stop()
        engine?.inputNode.removeTap(onBus: 0)
        engine?.stop()
        engine = nil
        player = nil
        feeding.lock()
        request?.endAudio()
        request = nil
        feeding.unlock()
        task?.cancel()
        task = nil
        recognizer = nil
        if !systemManaged { try? AVAudioSession.sharedInstance().setActive(false, options: .notifyOthersOnDeactivation) }
        if let problem {
            continuation.finish(throwing: problem)
        } else {
            continuation.finish()
        }
    }
}

/// `-myco-voice probe`: opens a call's microphone and speaker alone for a
/// few seconds, plays a short tone, and says in the system's log
/// (category "voice") what happened and never what was said: to see on a
/// real phone why a call would not start.
@MainActor
public enum VoiceProbe {
    public static func run(seconds: Double = 8) async {
        let log = Logger(subsystem: "dev.myco.ios", category: "voice")
        let audio = AppleVoiceAudio()
        log.notice("probe: start")
        let listening = Task { @MainActor in
            do {
                for try await event in audio.start(language: .zh) {
                    switch event {
                    case .ready:
                        log.notice("probe: ready")
                        audio.play(tone(), rate: 24000)
                    case .heard(let text, let final):
                        log.notice("probe: heard \(text.count, privacy: .public) characters, final \(final, privacy: .public)")
                    case .played:
                        log.notice("probe: played")
                    case .notice(let text):
                        log.notice("probe: notice: \(text, privacy: .public)")
                    }
                }
                log.notice("probe: ended")
            } catch {
                log.notice("probe: failed: \(String(describing: error), privacy: .public)")
            }
        }
        try? await Task.sleep(for: .seconds(seconds))
        audio.stop()
        await listening.value
        log.notice("probe: done")
    }

    /// Half a second of a quiet 440 Hz tone, as the voice's sound comes.
    private static func tone() -> Data {
        var data = Data()
        for index in 0..<12000 {
            let sample = Int16(sin(Double(index) * 2 * .pi * 440 / 24000) * 6000)
            withUnsafeBytes(of: sample.littleEndian) { data.append(contentsOf: $0) }
        }
        return data
    }
}

/// How loud the microphone and the voice are, for the call's picture:
/// written on the audio's threads, read on the main one (a lock between).
/// The voice's loudness is worked out as it is queued, a value every
/// 20 ms, and read back at the moment it plays.
final class LevelMeter: @unchecked Sendable {
    private let lock = NSLock()
    private var input = 0.0
    private var inputAt = 0.0
    private var output: [Double] = []
    private var outputFrom = 0.0
    private static let step = 0.02

    private static var now: Double { ProcessInfo.processInfo.systemUptime }

    /// What the microphone just heard (its first channel).
    func heard(_ buffer: AVAudioPCMBuffer) {
        guard let samples = buffer.floatChannelData?[0], buffer.frameLength > 0 else { return }
        let stride = buffer.format.isInterleaved ? Int(buffer.format.channelCount) : 1
        var sum: Float = 0
        let count = Int(buffer.frameLength)
        for frame in 0..<count {
            let value = samples[frame * stride]
            sum += value * value
        }
        let level = VoiceLevels.loudness(rms: (sum / Float(count)).squareRoot())
        lock.lock()
        input = level
        inputAt = Self.now
        lock.unlock()
    }

    /// Sound queued to play after what is queued already.
    func queued(_ samples: UnsafePointer<Float>, count: Int, rate: Double) {
        let chunk = max(1, Int(rate * Self.step))
        var levels: [Double] = []
        var start = 0
        while start < count {
            let end = min(count, start + chunk)
            var sum: Float = 0
            for index in start..<end { sum += samples[index] * samples[index] }
            levels.append(VoiceLevels.loudness(rms: (sum / Float(end - start)).squareRoot()))
            start = end
        }
        lock.lock()
        let now = Self.now
        // Nothing queued plays any more: this starts now.
        if outputFrom + Double(output.count) * Self.step < now {
            output = []
            outputFrom = now
        }
        output.append(contentsOf: levels)
        lock.unlock()
    }

    /// What was queued will not play.
    func flushed() {
        lock.lock()
        output = []
        lock.unlock()
    }

    var levels: VoiceLevels {
        lock.lock()
        defer { lock.unlock() }
        let now = Self.now
        let heard = now - inputAt < 0.3 ? input : 0
        var played = 0.0
        let index = Int((now - outputFrom) / Self.step)
        if index >= 0, index < output.count { played = output[index] }
        // (what has played is let go of)
        if index > 100 {
            let drop = min(index, output.count)
            output.removeFirst(drop)
            outputFrom += Double(drop) * Self.step
        }
        return VoiceLevels(available: true, input: heard, output: played)
    }
}
