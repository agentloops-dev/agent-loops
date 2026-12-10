import AppKit
import Foundation
import SwiftUI
import Testing
@testable import Agents

/// The component gallery's snapshot tests (#8629, epic #8625). Each entry of
/// `ComponentGallery.entries` is drawn light and dark at its fixed size and compared with the
/// picture stored in `Gallery/Snapshots` beside this file. A difference fails and keeps both
/// pictures (the stored one and the new one) as attachments and under `build/gallery-snapshots`.
///
/// To draw the pictures again after a change to a token or a standard component:
///
///     scripts/gallery-snapshots.sh record
///
/// Then commit them: they are a design-system path (design/review-paths.txt), so the pull
/// request waits for Alex's Approve (#8626).
@MainActor
@Suite("Component gallery snapshots")
struct GallerySnapshotTests {
    init() { PaperFonts.register() }

    /// Every component and state that `design/components.json` lists for the Mac has one entry
    /// in the gallery, and every entry is one of them, so a component added there is drawn
    /// here too (#8631). A component's tier says which clients draw it.
    @Test func everyMacComponentStateHasOneEntry() throws {
        let drawn = ComponentGallery.entries.map(\.id)
        #expect(Set(drawn).count == drawn.count, "an entry is in the gallery twice")
        try expectSame(drawn: drawn, listed: Self.listedStates(for: "mac"), client: "Mac")
    }

    /// The same for the Remote, whose gallery is the Mac's without `ComponentGallery.macOnly`.
    @Test func everyRemoteComponentStateHasOneEntry() throws {
        let macOnly = Set(ComponentGallery.macOnly.map(\.id))
        let drawn = ComponentGallery.entries.map(\.id).filter { !macOnly.contains($0) }
        try expectSame(drawn: drawn, listed: Self.listedStates(for: "remote"), client: "Remote")
    }

    private func expectSame(drawn: [String], listed: [String], client: String) {
        let missing = listed.filter { !drawn.contains($0) }
        #expect(missing.isEmpty, "components.json states for the \(client) with no gallery entry: \(missing)")
        let extra = drawn.filter { !listed.contains($0) }
        #expect(extra.isEmpty, "\(client) gallery entries that components.json does not list for it: \(extra)")
    }

    /// Every stored picture belongs to an entry: a renamed state leaves no old picture behind.
    @Test func everyStoredPictureHasAnEntry() throws {
        let names = Set(ComponentGallery.entries.filter(\.isDrawn).flatMap { entry in
            GalleryLook.allCases.map { "\(entry.pictureName)--\($0.rawValue).png" }
        })
        let stored = try FileManager.default.contentsOfDirectory(atPath: Self.snapshots.path)
            .filter { $0.hasSuffix(".png") }
        let orphans = stored.filter { !names.contains($0) }.sorted()
        #expect(orphans.isEmpty, "stored pictures with no gallery entry: \(orphans)")
        let older = try FileManager.default.contentsOfDirectory(atPath: Self.olderSnapshots.path)
            .filter { $0.hasSuffix(".png") }
        let unexpected = older.filter { !names.contains($0) || !$0.hasSuffix("--dark.png") }.sorted()
        #expect(unexpected.isEmpty, "older runner pictures with no dark gallery entry: \(unexpected)")
    }

    /// Each entry with a picture, in one look. One test for each look, not for each entry:
    /// the entries are the main actor's, and a test's arguments cannot be.
    @Test(arguments: GalleryLook.allCases)
    func entriesMatchTheirPictures(look: GalleryLook) throws {
        for entry in ComponentGallery.entries where entry.isDrawn {
            try check(entry, look: look)
        }
    }

    private func check(_ entry: GalleryEntry, look: GalleryLook) throws {
        let name = "\(entry.pictureName)--\(look.rawValue).png"
        let drawn = try GallerySnapshot.draw(entry, look: look)
        let stored = Self.snapshots.appending(path: name)

        if ProcessInfo.processInfo.environment["GALLERY_RECORD"] == "1" {
            try FileManager.default.createDirectory(at: Self.snapshots, withIntermediateDirectories: true)
            try drawn.png.write(to: stored)
            return
        }
        guard let storedData = try? Data(contentsOf: stored), let storedPicture = GallerySnapshot(png: storedData) else {
            try keep(drawn: drawn, stored: nil, name: name)
            Issue.record("No stored picture \(name). Draw it with scripts/gallery-snapshots.sh record.")
            return
        }
        if let difference = drawn.difference(from: storedPicture) {
            // The two xcode-27 runner images draw the native dark switch differently (#9081).
            // Use the same comparison limits for the captured older picture of each affected entry.
            if look == .dark,
               let olderData = try? Data(contentsOf: Self.olderSnapshots.appending(path: name)),
               let olderPicture = GallerySnapshot(png: olderData),
               drawn.difference(from: olderPicture) == nil {
                return
            }
            try keep(drawn: drawn, stored: storedData, name: name)
            Issue.record("\(entry.id) (\(look.rawValue)) differs from \(name): \(difference). If the change is meant, draw it again with scripts/gallery-snapshots.sh record; Alex approves it on the pull request.")
        }
    }

    /// The new picture and the stored one, as attachments and in `build/gallery-snapshots`,
    /// which CI keeps as an artifact.
    private func keep(drawn: GallerySnapshot, stored: Data?, name: String) throws {
        let base = (name as NSString).deletingPathExtension
        Attachment.record(drawn.png, named: "\(base)--new.png")
        if let stored { Attachment.record(stored, named: "\(base)--stored.png") }
        let folder = Self.repository.appending(path: "build/gallery-snapshots")
        try FileManager.default.createDirectory(at: folder, withIntermediateDirectories: true)
        try drawn.png.write(to: folder.appending(path: "\(base)--new.png"))
        if let stored { try stored.write(to: folder.appending(path: "\(base)--stored.png")) }
    }

    // MARK: - Where things are

    /// The checkout: `GALLERY_ROOT`, which scripts/gallery-snapshots.sh sets, as the shared build
    /// cache maps `#filePath` to a path of its own (`/^worktree/…`); else this file's.
    static let repository: URL = {
        if let root = ProcessInfo.processInfo.environment["GALLERY_ROOT"], !root.isEmpty {
            return URL(fileURLWithPath: root, isDirectory: true)
        }
        return URL(fileURLWithPath: #filePath).deletingLastPathComponent()
            .deletingLastPathComponent().deletingLastPathComponent().deletingLastPathComponent()
    }()
    static let snapshots = repository.appending(path: "App/Tests/Gallery/Snapshots")
    static let olderSnapshots = snapshots.appending(path: "xcode-27-20261123")

    /// The clients each parity tier (#2796) draws a component on. A web+link component is drawn
    /// on the web only: the Mac shows a link to it. Keep in step with Web/dev/catalog.ts.
    static let tierClients: [String: Set<String>] = [
        "core": ["mac", "remote", "web"],
        "mac+web": ["mac", "web"],
        "web+link": ["web"],
        "mac": ["mac"],
        "web": ["web"],
        "remote": ["remote"],
    ]

    /// "Component/state" for each state of each component whose tier names `client`.
    static func listedStates(for client: String) throws -> [String] {
        struct Catalogue: Decodable {
            struct Component: Decodable {
                let name: String
                let states: [String]
                let tier: String
            }
            let components: [Component]
        }
        let data = try Data(contentsOf: repository.appending(path: "design/components.json"))
        let catalogue = try JSONDecoder().decode(Catalogue.self, from: data)
        let unknown = catalogue.components.filter { tierClients[$0.tier] == nil }.map(\.tier)
        #expect(unknown.isEmpty, "components.json tiers with no clients in GallerySnapshotTests.tierClients: \(unknown)")
        return catalogue.components.filter { tierClients[$0.tier]?.contains(client) == true }.flatMap { component in
            component.states.map { "\(component.name)/\($0)" }
        }
    }
}

/// A gallery entry drawn to pixels, and how it differs from another.
struct GallerySnapshot {
    let width: Int
    let height: Int
    /// RGBA, 8 bits a channel, row by row.
    let pixels: [UInt8]

    /// Drawn at 2 pixels a point, whatever the screen: the same picture on a laptop and CI.
    static let scale: CGFloat = 2

    /// A channel that differs by more than this counts the pixel as changed: below it is the
    /// rounding of one renderer against another.
    static let channelTolerance = 4
    /// The share of pixels that may change: a line of text drawn a hair aside. A token's
    /// colour changes far more than this.
    static let pixelTolerance = 0.001

    @MainActor static func draw(_ entry: GalleryEntry, look: GalleryLook) throws -> GallerySnapshot {
        let sharp = entry.macSharpened
        let size = CGSize(width: sharp?.width ?? entry.width, height: sharp?.height ?? entry.height)
        let host = NSHostingView(rootView: GalleryFrame(entry: entry, look: look)
            .transaction { $0.disablesAnimations = true })
        let appearance = NSAppearance(named: look == .dark ? .darkAqua : .aqua)
        let window = NSWindow(contentRect: CGRect(origin: .zero, size: size), styleMask: [.borderless],
                              backing: .buffered, defer: false)
        window.appearance = appearance
        host.appearance = appearance
        window.contentView = host
        host.frame = CGRect(origin: .zero, size: size)
        host.layoutSubtreeIfNeeded()
        // One turn of the run loop, so SwiftUI has drawn what it laid out.
        RunLoop.main.run(until: Date().addingTimeInterval(0.05))
        host.layoutSubtreeIfNeeded()

        let pixelsWide = Int(size.width * scale), pixelsHigh = Int(size.height * scale)
        guard let rep = NSBitmapImageRep(bitmapDataPlanes: nil, pixelsWide: pixelsWide, pixelsHigh: pixelsHigh,
                                         bitsPerSample: 8, samplesPerPixel: 4, hasAlpha: true, isPlanar: false,
                                         colorSpaceName: .deviceRGB, bytesPerRow: pixelsWide * 4, bitsPerPixel: 32)
        else { throw GallerySnapshotError.noBitmap }
        rep.size = size
        appearance?.performAsCurrentDrawingAppearance {
            host.cacheDisplay(in: host.bounds, to: rep)
        }
        window.contentView = nil
        guard let png = rep.representation(using: .png, properties: [:]), let snapshot = GallerySnapshot(png: png)
        else { throw GallerySnapshotError.noBitmap }
        return snapshot
    }

    /// Reads a PNG into RGBA pixels in sRGB, so a stored picture and a new one compare alike.
    init?(png: Data) {
        guard let source = CGImageSourceCreateWithData(png as CFData, nil),
              let image = CGImageSourceCreateImageAtIndex(source, 0, nil),
              let space = CGColorSpace(name: CGColorSpace.sRGB) else { return nil }
        let wide = image.width, high = image.height
        var buffer = [UInt8](repeating: 0, count: wide * high * 4)
        let drawn = buffer.withUnsafeMutableBytes { bytes -> Bool in
            guard let context = CGContext(data: bytes.baseAddress, width: wide, height: high, bitsPerComponent: 8,
                                          bytesPerRow: wide * 4, space: space,
                                          bitmapInfo: CGImageAlphaInfo.premultipliedLast.rawValue) else { return false }
            context.draw(image, in: CGRect(x: 0, y: 0, width: wide, height: high))
            return true
        }
        guard drawn else { return nil }
        width = wide
        height = high
        pixels = buffer
    }

    /// The pixels again as a PNG.
    var png: Data {
        guard let space = CGColorSpace(name: CGColorSpace.sRGB),
              let provider = CGDataProvider(data: Data(pixels) as CFData),
              let image = CGImage(width: width, height: height, bitsPerComponent: 8, bitsPerPixel: 32, bytesPerRow: width * 4,
                                  space: space, bitmapInfo: CGBitmapInfo(rawValue: CGImageAlphaInfo.premultipliedLast.rawValue),
                                  provider: provider, decode: nil, shouldInterpolate: false, intent: .defaultIntent)
        else { return Data() }
        return NSBitmapImageRep(cgImage: image).representation(using: .png, properties: [:]) ?? Data()
    }

    /// Nil when the two are the same picture within the tolerances; else what differs.
    func difference(from other: GallerySnapshot) -> String? {
        guard width == other.width, height == other.height else {
            return "size \(width)×\(height) px, stored \(other.width)×\(other.height) px"
        }
        var changed = 0
        for pixel in stride(from: 0, to: pixels.count, by: 4) {
            for channel in 0 ..< 4 where abs(Int(pixels[pixel + channel]) - Int(other.pixels[pixel + channel])) > Self.channelTolerance {
                changed += 1
                break
            }
        }
        let share = Double(changed) / Double(width * height)
        guard share > Self.pixelTolerance else { return nil }
        return String(format: "%d pixels (%.2f%%) changed", changed, share * 100)
    }
}

enum GallerySnapshotError: Error {
    case noBitmap
}
