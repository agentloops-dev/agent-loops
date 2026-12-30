import Testing
@testable import AgentsKitCore

/// Reports in the new main window (#10016): the tabs Cost, Velocity, Cycle time and Follow-on commits,
/// in that order, under the project filter.
struct MainWindowReportsTests {
    @Test func theTabsAreCostVelocityCycleTimeAndFollowOn() {
        #expect(MainWindowReports.Tab.allCases.map(\.title) == ["Cost", "Velocity", "Cycle time", "Follow-on commits"])
        // The window keeps the tab by its raw value.
        #expect(MainWindowReports.Tab(rawValue: "cycleTime") == .cycleTime)
    }
}
