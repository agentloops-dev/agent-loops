import Foundation
import Testing
@testable import AgentsKitCore

/// What crosses the control plane is bounded (#167): a host says a broadcast once for every
/// channel that hears it, the control plane copies it only to those, and a reader that
/// falls behind is closed rather than queued for without end.
@Suite("Backpressure on the control plane", .timeLimit(.minutes(1)))
struct BackpressureTests {
    let home = MachineRef(rawValue: "mac")
    let server = MachineRef(rawValue: "k3v9x0qa")

    // MARK: The wire

    @Test func aFanOutFrameReadsBackOnTheFastPathAndParsed() throws {
        let message = #"{"jsonrpc":"2.0","method":"agent/changed","params":{"x":[1,2]}}"#
        let line = ControlWire.fanOut([3, 1, 7], message: message)
        #expect(line == #"{"f":[3,1,7],"m":"# + message + "}")
        #expect(try ControlWire.readHost(line) == .fanOut(channels: [3, 1, 7], message: message))
        // Laid out another way, it is parsed whole.
        let spaced = #"{ "m": {"jsonrpc":"2.0","method":"x"}, "f": [2, 4] }"#
        guard case .fanOut(let channels, let parsed) = try ControlWire.readHost(spaced) else {
            Issue.record("not read as a fan-out frame")
            return
        }
        #expect(channels == [2, 4])
        #expect(parsed.contains(#""method":"x""#))
        // Channel 0 is the host's own; nothing fans out to it.
        #expect(throws: (any Error).self) { try ControlWire.readHost(#"{"f":[0,1],"m":{}}"#) }
    }

    @Test func boundedLinesSaysWhenTheBacklogPassesItsLimitAndWhenItFalls() async throws {
        final class Marks: @unchecked Sendable {
            let lock = NSLock()
            var high = 0
            var low = 0
        }
        let marks = Marks()
        let lines = BoundedLines(high: 10, low: 5, onHigh: { marks.lock.withLock { marks.high += 1 } },
                                 onLow: { marks.lock.withLock { marks.low += 1 } })
        // One line larger than the limit, with nothing waiting, is not a backlog.
        lines.yield(String(repeating: "a", count: 20))
        #expect(marks.lock.withLock { marks.high } == 0)
        lines.yield("bbbbb")
        #expect(marks.lock.withLock { marks.high } == 1)
        lines.yield("ccccc")
        #expect(marks.lock.withLock { marks.high } == 1)
        #expect(lines.bytesWaiting == 30)
        var iterator = lines.lines.makeAsyncIterator()
        _ = try await iterator.next()
        #expect(marks.lock.withLock { marks.low } == 0)
        _ = try await iterator.next()
        #expect(marks.lock.withLock { marks.low } == 1)
        #expect(lines.bytesWaiting == 5)
    }
}
