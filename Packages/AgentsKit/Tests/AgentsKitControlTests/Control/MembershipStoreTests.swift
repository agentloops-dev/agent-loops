import Foundation
import Observation
import Synchronization
import Testing
@testable import AgentsKitCore

/// The pairing kept in memory (#9818): a body that asks for it never reads the disk, and
/// every write and removal made through the store is seen by the next ask.
@Suite("Membership store")
struct MembershipStoreTests {
    func membership(_ name: String) -> ControlMembership {
        ControlMembership(client: UUID(), controlKey: Data([4] + Array(repeating: 1, count: 64)), addresses: [], name: name,
                          url: "wss://control.example:7443", pin: ControlCode.base64url(Data(repeating: 7, count: 32)))
    }

    func scratchFile() throws -> URL {
        let folder = FileManager.default.temporaryDirectory.appendingPathComponent("membership-store-\(UUID().uuidString)")
        try FileManager.default.createDirectory(at: folder, withIntermediateDirectories: true)
        return folder.appendingPathComponent("control-client.json")
    }

    @Test("repeated asks read the disk once")
    func readsOnce() throws {
        let file = try scratchFile()
        defer { try? FileManager.default.removeItem(at: file.deletingLastPathComponent()) }
        let first = membership("first")
        try first.save(file, backedUp: false)
        let store = MembershipStore(file: file)
        #expect(store.diskReads == 0)
        for _ in 0..<100 { #expect(store.current == first) }
        #expect(store.diskReads == 1)
        // A change on disk behind the store's back is not read: no ask touches the disk again.
        try membership("behind").save(file, backedUp: false)
        #expect(store.current == first)
        #expect(store.diskReads == 1)
    }

    @Test("a save, a write and a removal are seen by the next ask, with no read")
    func changesAreSeen() throws {
        let file = try scratchFile()
        defer { try? FileManager.default.removeItem(at: file.deletingLastPathComponent()) }
        let store = MembershipStore(file: file)
        #expect(store.current == nil)
        #expect(store.diskReads == 1)

        let paired = membership("paired")
        try store.save(paired)
        #expect(store.current == paired)
        #expect(ControlMembership.load(file) == paired)

        let other = membership("other")
        try store.write(JSONEncoder().encode(other))
        #expect(store.current == other)
        #expect(ControlMembership.load(file) == other)

        store.remove()
        #expect(store.current == nil)
        #expect(!FileManager.default.fileExists(atPath: file.path))
        #expect(store.diskReads == 1)
    }

    @Test("a save made before the first ask is seen without a read")
    func saveBeforeAsk() throws {
        let file = try scratchFile()
        defer { try? FileManager.default.removeItem(at: file.deletingLastPathComponent()) }
        let store = MembershipStore(file: file)
        let paired = membership("paired")
        try store.save(paired)
        #expect(store.current == paired)
        #expect(store.diskReads == 0)
    }

    @Test("a save the disk refuses changes nothing")
    func refusedSave() throws {
        let file = try scratchFile()
        defer { try? FileManager.default.removeItem(at: file.deletingLastPathComponent()) }
        let store = MembershipStore(file: file)
        let paired = membership("paired")
        try store.save(paired)
        var big = membership("big")
        big.addresses = Array(repeating: String(repeating: "a", count: 1024), count: ControlMembership.mostBytes / 1024)
        #expect(throws: ControlMembership.TooLarge.self) { try store.save(big) }
        #expect(store.current == paired)
    }

    @Test("a body that asks is told when a pairing is made or goes")
    func observed() throws {
        let file = try scratchFile()
        defer { try? FileManager.default.removeItem(at: file.deletingLastPathComponent()) }
        let store = MembershipStore(file: file)
        let changes = Mutex(0)
        func track() {
            withObservationTracking { _ = store.current } onChange: { changes.withLock { $0 += 1 } }
        }
        track()
        try store.save(membership("paired"))
        #expect(changes.withLock { $0 } == 1)
        track()
        store.remove()
        #expect(changes.withLock { $0 } == 2)
    }
}
