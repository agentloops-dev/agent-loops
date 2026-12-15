import Foundation
import Testing
@testable import AgentsKitCore

/// Welcome to Dragon Rider's rail (#9092): three sections for the whole app, their keys and
/// badges, and the words of its Projects and Status rows.
@Suite("Welcome rail")
struct WelcomeRailTests {
    @Test func theRailIsFourTabsInOrder() {
        #expect(WelcomeRail.Section.allCases.map(\.rawValue) == ["Projects", "Workflows", "Machines", "Status"])
        #expect(WelcomeRail.position(of: .machines) == "tab 3 of 4")
        #expect(WelcomeRail.Section.allCases.map(WelcomeRail.keyNumber(of:)) == [1, 2, 3, 4])
    }

    @Test func theWindowKeepsItsSectionAndOpensToProjects() {
        #expect(WelcomeRail.section(stored: "") == .projects)
        #expect(WelcomeRail.section(stored: "Sessions") == .projects)
        #expect(WelcomeRail.section(stored: "Status") == .status)
    }

    @Test func badgesCountAcrossAllProjects() {
        let dot = SectionRail.Badge.Dot(tone: .failure, words: "No runtime works")
        let shop = WelcomeRail.ProjectNeed(key: .folder(FolderKey(folder: URL(filePath: "/tmp/shop"))), name: "shop", count: 3)
        let none = WelcomeRail.Needs(projects: [], machines: [], askingCards: 0)
        let three = WelcomeRail.Needs(projects: [shop], machines: [], askingCards: 0)
        let machines = WelcomeRail.Needs(projects: [], machines: [.mac, MachineRef(rawValue: "build-01")], askingCards: 0)
        #expect(WelcomeRail.badge(of: .projects, needs: three, status: nil) == .count(3))
        #expect(WelcomeRail.badge(of: .projects, needs: machines, status: nil) == nil)
        #expect(WelcomeRail.badge(of: .machines, needs: machines, status: nil) == .count(2))
        #expect(WelcomeRail.badge(of: .machines, needs: none, status: nil) == nil)
        #expect(WelcomeRail.badge(of: .workflows, needs: three, status: dot) == nil)
        #expect(WelcomeRail.badge(of: .status, needs: three, status: dot) == .dot(dot))
        #expect(WelcomeRail.label(of: .projects, badge: .count(1)) == "Projects, 1 needs you")
        #expect(WelcomeRail.label(of: .status, badge: nil) == "Status")
    }

    /// #9328: Projects said 99+ and Machines 1 beside "Nothing needs you now". The badges
    /// count only what Needs you lists: its projects' links, its machine cards, its cards.
    @Test func theBadgesCountWhatNeedsYouLists() {
        func key(_ name: String) -> ProjectWindowKey { .folder(FolderKey(folder: URL(filePath: "/tmp/\(name)"))) }
        let counts = [("shop", 60), ("site", 20), ("api", 12), ("docs", 6), ("ops", 4), ("app", 2), ("idle", 0)]
        let needs = WelcomeRail.Needs(projects: counts.map { WelcomeRail.ProjectNeed(key: key($0), name: $0, count: $1) },
                                      machines: [MachineRef(rawValue: "build-01")], askingCards: 1)
        // A project with nothing is no link; the rest, most first.
        #expect(needs.projects.map(\.name) == ["shop", "site", "api", "docs", "ops", "app"])
        #expect(needs.sessions == 104)
        #expect(WelcomeRail.needsYouLine(sessions: needs.sessions, projects: needs.projects.count)
            == "104 sessions need you in 6 projects")
        // Projects: the links' counts and the card that asks; Machines: the machine cards.
        #expect(WelcomeRail.badge(of: .projects, needs: needs, status: nil)
            == .count(needs.projects.reduce(0) { $0 + $1.count } + needs.askingCards))
        #expect(WelcomeRail.badge(of: .machines, needs: needs, status: nil) == .count(needs.machines.count))
        #expect(WelcomeRail.projectNeedDetail(60) == "60 need you")
        #expect(WelcomeRail.projectNeedDetail(1) == "1 needs you")
        #expect(WelcomeRail.projectNeedHelp("shop") == "Open shop at Needs you")
        #expect(WelcomeRail.showMachine("build-01") == "Show build-01")
    }

    @Test func nothingNeedsYouHasNoLineAndNoBadge() {
        let needs = WelcomeRail.Needs(projects: [], machines: [], askingCards: 0)
        #expect(WelcomeRail.needsYouLine(sessions: 0, projects: 0) == nil)
        #expect(WelcomeRail.needsYouLine(sessions: 1, projects: 1) == "1 session needs you in 1 project")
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

    @Test func aStatusRowSaysAutopilotAndConnectors() {
        #expect(WelcomeRail.projectHealth(autopilot: .lowest, connectors: "3 connectors") == "Autopilot: On, all work · 3 connectors")
        #expect(WelcomeRail.projectHealth(autopilot: .off, connectors: nil) == "Autopilot off")
        #expect(WelcomeRail.projectHealth(autopilot: .high, connectors: "1 not answering")
            == "Autopilot: On, High and above · 1 not answering")
        #expect(WelcomeRail.projectHealth(autopilot: nil, connectors: nil) == "Not read yet")
    }
}
