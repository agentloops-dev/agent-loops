import AgentsKitCore
import AppKit
import Testing
@testable import Agents

/// Marking a region of an attached picture (#8797).
@Suite("Picture mark")
struct PictureMarkTests {
    @Test("A drag gives a region in the picture's unit space, whichever way it went")
    func region() {
        let size = CGSize(width: 200, height: 100)
        let down = PictureMarker.region(from: CGPoint(x: 20, y: 10), to: CGPoint(x: 120, y: 60), in: size)
        let up = PictureMarker.region(from: CGPoint(x: 120, y: 60), to: CGPoint(x: 20, y: 10), in: size)
        #expect(down == CGRect(x: 0.1, y: 0.1, width: 0.5, height: 0.5))
        #expect(up == down)
    }

    @Test("A region stays inside the picture, and a click is not a region")
    func regionLimits() {
        let size = CGSize(width: 200, height: 100)
        let past = PictureMarker.region(from: CGPoint(x: 100, y: 50), to: CGPoint(x: 400, y: -30), in: size)
        #expect(past == CGRect(x: 0.5, y: 0, width: 0.5, height: 0.5))
        #expect(PictureMarker.region(from: CGPoint(x: 50, y: 50), to: CGPoint(x: 51, y: 50), in: size) == nil)
        #expect(PictureMarker.region(from: .zero, to: CGPoint(x: 10, y: 10), in: .zero) == nil)
    }

    @Test("The caption says the note in one line, and an empty note has none")
    func caption() {
        #expect(PictureMarker.caption("  the button\n is cut ") == "Marked region: the button is cut")
        #expect(PictureMarker.caption(" \n") == nil)
    }

    @Test("The marked copy has the box, the note's band, the same id, and leaves the original")
    @MainActor
    func markedCopy() throws {
        let original = Attachment.image(try Self.png(width: 200, height: 100), mimeType: "image/png", name: "shot.png")
        let mark = PictureMark(region: CGRect(x: 0.25, y: 0.2, width: 0.5, height: 0.6), note: "This button is cut")
        let copy = try #require(PictureMarker.marked(original, with: mark))
        #expect(copy.id == original.id)
        #expect(copy.displayName == "shot.png")
        guard case .image(let data, let mimeType, _) = copy.block else {
            Issue.record("The copy is not a picture")
            return
        }
        #expect(mimeType == "image/png")
        #expect(copy.byteCount == data.count)
        let drawn = try #require(NSBitmapImageRep(data: data))
        #expect(drawn.pixelsWide == 200)
        // The note is in a band under the picture.
        #expect(drawn.pixelsHigh > 100)
        // On the box's top edge the picture's blue is gone; inside the box it is still there.
        let edge = try #require(drawn.colorAt(x: 100, y: 20)?.usingColorSpace(.sRGB))
        let inside = try #require(drawn.colorAt(x: 100, y: 50)?.usingColorSpace(.sRGB))
        #expect(edge.redComponent > 0.5 && edge.blueComponent < 0.5)
        #expect(inside.blueComponent > 0.9 && inside.redComponent < 0.1)
        // The original is as it was.
        guard case .image(let before, _, _) = original.block else { return }
        #expect(before != data)
        let plain = try #require(PictureMarker.marked(original, with: PictureMark(region: mark.region, note: "")))
        guard case .image(let noNote, _, _) = plain.block else { return }
        #expect(NSBitmapImageRep(data: noNote)?.pixelsHigh == 100)
    }

    @Test("Something that is not a picture is not marked")
    @MainActor
    func notAPicture() {
        let file = Attachment.file(URL(fileURLWithPath: "/tmp/notes.md"))
        #expect(PictureMarker.marked(file, with: PictureMark(region: CGRect(x: 0, y: 0, width: 1, height: 1), note: "")) == nil)
    }

    /// A plain blue picture.
    private static func png(width: Int, height: Int) throws -> Data {
        let rep = try #require(NSBitmapImageRep(bitmapDataPlanes: nil, pixelsWide: width, pixelsHigh: height, bitsPerSample: 8,
                                                samplesPerPixel: 4, hasAlpha: true, isPlanar: false,
                                                colorSpaceName: .deviceRGB, bytesPerRow: 0, bitsPerPixel: 0))
        let context = try #require(NSGraphicsContext(bitmapImageRep: rep))
        context.cgContext.setFillColor(CGColor(srgbRed: 0, green: 0, blue: 1, alpha: 1))
        context.cgContext.fill(CGRect(x: 0, y: 0, width: width, height: height))
        return try #require(rep.representation(using: .png, properties: [:]))
    }
}
