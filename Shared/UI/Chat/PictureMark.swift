import AgentsKitCore
import CoreText
import ImageIO
import SwiftUI
import UniformTypeIdentifiers
#if os(macOS)
import AppKit
#else
import UIKit
#endif

/// One marked region of an attached picture and its note (#8797): what a person points an
/// agent at before the picture is sent.
struct PictureMark: Equatable {
    /// The region in the picture's unit space (0 to 1), from its top left.
    var region: CGRect
    /// A short note about the region. Empty means the box alone.
    var note: String
}

/// A picture as it was attached, kept so that a changed or removed mark starts from it and
/// not from the marked copy.
struct MarkedPicture: Equatable {
    var original: Attachment
    var mark: PictureMark
}

/// Makes the marked copy of a picture (#8797). The file that was attached is not changed: the
/// copy goes in its place on the prompt, by value, as any pasted picture does. One for the Mac
/// and the Remote (#9948), so the two draw the same copy.
enum PictureMarker {
    /// A marked photograph's JPEG quality on the Mac.
    static let jpegQuality: CGFloat = 0.9

    /// The least side of a region, in the unit space: a click is not a mark.
    static let leastSide: CGFloat = 0.01

    /// The region a drag from `start` to `end` marks on a picture drawn at `size`, held inside
    /// the picture. Nil when the drag is too small to be a region.
    static func region(from start: CGPoint, to end: CGPoint, in size: CGSize) -> CGRect? {
        guard size.width > 0, size.height > 0 else { return nil }
        func unit(_ value: CGFloat, _ length: CGFloat) -> CGFloat { min(1, max(0, value / length)) }
        let x0 = unit(min(start.x, end.x), size.width), x1 = unit(max(start.x, end.x), size.width)
        let y0 = unit(min(start.y, end.y), size.height), y1 = unit(max(start.y, end.y), size.height)
        guard x1 - x0 >= leastSide, y1 - y0 >= leastSide else { return nil }
        return CGRect(x: x0, y: y0, width: x1 - x0, height: y1 - y0)
    }

    /// The words under the marked picture, or nil for a note with no words.
    static func caption(_ note: String) -> String? {
        let words = note.split(whereSeparator: \.isWhitespace).joined(separator: " ")
        return words.isEmpty ? nil : "Marked region: \(words)"
    }

    /// The sizes of the marks on a picture `width` × `height` pixels: they follow the picture,
    /// so a mark on a large screenshot is still seen when the picture is shown small.
    static func metrics(width: Int, height: Int) -> (stroke: CGFloat, font: CGFloat, padding: CGFloat) {
        let longest = CGFloat(max(width, height))
        let stroke = max(3, (longest / 250).rounded())
        let font = min(36, max(14, (CGFloat(width) / 50).rounded()))
        return (stroke, font, (font * 0.6).rounded())
    }

    /// `attachment` with `mark` drawn on it: a box round the region, and the note in a band
    /// under the picture. The same id, so it takes the original's place. Nil when `attachment`
    /// is not a picture that can be read. `jpegQuality` is a photograph's: the Remote gives
    /// `PhoneAttachment`'s, so the copy stays about the size of the picture it shrank.
    static func marked(_ attachment: Attachment, with mark: PictureMark, jpegQuality: CGFloat = jpegQuality) -> Attachment? {
        guard case .image(let data, let mimeType, _) = attachment.block,
              let source = CGImageSourceCreateWithData(data as CFData, nil),
              let picture = CGImageSourceCreateImageAtIndex(source, 0, nil) else { return nil }
        let width = picture.width, height = picture.height
        let sizes = metrics(width: width, height: height)
        let caption = caption(mark.note).map { text in
            // Core Text's own keys, which it reads the same on the Mac and on iOS.
            NSAttributedString(string: text, attributes: [
                NSAttributedString.Key(kCTFontAttributeName as String): font(ofSize: sizes.font),
                NSAttributedString.Key(kCTForegroundColorAttributeName as String): pixel(Paper.ink),
            ])
        }
        let setter = caption.map { CTFramesetterCreateWithAttributedString($0) }
        let textWidth = CGFloat(width) - 2 * sizes.padding
        let textHeight = setter.map {
            CTFramesetterSuggestFrameSizeWithConstraints($0, CFRange(), nil,
                                                         CGSize(width: textWidth, height: .greatestFiniteMagnitude), nil).height.rounded(.up)
        } ?? 0
        let band = setter == nil ? 0 : Int(textHeight + 2 * sizes.padding)
        guard let context = CGContext(data: nil, width: width, height: height + band, bitsPerComponent: 8, bytesPerRow: 0,
                                      space: CGColorSpace(name: CGColorSpace.sRGB) ?? CGColorSpaceCreateDeviceRGB(),
                                      bitmapInfo: CGImageAlphaInfo.premultipliedLast.rawValue) else { return nil }
        // Core Graphics counts from the bottom left: the band is at the bottom, the picture over it.
        context.draw(picture, in: CGRect(x: 0, y: band, width: width, height: height))
        let box = CGRect(x: mark.region.minX * CGFloat(width),
                         y: CGFloat(band) + (1 - mark.region.maxY) * CGFloat(height),
                         width: mark.region.width * CGFloat(width),
                         height: mark.region.height * CGFloat(height))
        // A light edge under the line, so the box is seen on a dark picture and on a red one.
        context.setStrokeColor(pixel(Paper.raised))
        context.setLineWidth(sizes.stroke * 2)
        context.stroke(box)
        context.setStrokeColor(pixel(StateTint.failure.color ?? Paper.ink))
        context.setLineWidth(sizes.stroke)
        context.stroke(box)
        if let setter {
            context.setFillColor(pixel(Paper.raised))
            context.fill(CGRect(x: 0, y: 0, width: width, height: band))
            let path = CGPath(rect: CGRect(x: sizes.padding, y: sizes.padding, width: textWidth, height: textHeight), transform: nil)
            CTFrameDraw(CTFramesetterCreateFrame(setter, CFRange(), path, nil), context)
        }
        guard let drawn = context.makeImage() else { return nil }
        // A photograph stays a JPEG, so the copy is not many times its size; anything else is a PNG.
        let jpeg = mimeType == "image/jpeg"
        let out = NSMutableData()
        guard let destination = CGImageDestinationCreateWithData(out, (jpeg ? UTType.jpeg : UTType.png).identifier as CFString, 1, nil)
        else { return nil }
        CGImageDestinationAddImage(destination, drawn,
                                   jpeg ? [kCGImageDestinationLossyCompressionQuality: jpegQuality] as CFDictionary : nil)
        guard CGImageDestinationFinalize(destination) else { return nil }
        var copy = Attachment.image(out as Data, mimeType: jpeg ? "image/jpeg" : "image/png", name: attachment.displayName)
        copy.id = attachment.id
        return copy
    }

    /// A token's colour as it is in the light appearance: a marked picture is the same picture
    /// whichever appearance the window has.
    private static func pixel(_ color: Color) -> CGColor {
        #if os(macOS)
        var out = CGColor(gray: 0, alpha: 1)
        NSAppearance(named: .aqua)?.performAsCurrentDrawingAppearance { out = NSColor(color).cgColor }
        return out
        #else
        UIColor(color).resolvedColor(with: UITraitCollection(userInterfaceStyle: .light)).cgColor
        #endif
    }

    /// The caption's face: the system's, medium.
    private static func font(ofSize size: CGFloat) -> CTFont {
        #if os(macOS)
        NSFont.systemFont(ofSize: size, weight: .medium) as CTFont
        #else
        UIFont.systemFont(ofSize: size, weight: .medium) as CTFont
        #endif
    }
}

/// Mark a region of an attached picture and say what it is (#8797): drag on the picture, type a
/// note, Mark. Remove Mark puts the picture back as it was attached.
struct MarkPictureSheet: View {
    /// The picture as it was attached.
    let original: Attachment
    /// The mark it has now, if any.
    let mark: PictureMark?
    /// The new mark, or nil to remove the one it has.
    let done: (PictureMark?) -> Void

    @Environment(\.dismiss) private var dismiss
    @State private var region: CGRect?
    @State private var note: String
    @State private var picture: PlatformImage?
    @FocusState private var noteFocused: Bool

    init(original: Attachment, mark: PictureMark?, done: @escaping (PictureMark?) -> Void) {
        self.original = original
        self.mark = mark
        self.done = done
        _region = State(initialValue: mark?.region)
        _note = State(initialValue: mark?.note ?? "")
        if case .image(let data, _, _) = original.block { _picture = State(initialValue: PlatformImage(data: data)) }
    }

    var body: some View {
        PaperSheet(title: Self.title(original), size: .wide,
                   primary: PaperSheetPrimary(title: "Mark", busyVerb: "Marking…", isEnabled: region != nil) {
                       if let region { done(PictureMark(region: region, note: note)) }
                       dismiss()
                   },
                   content: {
                       #if os(macOS)
                       parts
                       #else
                       // The bar has the title, Cancel and Mark; the parts scroll under it, so
                       // the note stays in reach over the keyboard.
                       ScrollView {
                           VStack(alignment: .leading, spacing: Paper.Space.m) { parts }
                               .paperPageEdge()
                               .padding(.vertical, Paper.Space.m)
                       }
                       #endif
                   },
                   link: {
                       if mark != nil {
                           Button("Remove Mark") {
                               done(nil)
                               dismiss()
                           }
                       }
                   })
        #if os(macOS)
        .frame(width: Paper.SheetWidth.wide)
        .paperSheet()
        #else
        // A drag down on the picture draws a region: it does not pull the sheet away.
        .interactiveDismissDisabled()
        #endif
    }

    /// The sheet's title: on the Mac it names the picture; an iPhone's bar has no room for a name.
    private static func title(_ original: Attachment) -> String {
        #if os(macOS)
        "Mark a region of \(original.displayName)"
        #else
        "Mark a Region"
        #endif
    }

    /// How to, the picture, the note.
    @ViewBuilder private var parts: some View {
        Text("Drag on the picture to mark the region. The agent gets a copy with the mark and the note. The picture itself is not changed.")
            .appText(.fine)
            .foregroundStyle(Paper.secondary)
            .fixedSize(horizontal: false, vertical: true)
        canvas
        TextField("Note about the region", text: $note)
            .textFieldStyle(.roundedBorder)
            .focused($noteFocused)
            .accessibilityLabel("Note about the region")
    }

    /// The picture, as large as the sheet lets it be, with the region over it.
    @ViewBuilder private var canvas: some View {
        if let picture {
            Image(platformImage: picture)
                .resizable()
                .aspectRatio(contentMode: .fit)
                .overlay {
                    GeometryReader { geometry in
                        let size = geometry.size
                        ZStack(alignment: .topLeading) {
                            Rectangle().fill(.clear).contentShape(Rectangle())
                            if let region {
                                Rectangle()
                                    .strokeBorder(StateTint.failure.style(or: .primary), lineWidth: 2)
                                    .background(Rectangle().strokeBorder(Paper.raised, lineWidth: 4))
                                    .frame(width: region.width * size.width, height: region.height * size.height)
                                    .offset(x: region.minX * size.width, y: region.minY * size.height)
                                    .accessibilityHidden(true)
                            }
                        }
                        .gesture(DragGesture(minimumDistance: 0)
                            .onChanged { drag in
                                region = PictureMarker.region(from: drag.startLocation, to: drag.location, in: size) ?? region
                            }
                            .onEnded { _ in
                                // The Mac goes on to the note. On iPhone and iPad the keyboard
                                // would cover the picture while the region is still being drawn.
                                #if os(macOS)
                                noteFocused = true
                                #endif
                            })
                    }
                }
                .frame(maxWidth: .infinity, maxHeight: 380)
                .clipShape(RoundedRectangle(cornerRadius: Paper.Radius.control))
                .accessibilityElement()
                .accessibilityLabel(region == nil ? "Picture, no region marked" : "Picture, a region is marked")
                .accessibilityHint("Drag to mark a region")
        }
    }
}
