import CoreGraphics
import Foundation
import Observation

/// A window's view of one machine's browser (#3528, spike #3527): the page an agent drives,
/// as a screencast from that machine's host, and the person's clicks, keys and the bar's
/// buttons sent back to it.
///
/// One per host per window. Each pane that shows it says `watch` while on screen and
/// `unwatch` when it goes; the host sends frames while any does. A watch names the pane's
/// session, and the host shows that session's own tab (#3916). A frame is acked as it
/// lands, so the host sends the next only then, and a slow link gets fewer frames rather
/// than a backlog.
@MainActor
@Observable
public final class MachineBrowser {
    public private(set) var state = DaemonAPI.BrowserPageState(status: .stopped)
    /// The newest frame: a JPEG, and the page's size in CSS pixels.
    public private(set) var frame: DaemonAPI.BrowserFrame?
    /// The provisional translation of the current JPEG, in page pixels.
    public private(set) var scrollEcho: CGPoint = .zero
    /// A call that failed, said under the page; cleared by the next one that works.
    public private(set) var problem: String?
    /// What the host said after the person's last click: whether the page's focus is in a
    /// field that takes text, so a touch pane opens or closes its keyboard. Each click makes a
    /// new one, so a second tap in a field opens the keyboard again after the person hid it.
    public private(set) var editing: PageEditing?
    /// Where a copy or cut from the page goes: the client's clipboard (#5119). Called with
    /// the page's selected text, only when there is some.
    @ObservationIgnored public var copied: (@MainActor (String) -> Void)?

    private let client: DaemonClient
    private let describe: @MainActor (any Error) -> String
    /// How many panes watch, and the size the last one asked for.
    @ObservationIgnored private var watchers = 0
    @ObservationIgnored private var size: (width: Int, height: Int) = (0, 0)
    /// The session whose tab the last watch asked for.
    @ObservationIgnored private var session: UUID?
    /// The person's input, sent one call at a time, in order.
    @ObservationIgnored private var outbox: [DaemonAPI.BrowserInputRequest] = []
    @ObservationIgnored private var sender: Task<Void, Never>?
    @ObservationIgnored private var scrollEchoTimer: Task<Void, Never>?
    /// The address a link asked for (#8881), by session, until that session's pane watches.
    @ObservationIgnored private var asked: [UUID: String] = [:]
    /// The host answered the watch of `session`: it takes an address for that session now.
    @ObservationIgnored private var answered = false

    public init(client: DaemonClient, describe: @escaping @MainActor (any Error) -> String) {
        self.client = client
        self.describe = describe
    }

    /// A pane of `session` came on screen at this size, in points, or changed size.
    public func watch(session: UUID, width: Int, height: Int, adding: Bool) async {
        if adding { watchers += 1 }
        guard watchers > 0, width > 0, height > 0 else { return }
        clearScrollEcho()
        size = (width, height)
        if self.session != session {
            // Another session's page is not this one's.
            self.session = session
            frame = nil
        }
        await sayWatch()
    }

    private func sayWatch() async {
        answered = false
        do {
            state = try await client.call(DaemonAPI.Method.browserWatch,
                                          DaemonAPI.BrowserWatchRequest(width: size.width, height: size.height, agent: session),
                                          returning: DaemonAPI.BrowserPageState.self)
            if state.sessionHasNoTab { frame = nil }
            problem = nil
        } catch {
            problem = describe(error)
            return
        }
        // The host takes an address for the watcher's own session, so a link's address
        // goes only after the watch (#8881).
        answered = true
        await goToAsked()
    }

    /// A link to a server on this machine (#8881, `LoopbackLink`): `session`'s tab goes to
    /// `address`, now when its pane watches, else when it next does. The client shows the
    /// pane; the newest address asked for is the one that opens.
    public func open(_ address: String, for session: UUID) {
        asked[session] = address
        guard watchers > 0, self.session == session, answered else { return }
        Task { await self.goToAsked() }
    }

    private func goToAsked() async {
        guard let session, let address = asked.removeValue(forKey: session) else { return }
        await navigate(.go, to: address)
    }

    /// The address `open` holds for `session` until its pane watches.
    public func addressAsked(for session: UUID) -> String? { asked[session] }

    /// A pane went off screen. The last one to go stops the frames.
    public func unwatch() async {
        guard watchers > 0 else { return }
        watchers -= 1
        clearScrollEcho()
        guard watchers == 0 else { return }
        frame = nil
        _ = try? await client.call(DaemonAPI.Method.browserUnwatch, DaemonAPI.Empty())
    }

    /// A new connection: the host forgot this window's watch with the old one.
    public func rewatchIfWatching() async {
        guard watchers > 0, size.width > 0 else { return }
        await sayWatch()
    }

    /// browser/frame or browser/pageChanged from this host.
    public func received(_ method: String, _ params: JSONValue?) {
        switch method {
        case DaemonAPI.Notification.browserFrame:
            guard watchers > 0, let f = try? params?.decode(DaemonAPI.BrowserFrame.self) else { return }
            clearScrollEcho()
            frame = f
            Task { _ = try? await self.client.call(DaemonAPI.Method.browserAck, DaemonAPI.BrowserAckRequest(ack: f.ack)) }
        case DaemonAPI.Notification.browserPageChanged:
            guard let s = try? params?.decode(DaemonAPI.BrowserPageState.self) else { return }
            if s.url != state.url || s.status != .running || s.sessionHasNoTab { clearScrollEcho() }
            state = s
            if s.status != .running || s.sessionHasNoTab { frame = nil }
        default:
            break
        }
    }

    /// The person's input, queued and sent in order. A move waiting behind another move is
    /// replaced by it: only where the pointer is now matters.
    public func send(_ input: DaemonAPI.BrowserInputRequest) {
        guard state.status == .running else { return }
        if input.kind == .wheel, let frame, input.modifiers ?? 0 == 0 {
            echoScroll(input, in: frame)
        } else if input.kind != .mouse || input.type != "mouseMoved" {
            clearScrollEcho()
        }
        if input.kind == .mouse, input.type == "mouseMoved", let last = outbox.last,
           last.kind == .mouse, last.type == "mouseMoved" {
            outbox[outbox.count - 1] = input
        } else {
            outbox.append(input)
        }
        guard sender == nil else { return }
        sender = Task { await self.drain() }
    }

    private func drain() async {
        while !outbox.isEmpty {
            let next = outbox.removeFirst()
            do {
                let said = try await client.call(DaemonAPI.Method.browserInput, next,
                                                 returning: DaemonAPI.BrowserInputResult.self)
                if let field = said.editing {
                    editing = PageEditing(inField: field, click: (editing?.click ?? 0) + 1)
                }
                if let text = said.copied, !text.isEmpty { copied?(text) }
                problem = nil
            } catch {
                // Input queued behind a failure is not sent later, out of context.
                outbox.removeAll()
                clearScrollEcho()
                problem = describe(error)
            }
        }
        sender = nil
    }

    /// Take over in the browser's own window (#7259): on the Mac that runs the browser, the
    /// window with `session`'s tab comes onto the screen. It says the host's answer: the
    /// window's name and the browser's pid, for the Mac app to bring to the front; nil when
    /// the host cannot (the screen is another agent's, the browser has no window here): the
    /// take over shows the screencast then.
    public func showWindow(session: UUID) async -> DaemonAPI.BrowserWindowResult? {
        do {
            let said = try await client.call(DaemonAPI.Method.browserWindow,
                                             DaemonAPI.BrowserWindowRequest(agent: session, show: true),
                                             returning: DaemonAPI.BrowserWindowResult.self)
            return said.shown ? said : nil
        } catch {
            return nil
        }
    }

    /// The take over in the browser's own window ended: the window goes back below the screen.
    public func putBackWindow(session: UUID) async {
        _ = try? await client.call(DaemonAPI.Method.browserWindow,
                                   DaemonAPI.BrowserWindowRequest(agent: session, show: false),
                                   returning: DaemonAPI.BrowserWindowResult.self)
    }

    /// Back, Forward, Reload, or an address typed in the bar.
    public func navigate(_ action: DaemonAPI.BrowserNavigateAction, to address: String? = nil) async {
        clearScrollEcho()
        do {
            _ = try await client.call(DaemonAPI.Method.browserNavigate,
                                      DaemonAPI.BrowserNavigateRequest(action: action, url: address))
            problem = nil
        } catch {
            problem = describe(error)
        }
    }

    private func echoScroll(_ input: DaemonAPI.BrowserInputRequest, in frame: DaemonAPI.BrowserFrame) {
        let x = input.deltaX ?? 0
        let y = input.deltaY ?? 0
        guard x.isFinite, y.isFinite, x != 0 || y != 0 else { return }
        // The JPEG cannot show new pixels. Limit the exposed area and restore it if
        // the page produces no frame, for example when the scroll reaches an edge.
        let limitX = frame.width / 4
        let limitY = frame.height / 4
        scrollEcho = CGPoint(x: min(max(scrollEcho.x - x, -limitX), limitX),
                             y: min(max(scrollEcho.y - y, -limitY), limitY))
        guard scrollEchoTimer == nil else { return }
        scrollEchoTimer = Task { [weak self] in
            try? await Task.sleep(for: .milliseconds(300))
            guard !Task.isCancelled else { return }
            self?.clearScrollEcho()
        }
    }

    private func clearScrollEcho() {
        scrollEchoTimer?.cancel()
        scrollEchoTimer = nil
        if scrollEcho != .zero { scrollEcho = .zero }
    }

    /// Scale the translation by the same factor as the fitted JPEG.
    public func scrollEcho(in view: CGSize) -> CGSize {
        guard scrollEcho != .zero, let frame, frame.width > 0 else { return .zero }
        let page = CGSize(width: frame.width, height: frame.height)
        let scale = Self.fitted(page, in: view).width / page.width
        return CGSize(width: scrollEcho.x * scale, height: scrollEcho.y * scale)
    }

    /// Where in the page a point of the view is, in CSS pixels, when the page is drawn to
    /// fit the view and centred in it; nil outside the page.
    public nonisolated static func pagePoint(_ point: CGPoint, in view: CGSize, page: CGSize) -> CGPoint? {
        let fit = fitted(page, in: view)
        guard fit.width > 0, fit.height > 0, fit.contains(point) else { return nil }
        return CGPoint(x: (point.x - fit.minX) * page.width / fit.width,
                       y: (point.y - fit.minY) * page.height / fit.height)
    }

    /// The rectangle a page of this size takes when drawn to fit the view, centred.
    public nonisolated static func fitted(_ page: CGSize, in view: CGSize) -> CGRect {
        guard page.width > 0, page.height > 0, view.width > 0, view.height > 0 else { return .zero }
        let scale = min(view.width / page.width, view.height / page.height)
        let size = CGSize(width: page.width * scale, height: page.height * scale)
        return CGRect(x: (view.width - size.width) / 2, y: (view.height - size.height) / 2,
                      width: size.width, height: size.height)
    }
}

/// Whether a click left the page's focus in a field that takes text, and which click it was.
public struct PageEditing: Hashable, Sendable {
    public var inField: Bool
    public var click: Int
}

/// A key on a Mac keyboard as the page's key events name it (#3528): the DOM `key` and
/// `code`, and the Windows virtual key code Chromium needs to act on keys with no text.
public enum BrowserKeys {
    /// Keys with no text, by the Mac's virtual key code.
    static let named: [UInt16: (key: String, code: String, keyCode: Int)] = [
        36: ("Enter", "Enter", 13), 76: ("Enter", "NumpadEnter", 13), 48: ("Tab", "Tab", 9),
        51: ("Backspace", "Backspace", 8), 117: ("Delete", "Delete", 46), 53: ("Escape", "Escape", 27),
        123: ("ArrowLeft", "ArrowLeft", 37), 124: ("ArrowRight", "ArrowRight", 39),
        125: ("ArrowDown", "ArrowDown", 40), 126: ("ArrowUp", "ArrowUp", 38),
        115: ("Home", "Home", 36), 119: ("End", "End", 35), 116: ("PageUp", "PageUp", 33),
        121: ("PageDown", "PageDown", 34), 49: (" ", "Space", 32),
    ]

    /// The editing command a ⌘ shortcut is in the page (#5119): ⌘A, ⌘C, ⌘X, ⌘Z and ⇧⌘Z.
    /// `bare` is the key's letter with no modifier. Nil for a shortcut that stays the app's.
    public static func edit(bare: String, command: Bool, shift: Bool, option: Bool, control: Bool)
        -> DaemonAPI.BrowserEditCommand? {
        guard command, !option, !control else { return nil }
        switch (bare.lowercased(), shift) {
        case ("a", false): return .selectAll
        case ("c", false): return .copy
        case ("x", false): return .cut
        case ("z", false): return .undo
        case ("z", true): return .redo
        default: return nil
        }
    }

    /// The modifier bits CDP takes: Alt 1, Control 2, Meta 4, Shift 8.
    public static func modifiers(option: Bool, control: Bool, command: Bool, shift: Bool) -> Int {
        (option ? 1 : 0) | (control ? 2 : 0) | (command ? 4 : 0) | (shift ? 8 : 0)
    }

    /// A key going down or up. `characters` is what it types, `bare` what it types with no
    /// modifier but Shift (the key's own letter), `macKeyCode` the Mac's virtual key code.
    public static func input(down: Bool, characters: String, bare: String, macKeyCode: UInt16,
                             modifiers: Int) -> DaemonAPI.BrowserInputRequest {
        let type = down ? "keyDown" : "keyUp"
        if let n = named[macKeyCode] {
            // Space types a space; the others type nothing.
            let text = down && n.key == " " ? " " : nil
            return DaemonAPI.BrowserInputRequest(kind: .key, type: type, key: n.key, code: n.code,
                                                 keyCode: n.keyCode, text: text, modifiers: modifiers)
        }
        let letter = bare.first.map(String.init) ?? characters
        var code: String?
        var keyCode: Int?
        if let c = letter.uppercased().unicodeScalars.first, letter.count == 1 {
            if ("A"..."Z").contains(Character(c)) {
                code = "Key\(Character(c))"
                keyCode = Int(c.value)
            } else if ("0"..."9").contains(Character(c)) {
                code = "Digit\(Character(c))"
                keyCode = Int(c.value)
            }
        }
        // Text goes only with a key that types: not with Command or Control held.
        let types = down && modifiers & (2 | 4) == 0 && !characters.isEmpty
            && characters.unicodeScalars.allSatisfy { $0.value >= 0x20 && !(0xF700...0xF8FF).contains($0.value) }
        return DaemonAPI.BrowserInputRequest(kind: .key, type: type, key: characters.isEmpty ? letter : characters,
                                             code: code, keyCode: keyCode, text: types ? characters : nil,
                                             modifiers: modifiers)
    }
}
