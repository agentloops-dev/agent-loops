import AgentsKitCore
import Foundation
import Testing

/// The page a Work window is keyed by (#5475).
struct WorkWindowKeyTests {
    private let ref = "github.com/acme/app#12"

    @Test func anItemsPageHasAWindowAndAListHasNone() {
        #expect(WorkWindowKey(WorkPlace(kind: .issue)) == nil)
        #expect(WorkWindowKey(WorkPlace(kind: .lanes, ref: ref)) == nil)
        #expect(WorkWindowKey(WorkPlace(kind: .pr, ref: ref)) == WorkWindowKey(kind: "pr", ref: ref))
    }

    @Test func thePageIsTheSameFromItsListAndFromItsFiles() {
        let key = WorkWindowKey(WorkPlace(kind: .pr, ref: ref, fromList: true))
        #expect(key == WorkWindowKey(WorkPlace(kind: .pr, ref: ref, files: true)))
        #expect(key?.place == WorkPlace(kind: .pr, ref: ref), "no Previous and Next in a window of its own")
    }

    @Test func aTimelineWindowOfAnOlderBuildOpensGoals() throws {
        // Work ▸ Timeline was removed (#10003): a window or a place kept by an older build opens Goals.
        let saved = Data(#"{"kind":"timeline","ref":""}"#.utf8)
        #expect(try JSONDecoder().decode(WorkWindowKey.self, from: saved).place == WorkPlace(kind: .goals))
        #expect(try JSONDecoder().decode(WorkList.Kind.self, from: Data(#""timeline""#.utf8)) == .goals)
        #expect(WorkList.Kind(rawValue: "lanes") == .lanes)
        #expect(WorkList.Kind(rawValue: "later") == nil)
    }

    @Test func aKindOfALaterBuildIsNoPageHere() throws {
        let saved = Data(#"{"kind":"later","ref":"d1"}"#.utf8)
        let key = try JSONDecoder().decode(WorkWindowKey.self, from: saved)
        #expect(key.place == nil && key.docRef == nil)
        #expect(try JSONDecoder().decode(WorkWindowKey.self, from: JSONEncoder().encode(key)) == key)
    }

    @Test func aDocsPageIsFoundByItsRef() {
        #expect(WorkWindowKey.doc("github:doc:acme/app#README.md").docRef == "github:doc:acme/app#README.md")
        #expect(WorkWindowKey.doc("notion:1").place == nil, "no item's page")
        #expect(WorkWindowKey(kind: "pr", ref: ref).docRef == nil)
        #expect(WorkWindowKey.doc("").docRef == nil)
    }

    @Test func aDocsLinkNamesTheNextDocOfItsFolder() {
        let doc = DaemonAPI.Doc(ref: "github:doc:acme/app#docs/a.md", title: "A", source: "/w", folder: "/w", path: "docs/a.md")
        #expect(DocsList.ref(of: doc, at: "docs/b.md") == "github:doc:acme/app#docs/b.md")
        let page = DaemonAPI.Doc(ref: "notion:1", title: "A", source: "mcp:notion")
        #expect(DocsList.ref(of: page, at: "docs/b.md") == nil)
    }

    @Test func aConversationsWindowIsFoundByItsKeyAndIsNoItemsPage() throws {
        let key = WorkWindowKey(conversation: "slack:C01")
        #expect(key.conversation == "slack:C01")
        #expect(key.place == nil)
        #expect(try JSONDecoder().decode(WorkWindowKey.self, from: JSONEncoder().encode(key)) == key)
        #expect(WorkWindowKey(conversation: "").conversation == nil)
        #expect(WorkWindowKey(kind: "pr", ref: ref).conversation == nil)
    }

    @Test func aSidebarRowsRootPageHasAWindow() throws {
        // #7255: Open in New Window on a list's row in the sidebar, not selected, opens the list.
        let issues = try #require(WorkWindowKey.page(WorkPlace(kind: .issue)))
        #expect(issues == .list(.issue))
        #expect(issues.place == WorkPlace(kind: .issue))
        #expect(WorkWindowKey.list(.lanes).place == WorkPlace(kind: .lanes))
        #expect(WorkWindowKey.page(WorkPlace(kind: .pr, ref: ref)) == WorkWindowKey(kind: "pr", ref: ref))
        #expect(WorkWindowKey.page(WorkPlace(kind: .pr, ref: ref, files: true)) == WorkWindowKey(kind: "pr", ref: ref))
        #expect(try JSONDecoder().decode(WorkWindowKey.self, from: JSONEncoder().encode(issues)) == issues)
    }

    @Test func docsAndMessagesListsAreNoItemsPage() {
        #expect(WorkWindowKey.docs.isDocs && WorkWindowKey.docs.docRef == nil && WorkWindowKey.docs.place == nil)
        #expect(WorkWindowKey.doc("notion:1").isDocs)
        #expect(WorkWindowKey.messagesList.isMessages && WorkWindowKey.messagesList.conversation == nil)
        #expect(WorkWindowKey.messagesList.place == nil)
        #expect(WorkWindowKey(conversation: "slack:C01").isMessages)
        #expect(!WorkWindowKey.list(.issue).isDocs && !WorkWindowKey.list(.issue).isMessages)
    }

    @Test func theTitleIsTheNumberAndTheItemsTitle() {
        #expect(WorkWindowKey.title("Fix the build", ref: ref) == "#12 Fix the build")
        #expect(WorkWindowKey.title("Fix the build #12", ref: ref) == "Fix the build #12")
        #expect(WorkWindowKey.title(nil, ref: ref) == "#12")
    }
}
