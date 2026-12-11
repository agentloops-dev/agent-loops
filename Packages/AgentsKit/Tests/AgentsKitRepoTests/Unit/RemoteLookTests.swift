import Foundation
import Testing

/// The Remote's swipes, alerts and offline rows (#9236, R1.5 of #9231): a swipe's fill is a
/// token, never a system colour; a question is a held alert, never a `confirmationDialog`; and
/// an offline or stale row says it in words and `cloud-off`, never faded. A source scan, as
/// `RemoteWordsTests` is: the Remote has no test target.
@Suite("Remote look")
struct RemoteLookTests {
    /// Each line of code (not a comment) in the Remote's Swift files.
    static func codeLines() throws -> [(place: String, line: String)] {
        let base = DesignTokensTests.root.appending(path: "Remote/Sources")
        let files = FileManager.default.enumerator(atPath: base.path(percentEncoded: false))?
            .compactMap { $0 as? String }.filter { $0.hasSuffix(".swift") } ?? []
        var lines: [(String, String)] = []
        for file in files {
            let text = try String(contentsOf: base.appending(path: file), encoding: .utf8)
            for (n, line) in text.split(separator: "\n", omittingEmptySubsequences: false).enumerated() {
                let code = String(line.split(separator: " //", maxSplits: 1).first ?? "")
                guard !code.trimmingCharacters(in: .whitespaces).hasPrefix("//") else { continue }
                lines.append(("Remote/Sources/\(file):\(n + 1)", code))
            }
        }
        return lines
    }

    @Test("a swipe's fill is a token, never a system colour")
    func swipeTintsAreTokens() throws {
        let system = /\.tint\(\s*(?:Color)?\.(?:gray|grey|indigo|blue|red|orange|green|yellow|purple|pink|teal|mint|cyan|brown)\s*\)/
        let found = try Self.codeLines().filter { $0.line.contains(system) }.map(\.place)
        #expect(found.isEmpty, "use Paper.accent, Paper.edge or a StateTint: \(found)")
    }

    @Test("a question is a held alert, never a confirmationDialog")
    func heldAlertsOnly() throws {
        let found = try Self.codeLines().filter { $0.line.contains(".confirmationDialog(") }.map(\.place)
        #expect(found.isEmpty, "use .heldAlert: \(found)")
    }

    @Test("a stale or offline row is never faded")
    func staleIsNotFaded() throws {
        let faded = /\.opacity\(.*(?:stale|Stale|offline|Offline).*\?\s*0?\.\d/
        let found = try Self.codeLines().filter { $0.line.contains(faded) }.map(\.place)
        #expect(found.isEmpty, "say it in words with cloud-off (OfflineRowWords): \(found)")
    }
}
