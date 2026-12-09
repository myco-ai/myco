import Foundation
import Testing
@testable import MycoCore

/// Doubao streaming recognition's protocol, as the desktop app speaks it
/// (internal/console/doubao_asr.go).
struct DoubaoRecognitionTests {
    /// A server frame: a full response with a sequence number and JSON.
    static func response(_ json: String, last: Bool = false) -> Data {
        var data = Data([0x11, 0b1001 << 4 | 0b0001 | (last ? 0b0010 : 0), 0x10, 0])
        data.append(contentsOf: [0, 0, 0, 1])
        let payload = Data(json.utf8)
        withUnsafeBytes(of: UInt32(payload.count).bigEndian) { data.append(contentsOf: $0) }
        data.append(payload)
        return data
    }

    @Test func framesAreWrittenAsTheServiceReadsThem() throws {
        let audio = DoubaoRecognition.audio(Data([1, 2, 3]))
        #expect([UInt8](audio) == [0x11, 0x20, 0x00, 0x00, 0, 0, 0, 3, 1, 2, 3])
        let end = DoubaoRecognition.audio(Data(), last: true)
        #expect([UInt8](end) == [0x11, 0x22, 0x00, 0x00, 0, 0, 0, 0])
        let start = DoubaoRecognition.start(hotwords: ["Kettu", " ", "Claude"])
        #expect([UInt8](start.prefix(4)) == [0x11, 0x10, 0x10, 0x00])
        let body = try JSONSerialization.jsonObject(with: start.dropFirst(8)) as? [String: Any]
        let audioPart = body?["audio"] as? [String: Any]
        #expect(audioPart?["rate"] as? Int == 16000)
        #expect(audioPart?["format"] as? String == "pcm")
        let request = body?["request"] as? [String: Any]
        #expect(request?["show_utterances"] as? Bool == true)
        let context = (request?["corpus"] as? [String: Any])?["context"] as? String
        #expect(context?.contains("\"Kettu\"") == true)
        #expect(context?.contains("\" \"") == false)
    }

    @Test func answersAreRead() throws {
        let json = #"{"result":{"text":"你好世界","utterances":[{"text":"你好世界","start_time":0,"end_time":900,"definite":true}]}}"#
        guard case .result(let result?, let last) = try DoubaoRecognition.parse(Self.response(json)) else {
            Issue.record("not a result")
            return
        }
        #expect(!last)
        #expect(result.utterances == [.init(text: "你好世界", startTime: 0, endTime: 900, definite: true)])
        guard case .result(_, true) = try DoubaoRecognition.parse(Self.response(#"{"result":{"text":""}}"#, last: true)) else {
            Issue.record("not the last")
            return
        }
        #expect(try DoubaoRecognition.parse(Self.response(#"{"code":20000003}"#)) == .silence)
        #expect(try DoubaoRecognition.parse(Self.response(#"{"code":45000001,"message":"bad"}"#)) == .failed(code: 45_000_001, message: "bad"))
        // An error frame: code, length, message.
        var error = Data([0x11, 0xF0, 0x10, 0x00, 0x02, 0xAE, 0xA5, 0x41, 0, 0, 0, 2])
        error.append(contentsOf: Array("no".utf8))
        #expect(try DoubaoRecognition.parse(error) == .failed(code: 45_000_001, message: "no"))
        #expect(throws: DoubaoRecognition.Unreadable.self) { try DoubaoRecognition.parse(Data([0x11])) }
        // A length that does not match is not read as words.
        var short = Self.response(#"{"result":{}}"#)
        short.removeLast()
        #expect(throws: DoubaoRecognition.Unreadable.self) { try DoubaoRecognition.parse(short) }
    }

    @Test func aProblemNeverSaysTheKey() {
        let said = DoubaoRecognition.problem(status: 0, code: 1, message: "bad key secret-123", key: "secret-123")
        #expect(!said.contains("secret-123"))
        #expect(DoubaoRecognition.notEnabled(status: 403, message: ""))
        #expect(DoubaoRecognition.notEnabled(status: 0, message: "requested resource not granted"))
        #expect(!DoubaoRecognition.notEnabled(status: 401, message: "invalid api key"))
    }

    typealias U = DoubaoRecognition.Result.Utterance

    @Test func onlyTheCurrentUtteranceGoesOnAndSettledOnesRetire() {
        var heard = DoubaoRecognition.Utterances()
        func say(_ utterances: [U], last: Bool = false) -> (String, Bool)? {
            heard.update(.init(text: "", utterances: utterances), last: last).map { ($0.text, $0.final) }
        }
        #expect(say([U(text: "打开", startTime: 0, endTime: 400, definite: false)])! == ("打开", false))
        // The same words again: nothing new.
        #expect(say([U(text: "打开", startTime: 0, endTime: 450, definite: false)]) == nil)
        #expect(say([U(text: "打开项目", startTime: 0, endTime: 800, definite: true)])! == ("打开项目", true))
        // The stream keeps it, but it was taken: only the next one goes on.
        #expect(say([U(text: "打开项目", startTime: 0, endTime: 800, definite: true), U(text: "然后", startTime: 1500, endTime: 1800, definite: false)])! == ("然后", false))
    }

    @Test func wordsTakenOnAPauseAreNotHeardAgain() {
        var heard = DoubaoRecognition.Utterances()
        _ = heard.update(.init(utterances: [U(text: "帮我看下", startTime: 0, endTime: 700, definite: false)]), last: false)
        // The call took them on a pause; the person goes on in the same utterance.
        heard.retire()
        let next = heard.update(.init(utterances: [U(text: "帮我看下，测试结果", startTime: 0, endTime: 1900, definite: false)]), last: false)
        #expect(next?.text == "测试结果")
        let done = heard.update(.init(utterances: [U(text: "帮我看下测试结果。", startTime: 0, endTime: 2000, definite: true)]), last: false)
        #expect(done?.text == "测试结果。")
        #expect(done?.final == true)
        // Settled with nothing after what was taken: nothing goes on.
        _ = heard.update(.init(utterances: [U(text: "好的", startTime: 3000, endTime: 3300, definite: false)]), last: false)
        heard.retire()
        #expect(heard.update(.init(utterances: [U(text: "好的", startTime: 3000, endTime: 3400, definite: true)]), last: false) == nil)
        #expect(heard.update(.init(utterances: [U(text: "再见", startTime: 4000, endTime: 4300, definite: true)]), last: false)?.text == "再见")
    }

    @Test func withoutUtterancesTheTextWaitsForTheEnd() {
        var heard = DoubaoRecognition.Utterances()
        #expect(heard.update(.init(text: "你好"), last: false) == nil)
        let end = heard.update(nil, last: true)
        #expect(end?.text == "你好")
        #expect(end?.final == true)
    }
}
