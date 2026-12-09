import Foundation

// Speech recognition by Doubao (Volcengine's 豆包流式语音识别) for voice
// calls: speech as it is said, over a websocket, in a binary protocol. The
// desktop app's, internal/console/doubao_asr.go and voice_asr.go. Only the
// protocol is here (frames, results, utterances), so it can be tested; the
// phone's call audio (MycoFeatures/CallAudio.swift) opens the socket.
//
// The key is never logged, printed or put in an error.

public enum DoubaoRecognition {
    public static let url = URL(string: "wss://openspeech.bytedance.com/api/v3/sauc/bigmodel_async")!
    /// The streaming model 2.0, then 1.0 for accounts that have only that.
    public static let resources = ["volc.seedasr.sauc.duration", "volc.bigasr.sauc.duration"]
    /// What the service wants: 16 kHz, mono, 16-bit little-endian PCM,
    /// about 200 ms (6400 bytes) at a time.
    public static let sampleRate = 16000.0
    public static let chunkBytes = 6400
    static let ok = 20_000_000
    /// No speech: the stream ended with nothing said, which is no error.
    static let silence = 20_000_003
    /// The service to turn on, as the Volcengine console names it.
    public static let serviceName = "豆包流式语音识别"

    // Message types and flags of the protocol's 4-byte header.
    static let fullRequest: UInt8 = 0b0001
    static let audioOnly: UInt8 = 0b0010
    static let fullResponse: UInt8 = 0b1001
    static let errorMessage: UInt8 = 0b1111
    static let flagSequence: UInt8 = 0b0001
    static let flagLast: UInt8 = 0b0010
    static let json: UInt8 = 0b0001

    static func frame(_ type: UInt8, flags: UInt8 = 0, serialization: UInt8 = 0, _ payload: Data) -> Data {
        var data = Data([0b0001 << 4 | 0b0001, type << 4 | flags, serialization << 4, 0])
        withUnsafeBytes(of: UInt32(payload.count).bigEndian) { data.append(contentsOf: $0) }
        data.append(payload)
        return data
    }

    /// The first frame: the audio's format, and the words to listen for.
    public static func start(hotwords: [String]) -> Data {
        var request: [String: Any] = [
            "model_name": "bigmodel", "enable_itn": true, "enable_punc": true, "result_type": "full", "show_utterances": true,
        ]
        let words = hotwords.map { $0.trimmingCharacters(in: .whitespacesAndNewlines) }.filter { !$0.isEmpty }
        if !words.isEmpty,
           let context = try? JSONSerialization.data(withJSONObject: ["hotwords": words.map { ["word": $0] }]),
           let text = String(data: context, encoding: .utf8) {
            request["corpus"] = ["context": text]
        }
        let body: [String: Any] = [
            "user": ["uid": "myco"],
            "audio": ["format": "pcm", "codec": "raw", "rate": 16000, "bits": 16, "channel": 1],
            "request": request,
        ]
        let payload = (try? JSONSerialization.data(withJSONObject: body, options: [.sortedKeys])) ?? Data()
        return frame(fullRequest, serialization: json, payload)
    }

    /// A piece of audio; `last` says the audio has ended.
    public static func audio(_ pcm: Data, last: Bool = false) -> Data {
        frame(audioOnly, flags: last ? flagLast : 0, pcm)
    }

    /// A recognition result: the whole text so far, and its sentences
    /// with times in milliseconds.
    public struct Result: Sendable, Hashable, Decodable {
        public struct Utterance: Sendable, Hashable, Decodable {
            public var text: String
            public var startTime: Double
            public var endTime: Double
            public var definite: Bool

            public init(text: String, startTime: Double = 0, endTime: Double, definite: Bool) {
                self.text = text
                self.startTime = startTime
                self.endTime = endTime
                self.definite = definite
            }

            enum CodingKeys: String, CodingKey {
                case text
                case startTime = "start_time"
                case endTime = "end_time"
                case definite
            }

            public init(from decoder: Decoder) throws {
                let values = try decoder.container(keyedBy: CodingKeys.self)
                text = try values.decodeIfPresent(String.self, forKey: .text) ?? ""
                startTime = try values.decodeIfPresent(Double.self, forKey: .startTime) ?? 0
                endTime = try values.decodeIfPresent(Double.self, forKey: .endTime) ?? 0
                definite = try values.decodeIfPresent(Bool.self, forKey: .definite) ?? false
            }
        }

        public var text: String
        public var utterances: [Utterance]

        public init(text: String = "", utterances: [Utterance] = []) {
            self.text = text
            self.utterances = utterances
        }

        public init(from decoder: Decoder) throws {
            let values = try decoder.container(keyedBy: CodingKeys.self)
            text = try values.decodeIfPresent(String.self, forKey: .text) ?? ""
            utterances = try values.decodeIfPresent([Utterance].self, forKey: .utterances) ?? []
        }

        enum CodingKeys: String, CodingKey { case text, utterances }
    }

    /// What a frame from the service says.
    public enum Answer: Sendable, Hashable {
        /// Words so far; `last` when the stream is done.
        case result(Result?, last: Bool)
        /// The stream ended with nothing said.
        case silence
        /// The service said no (its code and message; never the key).
        case failed(code: Int, message: String)
        /// Something this side does not use.
        case other
    }

    public struct Unreadable: Error, Sendable {}

    public static func parse(_ frame: Data) throws -> Answer {
        let bytes = [UInt8](frame)
        guard bytes.count >= 4 else { throw Unreadable() }
        let header = Int(bytes[0] & 0x0f) * 4
        let type = bytes[1] >> 4, flags = bytes[1] & 0x0f
        guard header >= 4, bytes.count >= header else { throw Unreadable() }
        var rest = Array(bytes[header...])
        func uint32(_ at: Int) -> Int {
            Int(rest[at]) << 24 | Int(rest[at + 1]) << 16 | Int(rest[at + 2]) << 8 | Int(rest[at + 3])
        }
        switch type {
        case errorMessage:
            guard rest.count >= 8 else { throw Unreadable() }
            let code = uint32(0), count = uint32(4)
            let message = Array(rest[8...].prefix(count))
            if code == silence { return .silence }
            return .failed(code: code, message: String(decoding: message, as: UTF8.self))
        case fullResponse:
            if flags & flagSequence != 0 {
                guard rest.count >= 4 else { throw Unreadable() }
                rest.removeFirst(4)
            }
            guard rest.count >= 4 else { throw Unreadable() }
            let count = uint32(0)
            guard count == rest.count - 4 else { throw Unreadable() }
            var payload = Data(rest[4...])
            switch bytes[2] & 0x0f {
            case 0: break
            case 1: payload = try gunzip(payload)
            default: throw Unreadable()
            }
            struct Body: Decodable {
                var result: Result?
                var code: Int?
                var message: String?
            }
            let body = payload.isEmpty ? Body() : try JSONDecoder().decode(Body.self, from: payload)
            let code = body.code ?? 0
            if code == silence { return .silence }
            if code != 0, code != ok { return .failed(code: code, message: body.message ?? "") }
            return .result(body.result, last: flags & flagLast != 0)
        default:
            return .other
        }
    }

    /// A gzip member's deflate stream, inflated (the service compresses
    /// only when asked; this side never asks, but reads it all the same).
    static func gunzip(_ data: Data) throws -> Data {
        let bytes = [UInt8](data)
        guard bytes.count >= 18, bytes[0] == 0x1f, bytes[1] == 0x8b, bytes[2] == 8 else { throw Unreadable() }
        let flags = bytes[3]
        var at = 10
        if flags & 0x04 != 0 {
            guard bytes.count >= at + 2 else { throw Unreadable() }
            at += 2 + (Int(bytes[at]) | Int(bytes[at + 1]) << 8)
        }
        for flag: UInt8 in [0x08, 0x10] where flags & flag != 0 {
            while at < bytes.count, bytes[at] != 0 { at += 1 }
            at += 1
        }
        if flags & 0x02 != 0 { at += 2 }
        guard at < bytes.count - 8 else { throw Unreadable() }
        let deflated = Data(bytes[at..<(bytes.count - 8)])
        guard let inflated = try? (deflated as NSData).decompressed(using: .zlib) as Data, inflated.count <= 4 << 20 else {
            throw Unreadable()
        }
        return inflated
    }

    /// What went wrong, in words for the person (never the key, even
    /// echoed back by the service).
    public static func problem(status: Int, code: Int, message: String, key: String) -> String {
        var message = message
        if !key.isEmpty { message = message.replacingOccurrences(of: key, with: "…") }
        message = String(message.trimmingCharacters(in: .whitespacesAndNewlines).prefix(300))
        let low = message.lowercased()
        if status == 401 || low.contains("invalid api key") || low.contains("invalid x-api-key") || low.contains("unauthorized") {
            return L("豆包识别密钥不对（设置 › 语音聊天）", "The Doubao recognition key was not accepted (Settings › Voice chat)")
        }
        if notEnabled(status: status, message: message) {
            return L("这个密钥还没开通「\(serviceName)」（火山引擎控制台 › 豆包语音 › 开通服务）",
                     "Turn on \(serviceName) for this key in the Volcengine console (豆包语音 › 开通服务)")
        }
        if code == 55_000_031 || status == 429 { return L("豆包识别正忙", "Doubao recognition is busy") }
        return L("豆包识别出错", "Doubao recognition failed") + (code != 0 ? " \(code)" : status != 0 ? " HTTP \(status)" : "")
    }

    /// The service is not turned on for this key: the older model may be.
    public static func notEnabled(status: Int, message: String) -> Bool {
        let low = message.lowercased()
        return status == 403 || low.contains("not granted")
            || low.contains("resource") && (low.contains("grant") || low.contains("permission") || low.contains("not found"))
            || message.contains("未开通") || message.contains("未授权") || low.contains("requested resource")
    }

    /// The utterances of one stream, as the call takes them. Results hold
    /// the whole stream: only the current utterance goes on, and settled
    /// ones are retired, so old words cannot start work twice or cut in.
    /// (The desktop app's callUtterances, plus `retire`: the phone's call
    /// says when it took words on a pause, and the service may go on with
    /// the same utterance after it.)
    public struct Utterances: Sendable {
        private var through = 0.0
        private var partial = ""
        private var sent = ""
        private var latest: Result?
        /// Words taken from utterances still open, by where they start.
        private var taken: [Double: String] = [:]

        public init() {}

        /// The words to pass on, if any: the current utterance, and
        /// whether it is settled.
        public mutating func update(_ result: Result?, last: Bool) -> (text: String, final: Bool)? {
            if result != nil { latest = result }
            if let result, !result.utterances.isEmpty {
                var parts: [String] = []
                var end = through
                var definite = true
                for one in result.utterances where one.endTime > through {
                    var text = one.text.trimmingCharacters(in: .whitespacesAndNewlines)
                    if let before = taken[one.startTime] { text = Self.after(before, in: text) }
                    if !text.isEmpty { parts.append(text) }
                    end = max(end, one.endTime)
                    definite = definite && one.definite
                }
                let text = parts.joined(separator: " ")
                if definite || last {
                    through = end
                    taken = taken.filter { $0.key >= end }
                }
                guard !text.isEmpty else {
                    if definite || last {
                        partial = ""
                        sent = ""
                    }
                    return nil
                }
                partial = text
                var out: (String, Bool)?
                if text != sent || definite || last {
                    out = (text, definite || last)
                    sent = text
                }
                if definite || last {
                    partial = ""
                    sent = ""
                }
                return out
            }
            // Without utterances, the whole text waits for the end of the
            // stream: a partial would let the call find several ends of
            // speech and later hear the taken words again.
            if through == 0, let result {
                let text = result.text.trimmingCharacters(in: .whitespacesAndNewlines)
                if !text.isEmpty { partial = text }
            }
            var out: (String, Bool)?
            if last, !partial.isEmpty { out = (partial, true) }
            if last {
                partial = ""
                sent = ""
            }
            return out
        }

        /// The call took what was heard: words the stream has so far are
        /// not passed on again, only what comes after them.
        public mutating func retire() {
            for one in latest?.utterances ?? [] where one.endTime > through {
                if one.definite {
                    through = max(through, one.endTime)
                } else {
                    taken[one.startTime] = one.text.trimmingCharacters(in: .whitespacesAndNewlines)
                }
            }
            partial = ""
            sent = ""
        }

        /// What follows `before` in `text`, compared by letters and digits;
        /// when the service changed its mind about the beginning, what
        /// follows as many letters as `before` had.
        static func after(_ before: String, in text: String) -> String {
            func letters(_ text: String) -> [Character] {
                text.lowercased().filter { $0.unicodeScalars.allSatisfy { $0.properties.isAlphabetic || $0.properties.numericType != nil } }
            }
            var left = letters(before).count
            guard left > 0 else { return text }
            var rest = Substring(text)
            while left > 0, let first = rest.first {
                left -= letters(String(first)).count
                rest = rest.dropFirst()
            }
            // (What separated it from the taken words goes; its own end stays.)
            let separators = CharacterSet.whitespacesAndNewlines.union(.punctuationCharacters)
            return String(rest.drop { $0.unicodeScalars.allSatisfy(separators.contains) })
        }
    }
}
