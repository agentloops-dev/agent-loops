#if canImport(CryptoKit)
import CryptoKit
import Foundation
import Testing
@testable import AgentsKitCore

/// Client sealing (#3397): the window and the Remote make Go's associated data byte for byte,
/// open what Go sealed (`Fixtures/sealing/vectors.json`, which Go's TestTheSealingVectorsOpen
/// reads too), and what they seal for a recipient missing
/// opens there.
struct SealingTests {
    struct Vector: Decodable {
        var item: String
        var id: String?
        var user: String?
        var recipient: String
        var field: String
        var version: Int
        var ad: String
        var value: String
        var sealed: Envelope

        var associated: Data {
            ClientSealing.userSecretAD(user: user ?? "", recipient: recipient, name: field, version: version)
        }
        var info: String { ClientSealing.userSecretPurpose }
    }

    struct Vectors: Decodable {
        var privateKey: String
        var vectors: [Vector]
    }

    static func vectors() throws -> Vectors {
        let url = URL(filePath: #filePath).deletingLastPathComponent().deletingLastPathComponent()
            .appending(path: "Fixtures/sealing/vectors.json")
        return try JSONDecoder().decode(Vectors.self, from: Data(contentsOf: url))
    }

    static func raw(_ hex: String) -> Data {
        var out = Data()
        var at = hex.startIndex
        while at < hex.endIndex {
            let next = hex.index(at, offsetBy: 2)
            out.append(UInt8(hex[at..<next], radix: 16)!)
            at = next
        }
        return out
    }

    @Test func theAssociatedDataIsGosAndWhatGoSealedOpensHere() throws {
        let file = try Self.vectors()
        let key = try DeviceKey.software(privateKey: Self.raw(file.privateKey))
        #expect(file.vectors.count == 1)
        for v in file.vectors {
            #expect(String(decoding: v.associated, as: UTF8.self) == v.ad)
            let plain = try key.open(v.sealed, info: v.info, authenticating: v.associated)
            #expect(String(decoding: plain, as: UTF8.self) == v.value)
            #expect(throws: (any Error).self) {
                try key.open(v.sealed, info: v.info, authenticating: Data((v.ad + "x").utf8))
            }
        }
    }

    @Test func sealingWorkSealsACopyForEachRecipientMissing() throws {
        let admin = DeviceKey.ephemeral()
        let later = DeviceKey.ephemeral()
        let adminID = UUID()
        let laterID = UUID()
        let me = ClientSealing.clientRecipient(adminID)
        let mine = try Envelope.seal(Data("ghp-here".utf8), to: admin.publicKey, info: ClientSealing.userSecretPurpose,
                                     authenticating: ClientSealing.userSecretAD(user: "ada", recipient: me, name: "GITHUB_TOKEN", version: 3))
        let missing = DaemonAPI.SealRecipient(id: ClientSealing.clientRecipient(laterID), name: "Phone", publicKey: later.publicKey)
        let item = DaemonAPI.SealingItem(item: .userSecret, id: "GITHUB_TOKEN", user: "ada", version: 3,
                                         mine: ["value": mine], missing: [missing])
        let added = ClientSealing.seal(DaemonAPI.SealingWork(items: [item]), with: admin, client: adminID)
        #expect(added.count == 1)
        let theirs = try #require(added.first?.values[missing.id]?["value"])
        var copy = item
        copy.mine = ["value": theirs]
        #expect(try ClientSealing.open(copy, with: later, client: laterID)["value"] == Data("ghp-here".utf8))
        // A control plane that changed the version gets nothing sealed again.
        var moved = item
        moved.version = 4
        #expect(ClientSealing.seal(DaemonAPI.SealingWork(items: [moved]), with: admin, client: adminID).isEmpty)
    }

    @Test func aClientOpensItsOwnCopyToRevealOrCopy() throws {
        let key = DeviceKey.ephemeral()
        let client = UUID()
        let me = DaemonAPI.SealRecipient(id: ClientSealing.clientRecipient(client), name: "Window", publicKey: key.publicKey)
        let card = CardSecret(number: "4242424242424242", expiry: "09/28", cvc: "123", name: "Ada Example", zip: "94110")
        let sealed = try ClientSealing.sealSecret(user: "ada", name: "SHOP_CARD", version: 7, value: card.value, ask: true, to: [me])
        let secret = DaemonAPI.UserSealedSecret(name: "SHOP_CARD", version: 7, sealed: try #require(sealed[me.id]),
                                                kind: CardSecret.kind, needsApproval: true)
        let value = try ClientSealing.open(secret, user: "ada", with: key, client: client)
        let opened = try #require(CardSecret(value: value))
        #expect(opened.part(.cvc) == "123")
        #expect(opened.spacedNumber == "4242 4242 4242 4242")
        // Another person, another version, or a flag the control plane changed does not open.
        #expect(throws: (any Error).self) { try ClientSealing.open(secret, user: "kim", with: key, client: client) }
        var changed = secret
        changed.needsApproval = nil
        #expect(throws: (any Error).self) { try ClientSealing.open(changed, user: "ada", with: key, client: client) }
        #expect(CardSecret(value: "ghp_x") == nil)
        #expect(UserScopeWords.copied(.cvc) == "Copied the CVC. The clipboard clears in 90 s.")
        #expect(UserScopeWords.hidesIn(24, card: false) == "Hides in 24 s · in the audit log")
    }

    @Test func aSecretIsSetAboveTheKeptVersion() {
        let row = DaemonAPI.UserSecretRow(name: "A", updated: "", machines: [], leftOn: nil, version: 4, waiting: ["box"])
        #expect(UserScopeWords.nextVersion(row, now: Date(timeIntervalSince1970: 1)) == 5)
        #expect(UserScopeWords.nextVersion(nil, now: Date(timeIntervalSince1970: 1_762_300_000)) == 1_762_300_000_000)
        #expect(UserScopeWords.waiting(row) == "1 machine waits for one of your apps to seal it there. This happens when you open Agents.")
    }
}
#endif
