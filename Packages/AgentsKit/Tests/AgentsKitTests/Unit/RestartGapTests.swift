import Foundation
import Testing
@testable import AgentsKitCore

/// How long the daemon was down, and the words a waiting agent is told (#1219).
@Suite("Restart gap")
struct RestartGapTests {
    let at = Date(timeIntervalSince1970: 1_800_000_000)

    @Test func theReasonComesFromWhatTheLastDaemonLeft() {
        #expect(RestartGap(at: at, alive: nil).reason == .firstStart)
        #expect(RestartGap(at: at, alive: nil).downFor == nil)
        #expect(RestartGap(at: at, alive: nil).downForWords == "unknown")
        let crashed = RestartGap(at: at, alive: DaemonAlive(lastAlive: at.addingTimeInterval(-90)))
        #expect(crashed.reason == .crashed)
        #expect(crashed.downFor == 90)
        let stopped = RestartGap(at: at, alive: DaemonAlive(lastAlive: at.addingTimeInterval(-10),
                                                            stoppedAt: at.addingTimeInterval(-7_500)))
        #expect(stopped.reason == .stopped)
        #expect(stopped.downForWords == "2 h 5 min")
        #expect(stopped.details["down_for"] == "7500")
        #expect(stopped.details["reason"] == "stopped")
    }

    @Test func aClockSetBackIsNoGap() {
        #expect(RestartGap(at: at, alive: DaemonAlive(lastAlive: at.addingTimeInterval(60))).downFor == 0)
    }

    @Test func theWordsForTheLength() {
        func words(_ seconds: TimeInterval) -> String {
            RestartGap(at: at, reason: .crashed, downSince: at.addingTimeInterval(-seconds)).downForWords
        }
        #expect(words(40) == "40 s")
        #expect(words(180) == "3 min")
        #expect(words(3_600) == "1 h")
        #expect(words(3 * 86_400) == "3 days")
    }

    @Test func noServerMayRaiseASystemEvent() {
        #expect(EventCatalogue.reservedNouns.contains("system"))
        #expect(!EventCatalogue.isServerEventName("system.restarted"))
        #expect(EventCatalogue.kind(named: "system.restarted")?.isMacOnly == false)
    }
}
