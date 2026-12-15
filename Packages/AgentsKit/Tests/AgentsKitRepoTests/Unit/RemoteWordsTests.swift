import Foundation
import Testing

/// The Remote's words (#9237, R1.6 of #9231): "Try Again", never "Retry"; no contractions; the
/// machine's name, never "your Mac"; and one banner with one "Last update" at the top of a page.
/// A source scan, as `LucideIconsTests` is: the Remote has no test target.
@Suite("Remote words")
struct RemoteWordsTests {
    static let root = DesignTokensTests.root

    /// Each line of code (not a comment) that has a string in it, in the folders' Swift files.
    static func stringLines(in folders: [String]) throws -> [(place: String, line: String)] {
        var lines: [(String, String)] = []
        for folder in folders {
            let base = root.appending(path: folder)
            let files = FileManager.default.enumerator(atPath: base.path(percentEncoded: false))?
                .compactMap { $0 as? String }.filter { $0.hasSuffix(".swift") } ?? []
            for file in files {
                let text = try String(contentsOf: base.appending(path: file), encoding: .utf8)
                for (n, line) in text.split(separator: "\n", omittingEmptySubsequences: false).enumerated() {
                    let code = String(line.split(separator: " //", maxSplits: 1).first ?? "")
                    guard !code.trimmingCharacters(in: .whitespaces).hasPrefix("//"), code.contains("\"") else { continue }
                    lines.append(("\(folder)/\(file):\(n + 1)", code))
                }
            }
        }
        return lines
    }

    @Test("a button says Try Again, never Retry, on the Remote and in the shared views")
    func tryAgainNotRetry() throws {
        let retry = /(Button|StripButton\(title:)\s*\(?\s*"Retry/
        let found = try Self.stringLines(in: ["Remote/Sources", "Shared/UI"])
            // The gallery shows button sizes, not a place that tries again; its pictures stay.
            .filter { $0.line.contains(retry) && !$0.place.contains("/Gallery/") }.map(\.place)
        #expect(found.isEmpty, "say \"Try Again\": \(found)")
    }

    @Test("the Remote's words have no contractions")
    func noContractions() throws {
        let contraction = /"[^"]*\b(?:can|isn|didn|wasn|weren|hasn|haven|won|doesn|couldn|aren|don|shouldn|wouldn)['’]t\b/
            .ignoresCase()
        let found = try Self.stringLines(in: ["Remote/Sources"])
            .filter { $0.line.contains(contraction) }.map(\.place)
        #expect(found.isEmpty, "write the words in full (cannot, is not, did not): \(found)")
    }

    @Test("the Remote names the machine, never \"your Mac\"")
    func namesTheMachine() throws {
        let found = try Self.stringLines(in: ["Remote/Sources"])
            .filter { $0.line.range(of: "your Mac", options: .caseInsensitive) != nil }.map(\.place)
        #expect(found.isEmpty, "use model.macName or macNameAtStart: \(found)")
    }

    @Test("the stale banner is one PaneBanner with one Last update")
    func oneBannerOneLastUpdate() throws {
        let text = try String(contentsOf: Self.root.appending(path: "Remote/Sources/StaleBanner.swift"), encoding: .utf8)
        let code = text.split(separator: "\n").filter { !$0.trimmingCharacters(in: .whitespaces).hasPrefix("//") }
        #expect(code.filter { $0.contains("LastUpdateTimeline(") }.count == 1)
        #expect(!code.contains { $0.contains("LastUpdateText(") })
    }

    @Test("Add Machine…, not New Machine…, in the Remote's + menu")
    func addMachine() throws {
        let text = try String(contentsOf: Self.root.appending(path: "Remote/Sources/Sidebar/MachinesGroup.swift"), encoding: .utf8)
        #expect(text.contains("\"Add Machine…\""))
        #expect(!text.contains("Button(\"New Machine"))
    }
}
