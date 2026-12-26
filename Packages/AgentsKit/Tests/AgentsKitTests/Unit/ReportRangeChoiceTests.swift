import AgentsKitCore
import Foundation
import Testing

/// One range for every report (#10522): month with none kept, a choice on one report is
/// another's, and it stays after a restart.
struct ReportRangeChoiceTests {
    @Test func monthWithNoneKept() {
        let defaults = MemoryDefaults()
        #expect(ReportRangeChoice.stored(in: defaults) == .month)
        defaults.set("fortnight", forKey: ReportRangeChoice.key)
        #expect(ReportRangeChoice.stored(in: defaults) == .month)
    }

    /// Every report's `@AppStorage` names the same key, and writes the range's name.
    @Test func aChoiceOnOneReportIsAnothersRange() {
        let defaults = MemoryDefaults()
        let cost = UsageChart.Range.week
        defaults.set(cost.reportRange.rawValue, forKey: ReportRangeChoice.key)
        #expect(ReportRangeChoice.stored(in: defaults) == .week)
        #expect(UsageChart.Range(ReportRangeChoice.stored(in: defaults)) == cost)
    }

    /// What is kept is read again from the store, not held: a restart reads the same.
    @Test func keptAcrossARestart() {
        let defaults = MemoryDefaults()
        defaults.set(DaemonAPI.ReportRange.threeMonths.rawValue, forKey: ReportRangeChoice.key)
        #expect(ReportRangeChoice.stored(in: defaults) == .threeMonths)
        #expect(ReportRangeChoice.stored(in: defaults) == .threeMonths)
    }

    @Test func chartAndReportRangesRoundTrip() {
        for range in DaemonAPI.ReportRange.allCases {
            #expect(UsageChart.Range(range).reportRange == range)
        }
    }
}
