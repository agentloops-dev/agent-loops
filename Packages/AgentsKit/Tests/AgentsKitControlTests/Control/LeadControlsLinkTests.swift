import Foundation
import Testing
@testable import AgentsKitCore

/// The Mac's link to the web page's lane and issue lead controls (#7949; tier Web + Mac link, #4937).
struct LeadControlsLinkTests {
    @Test func aLaneOpensOnTheWebInTheWindowsProject() throws {
        let place = try #require(LeadControlsLink.place(.lane, ref: "github:lane:example/shop#checkout", project: "folder:mac|/tmp/shop"))
        #expect(place == "/work/lanes/github%3Alane%3Aexample%2Fshop%23checkout?project=folder%3Amac%7C%2Ftmp%2Fshop")
        let url = try #require(BrowserOpening.pageURL("http://127.0.0.1:8792", place: place))
        #expect(url.fragment(percentEncoded: true) == place)
        #expect(LeadControlsLink.place(.lane, ref: "github:lane:example/shop#checkout")
            == "/work/lanes/github%3Alane%3Aexample%2Fshop%23checkout")
    }

    @Test func anIssueOpensItsOwnPage() {
        #expect(LeadControlsLink.place(.issue, ref: "github:example/shop#12") == "/work/issue/github%3Aexample%2Fshop%2312")
        #expect(LeadControlsLink.place(.issue, ref: "") == nil)
        #expect(LeadControlsLink.place(.lane, ref: "", project: "p") == nil)
    }

    @Test func itCarriesNoCodeOrToken() throws {
        let place = try #require(LeadControlsLink.place(.lane, ref: "github:lane:example/shop#checkout", project: "p1"))
        #expect(!place.contains("code="))
        #expect(!place.contains("token"))
    }
}
