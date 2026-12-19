import Foundation
import Testing
@testable import AgentsKitCore

/// The pictures Compare Before and After offers (#9654).
@Suite("A session's pictures")
struct SessionPicturesTests {
    private let one = Data([1]), two = Data([2]), three = Data([3])

    @Test func picturesComeInChatOrderFromEachSource() throws {
        let call = ToolCall(title: "Screenshot", content: [.content(.image(data: three, mimeType: "image/png", uri: nil))])
        let items: [TranscriptItem] = [
            .entry(TranscriptEntry(kind: .userMessage("look", blocks: [.text("look"), .image(data: one, mimeType: "image/png", uri: nil)]))),
            .entry(TranscriptEntry(kind: .agentMessage(messageID: nil, text: "", blocks: [.image(data: two, mimeType: "image/jpeg", uri: nil)]))),
            .toolRun(id: UUID(), calls: [call]),
        ]
        let pictures = SessionPictures.collect(items)
        #expect(pictures.map(\.data) == [one, two, three])
        #expect(pictures.map(\.from) == [.person, .agent, .tool])
        #expect(pictures.map(\.id) == [0, 1, 2])
        #expect(try #require(pictures.first).name == "Picture 1 · from you")
    }

    @Test func aRepeatEmptyOrNonPictureIsLeftOut() {
        let items: [TranscriptItem] = [
            .entry(TranscriptEntry(kind: .agentMessage(messageID: nil, text: "", blocks: [
                .image(data: one, mimeType: "image/png", uri: nil),
                .image(data: one, mimeType: "image/png", uri: nil),
                .image(data: Data(), mimeType: "image/png", uri: "https://example.com/a.png"),
                .image(data: two, mimeType: "text/html", uri: nil),
            ]))),
        ]
        #expect(SessionPictures.collect(items).map(\.data) == [one])
    }

    @Test func beforeIsThePreviousPictureElseTheNext() throws {
        let items: [TranscriptItem] = [.entry(TranscriptEntry(kind: .agentMessage(messageID: nil, text: "", blocks: [
            .image(data: one, mimeType: "image/png", uri: nil),
            .image(data: two, mimeType: "image/png", uri: nil),
        ])))]
        let pictures = SessionPictures.collect(items)
        try #require(pictures.count == 2)
        let first = pictures[0], second = pictures[1] // index-ok: the count is required above
        #expect(SessionPictures.before(second, in: pictures)?.data == one)
        #expect(SessionPictures.before(first, in: pictures)?.data == two)
        #expect(SessionPictures.before(first, in: [first]) == nil)
    }
}
