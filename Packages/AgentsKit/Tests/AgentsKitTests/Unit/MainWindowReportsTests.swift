import Testing
@testable import AgentsKitCore

/// Reports in the new main window (#10016): the tabs Cost, Velocity, Cycle time, Follow-on commits and Multiplier,
/// in that order, under the project filter.
struct MainWindowReportsTests {
    @Test func theTabsAreCostVelocityCycleTimeFollowOnAndMultiplier() {
        #expect(MainWindowReports.Tab.allCases.map(\.title) == ["Cost", "Velocity", "Cycle time", "Follow-on commits", "Multiplier"])
        // The window keeps the tab by its raw value.
        #expect(MainWindowReports.Tab(rawValue: "cycleTime") == .cycleTime)
    }
}
