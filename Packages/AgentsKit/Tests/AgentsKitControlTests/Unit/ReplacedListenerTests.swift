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

    /// The first notification `client` hears within two seconds, from a listener started now.
    private func heard(_ client: DaemonClient, after send: @escaping @Sendable () -> Void) async -> String? {
        let notes = client.notifications()
        let listener = Task { () -> String? in
            for await note in notes { return note.method }
            return nil
        }
        try? await Task.sleep(for: .milliseconds(100))
        send()
        let timeout = Task {
            try? await Task.sleep(for: .seconds(2))
            listener.cancel()
        }
        defer { timeout.cancel() }
        return await listener.value
    }

    // The replacement missed its notification in shared CI and passed 20 isolated runs (#9694).
    @Test(.flakyUnderLoad) func aNewListenerHearsAfterTheOldOneIsCancelled() async throws {
        let host = Host()
        let client = DaemonClient(link: host)
        try await client.connect(startIfNeeded: false)

        // The window's first listener, replaced as `listen()` does: cancelled.
        let first = Task {
            for await _ in client.notifications() {}
        }
        try await Task.sleep(for: .milliseconds(100))
        first.cancel()
        _ = await first.value

        // The reconnect loop connects again, and listens again.
        try await client.connect(startIfNeeded: false)
        let method = await heard(client) { host.say("agent/changed") }
        #expect(method == "agent/changed")
    }

    /// A connection nobody stopped listening to is kept: a connect opens nothing new.
    @Test func aConnectionStillHeardIsKept() async throws {
        let host = Host()
        let client = DaemonClient(link: host)
        try await client.connect(startIfNeeded: false)
        let listener = Task {
            for await _ in client.notifications() {}
        }
        try await Task.sleep(for: .milliseconds(100))
        try await client.connect(startIfNeeded: false)
        #expect(host.opens == 1)
        listener.cancel()
    }
}
