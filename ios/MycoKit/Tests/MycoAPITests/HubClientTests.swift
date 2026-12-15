import Foundation
import Testing
@testable import MycoAPI

/// What a real hub (v0.19.2) answered, captured from a throwaway local hub:
/// the app must read every one of these.
struct RealAnswersTests {
    static func fixture(_ name: String) throws -> Data {
        let url = try #require(Bundle.module.url(forResource: name, withExtension: "json", subdirectory: "Fixtures"))
        return try Data(contentsOf: url)
    }

    static func read<T: Decodable>(_ type: T.Type, _ name: String) throws -> T {
        try HubJSON.decoder().decode(type, from: fixture(name))
    }

    @Test func whoIAmAndMyDevice() throws {
        let me = try Self.read(Whoami.self, "me")
        #expect(me.consoleSender == "@console:owner")
        #expect(me.device?.name == "iphone-sim")
        let pair = try Self.read(PairResponse.self, "pair")
        #expect(pair.token == "myco_console_EXAMPLE")
        #expect(pair.device.id.hasPrefix("con_"))
    }

    @Test func theOverview() throws {
        let overview = try Self.read(Overview.self, "overview")
        #expect(overview.agents.map(\.agent.name).sorted() == ["cloud-lead", "studio-claude-c41f", "studio-codex-7f3a"])
        // A hub with no machines leaves the list out.
        #expect(overview.machines.isEmpty)
        let helper = try #require(overview.agents.first { $0.agent.name == "studio-claude-c41f" })
        #expect(helper.state == "pending")
        #expect(helper.current.contains { $0.type == "task" })
    }

    @Test func projectsWithTheirCoordinator() throws {
        let project = try #require(try Self.read(ProjectsEnvelope.self, "projects").projects.first)
        #expect(project.title == "myco 手机端")
        #expect(project.members.first { $0.role == "coordinator" }?.name == "cloud-lead")
    }

    @Test func recentAsPairsAndByProject() throws {
        let pairs = try Self.read(RecentEnvelope.self, "recent-pairs").items
        #expect(pairs.count == 2)
        #expect(pairs.allSatisfy { $0.kind == "pair" && $0.participants.contains("@console:owner") })
        #expect(pairs.first { $0.participants.contains("studio-claude-c41f") }?.open != nil)
        let inProject = try Self.read(RecentEnvelope.self, "recent-project").items
        #expect(inProject.contains { $0.task?.from == "cloud-lead" && $0.task?.to == "studio-codex-7f3a" })
        #expect(try Self.read(RecentEnvelope.self, "recent").items.isEmpty == false)
    }

    @Test func aConversationWithItsProgressAndReply() throws {
        let messages = try Self.read(ExchangeEnvelope.self, "exchanges").messages
        #expect(messages.map(\.type) == ["reply", "progress", "task"])
        #expect(messages[0].replyTo == messages[2].id)
        let open = try Self.read(ExchangeEnvelope.self, "exchanges-open").messages
        #expect(open.map(\.type) == ["steer", "task"])
        #expect(open[1].isOpen)
    }

    @Test func aRunsSteps() throws {
        let trace = try Self.read(Trace.self, "trace")
        #expect(trace.status == "done")
        #expect(trace.events.map(\.kind) == ["text", "tool", "tool_result", "tool", "usage"])
        #expect(trace.events[1].data.id == "c1")
        #expect(trace.events[1].data.input == "git status --short")
    }

    @Test func whatSendingSteeringAndStoppingAnswer() throws {
        #expect(try Self.read(SendEnvelope.self, "send").message.status == "queued")
        #expect(try Self.read(Message.self, "steer").type == "steer")
        let stopped = try Self.read(Message.self, "stop")
        #expect(stopped.status == "failed")
        #expect(stopped.error == "stopped by the sender")
        #expect(try Self.read(HubError.self, "error").error == "not_found")
    }
}

struct AppLinkTests {
    @Test func readsALinkAndTheOpenInAppForm() throws {
        let link = try #require(AppLink("  https://hub.example.com/c/myco_pair_abc123\n"))
        #expect(link.hub.absoluteString == "https://hub.example.com")
        #expect(link.credential == "myco_pair_abc123")
        #expect(link.isPairingCode)

        let wrapped = try #require(AppLink("myco://add-hub?link=https%3A%2F%2Fhub.example.com%2Fc%2Fmyco_console_tok"))
        #expect(wrapped.hub.absoluteString == "https://hub.example.com")
        #expect(!wrapped.isPairingCode)

        // A hub on the local network, on a port, under a path.
        let local = try #require(AppLink("http://192.168.1.20:7777/myco/c/myco_pair_x/"))
        #expect(local.hub.absoluteString == "http://192.168.1.20:7777/myco")
    }

    @Test func refusesWhatIsNotOne() {
        for text in [
            "", "hello", "https://hub.example.com", "https://hub.example.com/c/", "https://hub.example.com/c/secret",
            "https://hub.example.com/j/myco_enroll_abc", "ftp://hub.example.com/c/myco_pair_abc",
            "https://user:pw@hub.example.com/c/myco_pair_abc", "https://hub.example.com/c/myco_pair_abc/extra",
        ] {
            #expect(AppLink(text) == nil, "\(text)")
        }
    }
}

/// The client against a stubbed network: the right calls, with the token,
/// and the hub's errors as they are.
@Suite(.serialized)
struct HubClientTests {
    final class Stub: URLProtocol, @unchecked Sendable {
        nonisolated(unsafe) static var handler: (@Sendable (URLRequest) -> (Int, Data))?
        nonisolated(unsafe) static var seen: [URLRequest] = []

        override class func canInit(with request: URLRequest) -> Bool { true }
        override class func canonicalRequest(for request: URLRequest) -> URLRequest { request }
        override func startLoading() {
            var recorded = request
            if recorded.httpBody == nil, let stream = recorded.httpBodyStream {
                stream.open()
                var body = Data(), bytes = [UInt8](repeating: 0, count: 4096)
                while true {
                    let count = stream.read(&bytes, maxLength: bytes.count)
                    if count <= 0 { break }
                    body.append(contentsOf: bytes.prefix(count))
                }
                stream.close()
                recorded.httpBody = body
            }
            Stub.seen.append(recorded)
            let (status, data) = Stub.handler?(recorded) ?? (500, Data())
            let response = HTTPURLResponse(url: request.url!, statusCode: status, httpVersion: nil, headerFields: nil)!
            client?.urlProtocol(self, didReceive: response, cacheStoragePolicy: .notAllowed)
            client?.urlProtocol(self, didLoad: data)
            client?.urlProtocolDidFinishLoading(self)
        }
        override func stopLoading() {}
    }

    func client() -> HubClient {
        let configuration = URLSessionConfiguration.ephemeral
        configuration.protocolClasses = [Stub.self]
        Stub.seen = []
        return HubClient(baseURL: URL(string: "https://hub.example.com/base")!, token: "tok", session: URLSession(configuration: configuration))
    }

    @Test func remoteSignalingUsesTheDeviceTokenAndKeepsPairingOutOfURLs() async throws {
        let hub = client()
        Stub.handler = { request in
            if request.url?.path.hasSuffix("/machines") == true {
                return (200, Data(#"{"machines":[{"machine":"app:mac","name":"Mac","os":"darwin","control":true}]}"#.utf8))
            }
            return (200, Data(#"{"id":"rd_one","machine":"app:mac","state":"pending"}"#.utf8))
        }
        #expect(try await hub.remoteComputers().first?.machine == "app:mac")
        _ = try await hub.connectRemote(machine: "app:mac", offer: RemoteOffer(description: RemoteDescription(type: "offer", sdp: "v=0\r\n"), pairingCode: "pair-test-only", control: true))
        _ = try await hub.remoteConnection("rd_one")
        try await hub.disconnectRemote("rd_one")
        #expect(Stub.seen.map { $0.httpMethod } == ["GET", "POST", "GET", "DELETE"])
        #expect(Stub.seen.allSatisfy { $0.value(forHTTPHeaderField: "Authorization") == "Bearer tok" })
        #expect(Stub.seen.allSatisfy { !($0.url?.absoluteString.contains("pair-test-only") ?? true) })
        #expect(Stub.seen[1].url?.path == "/base/v1/remote/sessions")
        Stub.handler = { _ in (404, Data(#"{"error":"not_found","message":"Upgrade the workspace"}"#.utf8)) }
        await #expect(throws: HubError.self) { _ = try await hub.remoteComputers() }
    }

    @Test func pushRegistrationRevocationAndCallsUseOnlyThePersonalHeader() async throws {
        let hub = client()
        Stub.handler = { request in
            let path = request.url!.path
            if path.contains("push-device") { return (200, Data(#"{"supported":true,"configured":true}"#.utf8)) }
            if path.hasSuffix("/presence") { return (200, Data("{}".utf8)) }
            let call = #"{"id":"call_one","agent":"helper","task_id":"task_original","event":"question","reason":"Decision needed","channel":"app_call","urgency":"normal","state":"connected","needs_approval":false,"expires_at":"2099-01-01T00:00:00Z"}"#
            return (200, Data((path.hasSuffix("/calls") ? "{\"calls\":[" + call + "]}" : call).utf8))
        }
        let request = PushDeviceRequest(workspaceId: "workspace-local", environment: "sandbox", alertToken: "aabbccdd", callMode: "time_sensitive",
                                        notificationPrefs: PushNotificationPreferences(enabled: true, progressToo: false, quietHours: true, quietFrom: 1320, quietTo: 480, zone: "UTC", mutedTargets: ["agent:muted-agent"]))
        #expect(try await hub.registerPushDevice(request).configured)
        #expect(try await hub.pushDeviceStatus().supported)
        try await hub.revokePushDevice()
        #expect(try await hub.incomingCalls().first?.taskId == "task_original")
        try await hub.incomingCallPresence(true)
        #expect(try await hub.incomingCallAction("call_one", action: "accept").state == "connected")
        #expect(try await hub.connectedIncomingCall("call_one").taskId == "task_original")
        #expect(Stub.seen.map { $0.httpMethod } == ["GET", "PUT", "GET", "DELETE", "GET", "PUT", "POST", "GET"])
        #expect(Stub.seen.allSatisfy { $0.value(forHTTPHeaderField: "Authorization") == "Bearer tok" })
        #expect(Stub.seen.allSatisfy { !($0.url?.absoluteString.contains("aabbccdd") ?? true) })
        #expect(Stub.seen[0].url?.path == "/base/v1/console/push-device")
        // Each heartbeat/check leaves room inside the Hub's 25-second lease.
        #expect(Stub.seen[5].timeoutInterval < 10)
        #expect(Stub.seen[7].timeoutInterval < 10)
        let encoded = try #require(JSONSerialization.jsonObject(with: HubJSON.encoder().encode(request)) as? [String: Any])
        #expect(encoded["alert_token"] as? String == "aabbccdd")
        #expect(encoded["voip_token"] as? String == "")
        #expect(encoded["workspace_id"] as? String == "workspace-local")
        #expect(encoded["call_mode"] as? String == "time_sensitive")
        let prefs = try #require(encoded["notification_prefs"] as? [String: Any])
        #expect(prefs["progress_too"] as? Bool == false)
        #expect(prefs["quiet_from"] as? Int == 1320)
        #expect(prefs["muted_targets"] as? [String] == ["agent:muted-agent"])
        #expect(encoded["owner"] == nil && encoded["recipient"] == nil)
    }

    @Test func pushRegistrationNegotiatesLegacyAndVoipWithoutEnablingOrdinaryNotifications() async throws {
        let hub = client()
        let prefs = PushNotificationPreferences(enabled: false, progressToo: false, quietHours: true, quietFrom: 1320, quietTo: 480, zone: "UTC", mutedTargets: ["agent:muted"])
        let request = PushDeviceRequest(workspaceId: "joined", environment: "production", alertToken: "test-alert", voipToken: "test-voip", locale: "zh", callMode: "voip", notificationPrefs: prefs)
        for supportsVoip in [false, true] {
            Stub.seen = []
            Stub.handler = { _ in
                (200, Data((supportsVoip ? #"{"supported":true,"configured":true,"voip":true}"# : #"{"supported":true,"configured":true}"#).utf8))
            }
            _ = try await hub.registerPushDevice(request)
            #expect(Stub.seen.map { $0.httpMethod } == ["GET", "PUT"])
            let sent = try #require(Stub.seen.last)
            let bytes = try #require(sent.httpBody)
            let body = try #require(JSONSerialization.jsonObject(with: bytes) as? [String: Any])
            #expect(body["call_mode"] as? String == (supportsVoip ? "voip" : "time_sensitive"))
            #expect(body["voip_token"] as? String == (supportsVoip ? "test-voip" : ""))
            #expect(body["locale"] as? String == (supportsVoip ? "zh" : nil))
            if !supportsVoip { #expect(body["locale"] == nil, "legacy strict decoding requires the field to be absent, not null") }
            let savedPrefs = try #require(body["notification_prefs"] as? [String: Any])
            #expect(savedPrefs["enabled"] as? Bool == false, "call consent never enables ordinary notifications")
            #expect(savedPrefs["muted_targets"] as? [String] == ["agent:muted"])
        }
        Stub.seen = []
        Stub.handler = { _ in (200, Data(#"{"supported":true,"configured":true}"#.utf8)) }
        var voipOnly = request
        voipOnly.alertToken = ""
        await #expect(throws: HubError.self) { _ = try await hub.registerPushDevice(voipOnly) }
        #expect(Stub.seen.map { $0.httpMethod } == ["GET", "DELETE"], "an old alert token is revoked when ordinary notifications are off")
        Stub.seen = []
        var pendingAlert = voipOnly
        pendingAlert.notificationPrefs.enabled = true
        await #expect(throws: HubError.self) { _ = try await hub.registerPushDevice(pendingAlert) }
        #expect(Stub.seen.map { $0.httpMethod } == ["GET"], "an alert token still registering must not revoke enabled alerts")
        Stub.seen = []
        Stub.handler = { _ in (200, Data(#"{"supported":true,"configured":true,"voip":true}"#.utf8)) }
        _ = try await hub.registerPushDevice(voipOnly)
        #expect(Stub.seen.map { $0.httpMethod } == ["GET", "PUT"], "modern VoIP needs no ordinary alert token")
    }

    @Test func asksForMyPairsWithTheToken() async throws {
        let hub = client()
        Stub.handler = { _ in (200, try! RealAnswersTests.fixture("recent-pairs")) }
        let items = try await hub.recent(.myPairs)
        #expect(items.count == 2)
        let request = try #require(Stub.seen.first)
        #expect(request.url?.path == "/base/v1/console/recent")
        #expect(request.url?.query == "group=pair&limit=100&side=me")
        #expect(request.value(forHTTPHeaderField: "Authorization") == "Bearer tok")
        // A project's threads, and everything this device may read.
        _ = try await hub.recent(.project("myco-ios"))
        _ = try await hub.recent(.everything)
        #expect(Stub.seen.map { $0.url?.query } == ["group=pair&limit=100&side=me", "limit=100&project=myco-ios", "limit=100"])
    }

    @Test func aConsoleSenderSurvivesTheQuery() async throws {
        let hub = client()
        Stub.handler = { _ in (200, try! RealAnswersTests.fixture("exchanges")) }
        let page = try await hub.exchanges(between: "@console:alice", and: "cloud-lead", before: Date(timeIntervalSince1970: 1_800_000_000.5))
        #expect(page.messages.count == 3)
        #expect(page.more == false)
        let items = URLComponents(url: try #require(Stub.seen.first?.url), resolvingAgainstBaseURL: false)?.queryItems ?? []
        #expect(items.first { $0.name == "a" }?.value == "@console:alice")
        #expect(items.first { $0.name == "b" }?.value == "cloud-lead")
        // Paging back: the hub takes the time in milliseconds.
        #expect(items.first { $0.name == "before" }?.value == "1800000000500")
    }

    @Test func theHubsErrorComesThroughAsItIs() async throws {
        let hub = client()
        Stub.handler = { _ in (404, try! RealAnswersTests.fixture("error")) }
        // (with the status it came with, for whoever looks at the details)
        await #expect(throws: HubError(error: "not_found", message: "message not found", retryable: false, status: 404)) {
            _ = try await hub.trace(of: "msg_nope", after: 0)
        }
        // Not JSON at all (a proxy's page): still an error, not a crash,
        // and its first words are kept.
        Stub.handler = { _ in (502, Data("<html><h1>502 Bad Gateway</h1><hr>nginx</html>".utf8)) }
        await #expect(throws: HubError(error: "http_502", message: "502 Bad Gateway nginx", status: 502)) { _ = try await hub.whoami() }
        // A page that says nothing, or an answer that is no failure of a
        // gateway: the status alone.
        Stub.handler = { _ in (403, Data("<html>forbidden</html>".utf8)) }
        await #expect(throws: HubError(error: "http_403", message: "The workspace answered 403.", status: 403)) { _ = try await hub.whoami() }
    }

    @Test func aFileGoesUpAsItIsUnderItsName() async throws {
        let hub = client()
        Stub.handler = { _ in (201, Data(#"{"id":"f_1","name":"a+b 图.png","size":3,"sha256":"x","content_type":"image/png","owner":"@console:alice","created_at":"2026-11-13T10:00:00Z"}"#.utf8)) }
        let file = try await hub.upload(Data([1, 2, 3]), name: "a+b 图.png", contentType: "image/png")
        #expect(file == HubFile(id: "f_1", name: "a+b 图.png", size: 3, contentType: "image/png"))
        let request = try #require(Stub.seen.first)
        #expect(request.httpMethod == "POST")
        #expect(request.url?.path == "/base/v1/console/files")
        // The name survives the query: a plus stays a plus, not a space.
        #expect(request.url?.query(percentEncoded: true) == "name=a%2Bb%20%E5%9B%BE.png")
        #expect(request.value(forHTTPHeaderField: "Content-Type") == "image/png")
        #expect(request.value(forHTTPHeaderField: "Authorization") == "Bearer tok")
    }

    @Test func aFileComesDownAsItsBytes() async throws {
        let hub = client()
        Stub.handler = { _ in (200, Data([9, 8, 7])) }
        #expect(try await hub.file("f_1") == Data([9, 8, 7]))
        #expect(Stub.seen.first?.url?.path == "/base/v1/console/files/f_1")
        // Gone, or a hub from before this: the hub's own error.
        Stub.handler = { _ in (404, try! RealAnswersTests.fixture("error")) }
        await #expect(throws: HubError.self) { _ = try await hub.file("f_gone") }
    }

    @Test func messagesNameTheirFilesOnlyWhenTheyHaveSome() throws {
        func json(_ request: SendRequest) throws -> [String: Any] {
            try #require(JSONSerialization.jsonObject(with: HubJSON.encoder().encode(request)) as? [String: Any])
        }
        let plain = try json(SendRequest(to: "cloud-lead", body: "hi"))
        #expect(plain["attachments"] == nil)
        let withFiles = try json(SendRequest(to: "cloud-lead", body: "hi", threadId: "t1", attachments: ["f_1", "f_2"]))
        #expect(withFiles["attachments"] as? [String] == ["f_1", "f_2"])
        #expect(withFiles["thread_id"] as? String == "t1")
    }

    @Test func tellsPicturesFromOtherFiles() {
        #expect(Attachment(fileId: "f", name: "x", size: 1, contentType: "image/png").isPicture)
        #expect(Attachment(fileId: "f", name: "x", size: 1, contentType: "image/jpeg; charset=binary").isPicture)
        #expect(!Attachment(fileId: "f", name: "x.png", size: 1, contentType: "application/pdf").isPicture)
        // No type (an older upload): by its name.
        #expect(Attachment(fileId: "f", name: "Shot.JPG", size: 1).isPicture)
        #expect(!Attachment(fileId: "f", name: "notes.md", size: 1).isPicture)
        #expect(!Attachment(fileId: "f", name: "vector.svg", size: 1, contentType: "image/svg+xml").isPicture)
    }

    @Test func pairingSendsTheCodeAndNoToken() async throws {
        let configuration = URLSessionConfiguration.ephemeral
        configuration.protocolClasses = [Stub.self]
        Stub.seen = []
        Stub.handler = { _ in (200, try! RealAnswersTests.fixture("pair")) }
        let paired = try await HubClient.pair(
            hub: URL(string: "https://hub.example.com")!, code: "myco_pair_abc", device: "iphone",
            session: URLSession(configuration: configuration))
        #expect(paired.token == "myco_console_EXAMPLE")
        let request = try #require(Stub.seen.first)
        #expect(request.url?.path == "/v1/console/pair")
        #expect(request.value(forHTTPHeaderField: "Authorization") == nil)
    }
}
