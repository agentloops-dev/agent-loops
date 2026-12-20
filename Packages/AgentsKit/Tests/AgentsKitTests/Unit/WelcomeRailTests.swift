import Foundation
import Testing
@testable import AgentsKitCore

/// Welcome to Dragon Rider's rail (#9092): four sections for the whole app, their keys and
/// badges, and the words of its Projects and Status rows.
@Suite("Welcome rail")
struct WelcomeRailTests {
    @Test func theRailIsFourTabsInOrder() {
        #expect(WelcomeRail.Section.allCases.map(\.rawValue) == ["Projects", "Workflows", "Machines", "Status"])
        #expect(WelcomeRail.position(of: .machines) == "tab 3 of 4")
        #expect(WelcomeRail.Section.allCases.map { WelcomeRail.keyNumber(of: $0) } == [1, 2, 3, 4])
    }

    @Test func theWindowKeepsItsSectionAndOpensToProjects() {
        #expect(WelcomeRail.section(stored: "") == .projects)
        #expect(WelcomeRail.section(stored: "Sessions") == .projects)
        #expect(WelcomeRail.section(stored: "Status") == .status)
    }

    /// The Mac's Welcome has no Status (#10025): three tabs, ⌘1–⌘3, and a kept Status opens Projects.
    @Test func theMacRailHasNoStatus() {
        let mac = WelcomeRail.macSections
        #expect(mac == [.projects, .workflows, .machines])
        #expect(WelcomeRail.position(of: .machines, in: mac) == "tab 3 of 3")
        #expect(mac.map { WelcomeRail.keyNumber(of: $0, in: mac) } == [1, 2, 3])
        #expect(WelcomeRail.section(stored: "Status", in: mac) == .projects)
        #expect(WelcomeRail.section(stored: "Machines", in: mac) == .machines)
    }

    @Test func badgesCountAcrossAllProjects() {
        let dot = SectionRail.Badge.Dot(tone: .failure, words: "No runtime works")
        let none = WelcomeRail.Needs(projectRequests: 0, machines: 0, askingCards: 0)
        let three = WelcomeRail.Needs(projectRequests: 3, machines: 0, askingCards: 0)
        let machines = WelcomeRail.Needs(projectRequests: 0, machines: 2, askingCards: 0)
        #expect(WelcomeRail.badge(of: .projects, needs: three, status: nil) == .count(3))
        #expect(WelcomeRail.badge(of: .projects, needs: machines, status: nil) == nil)
        #expect(WelcomeRail.badge(of: .machines, needs: machines, status: nil) == .count(2))
        #expect(WelcomeRail.badge(of: .machines, needs: none, status: nil) == nil)
        #expect(WelcomeRail.badge(of: .workflows, needs: three, status: dot) == nil)
        #expect(WelcomeRail.badge(of: .status, needs: three, status: dot) == .dot(dot))
        #expect(WelcomeRail.label(of: .projects, badge: .count(1)) == "Projects, 1 needs you")
        #expect(WelcomeRail.label(of: .status, badge: nil) == "Status")
    }

    @Test func theProjectsBadgeIncludesAccountRequests() {
        let needs = WelcomeRail.Needs(projectRequests: 104, machines: 1, askingCards: 1)
        #expect(WelcomeRail.badge(of: .projects, needs: needs, status: nil) == .count(105))
        #expect(WelcomeRail.badge(of: .machines, needs: needs, status: nil) == .count(1))
    }

    @Test func nothingNeedsYouHasNoBadge() {
        let needs = WelcomeRail.Needs(projectRequests: 0, machines: 0, askingCards: 0)
        #expect(WelcomeRail.Section.allCases.allSatisfy { WelcomeRail.badge(of: $0, needs: needs, status: nil) == nil })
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
}
