import AgentsKitCore
import AppKit
import Foundation
import Testing
@testable import Agents

/// A streamed reply's selectable text keeps up with the agent (#9165): each chunk makes the
/// reply's changed blocks again, not the whole reply, and the text is the same as one made
/// whole.
@MainActor
@Suite("Streamed prose")
struct ProseStreamTests {
    private let style = ProseStyle(zoom: 1, lineSpacing: 2, quiet: false)

    /// The reply `scripts/fake-acp-runtime.py stream` sends, as it stands after each chunk:
    /// the stage 8 review's stream (#9160).
    private static func stream(_ chunks: Int) -> [String] {
        var text = ""
        return (0..<chunks).map { index in
            text += "Line \(index + 1) of the reply, with *some* `marks` in it. "
            if index % 10 == 9 { text += "\n\n" }
            if index % 40 == 20 { text += "\n\n- a point\n- another point\n\n" }
            return text
        }
    }

    /// The blocks of the reply's last row, as the chat cuts it (`TurnRows`).
    private static func lastRow(_ text: String) -> [MarkdownBlock] {
        let blocks = MarkdownBlock.parsed(text)
        guard blocks.count > TurnRows.size else { return blocks }
        let rows: Int = (blocks.count - 1) / TurnRows.size
        let start: Int = rows * TurnRows.size
        return Array(blocks[start...])
    }

    @Test("Each chunk's text is the text made whole")
    func sameAsWhole() {
        let measure = ProseMeasure()
        for text in Self.stream(120) {
            let blocks = Self.lastRow(text)
            measure.set(ProseMeasure.Key(blocks: blocks, style: style, code: ProseCode()))
            let whole = ProseMeasure()
            whole.set(ProseMeasure.Key(blocks: blocks, style: style, code: ProseCode()))
            #expect(Self.same(measure.text, whole.text))
            #expect(measure.size(at: 600) == whole.size(at: 600))
        }
    }

    @Test("Code, lists and quotes that grow are made as they would be whole")
    func codeAsWhole() {
        let parts = ["Some words.", "\n\n```swift\nlet a = 1", "\nlet b = 2\n```", "\n\n> quoted", " words",
                     "\n\n1. one\n2. two", "\n3. three", "\n\nThe end", " of it."]
        var text = ""
        let measure = ProseMeasure()
        for part in parts {
            text += part
            let blocks = MarkdownBlock.parsed(text)
            let commands = ProseCodeSource.of(blocks).map { _ in "run" as String? }
            let code = ProseCode(spans: ProseCodeSource.of(blocks).map { _ in nil }, commands: commands, barHeight: 20)
            measure.set(ProseMeasure.Key(blocks: blocks, style: style, code: code))
            let whole = ProseMeasure()
            whole.set(ProseMeasure.Key(blocks: blocks, style: style, code: code))
            #expect(Self.same(measure.text, whole.text), "after \(part.debugDescription)")
            #expect(measure.size(at: 500) == whole.size(at: 500))
            #expect(measure.bars(at: 500) == whole.bars(at: 500))
        }
    }

    /// The stage 8 review's 300 chunks: the whole row made again on each was O(L) a chunk.
    @Test("A 300-chunk stream makes about its own length, not its length on each chunk")
    func costsItsChunks() {
        let texts = Self.stream(300)
        let measure = ProseMeasure()
        let start = ContinuousClock.now
        for text in texts {
            measure.set(ProseMeasure.Key(blocks: Self.lastRow(text), style: style, code: ProseCode()))
            _ = measure.size(at: 640)
        }
        let took = ContinuousClock.now - start
        // What making the whole row on each chunk made, as main did before #9165.
        let wholeStart = ContinuousClock.now
        var whole = 0
        for text in texts {
            let each = ProseMeasure()
            each.set(ProseMeasure.Key(blocks: Self.lastRow(text), style: style, code: ProseCode()))
            _ = each.size(at: 640)
            whole += each.made
        }
        let wholeTook = ContinuousClock.now - wholeStart
        // Each chunk makes the paragraph it grew, a few hundred characters; a whole row is
        // up to 24 blocks, thousands.
        #expect(measure.made * 4 < whole, "made \(measure.made), whole rows \(whole)")
        print("ProseStreamTests: 300 chunks in \(took), made \(measure.made) characters;"
            + " whole rows in \(wholeTook), made \(whole)")
    }

    /// The same text, with the same attributes; a code block's mark by what it draws.
    private static func same(_ a: NSAttributedString, _ b: NSAttributedString) -> Bool {
        guard a.string == b.string else { return false }
        var same = true
        a.enumerateAttributes(in: NSRange(location: 0, length: a.length)) { mine, range, stop in
            var theirRange = NSRange()
            let theirs = b.attributes(at: range.location, effectiveRange: &theirRange)
            guard theirRange == range, Set(mine.keys) == Set(theirs.keys),
                  mine.allSatisfy({ key, value in equal(value, theirs[key]) }) else {
                same = false
                stop.pointee = true
                return
            }
        }
        return same
    }

    private static func equal(_ a: Any, _ b: Any?) -> Bool {
        if let a = a as? ProseCodeMark, let b = b as? ProseCodeMark {
            return a.top == b.top && a.bottom == b.bottom && a.label?.string == b.label?.string
        }
        guard let a = a as? NSObject, let b = b as? NSObject else { return false }
        return a.isEqual(b)
    }
}
