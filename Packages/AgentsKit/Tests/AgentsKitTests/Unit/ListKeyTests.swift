import Foundation
import Testing
@testable import AgentsKitCore

/// The session list's single keys (#4796): which keys, where j, k and e go, and how to rename.
@MainActor
@Suite("The list's single keys")
struct ListKeyTests {
    private let first = UUID()
    private let second = UUID()
    private let third = UUID()
    private var ids: [UUID] { [first, second, third] }

    @Test func keysAreTheLettersWithNoModifier() {
        #expect(ListKey(typed: "j", modified: false) == .next)
        #expect(ListKey(typed: "k", modified: false) == .previous)
        #expect(ListKey(typed: "e", modified: false) == .archive)
        #expect(ListKey(typed: "l", modified: false) == nil)
        #expect(ListKey(typed: "r", modified: false) == .rename)
        #expect(ListKey(typed: "e", modified: true) == nil)
        #expect(ListKey(typed: "E", modified: false) == nil)
        #expect(ListKey(typed: "x", modified: false) == nil)
        #expect(ListKey(typed: "je", modified: false) == nil)
        #expect(ListKey.characters == "jker")
        #expect(ListKey.archive.glyph == "E")
    }

    @Test func jAndKStopAtTheEnds() {
        #expect(ListKey.step(from: first, in: ids, forward: true) == second)
        #expect(ListKey.step(from: third, in: ids, forward: true) == nil)
        #expect(ListKey.step(from: second, in: ids, forward: false) == first)
        #expect(ListKey.step(from: first, in: ids, forward: false) == nil)
        #expect(ListKey.step(from: nil, in: ids, forward: true) == first)
        #expect(ListKey.step(from: UUID(), in: ids, forward: false) == third)
        #expect(ListKey.step(from: nil, in: [], forward: true) == nil)
    }

    @Test func archiveOpensTheNextOrTheOneBefore() {
        #expect(ListKey.after(archiving: first, in: ids) == second)
        #expect(ListKey.after(archiving: third, in: ids) == second)
        #expect(ListKey.after(archiving: first, in: [first]) == nil)
        #expect(ListKey.after(archiving: UUID(), in: ids) == nil)
    }
}
