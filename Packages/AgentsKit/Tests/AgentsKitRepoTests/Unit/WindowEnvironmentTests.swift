import Foundation
import Testing

/// #8370: the Dashboard's own window crashed the Mac app ("No Observable object of type
/// SidebarFrame found") when a session waited on a permission. `PermissionView` reads
/// `@Environment(SidebarFrame.self)` and `@Environment(SidebarStates.self)`; the main window
/// gives them, and the Dashboard window did not. The window is opened again at launch, so the
/// app crashed again after each start.
///
/// This scan holds that each window's root view (a view `AgentsApp` names) reaches a view that
/// reads either object only through a view that gives both. A source scan, for the reason
/// `OneGroupingTests` gives: the view that breaks it does not exist yet. The scan is proved
/// against a sample first, so a scan that finds nothing does not pass silently.
@Suite("Window environment")
struct WindowEnvironmentTests {
    private static let root = URL(filePath: #filePath)
        .deletingLastPathComponent().deletingLastPathComponent()
        .deletingLastPathComponent().deletingLastPathComponent()
        .deletingLastPathComponent().deletingLastPathComponent()

    /// The text with each line's `//` comment taken out.
    private static func code(_ text: String) -> String {
        text.components(separatedBy: "\n").map { line in
            line.range(of: "//").map { String(line[..<$0.lowerBound]) } ?? line
        }.joined(separator: "\n")
    }

    private static var declaration: Regex<AnyRegexOutput> { try! Regex(
        #"(?m)^(?:(?:private|fileprivate|public|internal)\s+)?(struct|final class|class|enum|extension)\s+(\w+)"#) }

    /// Each struct's text, by name, from its declaration to the next top-level declaration.
    static func structs(in texts: [String]) -> [String: String] {
        var found: [String: String] = [:]
        for raw in texts {
            let text = code(raw)
            let matches = text.matches(of: declaration)
            for (index, match) in matches.enumerated() where match.output[1].substring == "struct" {
                guard let name = match.output[2].substring.map(String.init) else { continue }
                let end = index + 1 < matches.count ? matches[index + 1].range.lowerBound : text.endIndex
                found[name, default: ""] += String(text[match.range.lowerBound..<end])
            }
        }
        return found
    }

    /// A view that reads the frame or the states and would crash without them (not an optional read).
    static func reads(_ text: String) -> Bool {
        text.contains(try! Regex(#"@Environment\((SidebarFrame|SidebarStates)\.self\)\s+(private\s+)?var\s+\w+\s*\n"#))
    }

    /// A view that gives both, as `.environment(frame)` and `.environment(states)` (or a holder's).
    static func gives(_ text: String) -> Bool {
        text.contains(try! Regex(#"\.environment\((\w+\.)?frame\)"#))
            && text.contains(try! Regex(#"\.environment\((\w+\.)?\w*[sS]tates\)"#))
    }

    /// Each path, from a root to a view that reads, that passes no view that gives; as
    /// "Reader <- … <- Root".
    static func unsafePaths(structs: [String: String], roots: [String]) -> [String] {
        let readers = Set(structs.filter { reads($0.value) }.keys)
        let givers = Set(structs.filter { gives($0.value) }.keys)
        // A view draws another where the other's name comes before `(` or `{`.
        let use = try! Regex(#"\b([A-Z]\w*)\s*[({]"#)
        var edges: [String: [String]] = [:]
        for (name, text) in structs {
            let used = Set(text.matches(of: use).compactMap { $0.output[1].substring.map(String.init) })
            edges[name] = used.filter { $0 != name && structs[$0] != nil }.sorted()
        }
        var paths: [String] = []
        for root in roots.sorted() where !givers.contains(root) {
            var parent: [String: String] = [root: ""]
            var queue = [root]
            while !queue.isEmpty {
                let here = queue.removeFirst()
                for next in edges[here] ?? [] where parent[next] == nil && !givers.contains(next) {
                    parent[next] = here
                    queue.append(next)
                    if readers.contains(next) {
                        var path = [next]
                        while let up = parent[path.last!], !up.isEmpty { path.append(up) }
                        paths.append(path.joined(separator: " <- "))
                    }
                }
            }
        }
        return paths
    }

    @Test("the scan finds a window that draws a reader without the objects, and passes one that gives them")
    func scanBites() {
        let reader = """
        struct Card: View {
            @Environment(SidebarFrame.self) private var frame
            var body: some View { Text("x") }
        }
        """
        let bare = """
        struct Board: View {
            var body: some View { Card() }
        }
        """
        let window = """
        struct BoardWindow: View {
            @State private var frame = SidebarFrame()
            @State private var states = SidebarStates()
            var body: some View {
                Board()
                    .environment(frame)
                    .environment(states)
            }
        }
        """
        let bareWindow = "struct BareWindow: View {\n    var body: some View { Board() }\n}\n"
        let found = Self.structs(in: [reader, bare, window, bareWindow])
        #expect(Self.unsafePaths(structs: found, roots: ["BoardWindow"]).isEmpty)
        #expect(Self.unsafePaths(structs: found, roots: ["BareWindow"]) == ["Card <- Board <- BareWindow"])
        #expect(!Self.reads("    @Environment(WindowRequests.self) private var requests: WindowRequests?\n"))
    }

    @Test("each window gives SidebarFrame and SidebarStates before a view that reads them (#8370)")
    func windowsGiveTheObjects() throws {
        let base = Self.root.appending(path: "App/Sources")
        var texts: [String] = []
        let walker = try #require(FileManager.default.enumerator(at: base, includingPropertiesForKeys: nil))
        while let url = walker.nextObject() as? URL {
            guard url.pathExtension == "swift" else { continue }
            texts.append(try String(contentsOf: url, encoding: .utf8))
        }
        let found = Self.structs(in: texts)
        let app = Self.code(try String(contentsOf: base.appending(path: "AgentsApp.swift"), encoding: .utf8))
        let roots = found.keys.filter { app.contains(try! Regex(#"\b"# + $0 + #"\("#)) }
        #expect(roots.contains("DashboardWindow"), "the scan no longer finds the windows in AgentsApp")
        #expect(found.values.contains(where: Self.reads), "the scan no longer finds a view that reads SidebarFrame")
        #expect(Self.unsafePaths(structs: found, roots: roots) == [])
    }
}
