import CoreGraphics
import Foundation
import Testing
@testable import AgentsKitCore

/// The machine's browser on a client (#3528): where a click lands in the page, what a key
/// says, and that what the client sends is what the schema says.
@Suite("Machine browser")
struct MachineBrowserTests {
    @Test func aClickLandsWhereThePageIsDrawn() {
        // An 800×600 page in a 400×600 view: drawn 400×300, 150 points down.
        let page = CGSize(width: 800, height: 600)
        let view = CGSize(width: 400, height: 600)
        #expect(MachineBrowser.fitted(page, in: view) == CGRect(x: 0, y: 150, width: 400, height: 300))
        #expect(MachineBrowser.pagePoint(CGPoint(x: 200, y: 300), in: view, page: page) == CGPoint(x: 400, y: 300))
        #expect(MachineBrowser.pagePoint(CGPoint(x: 0, y: 150), in: view, page: page) == .zero)
        // Above the page, and with no page yet: nowhere.
        #expect(MachineBrowser.pagePoint(CGPoint(x: 200, y: 100), in: view, page: page) == nil)
        #expect(MachineBrowser.pagePoint(CGPoint(x: 1, y: 1), in: view, page: .zero) == nil)
    }

    @MainActor
    @Test func scrollMovesTheFittedImageUntilTheNextFrame() async throws {
        let browser = MachineBrowser(client: DaemonClient(link: DisconnectedLink())) { _ in "Offline" }
        let view = CGSize(width: 400, height: 600)
        await browser.watch(session: UUID(), width: 400, height: 600, adding: true)
        browser.received(DaemonAPI.Notification.browserPageChanged,
                         try .encoding(DaemonAPI.BrowserPageState(status: .running)))
        var frame = DaemonAPI.BrowserFrame(image: Data([0xFF, 0xD8]), ack: 1, width: 800, height: 600)
        browser.received(DaemonAPI.Notification.browserFrame, try .encoding(frame))

        browser.send(.init(kind: .wheel, deltaX: -20, deltaY: 40))
        #expect(browser.scrollEcho(in: view) == CGSize(width: 10, height: -20))
        browser.send(.init(kind: .wheel, deltaY: 1000))
        #expect(browser.scrollEcho(in: view) == CGSize(width: 10, height: -75))

        // The page can produce the same pixels at its scroll limit.
        frame.ack += 1
        browser.received(DaemonAPI.Notification.browserFrame, try .encoding(frame))
        #expect(browser.scrollEcho(in: view) == .zero)
        browser.send(.init(kind: .wheel, deltaY: 40, modifiers: 2))
        #expect(browser.scrollEcho(in: view) == .zero)
        await browser.unwatch()
    }

    /// A link's address (#8881) waits for the host to answer its session's watch, and the newest wins.
    @MainActor
    @Test func aLinkWaitsForItsSessionsPane() async {
        let browser = MachineBrowser(client: DaemonClient(link: DisconnectedLink())) { _ in "Offline" }
        let session = UUID(), other = UUID()
        browser.open("http://localhost:3000/", for: session)
        browser.open("http://localhost:8080/docs", for: session)
        #expect(browser.addressAsked(for: session) == "http://localhost:8080/docs")
        // Another session's pane does not take it, and a watch that failed keeps it.
        await browser.watch(session: other, width: 400, height: 600, adding: true)
        #expect(browser.addressAsked(for: session) == "http://localhost:8080/docs")
        await browser.watch(session: session, width: 400, height: 600, adding: false)
        #expect(browser.addressAsked(for: session) == "http://localhost:8080/docs")
        #expect(browser.addressAsked(for: other) == nil)
        await browser.unwatch()
    }

    @Test(arguments: [
        "http://localhost:3000", "https://localhost/", "http://LOCALHOST:8080/docs", "http://localhost./",
        "http://app.localhost:3000/a?b=c", "http://127.0.0.1:8080/docs", "http://127.1.2.3/", "http://127.255.255.255:1",
        "http://[::1]:3000/", "http://[0:0:0:0:0:0:0:1]/", "http://0.0.0.0:8000/",
    ])
    func aLinkToTheMachinesOwnServerIsLoopback(_ link: String) throws {
        #expect(LoopbackLink.isLoopback(try #require(URL(string: link))))
    }

    @Test(arguments: [
        "https://example.com/", "http://localhost.example.com/", "http://notlocalhost:3000/", "http://128.0.0.1/",
        "http://127.0.0.256/", "http://127.0.0/", "http://10.0.0.1:3000/", "http://[::2]/", "http://192.168.1.127/",
        "ftp://localhost/", "file:///Users/a/localhost", "localhost:3000", "agents://agent/localhost", "mailto:a@localhost",
    ])
    func everyOtherLinkIsNot(_ link: String) throws {
        #expect(!LoopbackLink.isLoopback(try #require(URL(string: link))))
    }

    private struct DisconnectedLink: DaemonLink {
        func transport() async throws -> any LineTransport { throw DaemonClient.ConnectError.couldNotConnect }
    }

    @Test func aKeyIsNamedAsThePageNamesIt() {
        let a = BrowserKeys.input(down: true, characters: "a", bare: "a", macKeyCode: 0, modifiers: 0)
        #expect(a.key == "a" && a.code == "KeyA" && a.keyCode == 65 && a.text == "a" && a.type == "keyDown")
        let up = BrowserKeys.input(down: false, characters: "a", bare: "a", macKeyCode: 0, modifiers: 0)
        #expect(up.type == "keyUp" && up.text == nil)
        let shifted = BrowserKeys.input(down: true, characters: "A", bare: "A", macKeyCode: 0,
                                        modifiers: BrowserKeys.modifiers(option: false, control: false, command: false, shift: true))
        #expect(shifted.key == "A" && shifted.code == "KeyA" && shifted.text == "A" && shifted.modifiers == 8)
        let seven = BrowserKeys.input(down: true, characters: "7", bare: "7", macKeyCode: 26, modifiers: 0)
        #expect(seven.code == "Digit7" && seven.keyCode == 55)
        // Keys with no text: named, with the code Chromium acts on, and no text.
        let back = BrowserKeys.input(down: true, characters: "\u{7F}", bare: "\u{7F}", macKeyCode: 51, modifiers: 0)
        #expect(back.key == "Backspace" && back.keyCode == 8 && back.text == nil)
        let enter = BrowserKeys.input(down: true, characters: "\r", bare: "\r", macKeyCode: 36, modifiers: 0)
        #expect(enter.key == "Enter" && enter.keyCode == 13)
        let left = BrowserKeys.input(down: true, characters: "\u{F702}", bare: "\u{F702}", macKeyCode: 123, modifiers: 0)
        #expect(left.key == "ArrowLeft" && left.keyCode == 37 && left.text == nil)
        let space = BrowserKeys.input(down: true, characters: " ", bare: " ", macKeyCode: 49, modifiers: 0)
        #expect(space.code == "Space" && space.text == " ")
        // A shortcut types nothing.
        let command = BrowserKeys.input(down: true, characters: "a", bare: "a", macKeyCode: 0,
                                        modifiers: BrowserKeys.modifiers(option: false, control: false, command: true, shift: false))
        #expect(command.text == nil && command.modifiers == 4 && command.code == "KeyA")
    }

    @Test func whatTheClientSendsIsWhatTheSchemaSays() throws {
        let schema = try WireSchema(WireSchemaTests.readSchema())
        func check(_ value: some Encodable, _ name: String) throws {
            let json = try JSONValue.parse(JSONEncoder().encode(value))
            #expect(schema.errors(json, against: name) == [], "\(name)")
        }
        try check(DaemonAPI.BrowserWatchRequest(width: 400, height: 600), "BrowserWatchRequest")
        try check(DaemonAPI.BrowserAckRequest(ack: 3), "BrowserAckRequest")
        try check(DaemonAPI.BrowserNavigateRequest(action: .go, url: "example.com"), "BrowserNavigateRequest")
        try check(DaemonAPI.BrowserNavigateRequest(action: .back), "BrowserNavigateRequest")
        try check(DaemonAPI.BrowserInputRequest(kind: .mouse, type: "mousePressed", x: 1.5, y: 2, button: "left",
                                                clickCount: 1, modifiers: 0), "BrowserInputRequest")
        try check(DaemonAPI.BrowserInputRequest(kind: .wheel, x: 1, y: 2, deltaX: 0, deltaY: 40), "BrowserInputRequest")
        try check(BrowserKeys.input(down: true, characters: "a", bare: "a", macKeyCode: 0, modifiers: 0), "BrowserInputRequest")
        try check(DaemonAPI.BrowserInputRequest(kind: .text, text: "pasted"), "BrowserInputRequest")
        try check(DaemonAPI.BrowserPageState(status: .starting, detail: "Downloading Chromium"), "BrowserPageState")
        try check(DaemonAPI.BrowserWatchRequest(width: 400, height: 600, agent: UUID()), "BrowserWatchRequest")
        try check(DaemonAPI.BrowserPageState(status: .running, noTab: true, holder: UUID(), holderTitle: "Sign up"),
                  "BrowserPageState")
        try check(DaemonAPI.BrowserFrame(image: Data([0xFF, 0xD8]), ack: 1, width: 800, height: 600), "BrowserFrame")
        try check(DaemonAPI.BrowserInputResult(editing: true), "BrowserInputResult")
        try check(DaemonAPI.BrowserInputResult(), "BrowserInputResult")
        try check(DaemonAPI.BrowserInputRequest(kind: .edit, command: .cut), "BrowserInputRequest")
        try check(DaemonAPI.BrowserInputResult(copied: "selected"), "BrowserInputResult")
    }

    /// #5119: the usual editing shortcuts act in the page; the others stay the app's.
    @Test func editingShortcutsGoToThePage() {
        func edit(_ bare: String, shift: Bool = false, option: Bool = false, control: Bool = false,
                  command: Bool = true) -> DaemonAPI.BrowserEditCommand? {
            BrowserKeys.edit(bare: bare, command: command, shift: shift, option: option, control: control)
        }
        #expect(edit("a") == .selectAll)
        #expect(edit("c") == .copy)
        #expect(edit("x") == .cut)
        #expect(edit("z") == .undo)
        #expect(edit("z", shift: true) == .redo)
        #expect(edit("Z", shift: true) == .redo)
        for other in ["w", "q", ",", "v", "n"] { #expect(edit(other) == nil, "⌘\(other)") }
        #expect(edit("c", option: true) == nil)
        #expect(edit("a", control: true) == nil)
        #expect(edit("a", command: false) == nil)
    }

    /// A tap in a field of the page opens the keyboard: the host says so after the click.
    /// A host from before it said so answers {}, which says nothing.
    @Test func aClickSaysWhetherThePageWantsTheKeyboard() throws {
        let said = try JSONDecoder().decode(DaemonAPI.BrowserInputResult.self, from: Data(#"{"editing":true}"#.utf8))
        #expect(said.editing == true)
        let old = try JSONDecoder().decode(DaemonAPI.BrowserInputResult.self, from: Data("{}".utf8))
        #expect(old.editing == nil)
    }

    /// #3916: a session's pane shows its own tab and says who else holds the browser.
    @Test func aPaneSaysWhoElseHoldsTheBrowser() {
        let me = UUID(), other = UUID()
        #expect(DaemonAPI.BrowserPageState(status: .running, holder: other).otherHolder(than: me) == other)
        #expect(DaemonAPI.BrowserPageState(status: .running, holder: me).otherHolder(than: me) == nil)
        #expect(DaemonAPI.BrowserPageState(status: .running).otherHolder(than: me) == nil)
        #expect(DaemonAPI.BrowserPageState(status: .running, noTab: true).sessionHasNoTab)
        #expect(!DaemonAPI.BrowserPageState(status: .stopped, noTab: true).sessionHasNoTab)
    }

    @Test func anAgentKeepsWhenItUsedTheBrowser() throws {
        var agent = Agent(runtimeID: "claude", cwd: URL(fileURLWithPath: "/tmp/x"))
        agent.browserUsedAt = Date(timeIntervalSince1970: 1_800_000_000)
        let back = try StoreCoding.decoder.decode(Agent.self, from: StoreCoding.encoder.encode(agent))
        #expect(back.browserUsedAt == agent.browserUsedAt)
    }

    @Test func aStatusThisBuildDoesNotKnowIsStopped() throws {
        let s = try JSONDecoder().decode(DaemonAPI.BrowserPageState.self, from: Data(#"{"status":"paused"}"#.utf8))
        #expect(s.status == .stopped)
    }
}
