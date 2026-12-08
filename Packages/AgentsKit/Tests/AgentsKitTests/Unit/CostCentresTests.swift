import Foundation
import Testing
@testable import AgentsKitCore

/// The Charge to pill's cost centre (#8970): the rules resolve as the control plane's
/// `spendreport.Resolver` does, and the chosen issue still wins over the centre.
@Suite("Cost centres")
struct CostCentresTests {
    private let centres = DaemonAPI.CostCentres(
        centres: [.init(id: "finance", name: "Finance"), .init(id: "eng", name: "Engineering")],
        rules: [
            .init(from: "2026-11-01", match: "project", value: "shop", centre: "eng"),
            .init(from: "2026-11-01", match: "feature", value: "feature:cost", centre: "finance"),
            .init(from: "2026-11-25", match: "feature", value: "feature:cost", centre: ""),
            .init(from: "2026-12-01", match: "person", value: "bea", centre: "finance"),
        ])

    @Test func theFeatureRuleWinsOverTheProject() {
        #expect(centres.centre(on: "2026-11-10", feature: "feature:cost", project: "shop")?.name == "Finance")
    }

    @Test func anEmptyCentreEndsTheRuleAndTheProjectApplies() {
        #expect(centres.centre(on: "2026-11-26", feature: "feature:cost", project: "shop")?.name == "Engineering")
    }

    @Test func aRuleAppliesFromItsDayOn() {
        #expect(centres.centre(on: "2026-10-31", feature: nil, project: "shop") == nil)
        #expect(centres.centre(on: "2026-11-30", feature: nil, project: "other", person: "bea") == nil)
        #expect(centres.centre(on: "2026-12-01", feature: nil, project: "other", person: "bea")?.name == "Finance")
    }

    @Test func theLaterRuleOfOneDayWins() {
        var later = centres
        later.rules.append(.init(from: "2026-11-01", match: "project", value: "shop", centre: "finance"))
        #expect(later.centre(on: "2026-11-01", feature: nil, project: "shop")?.name == "Finance")
    }

    @Test func readsTheControlPlanesObject() throws {
        let json = #"{"centres":[{"id":"eng","name":"Engineering","code":"P-1","holders":["bea"],"showPeople":false}],"#
            + #""rules":[{"from":"2026-11-01","match":"project","value":"shop","centre":"eng"}]}"#
        let read = try JSONDecoder().decode(DaemonAPI.CostCentres.self, from: Data(json.utf8))
        #expect(read.centre(on: "2026-12-08", feature: nil, project: "shop")?.name == "Engineering")
    }

    @Test func theDayIsUTC() {
        #expect(DaemonAPI.CostCentres.day(of: Date(timeIntervalSince1970: 1_800_000_000)) == "2027-01-15")
    }

    @Test func thePillShowsTheIssueElseTheCentreElseUnassigned() {
        let ref = SessionRefInput(key: SessionRefKey(provider: "github", instance: "github.com", scopeKind: "repository",
                                                     scopeID: "o/r", itemKind: "issue", itemID: "42"))
        #expect(SessionWorkRefs.chargePreview(refs: [ref], labels: [], prompt: "", costCentre: "Finance") == "#42")
        #expect(SessionWorkRefs.chargePreview(refs: nil, labels: [], prompt: "", costCentre: "Finance") == "Finance")
        #expect(SessionWorkRefs.chargePreview(refs: nil, labels: [], prompt: "", costCentre: nil) == "Unassigned")
    }
}
