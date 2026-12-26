import Foundation
import Testing
@testable import AgentsKitCore

/// Replies dropped and delayed on the way back (073): what waits on them ends, and says
/// so, rather than leaving an app that looks connected and does nothing.
@Suite("Dropped and delayed replies", .timeLimit(.minutes(1)))
struct DroppedReplyTests {
    /// A host that answers pings, and every other call as `fault` says.
    final class Host: DaemonLink, @unchecked Sendable {
        enum Fault: Sendable { case none, drop, delay(Duration), quiet }
        private let lock = NSLock()
        private var _fault: Fault
        var fault: Fault {
            get { lock.withLock { _fault } }
            set { lock.withLock { _fault = newValue } }
        }

        init(_ fault: Fault) { _fault = fault }

        func transport() async throws -> any LineTransport {
            let (near, far) = PairedTransport.pair()
            _ = Task { [weak self] in
                for try await line in far.lines() {
                    guard let self,
                          let object = try? JSONSerialization.jsonObject(with: Data(line.utf8)) as? [String: Any],
                          let id = object["id"] as? Int else { continue }
                    let reply = #"{"jsonrpc":"2.0","id":\#(id),"result":{}}"#
                    let isPing = object["method"] as? String == DaemonAPI.Method.ping
                    switch self.fault {
                    case .quiet: continue
                    case _ where isPing, .none: try? far.write(line: reply)
                    case .drop: continue
                    case .delay(let by):
                        Task {
                            try? await Task.sleep(for: by)
                            try? far.write(line: reply)
                        }
                    }
                }
            }
            return near
        }

        func start() async throws {}
    }

    private func connected(_ fault: Host.Fault) async throws -> (DaemonClient, Host) {
        let host = Host(.none)
        let client = DaemonClient(link: host)
        try await client.connect(startIfNeeded: false)
        host.fault = fault
        return (client, host)
    }

    /// Two connects at once open one connection (#285).
    @Test func twoConnectsAtOnceOpenOnce() async throws {
        let link = CountingLink()
        let client = DaemonClient(link: link)
        async let first: Void = client.connect(startIfNeeded: false)
        async let second: Void = client.connect(startIfNeeded: false)
        try await first
        try await second
        #expect(link.opens == 1)
        #expect(await client.isConnected)
        try await client.connect(startIfNeeded: false)
        #expect(link.opens == 1)
    }

    /// A host that counts every transport it hands out, and answers pings slowly
    /// enough that a second connect is in flight beside the first.
    private final class CountingLink: DaemonLink, @unchecked Sendable {
        private let lock = NSLock()
        private var opened = 0
        var opens: Int { lock.withLock { opened } }

        func transport() async throws -> any LineTransport {
            lock.withLock { opened += 1 }
            try await Task.sleep(for: .milliseconds(150))
            let (near, far) = PairedTransport.pair()
            _ = Task {
                for try await line in far.lines() {
                    guard let object = try? JSONSerialization.jsonObject(with: Data(line.utf8)) as? [String: Any],
                          let id = object["id"] as? Int,
                          object["method"] as? String == DaemonAPI.Method.ping else { continue }
                    try? far.write(line: #"{"jsonrpc":"2.0","id":\#(id),"result":{}}"#)
                }
            }
            return near
        }
    }

    @Test func aDroppedReplyEndsInNoAnswerAndTheConnectionStays() async throws {
        let (client, _) = try await connected(.drop)
        let started = ContinuousClock.now
        await #expect(throws: DaemonClient.NoAnswer.self) {
            try await DaemonClient.$patience.withValue(.milliseconds(300)) {
                try await client.call(DaemonAPI.Method.agentsList)
            }
        }
        #expect(ContinuousClock.now - started < .seconds(10))
        // It still answers pings: only that call was lost, so the connection is kept.
        #expect(await client.isConnected)
    }

    @Test func aHostGoneQuietIsLetGoSoTheListenerReconnects() async throws {
        let (client, _) = try await connected(.quiet)
        // Its ping unanswered too, the connection is closed, which fails the call with it.
        await #expect(throws: (any Error).self) {
            try await DaemonClient.$patience.withValue(.milliseconds(300)) {
                try await client.call(DaemonAPI.Method.agentsList)
            }
        }
        #expect(await !client.isConnected)
    }

    @Test func aReplyLateButInsideThePatienceArrives() async throws {
        let (client, _) = try await connected(.delay(.milliseconds(100)))
        let answer = try await DaemonClient.$patience.withValue(.seconds(5)) {
            try await client.call(DaemonAPI.Method.agentsList)
        }
        #expect(answer == [:])
    }

    @Test func aReplyTooLateIsNoAnswerAndTheNextCallStillWorks() async throws {
        let (client, host) = try await connected(.delay(.seconds(2)))
        await #expect(throws: DaemonClient.NoAnswer.self) {
            try await DaemonClient.$patience.withValue(.milliseconds(200)) {
                try await client.call(DaemonAPI.Method.agentsList)
            }
        }
        host.fault = .none
        let answer = try await DaemonClient.$patience.withValue(.seconds(5)) {
            try await client.call(DaemonAPI.Method.agentsList)
        }
        #expect(answer == [:])
    }

    /// A catching-up refresh makes its calls side by side; each is given the patience.
    @Test func thePatienceReachesCallsMadeSideBySide() async throws {
        let (client, _) = try await connected(.drop)
        let failed = await DaemonClient.$patience.withValue(.milliseconds(300)) {
            func noAnswer(_ method: String) async -> Bool {
                do { try await client.call(method); return false } catch { return error is DaemonClient.NoAnswer }
            }
            async let a = noAnswer(DaemonAPI.Method.agentsList)
            async let b = noAnswer(DaemonAPI.Method.foldersList)
            return await [a, b].filter { $0 }
        }
        #expect(failed.count == 2)
    }

    /// Outside the patience nothing changes: a call waits as long as its answer takes.
    @Test func withoutAPatienceACallStillWaits() async throws {
        let (client, _) = try await connected(.delay(.milliseconds(600)))
        let answer = try await client.call(DaemonAPI.Method.agentsList)
        #expect(answer == [:])
    }

    // MARK: A send held only while the host is there (#208)

    /// The Mac went quiet under a send: its pings go unanswered, the connection is let go,
    /// and the send fails rather than holding the Sending indicator up for good.
    @Test func aSendToAHostGoneQuietFails() async throws {
        let (client, _) = try await connected(.quiet)
        let started = ContinuousClock.now
        await #expect(throws: JSONRPCTransportError.self) {
            try await client.callWhileAnswering(DaemonAPI.Method.agentsPrompt, checkingEvery: .milliseconds(100),
                                                pingPatience: .milliseconds(200))
        }
        #expect(ContinuousClock.now - started < .seconds(10))
        #expect(await !client.isConnected)
    }

    /// A slow answer from a host that keeps answering pings is waited for: a start that
    /// makes a worktree is not a host gone away.
    @Test func aSlowAnswerFromAHostThatIsThereArrives() async throws {
        let (client, _) = try await connected(.delay(.milliseconds(800)))
        let answer = try await client.callWhileAnswering(DaemonAPI.Method.agentsStart,
                                                         checkingEvery: .milliseconds(100),
                                                         pingPatience: .seconds(2))
        #expect(answer == [:])
        #expect(await client.isConnected)
    }
}
