import Foundation

/// Reports in the new main window (#10016, epic #10005): one sidebar row below Machines that opens
/// a page with the tabs Cost, Velocity, Cycle time, Follow-on commits and Multiplier under the toolbar's project
/// filter, the server's report scope (#8952). Cost has the daily limit at its top: it is the
/// person's, across every project, so it shows with All projects and with one project.
public enum MainWindowReports {
    /// The sidebar row and the window's title.
    public static let title = "Reports"
    /// The row's help tag.
    public static let help = "Cost, velocity, cycle time, follow-on commits and Multiplier of the projects the filter shows"

    /// The page's tabs, in order.
    public enum Tab: String, CaseIterable, Identifiable, Sendable {
        case cost, velocity, cycleTime, followOn, multiplier

        public var id: Self { self }

        public var title: String {
            switch self {
            case .cost: "Cost"
            case .velocity: "Velocity"
            case .cycleTime: "Cycle time"
            case .followOn: "Follow-on commits"
            case .multiplier: "Multiplier"
            }
        }
    }
}
