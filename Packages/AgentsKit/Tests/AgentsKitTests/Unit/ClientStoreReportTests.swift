#if canImport(Darwin)
import Foundation
import Testing
@testable import AgentsKitCore

/// A client's own store sizes (#7204): each cache's bytes and count, the shared inbox's bytes and
/// shares, and why a cache that did not open is not measured.
@Suite("Client store sizes")
struct ClientStoreReportTests {
    private actor Cache: CacheStore {
        let held: CacheStats
        init(_ held: CacheStats) { self.held = held }
        func sweep() async {}
        func stats() async -> CacheStats { held }
        func forget() async {}
    }

    @Test func eachCacheIsMeasuredOrSaysWhyNot() async {
        let got = await ClientStoreReport.measure(caches: [
            ("client.work-cache", Cache(CacheStats(count: 3, bytes: 4096, oldest: nil))),
            ("client.local-copy", nil),
        ])
        #expect(got == [
            .init(id: "client.work-cache", bytes: 4096, records: 3),
            .init(id: "client.local-copy", why: ClientStoreReport.notOpenWords),
        ])
    }

    @Test func theInboxIsItsBytesAndShares() throws {
        let folder = FileManager.default.temporaryDirectory.appendingPathComponent("client-store-report-\(UUID().uuidString)")
        try FileManager.default.createDirectory(at: folder, withIntermediateDirectories: true)
        defer { try? FileManager.default.removeItem(at: folder) }
        #expect(ClientStoreReport.sharedInbox(in: folder) == .init(id: "client.shared-inbox", bytes: 0, records: 0))
        var items = SharedItems()
        items.add(text: "one")
        #expect(SharedInbox.add(items, into: folder) == nil)
        #expect(SharedInbox.add(items, into: folder) == nil)
        let measured = try #require(ClientStoreReport.sharedInbox(in: folder))
        #expect(measured.records == 2)
        #expect((measured.bytes ?? 0) > 0)
    }

    // The small stores (#8377): each by the keys it owns in defaults, or by its files.

    @Test func eachSmallStoreIsItsKeysBytesAndRecords() throws {
        let suite = "client-store-report-\(UUID().uuidString)"
        let defaults = try #require(UserDefaults(suiteName: suite))
        defer { defaults.removePersistentDomain(forName: suite) }
        defaults.set(["a", "bc"], forKey: "sidebar.folds")
        defaults.set(["d"], forKey: "sidebar.folded.root")
        defaults.set(Data("{}".utf8), forKey: "machineLockPin.0011")
        defaults.set(Data("{}".utf8), forKey: "machineLockPin.0011.lock")
        defaults.set("x", forKey: "draft.agent.1")
        defaults.set("y", forKey: "draft.start")
        defaults.set("z", forKey: "draft.root:walk.start")
        defaults.set("one\ntwo", forKey: MachinePins.key)
        defaults.set(["p": "/a"], forKey: "newSessionProjectFolders")

        let stores = ClientStoreReport.sharedDefaultsStores(newSessionFolders: ["newSessionFolder"],
                                                            newSessionProjects: "newSessionProjectFolders")
        let got = Dictionary(uniqueKeysWithValues: ClientStoreReport.measure(defaults: defaults, stores: stores).map { ($0.id, $0) })
        #expect(got["client.folds"] == .init(id: "client.folds", bytes: 13 + 3 + 19 + 1, records: 3))
        #expect(got["client.lock-pins"] == .init(id: "client.lock-pins", bytes: 19 + 2, records: 1))
        #expect(got["client.locks"] == .init(id: "client.locks", bytes: 24 + 2, records: 1))
        #expect(got["client.drafts"] == .init(id: "client.drafts", bytes: 13 + 1, records: 1))
        #expect(got["client.start-form"] == .init(id: "client.start-form", bytes: 11 + 1 + 21 + 1, records: 2))
        #expect(got["client.pinned-machines"] == .init(id: "client.pinned-machines", bytes: 20 + 7, records: 2))
        #expect(got["client.new-session-projects"] == .init(id: "client.new-session-projects", bytes: 24 + 3, records: 1))
        #expect(got["client.new-session-folder"] == .init(id: "client.new-session-folder", bytes: 0, records: 0))
    }

    @Test func aStoreOfFilesIsTheirBytesAndCount() throws {
        let folder = FileManager.default.temporaryDirectory.appendingPathComponent("client-store-files-\(UUID().uuidString)")
        defer { try? FileManager.default.removeItem(at: folder) }
        try FileManager.default.createDirectory(at: folder.appendingPathComponent("hangs/inner"), withIntermediateDirectories: true)
        try Data(count: 10).write(to: folder.appendingPathComponent("hangs/one.txt"))
        try Data(count: 5).write(to: folder.appendingPathComponent("hangs/inner/two.txt"))
        try Data(count: 3).write(to: folder.appendingPathComponent("pairing.json"))

        #expect(ClientStoreReport.files("client.hangs", at: [folder.appendingPathComponent("hangs")])
            == .init(id: "client.hangs", bytes: 15, records: 2))
        #expect(ClientStoreReport.files("client.control-membership", at: [folder.appendingPathComponent("pairing.json"),
                                                                           folder.appendingPathComponent("none")])
            == .init(id: "client.control-membership", bytes: 3, records: 1))
    }
}
#endif
