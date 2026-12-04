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
}
#endif
