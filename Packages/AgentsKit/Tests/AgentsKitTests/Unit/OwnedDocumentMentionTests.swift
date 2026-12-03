import Foundation
import Testing
@testable import AgentsKitCore

/// An owned document in the @ list (#7995): it is found by its title, said to be an owned
/// document, and attached by its artifact ref, which the host checks out before it goes.
@Suite("Owned documents in the @ list")
struct OwnedDocumentMentionTests {
    private let documents: [(ref: String, title: String)] = [
        ("agents:artifact:rollout#rollback-notes", "Rollback notes.md"),
        ("agents:artifact:rollout#release-plan", "Release plan.md"),
    ]

    @Test func matchesTheTitleAndSaysWhatItIs() throws {
        let found = FileMention.owned(documents, matching: "roll")
        #expect(found.map(\.name) == ["Rollback notes.md"])
        let mention = try #require(found.first)
        #expect(mention.relativePath == "Owned document")
        #expect(mention.isOwnedDocument)
        #expect(mention.id == "agents:artifact:rollout#rollback-notes")
    }

    @Test func choosingItAttachesTheRef() throws {
        let mention = try #require(FileMention.owned(documents, matching: "plan").first)
        let attachment = mention.attachment
        #expect(attachment.isOwnedDocument)
        #expect(attachment.displayName == "Release plan.md")
        guard case .resourceLink(let uri, let name, _, _, _) = attachment.block else {
            Issue.record("not a link: \(attachment.block)")
            return
        }
        #expect(uri == "agents:artifact:rollout#release-plan")
        #expect(name == "Release plan.md")
        // Completing the half-typed mention writes the title, as for a file.
        let text = "Review @rel"
        let query = try #require(FileMention.query(in: text))
        #expect(mention.completing(query, in: text) == "Review Release plan.md ")
    }

    @Test func aFileIsNotAnOwnedDocument() {
        let file = FileMention(url: URL(filePath: "/tmp/notes.md"), relativePath: "notes.md")
        #expect(!file.isOwnedDocument)
        #expect(!file.attachment.isOwnedDocument)
    }
}
