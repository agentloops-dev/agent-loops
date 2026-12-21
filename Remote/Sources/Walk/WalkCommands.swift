#if DEBUG && targetEnvironment(simulator)
import AgentsKitCore
import Darwin
import Foundation
import UIKit

/// What the Remote's walk socket does (#1182), on the main thread, in this process: the
/// window draws itself into a PNG, reads its own accessibility tree, and presses and types
/// into its own elements. The same verbs and replies as the Mac's (#1172), less the ones a
/// phone has no use for (the menu bar, window sizes, folding). A `Menu`'s menu opens and
/// runs its items through `press` (#4381).
@MainActor
enum WalkCommands {
    private static var markedFirstList = false

    /// Log once when a real session row has appeared and the main run loop is idle.
    static func markFirstList() {
        guard !markedFirstList, ProcessInfo.processInfo.arguments.contains(WalkServer.argument) else { return }
        markedFirstList = true
        var info = kinfo_proc()
        var size = MemoryLayout<kinfo_proc>.stride
        var name: [Int32] = [CTL_KERN, KERN_PROC, KERN_PROC_PID, getpid()]
        guard sysctl(&name, 4, &info, &size, nil, 0) == 0 else {
            note("perf first-list unavailable (process start time)")
            return
        }
        let start = info.kp_proc.p_un.__p_starttime
        let started = Date(timeIntervalSince1970: Double(start.tv_sec) + Double(start.tv_usec) / 1_000_000)
        let observer = CFRunLoopObserverCreateWithHandler(nil, CFRunLoopActivity.beforeWaiting.rawValue,
                                                          false, CFIndex.max) { _, _ in
            let milliseconds = Int(Date().timeIntervalSince(started) * 1000)
            note("perf first-list \(milliseconds) ms since launch")
        }
        CFRunLoopAddObserver(CFRunLoopGetMain(), observer, .commonModes)
    }

    static func run(_ line: Data) -> Data {
        let reply: [String: Any]
        do {
            guard let request = try JSONSerialization.jsonObject(with: line) as? [String: Any],
                  let verb = request["cmd"] as? String else { throw WalkError("want {\"cmd\": …}") }
            reply = try perform(verb, request)
        } catch let error as WalkError {
            reply = ["ok": false, "error": error.text]
        } catch {
            reply = ["ok": false, "error": "\(error)"]
        }
        return (try? JSONSerialization.data(withJSONObject: reply, options: [.sortedKeys])) ?? Data("{\"ok\":false}".utf8)
    }

    private static func perform(_ verb: String, _ request: [String: Any]) throws -> [String: Any] {
        switch verb {
        // Voice mode with no microphone and no sound (#2322).
        case "voice":
            return VoiceWalk.perform(request)
        // A host's notification, as if the host had sent it (#4140).
        case "notify":
            return WalkNotify.perform(request)
        case "ping":
            return ["ok": true, "pid": Int(getpid())]
        case "windows":
            return ["ok": true, "windows": windows().enumerated().map { describe($1, index: $0) }]
        case "views":
            // For when a shot or a press goes wrong.
            let window = try target(request)
            var lines: [String] = []
            func dump(_ view: UIView, _ level: Int) {
                guard level < (request["depth"] as? Int ?? 40) else { return }
                lines.append(String(repeating: "  ", count: level) + "\(type(of: view)) \(Int(view.frame.width))x\(Int(view.frame.height))"
                    + (view.isHidden ? " hidden" : "") + (view.isAccessibilityElement ? " ax" : ""))
                for sub in view.subviews { dump(sub, level + 1) }
            }
            dump(window, 0)
            return ["ok": true, "text": lines.joined(separator: "\n")]
        case "shot":
            let window = try target(request)
            guard let png = shot(window) else { throw WalkError("could not draw the window") }
            return ["ok": true, "png": png.base64EncodedString(), "width": Int(window.bounds.width),
                    "height": Int(window.bounds.height)]
        case "tree":
            let depth = request["depth"] as? Int ?? 30
            var lines: [String] = []
            for window in try scope(request) {
                lines.append("window · \(type(of: window)) \(Int(window.bounds.width))x\(Int(window.bounds.height))")
                visit(WalkAX(object: window), depth: 1, limit: depth) { element, level in
                    if element.shows { lines.append(String(repeating: "  ", count: level) + element.line(in: window)) }
                    return true
                }
            }
            return ["ok": true, "text": lines.joined(separator: "\n")]
        case "find":
            let found = try matches(request)
            return ["ok": !found.isEmpty, "matches": found.map { $0.element.line(in: $0.window) }]
        case "press", "select":
            // A list's row is pressed as a tap would: SwiftUI's List on iOS has no selection
            // of its own to set.
            return try act(request, verb: "pressed") { $0.press() }
        case "set":
            guard let value = request["value"] as? String else { throw WalkError("set wants a value") }
            // A field before a text with the same words (#3825): a field's label is often a
            // text beside it, and a text's own view can hold a different field.
            let found = try matches(request)
            guard let match = found.last(where: { $0.element.object is UITextField || $0.element.object is UITextView })
                ?? found.last else { throw WalkError("nothing matched \(request["text"] ?? "")") }
            guard let field = WalkAX.textInput(at: match.element, in: match.window) else {
                throw WalkError("\(match.element.line(in: match.window)) takes no text")
            }
            _ = field.becomeFirstResponder()
            if let input = field as? UITextInput, let range = input.textRange(from: input.beginningOfDocument, to: input.endOfDocument) {
                input.replace(range, withText: value)
            }
            return ["ok": true, "did": "set: \(match.element.line(in: match.window))"]
        case "key":
            // A key to the field being typed in: what the keyboard would send.
            guard let name = request["key"] as? String else { throw WalkError("key wants a key") }
            guard let input = firstResponder() as? UIKeyInput else { throw WalkError("nothing is being typed in") }
            switch name {
            case "return", "enter": input.insertText("\n")
            case "delete", "backspace": input.deleteBackward()
            case "escape", "dismiss": _ = (input as? UIResponder)?.resignFirstResponder()
            default: input.insertText(name)
            }
            return ["ok": true, "did": "key \(name)"]
        case "info":
            guard let match = try matches(request).last else { throw WalkError("nothing matched \(request["text"] ?? "")") }
            var lines: [String] = []
            var current: WalkAX? = match.element
            while let element = current, !(element.object is UIWindow), lines.count < 8 {
                lines.append("\(element.line(in: match.window)) [\(type(of: element.object))] traits: \(element.traitNames) actions: \(element.actionNames)")
                current = element.parent
            }
            return ["ok": true, "text": lines.joined(separator: "\n")]
        case "scroll":
            return try scroll(request)
        case "selecttext":
            return try selectText(request)
        case "context":
            return try editMenu(request)
        default:
            throw WalkError("unknown cmd \(verb)")
        }
    }

    // MARK: windows

    /// Every window of every scene, the key window first: an iPad may show more than one.
    static func windows() -> [UIWindow] {
        let all = UIApplication.shared.connectedScenes.compactMap { $0 as? UIWindowScene }
            .flatMap(\.windows).filter { !$0.isHidden && $0.bounds.width > 0 }
        return all.filter(\.isKeyWindow) + all.filter { !$0.isKeyWindow }
    }

    private static func describe(_ window: UIWindow, index: Int) -> [String: Any] {
        ["index": index, "title": window.windowScene?.title ?? "", "frame": box(window.frame), "sheet": false,
         "key": window.isKeyWindow, "class": "\(type(of: window))"]
    }

    /// `window`: an index from `windows`; else the key window, the app's own.
    static func target(_ request: [String: Any]) throws -> UIWindow {
        let all = windows()
        if let index = request["window"] as? Int {
            guard all.indices.contains(index) else { throw WalkError("no window \(index)") }
            return all[index]
        }
        guard let window = all.first else { throw WalkError("no window open") }
        return window
    }

    private static func scope(_ request: [String: Any]) throws -> [UIWindow] {
        request["window"] == nil ? windows() : [try target(request)]
    }

    // MARK: drawing

    /// The window as it is drawn on the simulator's screen, which no one can see here.
    static func shot(_ window: UIWindow) -> Data? {
        let format = UIGraphicsImageRendererFormat(for: window.traitCollection)
        let image = UIGraphicsImageRenderer(bounds: window.bounds, format: format).image { context in
            if !window.drawHierarchy(in: window.bounds, afterScreenUpdates: true) {
                window.layer.render(in: context.cgContext)
            }
        }
        return image.pngData()
    }

    // MARK: the accessibility tree, read in process

    private static func visit(_ element: WalkAX, depth: Int, limit: Int, _ body: (WalkAX, Int) -> Bool) {
        for child in element.children {
            guard body(child, depth) else { return }
            if depth < limit { visit(child, depth: depth + 1, limit: limit, body) }
        }
    }

    struct Match { let element: WalkAX; let window: UIWindow }

    /// Every element whose label, or `#identifier`, holds `text`; `=text` is the whole label.
    static func matches(_ request: [String: Any]) throws -> [Match] {
        guard let raw = request["text"] as? String, !raw.isEmpty else { throw WalkError("want text to match") }
        let exact = raw.hasPrefix("=")
        let needle = (exact ? String(raw.dropFirst()) : raw).lowercased()
        var found: [Match] = []
        for window in try scope(request) {
            visit(WalkAX(object: window), depth: 1, limit: 60) { element, _ in
                let text = element.label.lowercased()
                let hit = needle.hasPrefix("#") ? element.identifier.lowercased() == needle.dropFirst()
                    : exact ? text == needle : text.contains(needle)
                if hit && element.shows { found.append(Match(element: element, window: window)) }
                return true
            }
        }
        return found
    }

    /// The innermost match that takes the action, or the nearest of its parents that does.
    private static func act(_ request: [String: Any], verb: String, hops: Int = 6,
                            _ action: (WalkAX) -> Bool) throws -> [String: Any] {
        let found = try matches(request)
        guard !found.isEmpty else { throw WalkError("nothing matched \(request["text"] ?? "")") }
        let ordered = (request["first"] as? Bool ?? false) ? found : found.reversed()
        for match in ordered {
            var current: WalkAX? = match.element
            var hop = 0
            while let element = current, !(element.object is UIWindow), hop <= hops {
                if action(element) {
                    return ["ok": true, "did": "\(verb): \(element.line(in: match.window))"]
                }
                current = element.parent
                hop += 1
            }
        }
        throw WalkError("nothing that could be \(verb) matched \(request["text"] ?? "")")
    }

    private static func firstResponder() -> UIResponder? {
        func search(_ view: UIView) -> UIResponder? {
            if view.isFirstResponder { return view }
            for sub in view.subviews { if let found = search(sub) { return found } }
            return nil
        }
        return windows().lazy.compactMap(search).first
    }

    // MARK: selecting words (#5181)

    /// The text view that draws the words matched by `text`: the match, or a view around it.
    private static func textView(_ request: [String: Any]) throws -> UITextView {
        let found = try matches(request)
        for match in found.reversed() {
            var current: WalkAX? = match.element
            while let element = current, !(element.object is UIWindow) {
                if let view = element.object as? UITextView { return view }
                current = element.parent
            }
        }
        throw WalkError("no text view holds \(request["text"] ?? "")")
    }

    /// Words of a text view selected, as a long press and the handles would select them:
    /// `from` and `length` in characters, the whole text when neither is given.
    private static func selectText(_ request: [String: Any]) throws -> [String: Any] {
        let view = try textView(request)
        let whole = (view.text as NSString).length
        let from = request["from"] as? Int ?? 0
        let length = request["length"] as? Int ?? whole - from
        guard from >= 0, length >= 0, from + length <= whole else {
            throw WalkError("the text has \(whole) characters")
        }
        _ = view.becomeFirstResponder()
        view.selectedRange = NSRange(location: from, length: length)
        let words = (view.text as NSString).substring(with: view.selectedRange)
        return ["ok": true, "did": "selected \(words.debugDescription)"]
    }

    /// A text view's edit menu for its selection, as a long press opens it: its items, or
    /// `path`'s first item run. Copy and Select All stand in for the system's own items,
    /// which only a finger's menu has. With no item, the menu is also opened, for a shot.
    private static func editMenu(_ request: [String: Any]) throws -> [String: Any] {
        let view = try textView(request)
        let range = view.selectedRange
        let system = UIMenu(options: .displayInline, children: [
            UIAction(title: "Copy") { _ in view.copy(nil) },
            UIAction(title: "Select All") { _ in view.selectAll(nil) },
        ])
        let suggested: [UIMenuElement] = [UIMenu(title: "", identifier: .standardEdit, options: .displayInline,
                                                 children: system.children)]
        let menu = view.delegate?.textView?(view, editMenuForTextIn: range, suggestedActions: suggested)
            ?? UIMenu(children: suggested)
        func leaves(_ element: UIMenuElement) -> [UIAction] {
            if let action = element as? UIAction { return [action] }
            return (element as? UIMenu)?.children.flatMap(leaves) ?? []
        }
        let items = leaves(menu)
        if let wanted = (request["path"] as? [String])?.first {
            guard let item = items.first(where: { $0.title == wanted }) else {
                throw WalkError("no \(wanted) in \(items.map(\.title))")
            }
            guard !item.attributes.contains(.disabled) else { throw WalkError("\(wanted) is greyed") }
            UIButton().sendAction(item)
            return ["ok": true, "did": "chose \(wanted)"]
        }
        if let interaction = view.interactions.lazy.compactMap({ $0 as? UIEditMenuInteraction }).first,
           let start = view.position(from: view.beginningOfDocument, offset: range.location),
           let end = view.position(from: start, offset: range.length),
           let selected = view.textRange(from: start, to: end) {
            let box = view.firstRect(for: selected)
            interaction.presentEditMenu(with: UIEditMenuConfiguration(identifier: nil,
                                                                      sourcePoint: CGPoint(x: box.midX, y: box.minY)))
        }
        let titles = items.map { $0.attributes.contains(.disabled) ? "\($0.title) (greyed)" : $0.title }
        return ["ok": true, "did": titles.joined(separator: " · ")]
    }

    // MARK: scrolling

    /// `text`: bring it into view, or scroll the view it is in; `to` top|bottom, `y`, `by`.
    /// With no text, the biggest scroll view on the window.
    private static func scroll(_ request: [String: Any]) throws -> [String: Any] {
        let window = try target(request)
        var match: Match?
        if request["text"] != nil {
            guard let found = try matches(request).last else { throw WalkError("nothing matched \(request["text"] ?? "")") }
            match = found
        }
        if let step = request["sweep"] as? Double {
            guard step.isFinite, step >= 1 else { throw WalkError("sweep step must be at least 1 point") }
            // With no text, the scroll view with the most to scroll, found from the views alone:
            // a match reads the accessibility tree, and SwiftUI then moves every row's
            // accessibility node at each step, so the sweep timed the reader (#10079).
            let found = match.map { WalkAX.enclosingScrollView(of: $0.element) } ?? longestScrollView(in: window)
            guard let list = found else { throw WalkError("sweep found no list to scroll") }
            return try sweep(list, step: CGFloat(step))
        }
        let scrollView: UIScrollView? = match.flatMap { WalkAX.enclosingScrollView(of: $0.element) } ?? biggestScrollView(in: window)
        guard let scrollView else { throw WalkError("no scroll view") }
        let inset = scrollView.adjustedContentInset
        let top = -inset.top
        let bottom = max(top, scrollView.contentSize.height + inset.bottom - scrollView.bounds.height)
        var offset = scrollView.contentOffset
        if let to = request["to"] as? String {
            offset.y = to == "top" ? top : bottom
        } else if let y = request["y"] as? Double {
            offset.y = min(max(CGFloat(y), top), bottom)
        } else if let by = request["by"] as? Double {
            offset.y = min(max(offset.y + CGFloat(by), top), bottom)
        } else if let match {
            let box = WalkAX.local(match.element.frame, in: scrollView)
            dragged(scrollView) { scrollView.scrollRectToVisible(box, animated: false) }
            return ["ok": true, "did": "scrolled to \(match.element.line(in: match.window))", "y": Int(scrollView.contentOffset.y)]
        } else {
            throw WalkError("scroll wants text, to, y or by")
        }
        dragged(scrollView) { scrollView.setContentOffset(offset, animated: false) }
        return ["ok": true, "did": "scrolled \(type(of: scrollView))", "y": Int(scrollView.contentOffset.y)]
    }

    /// Time each step's layout and layer commit. A step over one 60 Hz frame is a hitch.
    /// These timings measure main-thread work in the simulator.
    private static func sweep(_ scroll: UIScrollView, step: CGFloat) throws -> [String: Any] {
        func move(to y: CGFloat) {
            scroll.setContentOffset(CGPoint(x: scroll.contentOffset.x, y: y), animated: false)
            scroll.window?.layoutIfNeeded()
            CATransaction.flush()
        }

        let top = -scroll.adjustedContentInset.top
        move(to: top)
        var times: [Double] = []
        while scroll.contentOffset.y < -scroll.adjustedContentInset.top + range(scroll) {
            let before = scroll.contentOffset.y
            let bottom = -scroll.adjustedContentInset.top + range(scroll)
            let started = ContinuousClock.now
            move(to: min(before + step, bottom))
            let (seconds, attoseconds) = (ContinuousClock.now - started).components
            times.append(Double(seconds) * 1000 + Double(attoseconds) / 1e15)
            guard scroll.contentOffset.y > before, times.count <= 10_000 else {
                throw WalkError("sweep stopped before the bottom")
            }
        }
        let sorted = times.sorted()
        func percentile(_ fraction: Double) -> Double {
            sorted.isEmpty ? 0 : sorted[min(sorted.count - 1, Int(Double(sorted.count) * fraction))]
        }
        return ["ok": true, "steps": times.count, "hitches": times.filter { $0 > 1000.0 / 60 }.count,
                "median": percentile(0.5), "p95": percentile(0.95), "worst": sorted.last ?? 0,
                "height": Int(scroll.contentSize.height)]
    }

    /// A move told to the scroll view's delegate as a drag that began and ended, as a finger
    /// makes one: SwiftUI's scroll phase then says a reader moved it, and a transcript that
    /// follows its foot lets go, as it does for a person.
    private static func dragged(_ scrollView: UIScrollView, _ move: () -> Void) {
        scrollView.delegate?.scrollViewWillBeginDragging?(scrollView)
        move()
        scrollView.delegate?.scrollViewDidScroll?(scrollView)
        var target = scrollView.contentOffset
        scrollView.delegate?.scrollViewWillEndDragging?(scrollView, withVelocity: .zero, targetContentOffset: &target)
        scrollView.delegate?.scrollViewDidEndDragging?(scrollView, willDecelerate: false)
    }

    /// Of the scroll views as big as half the window, the one with the most to scroll: a
    /// page's transcript, not the empty one SwiftUI wraps it in.
    private static func biggestScrollView(in window: UIWindow) -> UIScrollView? {
        var all: [UIScrollView] = []
        func search(_ view: UIView) {
            if let scroll = view as? UIScrollView, !scroll.isHidden, scroll.isScrollEnabled,
               scroll.bounds.width * scroll.bounds.height >= window.bounds.width * window.bounds.height / 2 {
                all.append(scroll)
            }
            for sub in view.subviews where !sub.isHidden { search(sub) }
        }
        search(window)
        return all.max { range($0) < range($1) }
    }

    /// Of every visible scroll view, of any size, the one with the most to scroll: on the
    /// iPad, the sidebar's list beside a smaller detail.
    private static func longestScrollView(in window: UIWindow) -> UIScrollView? {
        var best: UIScrollView?
        func search(_ view: UIView) {
            if let scroll = view as? UIScrollView, scroll.isScrollEnabled, range(scroll) > (best.map(range) ?? 0) {
                best = scroll
            }
            for sub in view.subviews where !sub.isHidden { search(sub) }
        }
        search(window)
        return best
    }

    private static func range(_ scroll: UIScrollView) -> CGFloat {
        scroll.contentSize.height + scroll.adjustedContentInset.top + scroll.adjustedContentInset.bottom - scroll.bounds.height
    }

    static func box(_ rect: CGRect) -> [String: Int] {
        WalkBox(rect).dictionary
    }
}

struct WalkError: Error {
    let text: String
    init(_ text: String) { self.text = text }
}
#endif
