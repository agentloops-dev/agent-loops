import Foundation
import Testing
@testable import AgentsKitCore

/// Project Settings ▸ Autopilot (#5904): the lines, as the web page says them.
struct AutopilotWordsTests {
    @Test func turningItOnFromOffAsksOnce() {
        #expect(AutopilotWords.needsConfirm(from: .off, to: .lowest))
        #expect(AutopilotWords.needsConfirm(from: .off, to: .high))
        #expect(!AutopilotWords.needsConfirm(from: .high, to: .lowest))
        #expect(!AutopilotWords.needsConfirm(from: .lowest, to: .off))
    }

    /// The minimum priority slider (#8978): six steps, each with what it starts.
    @Test func theSliderHasSixStepsAndSaysWhatEachStarts() {
        #expect(AutopilotWords.levels.map(AutopilotWords.level) == ["Urgent", "High", "Medium", "None", "Low", "Lowest"])
        #expect(AutopilotWords.levels.map(AutopilotWords.startsLine) == [
            "Starts Urgent work", "Starts High and Urgent work", "Starts Medium, High and Urgent work",
            "Starts Medium, High and Urgent work", "Starts all work with a priority except Lowest", "Starts all work with a priority",
        ])
        #expect(AutopilotWords.startsLine(.off) == "Starts nothing")
        #expect(DaemonAPI.AutopilotMode.allCases.map { AutopilotWords.title(of: $0) } == [
            "Off", "On, Urgent and above", "On, High and above", "On, Medium and above",
            "On, None and above", "On, Low and above", "On, all work",
        ])
    }

    @Test func theLastRunLineCountsWhatStartedAndWaits() {
        let ran = Date(timeIntervalSinceReferenceDate: 100)
        func row(_ state: DaemonAPI.AutopilotRow.State) -> DaemonAPI.AutopilotRow {
            .init(ref: "#1", kind: .lane, state: state, since: ran)
        }
        let status = DaemonAPI.AutopilotStatus(mode: .lowest, lastRunAt: ran, rows: [row(.started), row(.waiting), row(.waiting)])
        let now = ran.addingTimeInterval(120)
        #expect(AutopilotWords.lastRunLine(status, now: now) == "Last run 2 min ago · 1 started, 2 waiting")
        #expect(AutopilotWords.lastRunLine(.init(mode: .lowest), now: now) == AutopilotWords.never)
    }

    @Test func theStatusDecodesFromTheWire() throws {
        let json = ##"{"mode":"high","lastRunAt":100,"rows":[{"ref":"#7","kind":"lead","state":"paused","reason":"on hold","since":50}]}"##
        let status = try JSONDecoder().decode(DaemonAPI.AutopilotStatus.self, from: Data(json.utf8))
        #expect(status.mode == .high)
        #expect(status.rows.first?.state == .paused)
    }
}
