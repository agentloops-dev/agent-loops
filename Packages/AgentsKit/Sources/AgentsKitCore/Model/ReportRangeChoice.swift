import Foundation

/// One range for every report (#10522): a range chosen on any report (Cost, Tokens, a project's
/// Cost on the window and the Remote) is the range of all of them, and it stays after a restart.
/// With none kept, the last 30 days. Each client keeps it in its own store (#10522's decision):
/// the window and the Remote in defaults under `key`, by `@AppStorage`; the page in localStorage
/// (Web/src/model/reportRange.ts).
public enum ReportRangeChoice {
    /// The defaults key: the range's name on the wire (`day`, `week`, `month`, `threeMonths`).
    public static let key = "reports.range"
    /// The range a report opens on when none was chosen.
    public static let standard: DaemonAPI.ReportRange = .month

    /// The range kept in `defaults`, or month for none or a name that is not a range.
    public static func stored(in defaults: UserDefaults) -> DaemonAPI.ReportRange {
        defaults.string(forKey: key).flatMap(DaemonAPI.ReportRange.init(rawValue:)) ?? standard
    }
}

public extension UsageChart.Range {
    /// The chart's range for a report's.
    init(_ range: DaemonAPI.ReportRange) {
        switch range {
        case .day: self = .day
        case .week: self = .week
        case .month: self = .month
        case .threeMonths: self = .threeMonths
        }
    }

    /// The report's range for the chart's.
    var reportRange: DaemonAPI.ReportRange {
        switch self {
        case .day: .day
        case .week: .week
        case .month: .month
        case .threeMonths: .threeMonths
        }
    }
}
