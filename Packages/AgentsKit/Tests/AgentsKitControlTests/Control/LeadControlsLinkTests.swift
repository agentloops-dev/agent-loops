import Foundation
import Testing
@testable import AgentsKitCore

/// The Mac's link to the web page's issue lead controls (#7949; tier Web + Mac link, #4937).
struct LeadControlsLinkTests {
    @Test func anIssueOpensItsOwnPage() throws {
        let place = try #require(LeadControlsLink.place(.issue, ref: "github:example/shop#12"))
        #expect(place == "/work/issue/github%3Aexample%2Fshop%2312")
        let url = try #require(BrowserOpening.pageURL("http://127.0.0.1:8792", place: place))
        #expect(url.fragment(percentEncoded: true) == place)
        #expect(LeadControlsLink.place(.issue, ref: "") == nil)
    }

    @Test func itCarriesNoCodeOrToken() throws {
        let place = try #require(LeadControlsLink.place(.issue, ref: "github:example/shop#12"))
        #expect(!place.contains("code="))
        #expect(!place.contains("token"))
    }
}
