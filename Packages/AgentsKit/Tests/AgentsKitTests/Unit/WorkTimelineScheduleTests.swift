import Foundation
import Testing
@testable import AgentsKitCore

@Suite("Work Timeline schedule")
struct WorkTimelineScheduleTests {
    typealias Node = DaemonAPI.LineageNode
    typealias Row = DaemonAPI.WorkTimelineScheduleRow
    static let now = Date(timeIntervalSince1970: 1_800_000_000)

    static func d(_ days: Double) -> Date { now.addingTimeInterval(days * 86400) }
    static func node(_ n: Int) -> Node { Node(kind: "issue", ref: "github:alexec/Agents#\(n)") }
    static func forecast(_ mid: Double) -> DaemonAPI.WorkTimelineForecast {
        DaemonAPI.WorkTimelineForecast(low: d(mid - 1), mid: d(mid), high: d(mid + 2))
    }

    @Test func machinesSchedulesMergeOnceEachInTheScheduleOrder() {
        let a = DaemonAPI.WorkTimelineSchedule(places: 2, readAt: Self.now, rows: [
            Row(epic: Self.node(3), reason: "cycle"),
            Row(epic: Self.node(1), plannedStart: Self.d(1), finish: Self.forecast(2)),
        ])
        let b = DaemonAPI.WorkTimelineSchedule(places: 3, readAt: Self.d(-1), incomplete: true, rows: [
            Row(epic: Self.node(1), startedAt: Self.d(-1), finish: Self.forecast(2)),
            Row(epic: Self.node(2), startedAt: Self.d(-2), finish: Self.forecast(3)),
        ])
        let merged = DaemonAPI.WorkTimelineSchedule.merged([a, b])
        #expect(merged?.places == 3)
        #expect(merged?.readAt == Self.d(-1))
        #expect(merged?.incomplete == true)
        #expect(merged?.rows.map(\.epic.ref.last) == ["2", "1", "3"])
        #expect(DaemonAPI.WorkTimelineSchedule.merged([]) == nil)
        #expect(WorkTimeline.merge([.init(schedule: a)]).schedule == a)
    }

    @Test func aFirstAnswerKeepsTheScheduleOnScreen() {
        let schedule = DaemonAPI.WorkTimelineSchedule(places: 2, readAt: Self.now, rows: [])
        #expect(WorkTimeline.keepForecasts(.init(), shown: .init(schedule: schedule)).schedule == schedule)
    }
}
