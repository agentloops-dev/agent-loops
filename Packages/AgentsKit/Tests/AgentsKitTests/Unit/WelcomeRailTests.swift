import Foundation
import Testing
@testable import AgentsKitCore

/// Welcome to Dragon Rider's rail (#9092): three sections for the whole app, their keys and
/// badges, and the words of its Projects and Status rows.
@Suite("Welcome rail")
struct WelcomeRailTests {
    @Test func theRailIsThreeTabsInOrder() {
        #expect(WelcomeRail.Section.allCases.map(\.rawValue) == ["Projects", "Machines", "Status"])
        #expect(WelcomeRail.position(of: .machines) == "tab 2 of 3")
        #expect(WelcomeRail.Section.allCases.map(WelcomeRail.keyNumber(of:)) == [1, 2, 3])
    }

    @Test func theWindowKeepsItsSectionAndOpensToProjects() {
        #expect(WelcomeRail.section(stored: "") == .projects)
        #expect(WelcomeRail.section(stored: "Sessions") == .projects)
        #expect(WelcomeRail.section(stored: "Status") == .status)
    }

    @Test func badgesCountAcrossAllProjects() {
        let dot = SectionRail.Badge.Dot(tone: .failure, words: "No runtime works")
        #expect(WelcomeRail.badge(of: .projects, needsYou: 3, machines: 0, status: nil) == .count(3))
        #expect(WelcomeRail.badge(of: .projects, needsYou: 0, machines: 2, status: nil) == nil)
        #expect(WelcomeRail.badge(of: .machines, needsYou: 0, machines: 2, status: nil) == .count(2))
        #expect(WelcomeRail.badge(of: .status, needsYou: 5, machines: 5, status: dot) == .dot(dot))
        #expect(WelcomeRail.label(of: .projects, badge: .count(1)) == "Projects, 1 needs you")
        #expect(WelcomeRail.label(of: .status, badge: nil) == "Status")
    }

    @Test func aProjectsRowSaysWhatWorksAndWaits() {
        #expect(WelcomeRail.projectDetail("2 folders · This Mac", working: 2, waiting: 1)
            == "2 folders · This Mac · 2 working · 1 waiting")
        #expect(WelcomeRail.projectDetail("1 folder · This Mac", working: 0, waiting: 0) == "1 folder · This Mac")
        #expect(WelcomeRail.projectDetail("1 folder", working: 0, waiting: 4) == "1 folder · 4 waiting")
    }

    @Test func lastActivityIsTheNewestSessionElseWhenOpened() {
        let opened = Date(timeIntervalSince1970: 100)
        let worked = Date(timeIntervalSince1970: 200)
        #expect(WelcomeRail.lastActivity(sessions: worked, opened: opened) == worked)
        #expect(WelcomeRail.lastActivity(sessions: nil, opened: opened) == opened)
        #expect(WelcomeRail.lastActivity(sessions: nil, opened: nil) == nil)
    }

    @Test func aStatusRowSaysAutopilotAndConnectors() {
        #expect(WelcomeRail.projectHealth(autopilot: .on, connectors: "3 connectors") == "Autopilot on · 3 connectors")
        #expect(WelcomeRail.projectHealth(autopilot: .off, connectors: nil) == "Autopilot off")
        #expect(WelcomeRail.projectHealth(autopilot: .high, connectors: "1 not answering")
            == "Autopilot: only high priority · 1 not answering")
        #expect(WelcomeRail.projectHealth(autopilot: nil, connectors: nil) == "Not read yet")
    }
}
