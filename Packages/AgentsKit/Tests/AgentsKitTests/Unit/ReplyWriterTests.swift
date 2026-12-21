import Foundation
import Testing
@testable import AgentsKit
@testable import AgentsKitCore

/// What wrote each reply, and the divider where it changes (#10035). The web has the same
/// words in Web/test/turns.test.mjs.
@Suite("Which model wrote a reply")
struct ReplyWriterTests {
    private static let opus = ReplyWriter(runtimeID: "claude", model: "Opus 5.5", effort: "high")

    private static func reply(_ text: String, _ id: String, _ writer: ReplyWriter?) -> TranscriptEntry {
        TranscriptEntry(kind: .agentMessage(messageID: id, text: text, writer: writer))
    }

    @Test("the writer is read from and written to the agentMessage payload")
    func codingRoundTrips() throws {
        let entry = Self.reply("hi", "m", Self.opus)
        let data = try JSONEncoder().encode(entry)
        let back = try JSONDecoder().decode(TranscriptEntry.self, from: data)
        #expect(back.kind == entry.kind)
        let old = Self.reply("hi", "m", nil)
        let oldBack = try JSONDecoder().decode(TranscriptEntry.self, from: JSONEncoder().encode(old))
        #expect(oldBack.kind == old.kind, "a reply with no record has none")
    }

    @Test("the quiet line and the help tag")
    func words() {
        #expect(Self.opus.label == "Opus 5.5 · high")
        #expect(Self.opus.help.contains("Model: Opus 5.5"))
        #expect(ReplyWriter(runtimeID: "claude").isEmpty)
    }

    @Test("one divider where the model or the effort changes, none where they do not")
    func divider() {
        let astra = ReplyWriter(runtimeID: "codex", model: "GPT-6.3 Astra", effort: "high")
        let lower = ReplyWriter(runtimeID: "codex", model: "GPT-6.3 Astra", effort: "low")
        let items = TranscriptEntry.display([
            Self.reply("a", "m1", Self.opus), Self.reply("b", "m2", Self.opus), Self.reply("c", "m3", astra),
            Self.reply("d", "m4", nil), Self.reply("e", "m5", lower),
        ])
        let notes: [String] = items.compactMap {
            if case .entry(let entry) = $0, case .runtimeNote(let text) = entry.kind { return text }
            return nil
        }
        #expect(notes == ["Model changed to GPT-6.3 Astra, effort high", "Model changed to GPT-6.3 Astra, effort low"])
        #expect(items.count == 7)
    }
}
