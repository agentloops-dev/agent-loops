import Foundation
import Testing
@testable import AgentsKitCore

/// Work's one row (#10393): the title and number, and each page's info line, with no cost or age.
struct WorkRowWordsTests {
    static func label(_ name: String) -> DaemonAPI.ForgeLabel { .init(name: name, color: nil) }

    @Test func titleLosesItsOwnNumber() {
        #expect(WorkRowWords.titleAndNumber("Checkout v2 #812", number: "#812") == ("Checkout v2", "#812"))
        #expect(WorkRowWords.titleAndNumber("Checkout v2", number: "#812") == ("Checkout v2", "#812"))
        #expect(WorkRowWords.titleAndNumber("v1.24.0", number: "v1.24.0") == ("v1.24.0", nil))
        #expect(WorkRowWords.titleAndNumber("Checkout", number: nil) == ("Checkout", nil))
    }

    @Test func issueSaysSizeThenPriorityOrOnHold() {
        let labels = [Self.label("feature:work"), Self.label("size:S")]
        #expect(WorkRowWords.issue(labels: labels, priority: "medium", name: nil, onHold: false) == "S · Medium")
        #expect(WorkRowWords.issue(labels: labels, priority: "medium", name: nil, onHold: true) == "S · On hold")
        #expect(WorkRowWords.issue(labels: [], priority: nil, name: nil, onHold: false) == nil)
        #expect(WorkRowWords.closedIssue(stateReason: "not_planned") == "Not planned")
    }

    @Test func pullRequestSaysWhatItDoesNow() {
        #expect(WorkRowWords.pullRequest(state: "open", draft: false, checks: "pending", review: nil) == "Checks running")
        #expect(WorkRowWords.pullRequest(state: "open", draft: true, checks: "failing", review: "review_required")
            == "Draft · Checks failing · Review required")
        #expect(WorkRowWords.pullRequest(state: "open", draft: false, checks: nil, review: nil) == "Open")
        #expect(WorkRowWords.pullRequest(state: "merged", draft: false, checks: "passing", review: nil) == "Merged")
    }

    @Test func releaseAndAutopilot() {
        #expect(WorkRowWords.release(latest: true, draft: false, status: nil, repo: nil) == "Latest")
        #expect(WorkRowWords.release(latest: false, draft: false, status: nil, repo: "agents") == "Release · agents")
        #expect(WorkRowWords.autopilot(values: "S · High", state: "Starts next") == "S · High · Starts next")
        #expect(WorkRowWords.autopilot(values: nil, state: "Running") == "Running")
    }

    @Test func deployRowSaysNoTime() {
        let t = WorkDeploysTests.target("web", "production", .production, labels: ["region": "eu"],
                                        live: [("v0.18.0", "aaa", 90, WorkDeploysTests.t0)], next: [("v0.19.0", .running)])
        #expect(WorkDeploys.rowTitle(t) == "web in production")
        #expect(WorkDeploys.rowNumber(t) == "v0.18.0")
        #expect(WorkDeploys.rowState(t) == .deploying)
        #expect(WorkDeploys.rowInfo(t) == "Live · 90 % · Deploying v0.19.0 · region eu")
        let none = WorkDeploysTests.target("docs", "pages", .production)
        #expect(WorkDeploys.rowInfo(none) == "Nothing live")
        #expect(WorkDeploys.rowState(none) == .none)
    }
}
