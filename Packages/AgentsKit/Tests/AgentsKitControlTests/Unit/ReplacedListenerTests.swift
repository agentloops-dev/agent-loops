import Foundation
import Testing
@testable import AgentsKitCore

/// A window that stops listening and listens again on a connection that still answers (#8963).
///
/// The window replaces its listener each time it connects. A connection has one stream of
/// notifications, and a `for await` on it that is cancelled ends that stream for good. The
/// connection still answered pings, so the next connect kept it, and the new listener heard
/// nothing and ended at once: the window said it had lost its connection to this Mac and tried
/// again every 20 to 30 seconds, for good, while the host was up.
@Suite("A replaced listener", .timeLimit(.minutes(1)))
struct ReplacedListenerTests {
    /// A host that answers every call, and sends a notification when the test asks.
    final class Host: DaemonLink, @unchecked Sendable {
        private let lock = NSLock()
        private var fars: [PairedTransport] = []
        var opens: Int { lock.withLock { fars.count } }

        func transport() async throws -> any LineTransport {
            let (near, far) = PairedTransport.pair()
            lock.withLock { fars.append(far) }
            _ = Task {
                for try await line in far.lines() {
                    guard let object = try? JSONSerialization.jsonObject(with: Data(line.utf8)) as? [String: Any],
                          let id = object["id"] as? Int else { continue }
                    try? far.write(line: #"{"jsonrpc":"2.0","id":\#(id),"result":{}}"#)
                }
            }
            return near
        }

        func start() async throws {}

        /// A notification on the newest connection.
        func say(_ method: String) {
            let far = lock.withLock { fars.last }
            try? far?.write(line: #"{"jsonrpc":"2.0","method":"\#(method)","params":{}}"#)
        }
    }

    @Test func aNewListenerHearsAfterTheOldOneIsCancelled() async throws {
        let host = Host()
        let client = DaemonClient(link: host)
        try await client.connect(startIfNeeded: false)

        // A received notification proves that the first listener is active.
        let (received, ready) = AsyncStream<String>.makeStream(bufferingPolicy: .bufferingNewest(1))
        let notes = client.notifications()
        let first = Task {
            defer { ready.finish() }
            for await note in notes { ready.yield(note.method) }
        }
        defer { first.cancel() }
        host.say("agent/changed")
        var started = received.makeAsyncIterator()
        try #require(await started.next() == "agent/changed")
        first.cancel()
        _ = await first.value

        // The forwarding task marks the connection as unheard after the listener exits.
        // Wait for that state before testing what reconnect does with this connection.
        while await client.isConnected {
            try await Task.sleep(for: .milliseconds(10))
        }
        try await client.connect(startIfNeeded: false)
        try #require(host.opens == 2)
        var replacement = client.notifications().makeAsyncIterator()
        host.say("agent/changed")
        #expect(await replacement.next()?.method == "agent/changed")
    }

    /// A connection nobody stopped listening to is kept: a connect opens nothing new.
    @Test func aConnectionStillHeardIsKept() async throws {
        let host = Host()
        let client = DaemonClient(link: host)
        try await client.connect(startIfNeeded: false)
        var listener = client.notifications().makeAsyncIterator()
        host.say("agent/changed")
        try #require(await listener.next()?.method == "agent/changed")
        try await client.connect(startIfNeeded: false)
        #expect(host.opens == 1)
    }
}
