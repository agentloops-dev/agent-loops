import Foundation
import Testing
@testable import AgentsKitCore

/// A project window's Back and Forward (#9314): from an issue or a pull request back to its list.
@Suite("Window history")
struct WindowHistoryTests {
    private let there: (PagePlace) -> Bool = { _ in true }
    private let issues = WorkPlace(kind: .issue)

    private func item(_ ref: String, fromList: Bool = true) -> WorkPlace {
        WorkPlace(kind: .issue, ref: ref, fromList: fromList)
    }

    @Test func openThenBackIsTheList() {
        var h = WindowHistory()
        h.show(.work(.issue))
        h.showWork(item("o/r#1"))
        #expect(h.workPlace == item("o/r#1"))
        #expect(h.before(isThere: there).map(WindowHistory.workTitle) == "Issues")

        #expect(h.back(isThere: there) == .work(.issue))
        #expect(h.workPlace == issues)
        #expect(!h.canGoBack(isThere: there))
        // Forward opens the item again.
        #expect(h.forward(isThere: there) == .work(.issue))
        #expect(h.workPlace == item("o/r#1"))
    }

    @Test func openThenLinkThenBackTwice() {
        var h = WindowHistory()
        h.show(.work(.issue))
        h.showWork(item("o/r#1"))
        h.showWork(WorkPlace(kind: .pr, ref: "o/r#2"))
        #expect(h.before(isThere: there).map(WindowHistory.workTitle) == "#1")

        _ = h.back(isThere: there)
        #expect(h.workPlace == item("o/r#1"))
        _ = h.back(isThere: there)
        #expect(h.workPlace == issues)
        #expect(!h.canGoBack(isThere: there))
    }

    @Test func aSectionChangeGoesBackToTheItem() {
        var h = WindowHistory()
        let mac = SidebarItem.machine(.mac)
        h.show(.work(.issue))
        h.showWork(item("o/r#1"))
        h.show(mac)

        #expect(h.back(isThere: there) == .work(.issue))
        #expect(h.workPlace == item("o/r#1"))
        #expect(h.forward(isThere: there) == mac)
    }

    @Test func anotherListsRowShowsThatList() {
        var h = WindowHistory()
        h.show(.work(.next))
        h.showWork(item("o/r#1", fromList: false))
        h.show(.work(.issue))
        #expect(h.workPlace == issues)
    }

    @Test func anItemOpenedFromAnotherPageGoesBackToIt() {
        var h = WindowHistory()
        let chat = SidebarItem.session(UUID())
        h.show(chat)
        h.showWork(WorkPlace(kind: .pr, ref: "o/r#2"), picking: .work(.pr))
        #expect(h.pick == .work(.pr))
        #expect(h.back(isThere: there) == chat)
    }

    @Test func previousAndNextDoNotGoOnTheHistory() {
        var h = WindowHistory()
        h.show(.work(.issue))
        h.showWork(item("o/r#1"))
        var work = h.work
        work.replace(item("o/r#3"))
        h.setWork(work)
        #expect(h.workPlace == item("o/r#3"))
        _ = h.back(isThere: there)
        #expect(h.workPlace == issues)
    }

    @Test func aPickedCardIsNoPlace() {
        var h = WindowHistory()
        h.show(.events)
        h.show(.card("need-1"))
        h.show(.work(.issue))
        #expect(h.back(isThere: there) == .events)
    }

    @Test func aPlaceThatIsGoneIsSkipped() {
        var h = WindowHistory()
        let gone = SidebarItem.session(UUID())
        h.show(.work(.issue))
        h.show(gone)
        h.show(.events)
        #expect(h.back { $0.item != gone } == .work(.issue))
    }

    // #9471: Docs and Messages go Back and Forward with the window's buttons, not their own.

    @Test func aDocGoesBackToTheDocsList() {
        var h = WindowHistory()
        h.show(.events)
        h.show(.docs)
        h.showDocs(DocsPlace(ref: "repo:README.md"))
        #expect(h.back(isThere: there) == .docs)
        #expect(h.docs == DocsPlace())
        #expect(h.forward(isThere: there) == .docs)
        #expect(h.docs == DocsPlace(ref: "repo:README.md"))
        _ = h.back(isThere: there)
        #expect(h.back(isThere: there) == .events)
    }

    @Test func theDocsListNotedAgainIsNoNewPlace() {
        var h = WindowHistory()
        h.show(.events)
        h.show(.docs)
        h.showDocs(DocsPlace())
        #expect(h.back(isThere: there) == .events)
        #expect(!h.canGoBack(isThere: there))
    }

    @Test func aConversationGoesBackToMessages() {
        var h = WindowHistory()
        h.show(.messages)
        h.showConversation("slack:C1")
        #expect(h.back(isThere: there) == .messages)
        #expect(h.conversation == nil)
        #expect(h.forward(isThere: there) == .messages)
        #expect(h.conversation == "slack:C1")
    }

    @Test func anotherPageKeepsTheOpenConversation() {
        var h = WindowHistory()
        h.show(.messages)
        h.showConversation("slack:C1")
        h.show(.events)
        #expect(h.back(isThere: there) == .messages)
        #expect(h.conversation == "slack:C1")
    }
}
