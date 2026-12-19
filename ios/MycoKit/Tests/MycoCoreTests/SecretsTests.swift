import Foundation
import Testing
import MycoAPI
import MycoCrypto
import MycoFake
@testable import MycoCore

/// Entering a secret an agent asked for: sealed here in the hub's Go
/// format for the agent's receiving key, so only its computer opens it.
@MainActor
struct SecretsTests {
    /// The private half of FakeHub.secretRecipient: the Go package's test
    /// identity (internal/e2e TestVector).
    static let reader = "A9B0xMRtqEYZTbLjwjjBEIUSp4S5blHx8PApOWwE_2A.NwenZwz40Et2j2IYVqCTG5IV3QYWn_dSY2-rGgMUW6o"

    @Test func anEnvelopeSealedByGoOpensHere() throws {
        // internal/e2e TestVector: sealed by the Go code for this identity.
        let body = "myco-e2e:v1:eyJlcGsiOiJYa3Bxb0NqQUNpcUtKTl8xbURJbWZxQWphM0d1Y2d2S3hFUUxrTHlDcTFvIiwiayI6W3siaWQiOiI0Y2RlN2FlNzM5ZTZhZWQ4Iiwid2siOiI3Y0NoSmkyeFBFYkRGdUlEWTF2VzJVWFBqbUpINEcyWGJ3Mzd5bWhsejJhRnNsaDV4MnZkRGxHZTJuQkxlcUt0In1dLCJuIjoibWt0NVpnYzNTaTN5aEZneCIsImN0Ijoidi1PVjVKblh0UlpscXRCd1dTbHBiTF9uSmRMdy13IiwiZnJvbSI6IjViM2VhODI3Mzk0MDhmYzkiLCJzaWciOiJJejJiaDZPd3J2dGk4MV9oN254clVDZTFGZFFHRXRaMVZxMTdycHJxdVFWYXVMcHZlZUtQQmFpVUJHWGhZU3Q0YXIwWU0zS18xSmFwOUdlRUZaQU1EZyJ9"
        let me = try Envelope.Identity(marshaled: Self.reader)
        let header = Envelope.Header(from: "a", to: "b", type: "task")
        let opened = try Envelope.open(body, header: header, signKey: "CQoL5OpmG3MKa57d60bTvneJpURh8B7PaY3flwlCDrk", as: me)
        #expect(String(decoding: opened, as: UTF8.self) == "vector")
        // Rerouted, it does not.
        #expect(throws: Envelope.Failure.badSignature) {
            try Envelope.open(body, header: Envelope.Header(from: "a", to: "c", type: "task"), signKey: "CQoL5OpmG3MKa57d60bTvneJpURh8B7PaY3flwlCDrk", as: me)
        }
    }

    @Test func keysAreNamedAsGoNamesThem() throws {
        let me = try Envelope.Identity(marshaled: Self.reader)
        #expect(me.publicKeys.enc == FakeHub.secretRecipient.encKey)
        #expect(me.publicKeys.sign == FakeHub.secretRecipient.signKey)
        #expect(me.publicKeys.fingerprint == "CB32 31AD 404F 75F3 22E9")
        #expect(Envelope.keyID(me.publicKeys.enc) == "4cde7ae739e6aed8")
        #expect(me.publicKeys.isValid)
        #expect(!Envelope.PublicKeys(enc: "AAAA", sign: me.publicKeys.sign).isValid)
    }

    @Test func whatIsSealedHereOpensForTheReaderOnly() throws {
        let me = try Envelope.Identity(marshaled: Self.reader)
        let sender = Envelope.Identity()
        let header = Envelope.Header.secret(owner: "mem_owner", agent: "studio-codex-7f3a", secretID: "sec_1", version: 3)
        #expect(header.type == "secret.value" && header.replyTo == "sec_1@3")
        let sealed = try Envelope.seal(Data("sk-test-value".utf8), header: header, readers: [me.publicKeys.enc, me.publicKeys.enc], as: sender)
        #expect(Envelope.isSealed(sealed))
        #expect(!sealed.contains("sk-test-value"))
        #expect(Envelope.readers(sealed) == ["4cde7ae739e6aed8"])
        let opened = try Envelope.open(sealed, header: header, signKey: sender.publicKeys.sign, as: me)
        #expect(String(decoding: opened, as: UTF8.self) == "sk-test-value")
        // Another version, another reader or another signer: no.
        let older = Envelope.Header.secret(owner: "mem_owner", agent: "studio-codex-7f3a", secretID: "sec_1", version: 2)
        #expect(throws: Envelope.Failure.badSignature) { try Envelope.open(sealed, header: older, signKey: sender.publicKeys.sign, as: me) }
        #expect(throws: Envelope.Failure.notForMe) { try Envelope.open(sealed, header: header, signKey: sender.publicKeys.sign, as: Envelope.Identity()) }
        #expect(throws: Envelope.Failure.unknownSigner) { try Envelope.open(sealed, header: header, signKey: me.publicKeys.sign, as: me) }
    }

    /// A vector for the Go side (internal/e2e TestSealedOnIOS): sealed
    /// here, printed for pasting there when the format changes.
    @Test func aVectorForGo() throws {
        let me = try Envelope.Identity(marshaled: Self.reader)
        let sender = Envelope.Identity()
        let header = Envelope.Header.secret(owner: "mem_owner", agent: "studio-codex-7f3a", secretID: "sec_vector", version: 1)
        let sealed = try Envelope.seal(Data("sealed on iOS".utf8), header: header, readers: [me.publicKeys.enc], as: sender)
        print("MYCO-IOS-VECTOR sign=\(sender.publicKeys.sign) sealed=\(sealed)")
        #expect(try Envelope.open(sealed, header: header, signKey: sender.publicKeys.sign, as: me) == Data("sealed on iOS".utf8))
    }

    @Test func theValueIsTrimmedAndBounded() throws {
        #expect(try SecretEntry.value("abc\r\n") == Data("abc".utf8))
        #expect(try SecretEntry.value(" a b \n\n") == Data(" a b ".utf8))
        #expect(throws: SecretEntry.Problem.empty) { try SecretEntry.value("\n") }
        #expect(throws: SecretEntry.Problem.tooLong) { try SecretEntry.value(String(repeating: "x", count: SecretEntry.limit + 1)) }
        #expect(try SecretEntry.value(String(repeating: "x", count: SecretEntry.limit)).count == SecretEntry.limit)
    }

    @Test func commandsAreNarrowedOnlyWhenSomeAreLeftOut() {
        let asked = ["python eval.py", "make bench"]
        #expect(SecretEntry.narrowed(asked: asked, kept: Set(asked)) == nil)
        #expect(SecretEntry.narrowed(asked: asked, kept: ["make bench"]) == ["make bench"])
        #expect(SecretEntry.narrowed(asked: asked, kept: []) == [])
    }

    @Test func anEnteredSecretReachesTheHubSealedForTheAgentsComputer() async throws {
        let hub = FakeHub()
        let model = SuperagentModel(hub: hub)
        let asked = await hub.addSecretRequest(
            agent: "studio-codex-7f3a", name: "OPENAI_API_KEY", reason: "跑评测", commands: ["python eval.py", "make bench"])
        await model.load()
        let approval = try #require(model.approvals.first)
        #expect(approval.kind == "secret_request")
        #expect(approval.secret?.name == "OPENAI_API_KEY")
        #expect(await model.enterSecret(approval, value: "sk-live-123\n", kept: ["make bench"]))
        #expect(model.approvals.isEmpty)
        // The box stays, as a receipt with what the workspace allows.
        guard case .done(let receipt) = model.secretBoxes[asked.id] else { Issue.record("no receipt"); return }
        #expect(receipt.commands == ["make bench"])
        #expect(receipt.allowed)
        #expect(model.secretApprovals(of: "studio-codex-7f3a").map(\.id) == [asked.id])
        let entered = try #require(await hub.enteredSecrets[asked.id])
        #expect(entered.version == 1)
        #expect(entered.commands == ["make bench"])
        #expect(!entered.sealed.contains("sk-live-123"))
        // Only the agent's computer opens it, bound to this secret and version.
        let secretID = try #require(asked.secret?.secretId)
        let header = Envelope.Header.secret(owner: "mem_me", agent: "studio-codex-7f3a", secretID: secretID, version: 1)
        let opened = try Envelope.open(entered.sealed, header: header, signKey: entered.signKey, as: Envelope.Identity(marshaled: Self.reader))
        #expect(String(decoding: opened, as: UTF8.self) == "sk-live-123")
    }

    @Test func allCommandsKeptAreNotNarrowed() async throws {
        let hub = FakeHub()
        let model = SuperagentModel(hub: hub)
        let asked = await hub.addSecretRequest(agent: "studio-codex-7f3a", name: "K", reason: "", commands: ["a", "b"])
        await model.load()
        #expect(await model.enterSecret(try #require(model.approvals.first), value: "v", kept: ["a", "b"]))
        #expect(await hub.enteredSecrets[asked.id]?.commands == nil)
    }

    @Test func aChangedReceivingKeyIsRefusedAndNothingIsSent() async throws {
        let hub = FakeHub()
        let model = SuperagentModel(hub: hub)
        let asked = await hub.addSecretRequest(agent: "studio-codex-7f3a", name: "K", reason: "", commands: ["a"], fingerprint: "0000 0000 0000 0000 0000")
        await model.load()
        #expect(!(await model.enterSecret(try #require(model.approvals.first), value: "v", kept: ["a"])))
        #expect(model.secretBoxes[asked.id] == .failed(SecretEntry.words(.keyChanged)))
        #expect(await hub.enteredSecrets[asked.id] == nil)
        #expect(model.approvals.count == 1)
        // No key at all, or nothing typed: the same.
        let noKey = await hub.addSecretRequest(agent: "studio-codex-7f3a", name: "K2", reason: "", commands: ["a"], recipient: nil)
        await model.load()
        #expect(!(await model.enterSecret(try #require(model.approvals.first { $0.id == noKey.id }), value: "v", kept: ["a"])))
        #expect(model.secretBoxes[noKey.id] == .failed(SecretEntry.words(.noKey)))
        #expect(!(await model.enterSecret(try #require(model.approvals.first { $0.id == noKey.id }), value: "\n", kept: ["a"])))
        #expect(model.secretBoxes[noKey.id] == .failed(SecretEntry.words(.empty)))
    }

    @Test func aCommandIsAllowedOnceOrAlways() async throws {
        let hub = FakeHub()
        let model = SuperagentModel(hub: hub)
        let once = await hub.addSecretCommand(agent: "studio-codex-7f3a", names: ["GITHUB_TOKEN"], command: "curl https://api.github.com/user")
        let always = await hub.addSecretCommand(agent: "studio-codex-7f3a", names: ["GITHUB_TOKEN"], command: "gh pr list")
        await model.load()
        #expect(model.approvals.first?.secret?.command == "curl https://api.github.com/user")
        await model.allowCommand(try #require(model.approvals.first { $0.id == once.id }), remember: false)
        await model.allowCommand(try #require(model.approvals.first { $0.id == always.id }), remember: true)
        #expect(model.approvals.isEmpty)
        let allowed = await hub.allowedCommands
        #expect(allowed.map(\.approval) == [once.id, always.id])
        #expect(allowed.map(\.remember) == [false, true])
        guard case .done(let receipt) = model.secretBoxes[always.id] else { Issue.record("no receipt"); return }
        #expect(receipt.commands == ["gh pr list"] && receipt.allowed)
    }

    @Test func aRefusedRequestBecomesAReceipt() async throws {
        let hub = FakeHub()
        let model = SuperagentModel(hub: hub)
        let asked = await hub.addSecretRequest(agent: "studio-codex-7f3a", name: "K", reason: "", commands: ["a"])
        await model.load()
        await model.refuseSecret(model.approvals[0])
        guard case .done(let receipt) = model.secretBoxes[asked.id] else { Issue.record("no receipt"); return }
        #expect(!receipt.allowed)
        #expect(try await hub.approvals().isEmpty)
        #expect(await hub.enteredSecrets.isEmpty)
    }

    @Test func anAnswerLostAfterTheWorkspaceTookItIsCheckedNotSentAgain() async throws {
        let hub = FakeHub()
        let model = SuperagentModel(hub: hub)
        let asked = await hub.addSecretRequest(agent: "studio-codex-7f3a", name: "K", reason: "", commands: ["a", "b"])
        await model.load()
        await hub.setLostAnswer(.after)
        #expect(await model.enterSecret(model.approvals[0], value: "v", kept: ["b"]))
        guard case .done(let receipt) = model.secretBoxes[asked.id] else { Issue.record("not settled"); return }
        #expect(receipt.commands == ["b"])
        #expect(await hub.enteredSecrets.count == 1)
    }

    @Test func anAnswerLostBeforeTheWorkspaceTookItLeavesTheBoxWaiting() async throws {
        let hub = FakeHub()
        let model = SuperagentModel(hub: hub)
        let asked = await hub.addSecretRequest(agent: "studio-codex-7f3a", name: "K", reason: "", commands: ["a"])
        let command = await hub.addSecretCommand(agent: "studio-codex-7f3a", names: ["K"], command: "x")
        await model.load()
        await hub.setLostAnswer(.before)
        #expect(!(await model.enterSecret(try #require(model.approvals.first { $0.id == asked.id }), value: "v", kept: ["a"])))
        guard case .failed = model.secretBoxes[asked.id] else { Issue.record("not failed"); return }
        #expect(await hub.enteredSecrets.isEmpty)
        #expect(model.approvals.contains { $0.id == asked.id })
        // Only that box was held up: the other one goes as before.
        await model.allowCommand(try #require(model.approvals.first { $0.id == command.id }), remember: false)
        guard case .done = model.secretBoxes[command.id] else { Issue.record("not settled"); return }
        // And it can be tried again by hand.
        #expect(await model.enterSecret(try #require(model.approvals.first { $0.id == asked.id }), value: "v", kept: ["a"]))
    }

    @Test func aSettledBoxTakesNothingMore() async throws {
        let hub = FakeHub()
        let model = SuperagentModel(hub: hub)
        let asked = await hub.addSecretRequest(agent: "studio-codex-7f3a", name: "K", reason: "", commands: ["a"])
        await model.load()
        let approval = model.approvals[0]
        #expect(await model.enterSecret(approval, value: "v", kept: ["a"]))
        #expect(!(await model.enterSecret(approval, value: "w", kept: ["a"])))
        #expect(await hub.enteredSecrets[asked.id] != nil)
    }

    @Test func lostAnswersAreUnclearRefusalsAreNot() {
        #expect(SecretBox.unclear(HubError.unreachable("lost")))
        #expect(SecretBox.unclear(HubError(error: "http_502", message: "", status: 502)))
        #expect(!SecretBox.unclear(HubError(error: "invalid_argument", message: "", status: 400)))
        #expect(!SecretBox.unclear(HubError(error: "invalid_state", message: "", status: 409)))
    }

    @Test func aSecretApprovalIsReadFromTheHubsJSON() throws {
        let json = """
        {"approvals":[
         {"id":"apr_1","agent":"a","what":"保存密钥 K","status":"pending","created_at":"2026-12-18T10:00:00Z","expires_at":"2026-12-19T10:00:00Z",
          "kind":"secret_request","payload":{"secret_id":"sec_1","name":"K","commands":["make bench"],"ttl_seconds":3600,"fingerprint":"AB12 CD34"}},
         {"id":"apr_2","agent":"a","what":"用密钥","status":"pending","created_at":"2026-12-18T10:00:00Z","expires_at":"2026-12-19T10:00:00Z",
          "kind":"secret_command","payload":{"secret_ids":["sec_1"],"names":["K"],"command":"make x"}},
         {"id":"apr_3","agent":"a","what":"用电脑","status":"pending","created_at":"2026-12-18T10:00:00Z","expires_at":"2026-12-19T10:00:00Z",
          "kind":"action_grant","payload":{"grant_id":"g1","commands":7}}
        ]}
        """
        struct List: Decodable { var approvals: [Approval] }
        let list = try HubJSON.decoder().decode(List.self, from: Data(json.utf8)).approvals
        #expect(list.count == 3)
        #expect(list[0].secret == SecretApproval(secretId: "sec_1", name: "K", commands: ["make bench"], ttlSeconds: 3600, fingerprint: "AB12 CD34"))
        #expect(list[1].secret == SecretApproval(secretIds: ["sec_1"], names: ["K"], command: "make x"))
        #expect(list[2].secret == nil)
        #expect(list[2].method == "")
    }
}
