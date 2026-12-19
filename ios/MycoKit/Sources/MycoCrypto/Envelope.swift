import CryptoKit
import Foundation

/// End-to-end encrypted bodies, in the format of the hub's Go package
/// `internal/e2e` (`myco-e2e:v1:`). A body is sealed with a random content
/// key (AES-256-GCM); the content key is wrapped for each reader with a key
/// derived (HKDF-SHA256) from X25519 between a one-message ephemeral key and
/// the reader's key; the sender signs the routing header and the ciphertext
/// with Ed25519. The phone seals secret values this way (for the computer
/// of the agent that asked); it does not open messages yet.
public enum Envelope {
    public static let prefix = "myco-e2e:v1:"

    public static func isSealed(_ body: String) -> Bool {
        body.hasPrefix(prefix)
    }

    public enum Failure: Error, Equatable {
        case noReaders
        case badKey
        case malformed
        case badSignature
        case unknownSigner
        case notForMe
    }

    /// What the sender signs besides the ciphertext: where the body goes and
    /// what it is, so the hub can neither reroute nor relabel it.
    public struct Header: Sendable, Hashable {
        public var from: String
        public var to: String
        public var type: String
        public var replyTo: String

        public init(from: String, to: String, type: String, replyTo: String = "") {
            self.from = from
            self.to = to
            self.type = type
            self.replyTo = replyTo
        }

        /// A secret's value for an agent (Go `e2e.SecretHeader`): bound to
        /// its owner, the agent, the secret and the value's version.
        public static func secret(owner: String, agent: String, secretID: String, version: Int) -> Header {
            Header(from: owner, to: agent, type: "secret.value", replyTo: "\(secretID)@\(version)")
        }
    }

    /// One party's key pair: X25519 to receive, Ed25519 to sign.
    public struct Identity: Sendable {
        public let enc: Curve25519.KeyAgreement.PrivateKey
        public let sign: Curve25519.Signing.PrivateKey

        /// A fresh one (a secret's value is signed by a one-time identity,
        /// as the computer App does).
        public init() {
            enc = Curve25519.KeyAgreement.PrivateKey()
            sign = Curve25519.Signing.PrivateKey()
        }

        /// Go `e2e.ParseIdentity`'s form: "<x25519>.<ed25519 seed>", base64url.
        public init(marshaled: String) throws {
            let parts = marshaled.trimmingCharacters(in: .whitespacesAndNewlines).split(separator: ".", maxSplits: 1)
            guard parts.count == 2, let enc = Base64URL.decode(String(parts[0])),
                  let seed = Base64URL.decode(String(parts[1])), seed.count == 32
            else { throw Failure.badKey }
            do {
                self.enc = try .init(rawRepresentation: enc)
                self.sign = try .init(rawRepresentation: seed)
            } catch {
                throw Failure.badKey
            }
        }

        public var publicKeys: PublicKeys {
            PublicKeys(enc: Base64URL.encode(enc.publicKey.rawRepresentation),
                       sign: Base64URL.encode(sign.publicKey.rawRepresentation))
        }
    }

    /// An identity's public halves, base64url, as the hub stores them.
    public struct PublicKeys: Sendable, Hashable {
        public var enc: String
        public var sign: String

        public init(enc: String, sign: String) {
            self.enc = enc
            self.sign = sign
        }

        /// Two well-formed keys.
        public var isValid: Bool {
            guard let e = Base64URL.decode(enc), let s = Base64URL.decode(sign), s.count == 32 else { return false }
            return (try? Curve25519.KeyAgreement.PublicKey(rawRepresentation: e)) != nil
                && (try? Curve25519.Signing.PublicKey(rawRepresentation: s)) != nil
        }

        /// For people to compare (Go `e2e.Fingerprint`): groups of four.
        public var fingerprint: String {
            let hex = SHA256.hash(data: Data((enc + "|" + sign).utf8)).prefix(10).map { String(format: "%02X", $0) }.joined()
            return stride(from: 0, to: hex.count, by: 4).map { i -> String in
                let start = hex.index(hex.startIndex, offsetBy: i)
                return String(hex[start..<hex.index(start, offsetBy: 4)])
            }.joined(separator: " ")
        }
    }

    /// A short id of a public key (Go `e2e.KeyID`).
    public static func keyID(_ publicKey: String) -> String {
        let raw = Base64URL.decode(publicKey) ?? Data()
        return SHA256.hash(data: raw).prefix(8).map { String(format: "%02x", $0) }.joined()
    }

    struct Wrapped: Codable, Equatable {
        var id: String
        var wk: String
    }

    struct Body: Codable, Equatable {
        var epk: String
        var k: [Wrapped]
        var n: String
        var ct: String
        var from: String
        var sig: String
    }

    /// Encrypts payload for readers (their X25519 public keys, base64url;
    /// duplicates are dropped) and signs it as sender (Go `e2e.Seal`).
    public static func seal(_ payload: Data, header: Header, readers: [String], as sender: Identity) throws -> String {
        guard !readers.isEmpty else { throw Failure.noReaders }
        let contentKey = SymmetricKey(size: .bits256)
        let ephemeral = Curve25519.KeyAgreement.PrivateKey()
        let epk = ephemeral.publicKey.rawRepresentation
        var wrapped: [Wrapped] = []
        var seen = Set<String>()
        for reader in readers {
            let id = keyID(reader)
            guard seen.insert(id).inserted else { continue }
            guard let raw = Base64URL.decode(reader),
                  let pub = try? Curve25519.KeyAgreement.PublicKey(rawRepresentation: raw)
            else { throw Failure.badKey }
            let shared = try ephemeral.sharedSecretFromKeyAgreement(with: pub)
            let wrapKey = shared.hkdfDerivedSymmetricKey(using: SHA256.self, salt: epk + raw,
                                                         sharedInfo: Data("myco-e2e v1 wrap".utf8), outputByteCount: 32)
            let box = try AES.GCM.seal(contentKey.withUnsafeBytes { Data($0) }, using: wrapKey,
                                       nonce: try AES.GCM.Nonce(data: Data(count: 12)))
            wrapped.append(Wrapped(id: id, wk: Base64URL.encode(box.ciphertext + box.tag)))
        }
        wrapped.sort { $0.id < $1.id }
        let sealed = try AES.GCM.seal(payload, using: contentKey, nonce: AES.GCM.Nonce(), authenticating: Data(prefix.utf8))
        var body = Body(epk: Base64URL.encode(epk), k: wrapped, n: Base64URL.encode(sealed.nonce.withUnsafeBytes { Data($0) }),
                        ct: Base64URL.encode(sealed.ciphertext + sealed.tag),
                        from: keyID(sender.publicKeys.sign), sig: "")
        body.sig = Base64URL.encode(try sender.sign.signature(for: signed(header, body)))
        let encoder = JSONEncoder()
        encoder.outputFormatting = [.withoutEscapingSlashes]
        return prefix + Base64URL.encode(try encoder.encode(body))
    }

    /// Verifies body's signature with signKey (the sender's Ed25519 public
    /// key, base64url) and decrypts it as reader (Go `e2e.Open`).
    public static func open(_ sealed: String, header: Header, signKey: String, as reader: Identity) throws -> Data {
        let body = try parse(sealed)
        guard keyID(signKey) == body.from, let signRaw = Base64URL.decode(signKey),
              let signer = try? Curve25519.Signing.PublicKey(rawRepresentation: signRaw)
        else { throw Failure.unknownSigner }
        guard let sig = Base64URL.decode(body.sig), signer.isValidSignature(sig, for: signed(header, body)) else {
            throw Failure.badSignature
        }
        let mine = keyID(reader.publicKeys.enc)
        guard let wk = body.k.first(where: { $0.id == mine })?.wk else { throw Failure.notForMe }
        do {
            guard let epkRaw = Base64URL.decode(body.epk), let wkRaw = Base64URL.decode(wk), wkRaw.count == 48,
                  let nonce = Base64URL.decode(body.n), let ct = Base64URL.decode(body.ct), ct.count >= 16
            else { throw Failure.malformed }
            let epk = try Curve25519.KeyAgreement.PublicKey(rawRepresentation: epkRaw)
            let shared = try reader.enc.sharedSecretFromKeyAgreement(with: epk)
            let wrapKey = shared.hkdfDerivedSymmetricKey(using: SHA256.self, salt: epkRaw + reader.enc.publicKey.rawRepresentation,
                                                         sharedInfo: Data("myco-e2e v1 wrap".utf8), outputByteCount: 32)
            let contentKey = try AES.GCM.open(
                AES.GCM.SealedBox(nonce: AES.GCM.Nonce(data: Data(count: 12)), ciphertext: wkRaw.prefix(32), tag: wkRaw.suffix(16)),
                using: wrapKey)
            return try AES.GCM.open(
                AES.GCM.SealedBox(nonce: AES.GCM.Nonce(data: nonce), ciphertext: ct.dropLast(16), tag: ct.suffix(16)),
                using: SymmetricKey(data: contentKey), authenticating: Data(prefix.utf8))
        } catch let failure as Failure {
            throw failure
        } catch {
            throw Failure.malformed
        }
    }

    /// The key ids body is sealed for.
    public static func readers(_ sealed: String) -> [String] {
        ((try? parse(sealed))?.k ?? []).map(\.id)
    }

    static func parse(_ sealed: String) throws -> Body {
        guard isSealed(sealed), let json = Base64URL.decode(String(sealed.dropFirst(prefix.count))),
              let body = try? JSONDecoder().decode(Body.self, from: json),
              !body.epk.isEmpty, !body.ct.isEmpty, !body.sig.isEmpty, !body.k.isEmpty
        else { throw Failure.malformed }
        return body
    }

    /// The byte string the sender signs (Go `e2e.signed`).
    static func signed(_ header: Header, _ body: Body) -> Data {
        let ct = SHA256.hash(data: Data(body.ct.utf8)).map { String(format: "%02x", $0) }.joined()
        var text = "myco-e2e v1\n"
        for part in [header.from, header.to, header.type, header.replyTo, body.epk, body.n, ct, body.from] {
            text += part + "\n"
        }
        for k in body.k {
            text += k.id + ":" + k.wk + "\n"
        }
        return Data(text.utf8)
    }
}

/// base64url without padding (Go `base64.RawURLEncoding`).
public enum Base64URL {
    public static func encode(_ data: Data) -> String {
        data.base64EncodedString()
            .replacingOccurrences(of: "+", with: "-")
            .replacingOccurrences(of: "/", with: "_")
            .replacingOccurrences(of: "=", with: "")
    }

    public static func decode(_ text: String) -> Data? {
        guard !text.contains("="), !text.contains("+"), !text.contains("/") else { return nil }
        var s = text.replacingOccurrences(of: "-", with: "+").replacingOccurrences(of: "_", with: "/")
        if s.count % 4 == 1 { return nil }
        while s.count % 4 != 0 { s += "=" }
        return Data(base64Encoded: s)
    }
}
