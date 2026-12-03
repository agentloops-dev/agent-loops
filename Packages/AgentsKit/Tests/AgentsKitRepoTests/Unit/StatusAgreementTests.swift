import Foundation
import Testing
@testable import AgentsKitCore

/// The card's status and the sidebar's group agree on every state (#8228, epic #8227).
///
/// `StatusShape` gives the mark on the Mac's row and the Remote's card; `AgentGroup` gives the
/// sidebar's heading, and `SidebarSmartRow.home` the smart group above it. Each decides "needs a
/// person" by itself. This runs both over the full cross-product of what they read (state,
/// report, outcome asked, event wait, ending, allowance, coming back) and pins the answers to
/// `Fixtures/web/status/agreement.json`. `Web/test/statusAgreement.test.mjs` runs the web's
/// `shapeOf`, `groupOf` and `home` over the same rows, and the TLA+ model of the lifecycle
/// (#8229) reads the same table.
///
/// The file is written the way the other web fixtures are:
///
///     AGENTS_WRITE_WEB_FIXTURES=1 swift test --package-path Packages/AgentsKit --filter WebFixtures
extension WebFixturesTests {
    /// The shape and the groups that agree with it: one group for each shape, and Archived
    /// drawn with the stop mark.
    static let agreeing: [(StatusShape, [AgentGroup])] = [
        (.working, [.running]), (.needsYou, [.needsAttention]), (.waiting, [.waiting]),
        (.done, [.finished]), (.stopped, [.stopped, .archived]),
    ]

    /// Where the two differ by design, and why. A row that disagrees for any other reason is a
    /// mistake, and this test fails on it.
    static let byDesign: [(String, String)] = [
        ("comingBack", "Only StatusShape reads isComingBack: the daemon is bringing the chat back after a restart, "
            + "so the card shows the spinner, while the record (and so the group) still reads what it was until the pick-up lands."),
        ("outcomeAsked", "Only AgentGroup reads outcomeAsked for a running session: a turn that answers the app's "
            + "question about how it went keeps the session where it was in the sidebar, while the card shows that a turn is going."),
    ]

    /// Where the two differ by mistake, with the bug that tracks it. Every row still runs and is
    /// still pinned; the mark only says the difference is known. When the bug is fixed, write the
    /// table again and remove the entry: an entry that marks no row fails.
    static let knownBugs: [(String, String)] = [
        ("8314", "A finished session with no report, asked how it went, whose ending is not endTurn: AgentGroup "
            + "puts it under Needs you (outcomeAsked && report == nil), StatusShape shows Done or Waiting "
            + "(endingIsUnaccountedFor also needs endTurn)."),
    ]

    /// The values of each input, named, with the JSON each puts on the agent.
    static var agreementParts: (reports: [(String, WorkReport?)], waits: [(String, EventWait?)],
                                endings: [EndedReason?], allowance: ContinueWhenBack) {
        (reports: [
            ("none", nil), ("done", report(.done)), ("nothingToDo", report(.nothingToDo)),
            ("needsAnswer", report(.needsAnswer)),
            ("waitingOnAgents", report(.waiting, block: Block(waits: [Wait(agentID: id(77), nameAtReport: "Build")]))),
            ("waitingOnNothing", report(.waiting)),
         ],
         waits: [("none", nil), ("open", openWait), ("ended", endedWait), ("forPerson", personWait)],
         endings: [nil, .endTurn, .cancelled, .stoppedByAgent, .stoppedByAdmin, .allowanceSpent],
         allowance: ContinueWhenBack(at: at(60), resetKnown: true))
    }

    static let agreementColumns = ["state", "report", "outcomeAsked", "eventWait", "endedReason", "allowance",
                                   "isComingBack", "shape", "group", "smart", "why"]

    /// Why a shape and a group disagree: nil when they agree, a key of `byDesign` or of
    /// `knownBugs`, or "mistake".
    static func disagreement(_ shape: StatusShape, _ group: AgentGroup, agent: Agent, isComingBack: Bool) -> String? {
        if agreeing.first(where: { $0.0 == shape })?.1.contains(group) == true { return nil }
        if isComingBack { return "comingBack" }
        if agent.state == .running, agent.outcomeAsked { return "outcomeAsked" }
        if agent.state == .finished, agent.report == nil, agent.outcomeAsked, agent.endedReason != .endTurn {
            return "8314"
        }
        return "mistake"
    }

    /// The table, as the file holds it: one row a line, so a change reads as the rows it moved.
    static func agreementTable() throws -> String {
        let parts = agreementParts
        let compact = JSONEncoder()
        compact.outputFormatting = [.sortedKeys, .withoutEscapingSlashes]
        func json(_ value: JSONValue) throws -> String { String(decoding: try compact.encode(value), as: UTF8.self) }

        let base = agent(1, .starting)
        var rows: [String] = []
        for state in AgentState.allCases {
            for (reportName, report) in parts.reports {
                for outcomeAsked in [false, true] {
                    for (waitName, wait) in parts.waits {
                        for ending in parts.endings {
                            for allowance in [false, true] {
                                for isComingBack in [false, true] {
                                    var agent = base
                                    agent.state = state
                                    agent.report = report
                                    agent.outcomeAsked = outcomeAsked
                                    agent.eventWait = wait
                                    agent.endedReason = ending
                                    agent.continueWhenBack = allowance ? parts.allowance : nil
                                    let shape = StatusShape(row: agent, isComingBack: isComingBack)
                                    let group = agent.group()
                                    let smart = SidebarSmartRow.home(of: agent, in: group, isPinned: false)
                                    let why = disagreement(shape, group, agent: agent, isComingBack: isComingBack)
                                    let row: [JSONValue] = [
                                        .string(state.rawValue), .string(reportName), .bool(outcomeAsked),
                                        .string(waitName), ending.map { .string($0.rawValue) } ?? .null, .bool(allowance),
                                        .bool(isComingBack), .string(name(of: shape)), .string(group.rawValue),
                                        smart.map { .string($0.rawValue) } ?? .null, why.map(JSONValue.string) ?? .null,
                                    ]
                                    rows.append(try json(.array(row)))
                                }
                            }
                        }
                    }
                }
            }
        }

        func object(_ pairs: [(String, JSONValue)]) -> JSONValue {
            .object(Dictionary(uniqueKeysWithValues: pairs))
        }
        let header: [(String, JSONValue)] = [
            ("about", .string("Every combination of what StatusShape (the card) and AgentGroup (the sidebar) read, "
                + "with the shape, the group and the smart group (SidebarSmartRow.home, not pinned) Swift gives. "
                + "Written by StatusAgreementTests (#8228); do not edit by hand. To make a row's agent, take parts.base "
                + "and set state, report (parts.report), outcomeAsked, eventWait (parts.eventWait), endedReason, and "
                + "continueWhenBack (parts.continueWhenBack) when allowance is true; a null part is left out. "
                + "why is null when the shape and the group agree (see agree), else a key of byDesign, or of knownBugs (the issue that tracks it).")),
            ("columns", .array(agreementColumns.map(JSONValue.string))),
            ("agree", object(agreeing.map { (name(of: $0.0), .array($0.1.map { .string($0.rawValue) })) })),
            ("byDesign", object(byDesign.map { ($0.0, .string($0.1)) })),
            ("knownBugs", object(knownBugs.map { ($0.0, .string($0.1)) })),
            ("parts", object([
                ("base", try encode(base)),
                ("report", object(try parts.reports.map { ($0.0, try $0.1.map(encode) ?? .null) })),
                ("eventWait", object(try parts.waits.map { ($0.0, try $0.1.map(encode) ?? .null) })),
                ("continueWhenBack", try encode(parts.allowance)),
            ])),
        ]
        var lines = ["{"]
        for (key, value) in header { lines.append("  \(try json(.string(key))): \(try json(value)),") }
        lines.append("  \"rows\": [")
        lines.append(rows.map { "    " + $0 }.joined(separator: ",\n"))
        lines.append("  ]")
        lines.append("}")
        return lines.joined(separator: "\n") + "\n"
    }

    @Test func statusAgreement() throws {
        let table = try Self.agreementTable()
        let url = Self.folder.appending(path: "status/agreement.json")
        if Self.writing {
            try Data(table.utf8).write(to: url)
        } else {
            let held = try String(contentsOf: url, encoding: .utf8)
            #expect(held == table, "status/agreement.json differs from what Swift does; run AGENTS_WRITE_WEB_FIXTURES=1 swift test --filter WebFixtures")
        }

        let parsed = try JSONValue.parse(Data(table.utf8))
        let rows = parsed["rows"]?.arrayValue ?? []
        let why = Self.agreementColumns.firstIndex(of: "why")!
        let group = Self.agreementColumns.firstIndex(of: "group")!
        let smart = Self.agreementColumns.firstIndex(of: "smart")!
        // Every combination, once.
        let parts = Self.agreementParts
        let combinations = AgentState.allCases.count * parts.reports.count * 2 * parts.waits.count * parts.endings.count * 2 * 2
        #expect(rows.count == combinations)
        let whys = Set(rows.compactMap { $0.arrayValue?[why].stringValue })
        for (bug, _) in Self.knownBugs {
            #expect(whys.contains(bug), "#\(bug) marks no row: it is fixed, so remove it from knownBugs")
        }
        for row in rows {
            let cells = row.arrayValue ?? []
            // The card and the sidebar agree, or differ only where the fixture says why.
            let mistake = JSONValue.string("mistake")
            #expect(cells[why] != mistake, "the card and the sidebar disagree: \(row)")
            // Needs You lists exactly the sessions under the Needs you heading: none asks to be
            // archived or is pinned here, so nothing else puts one there.
            let needsYou: Bool = cells[group] == JSONValue.string(AgentGroup.needsAttention.rawValue)
            let listed: Bool = cells[smart] == JSONValue.string(SidebarSmartRow.needsYou.rawValue)
            #expect(listed == needsYou, "smart group: \(row)")
        }
    }
}
