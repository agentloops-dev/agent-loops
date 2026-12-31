#if DEBUG
import AppKit
import Foundation
import SwiftTerm
import WebKit

/// The window drawn into a PNG by itself (#1172), with its sheet and child windows over it
/// where they sit, at the screen's scale or at one asked for (#1855: a video's 2× on a 1×
/// screen). No window server capture, so a locked screen still gets a picture.
///
/// Every view draws into its layer first, then the layer tree is rendered (`render(in:)`):
/// SwiftUI draws most of a page as plain layers with no view, which `cacheDisplay` leaves
/// out. What a layer render cannot draw is drawn again over it: glass and a scroll view's
/// edge show their content through portals, a selected sidebar row is a material, and the
/// terminal draws only when asked. Glass that the render leaves clear, and a search field
/// it draws white, are filled with the colour the screen's material has (#8939). A web view
/// draws in its own process, so its picture is asked for before the shot
/// (`snapshotWebViews`) and drawn in place (#3854). The spike behind this is in the PR for
/// #1172.
@MainActor
enum WalkShot {
    /// A drawn window, made into a PNG off the main thread: the encoding was a fifth of a
    /// shot's time, and a video takes several a second (#1078). Nothing draws into it after.
    struct Drawn: @unchecked Sendable {
        let canvas: NSBitmapImageRep
        var png: Data? { canvas.representation(using: .png, properties: [:]) }
    }

    /// Without `shadows`, the layers' shadows are left out: a layer render blurs each one in
    /// software, most of a shot's time, too slow for a video's frames (#1078).
    static func picture(of window: NSWindow, shadows: Bool = true, scale: CGFloat? = nil) -> Drawn? {
        prepare(window)
        let scale = scale ?? window.backingScaleFactor
        guard window.contentView != nil else { return nil }
        let over = [window.attachedSheet].compactMap { $0 } + (window.childWindows ?? []).filter(\.isVisible)
        // A clear layer draws nothing, but a layer render still draws all under it, through
        // a picture of its own: a pane SwiftUI keeps by its opacity was most of a shot's
        // time (#1078). Hidden while the shot is drawn, as are shadows when not wanted, and
        // the sidebar's faint tint (5%), drawn the same way over all of the sidebar.
        let roots = ([window] + over).compactMap { $0.contentView?.superview ?? $0.contentView }
        // Sampled before layers are changed. `cacheDisplay` follows the window's appearance.
        // A layer render of the same glass does not (#8939).
        let fills = plainFills(under: roots)
        for each in roots { redraw(each, scale: scale) }
        let muted = MutedLayers(roots, shadows: shadows, fills: fills)
        defer { muted.restore() }
        let appearance = window.effectiveAppearance
        let placements: [(NSView, CGRect)] = ([window] + over).enumerated().compactMap { index, layer in
            guard let view = layer.contentView?.superview ?? layer.contentView else { return nil }
            // Where it sits on the window, in points from the window's bottom left.
            let origin = index == 0 ? CGPoint.zero
                : CGPoint(x: layer.frame.minX - window.frame.minX, y: layer.frame.minY - window.frame.minY)
            return (view, CGRect(origin: origin, size: layer.frame.size))
        }
        return picture(size: window.frame.size, scale: scale) {
            appearance.performAsCurrentDrawingAppearance {
                for (view, place) in placements {
                    render(view, in: place)
                    // After the render: a fill drawn under the glass is wiped when the glass
                    // composites, and a clear pixel is white in a viewer.
                    paintUnder(fills, on: view, place: place)
                }
            }
        }
    }

    /// Every view draws into its layer: a window that is not on screen (locked, covered)
    /// has left that for later. Before the canvas is made the current context: drawn while
    /// it was, SwiftUI's text layers kept a picture upside down (#1078).
    ///
    /// At a `scale` over the screen's, each layer is drawn again at that scale first, so its
    /// text is sharp on the canvas, not a 1× picture made bigger (#1855).
    private static func redraw(_ root: NSView, scale: CGFloat? = nil) {
        root.layoutSubtreeIfNeeded()
        if let scale, let layer = root.layer, scale > (root.window?.backingScaleFactor ?? scale) {
            func sharpen(_ layer: CALayer) {
                defer { layer.sublayers?.forEach(sharpen) }
                // Only a layer that draws its own contents (text, a path) is drawn again at
                // the scale. One whose contents were given it (a symbol, an image) keeps them
                // and its scale: asked to draw, it would be left empty.
                guard layer.contentsScale != scale, draws(layer) else { return }
                layer.contentsScale = scale
                layer.setNeedsDisplay()
            }
            sharpen(layer)
        }
        for view in [root] + root.subviews(of: NSView.self) where !view.isHiddenOrHasHiddenAncestor {
            view.needsDisplay = true
            view.displayIfNeeded()
        }
    }

    /// Whether `layer` makes its own contents: through its delegate (a view), or as a class
    /// that draws (SwiftUI's text).
    private static func draws(_ layer: CALayer) -> Bool {
        if let delegate = layer.delegate,
           delegate.responds(to: #selector(CALayerDelegate.draw(_:in:))) || delegate.responds(to: #selector(CALayerDelegate.display(_:))) {
            return true
        }
        let type: AnyClass = type(of: layer)
        return [#selector(CALayer.draw(in:)), #selector(CALayer.display)].contains {
            class_getMethodImplementation(type, $0) != class_getMethodImplementation(CALayer.self, $0)
        }
    }

    /// `root`'s layer tree rendered as it stands, once `redraw` has had every view draw.
    /// SwiftUI draws much of a page as plain layers with no view, which only this reaches.
    private static func render(_ root: NSView, in place: CGRect) {
        // A rect in `root`'s points to one on the canvas, which counts from the bottom left.
        let canvas = { (rect: CGRect) -> CGRect in
            let y = root.isFlipped ? root.bounds.height - rect.maxY : rect.minY
            return CGRect(x: place.minX + rect.minX, y: place.minY + y, width: rect.width, height: rect.height)
        }
        renderLayer(of: root, at: place, clip: place)
        // A view raised above its siblings (`AboveAppKit`, #8748) composites over the content
        // drawn again below, which would otherwise go over it: the chat's bubble over the
        // inspector (#10745). So it, and what it shows through its own portals, come last.
        let raised = root.subviews(of: RaisedHostingView.self).filter(isShown)
        let below = root.subviews(of: NSView.self).filter { view in !raised.contains { view.isDescendant(of: $0) } }
        drawAgain(below, root: root, canvas: canvas)
        for each in raised {
            // Turned over from what the rule says, as a row's cell is.
            let shown = canvas(each.convert(each.bounds, to: root))
            renderLayer(of: each, at: shown, clip: shown, flip: each.isFlipped == each.layer?.isGeometryFlipped)
            drawAgain(each.subviews(of: NSView.self), root: root, canvas: canvas)
        }
        // Last, so no glass or scroll content drawn again goes over them.
        for view in root.subviews(of: WKWebView.self) where isShown(view) {
            guard let image = webShots[ObjectIdentifier(view)] else { continue }
            let shown = view.enclosingScrollView.map { $0.contentView.convert($0.contentView.visibleRect, to: root) } ?? root.bounds
            guard let context = NSGraphicsContext.current?.cgContext else { continue }
            context.saveGState()
            context.clip(to: canvas(shown))
            image.draw(in: canvas(view.convert(view.bounds, to: root)))
            context.restoreGState()
        }
    }

    /// What a layer render of `root` cannot draw, drawn again over it, for each of `views`.
    private static func drawAgain(_ views: [NSView], root: NSView, canvas: (CGRect) -> CGRect) {
        func again(_ view: NSView, _ within: CGRect) {
            renderLayer(of: view, at: canvas(view.convert(view.bounds, to: root)), clip: canvas(within))
        }
        for view in views where isShown(view) {
            let name = view.className
            if name.contains("GlassEffectView") {
                // Glass shows its content through a portal, which a layer render leaves out:
                // the content again, over the glass.
                for content in view.subviews where !content.isHidden && !isMaterial(content) {
                    again(content, content.convert(content.bounds, to: root))
                }
            } else if let clip = view as? NSClipView {
                // A scroll view with an edge effect shows its content through one too.
                let shown = clip.convert(clip.visibleRect, to: root)
                for content in clip.subviews where !content.isHidden { again(content, shown) }
            } else if let table = view as? NSTableView {
                selection(of: table, root: root, canvas: canvas)
            } else if view is TerminalView || name.hasPrefix("_NSTheme") {
                // The terminal and the window's buttons draw only when asked to, which a
                // layer render does not do.
                draw(view, view.bounds, at: canvas(view.convert(view.bounds, to: root)))
            }
        }
    }

    /// What each web view showed when last asked (#3854): a WKWebView draws in the web
    /// content process, which a layer render cannot reach, so it is drawn blank.
    private static var webShots: [ObjectIdentifier: NSImage] = [:]

    /// Asks each web view shown on `window` (and its sheet and child windows) for its own
    /// picture, for the next shot to draw. Each leaves `group` when its picture comes, on
    /// the main thread: the walk socket waits on `group` off it, then takes the shot.
    static func snapshotWebViews(in window: NSWindow, group: DispatchGroup) {
        webShots = [:]
        let over = [window.attachedSheet].compactMap { $0 } + (window.childWindows ?? []).filter(\.isVisible)
        for each in [window] + over {
            guard let root = each.contentView?.superview ?? each.contentView else { continue }
            for view in root.subviews(of: WKWebView.self) where isShown(view) && view.bounds.width >= 1 && view.bounds.height >= 1 {
                group.enter()
                view.takeSnapshot(with: nil) { image, _ in
                    MainActor.assumeIsolated { webShots[ObjectIdentifier(view)] = image }
                    group.leave()
                }
            }
        }
    }

    /// A selected row is drawn with a vibrant colour, which comes out black off screen: the
    /// grey of a window that is not key, which a scratch window never is, and the row's cells
    /// over it again.
    private static func selection(of table: NSTableView, root: NSView, canvas: (CGRect) -> CGRect) {
        // Lists that draw their own selection already show it in the cell's layer.
        guard table.selectionHighlightStyle != .none,
              let shown = table.enclosingScrollView.map({ $0.contentView.convert($0.contentView.visibleRect, to: root) })
        else { return }
        for row in table.selectedRowIndexes {
            guard let rowView = table.rowView(atRow: row, makeIfNecessary: false), isShown(rowView) else { continue }
            // A sidebar's selection is a material view in the row; a plain list's is drawn
            // into the row's content.
            let pill = rowView.subviews.first(where: { $0 is NSVisualEffectView })?.frame
                ?? rowView.layer?.sublayers?.first(where: { $0.className.contains("ContentLayer") })?.frame ?? rowView.bounds
            let place = canvas(rowView.convert(pill, to: root))
            guard let context = NSGraphicsContext.current?.cgContext else { continue }
            context.saveGState()
            context.clip(to: canvas(shown))
            rowView.effectiveAppearance.performAsCurrentDrawingAppearance {
                NSColor.unemphasizedSelectedContentBackgroundColor.setFill()
                NSBezierPath(roundedRect: place, xRadius: 5, yRadius: 5).fill()
            }
            context.restoreGState()
            for cell in rowView.subviews where isShown(cell) && !isMaterial(cell) && !cell.className.contains("Separator") {
                // Over the grey, so not `cacheDisplay`, which fills the cell white; and turned
                // over from what the rule says, as a row's cell is.
                renderLayer(of: cell, at: canvas(cell.convert(cell.bounds, to: root)), clip: canvas(shown),
                            flip: cell.isFlipped == cell.layer?.isGeometryFlipped)
            }
        }
    }

    /// Not hidden, by itself or above: SwiftUI hides a pane it keeps by its opacity.
    private static func isShown(_ view: NSView) -> Bool {
        var current: NSView? = view
        while let now = current {
            if now.isHidden || now.alphaValue == 0 || now.layer?.isHidden == true || now.layer?.opacity == 0 { return false }
            current = now.superview
        }
        return true
    }

    /// The `n`th view whose class name holds `name` (`name#2`), for looking at one view.
    static func pick(_ name: String, in window: NSWindow) -> NSView? {
        let parts = name.split(separator: "#")
        let nth = parts.count > 1 ? Int(parts[1]) ?? 1 : 1
        guard let root = window.contentView?.superview, let first = parts.first else { return nil }
        let all = ([root] + root.subviews(of: NSView.self)).filter { $0.className.contains(first) }
        return all.indices.contains(nth - 1) ? all[nth - 1] : nil
    }

    /// One view's layer tree at `place` on the canvas, cut to `clip`.
    private static func renderLayer(of view: NSView, at place: CGRect, clip: CGRect, flip: Bool? = nil) {
        guard let layer = view.layer, let context = NSGraphicsContext.current?.cgContext else { return }
        context.saveGState()
        context.clip(to: clip)
        context.translateBy(x: place.minX, y: place.minY)
        // A flipped view's layer counts from its top left, the canvas from its bottom left.
        if flip ?? (view.isFlipped != layer.isGeometryFlipped) {
            context.translateBy(x: 0, y: place.height)
            context.scaleBy(x: 1, y: -1)
        }
        layer.render(in: context)
        context.restoreGState()
    }

    /// One view only, the first whose class name holds `name` (`name#2`, the second): to
    /// see what draws.
    static func picture(ofView name: String, in window: NSWindow) -> Drawn? {
        prepare(window)
        guard let view = pick(name, in: window) else { return nil }
        let fills = plainFills(under: [view])
        redraw(view)
        let muted = MutedLayers([view], shadows: true, fills: fills)
        defer { muted.restore() }
        let appearance = window.effectiveAppearance
        return picture(size: view.bounds.size, scale: window.backingScaleFactor) {
            appearance.performAsCurrentDrawingAppearance {
                let place = CGRect(origin: .zero, size: view.bounds.size)
                render(view, in: place)
                paintUnder(fills, on: view, place: place)
            }
        }
    }

    /// What a window that is not on screen leaves for later, made now: a locked or covered
    /// window's table and outline make no row views until they are drawn on screen.
    static func prepare(_ window: NSWindow) {
        window.contentView?.layoutSubtreeIfNeeded()
        for table in window.contentView?.subviews(of: NSTableView.self) ?? [] {
            let rows = table.rows(in: table.visibleRect)
            guard rows.length > 0 else { continue }
            for row in rows.location..<(rows.location + rows.length) {
                _ = table.rowView(atRow: row, makeIfNecessary: true)
            }
        }
    }

    private static func picture(size: CGSize, scale: CGFloat, _ draw: () -> Void) -> Drawn? {
        guard size.width >= 1, size.height >= 1,
              let canvas = NSBitmapImageRep(bitmapDataPlanes: nil, pixelsWide: Int(size.width * scale),
                                            pixelsHigh: Int(size.height * scale), bitsPerSample: 8,
                                            samplesPerPixel: 4, hasAlpha: true, isPlanar: false,
                                            colorSpaceName: .deviceRGB, bytesPerRow: 0, bitsPerPixel: 0),
              let context = NSGraphicsContext(bitmapImageRep: canvas) else { return nil }
        canvas.size = size
        // The canvas counts in pixels: everything is drawn in points (#1078, a Retina screen).
        context.cgContext.scaleBy(x: scale, y: scale)
        NSGraphicsContext.saveGraphicsState()
        NSGraphicsContext.current = context
        draw()
        NSGraphicsContext.restoreGraphicsState()
        return Drawn(canvas: canvas)
    }

    /// One material and the colour the screen gives it. Opaque, so a clear pixel does not
    /// stay clear: a viewer draws that as white.
    private struct PlainFill {
        let view: NSView
        let color: NSColor
    }

    /// The glass and the sidebar search field, in the colour `cacheDisplay` gives them.
    /// That colour follows the view's appearance. A layer render does not: its stand-in for
    /// the window server's backdrop is white in a dark window, or it draws nothing (#8939).
    private static func plainFills(under roots: [NSView]) -> [PlainFill] {
        var fills: [PlainFill] = []
        for root in roots {
            for view in [root] + root.subviews(of: NSView.self) where wantsPlainFill(view) && isShown(view) {
                guard let color = plainFill(of: view) else { continue }
                fills.append(PlainFill(view: view, color: color))
            }
        }
        return fills
    }

    /// Drawn behind the layer render, in the same canvas. `destinationOver` leaves text and
    /// rows, and fills only what the glass left clear. A fill painted first is wiped: the
    /// glass composites its own clear picture over it. Smaller fills go first, so the search
    /// field keeps its colour when the sidebar is painted behind the rest.
    private static func paintUnder(_ fills: [PlainFill], on root: NSView, place: CGRect) {
        guard let context = NSGraphicsContext.current?.cgContext, !fills.isEmpty else { return }
        let ordered = fills.sorted {
            $0.view.bounds.width * $0.view.bounds.height < $1.view.bounds.width * $1.view.bounds.height
        }
        context.saveGState()
        context.setBlendMode(.destinationOver)
        for fill in ordered where fill.view === root || fill.view.isDescendant(of: root) {
            let local = fill.view.convert(fill.view.bounds, to: root)
            let y = root.isFlipped ? root.bounds.height - local.maxY : local.minY
            let rect = CGRect(x: place.minX + local.minX, y: place.minY + y, width: local.width, height: local.height)
            guard rect.width >= 1, rect.height >= 1 else { continue }
            context.saveGState()
            context.clip(to: rect)
            context.setFillColor(fill.color.cgColor)
            context.fill(rect)
            context.restoreGState()
        }
        context.restoreGState()
    }

    /// What the shot hides, put back when the picture returns. Faint layers and unwanted
    /// shadows, as before, and the search field's glass: that glass is an SDF layer with no
    /// contents, and off screen it draws white. Its label is a sibling, so hiding the glass
    /// leaves the words (#8939).
    @MainActor
    private final class MutedLayers {
        private var shadowed: [(CALayer, Float)] = []
        private var clear: [CALayer] = []
        private var whitened: [(CALayer, CGColor)] = []

        init(_ roots: [NSView], shadows: Bool, fills: [PlainFill]) {
            let filled = Set(fills.map { ObjectIdentifier($0.view) })
            func visit(_ layer: CALayer, inFill: Bool, inSearch: Bool) {
                let delegate = layer.delegate as? NSView
                let name = delegate?.className ?? ""
                let starts = delegate.map { filled.contains(ObjectIdentifier($0)) } ?? false
                let fill = inFill || starts
                let search = inSearch || (starts && name.contains("SearchField"))
                let kind = layer.className
                let standIn = ["SDF", "Backdrop", "Portal", "Chameleon", "Glass"].contains { kind.contains($0) }
                if fill, standIn || search, let background = layer.backgroundColor, WalkShot.isNearlyWhite(background) {
                    whitened.append((layer, background))
                }
                if search, layer.contents == nil, kind.contains("SDF"),
                   layer.bounds.height < 80, layer.bounds.width > 100, !layer.isHidden {
                    clear.append(layer)
                }
                if layer.opacity < 0.1, !layer.isHidden { clear.append(layer); return }
                if !shadows, layer.shadowOpacity > 0 { shadowed.append((layer, layer.shadowOpacity)) }
                layer.sublayers?.forEach { visit($0, inFill: fill, inSearch: search) }
            }
            for each in roots { each.layer.map { visit($0, inFill: false, inSearch: false) } }
            CATransaction.begin()
            CATransaction.setDisableActions(true)
            shadowed.forEach { $0.0.shadowOpacity = 0 }
            clear.forEach { $0.isHidden = true }
            whitened.forEach { $0.0.backgroundColor = nil }
        }

        func restore() {
            shadowed.forEach { $0.0.shadowOpacity = $0.1 }
            clear.forEach { $0.isHidden = false }
            whitened.forEach { $0.0.backgroundColor = $0.1 }
            CATransaction.commit()
        }
    }

    /// A large glass (the sidebar) and the search field. A small glass is a toolbar
    /// button: its own layers already draw, and a flat fill would cover the symbol.
    private static func wantsPlainFill(_ view: NSView) -> Bool {
        let name = view.className
        if name.contains("AppKitSearchField") || name == "NSSearchField" { return true }
        guard let glass = NSClassFromString("NSGlassEffectView"), view.isKind(of: glass) else { return false }
        return view.bounds.width >= 100 && view.bounds.height >= 100
    }

    /// `cacheDisplay` of the material, with the rows hidden so a row is not the sample.
    /// The effect overlay stays. A white or black sample is the stand-in, not the fill, so
    /// a dark window uses its own background instead.
    private static func plainFill(of view: NSView) -> NSColor? {
        let dark = view.effectiveAppearance.bestMatch(from: [.darkAqua, .aqua]) == .darkAqua
        let color: NSColor?
        if let sampled = sampleFill(of: view), usableFill(sampled) {
            color = sampled
        } else if dark {
            var resolved: NSColor?
            view.effectiveAppearance.performAsCurrentDrawingAppearance {
                resolved = NSColor.windowBackgroundColor.usingColorSpace(.sRGB)
            }
            color = resolved
        } else {
            color = nil
        }
        // Opaque. A translucent fill would leave the PNG clear, which a viewer draws white.
        guard let color, let rgb = color.usingColorSpace(.sRGB) else { return nil }
        return rgb.withAlphaComponent(1)
    }

    private static func sampleFill(of view: NSView) -> NSColor? {
        let bounds = view.bounds
        guard bounds.width >= 1, bounds.height >= 1,
              let rep = view.bitmapImageRepForCachingDisplay(in: bounds) else { return nil }
        let content = view.subviews.filter { !$0.className.contains("NSCoreHostingView") }
        let was = content.map(\.isHidden)
        content.forEach { $0.isHidden = true }
        defer { for (child, hidden) in zip(content, was) { child.isHidden = hidden } }
        let saved = NSGraphicsContext.current
        NSGraphicsContext.current = nil
        defer { NSGraphicsContext.current = saved }
        view.cacheDisplay(in: bounds, to: rep)
        return rep.colorAt(x: min(8, rep.pixelsWide - 1), y: rep.pixelsHigh / 2)
    }

    /// A grey with some body: the material. White is the stand-in. Black is a layer whose
    /// contents are on the GPU. A tint (an icon) is not a fill.
    private static func usableFill(_ color: NSColor) -> Bool {
        guard let rgb = color.usingColorSpace(.sRGB), rgb.alphaComponent > 0.2 else { return false }
        if isNearlyWhite(rgb) || isNearlyBlack(rgb) { return false }
        let spread = max(rgb.redComponent, rgb.greenComponent, rgb.blueComponent)
            - min(rgb.redComponent, rgb.greenComponent, rgb.blueComponent)
        return spread < 0.08
    }

    private static func isNearlyWhite(_ color: NSColor) -> Bool {
        guard let rgb = color.usingColorSpace(.sRGB) else { return false }
        return rgb.alphaComponent > 0.45 && rgb.redComponent > 0.9 && rgb.greenComponent > 0.9 && rgb.blueComponent > 0.9
    }

    private static func isNearlyBlack(_ color: NSColor) -> Bool {
        guard let rgb = color.usingColorSpace(.sRGB) else { return false }
        return rgb.redComponent < 0.04 && rgb.greenComponent < 0.04 && rgb.blueComponent < 0.04
    }

    private static func isNearlyWhite(_ color: CGColor) -> Bool {
        guard color.alpha > 0.45, let components = color.components, !components.isEmpty else { return false }
        let red = components[0]
        let green = components.count >= 3 ? components[1] : red
        let blue = components.count >= 3 ? components[2] : red
        return red > 0.9 && green > 0.9 && blue > 0.9
    }

    /// Glass, a material, a scroll edge: drawn on screen from what is behind the window, and
    /// as a flat fill off it, which would cover the content.
    private static func isMaterial(_ view: NSView) -> Bool {
        let name = view.className
        return ["Glass", "VisualEffect", "Backdrop", "Pocket", "NSCoreHostingView", "TitlebarBackground"].contains { name.contains($0) }
    }

    private static func draw(_ view: NSView, _ rect: CGRect, at place: CGRect) {
        guard rect.width >= 1, rect.height >= 1, var rep = view.bitmapImageRepForCachingDisplay(in: rect) else { return }
        // At the canvas's scale, not the screen's (#1855).
        let scale = abs(NSGraphicsContext.current?.cgContext.ctm.a ?? 1)
        if scale > CGFloat(rep.pixelsWide) / rect.width,
           let sharp = NSBitmapImageRep(bitmapDataPlanes: nil, pixelsWide: Int(rect.width * scale), pixelsHigh: Int(rect.height * scale),
                                        bitsPerSample: 8, samplesPerPixel: 4, hasAlpha: true, isPlanar: false,
                                        colorSpaceName: .deviceRGB, bytesPerRow: 0, bitsPerPixel: 0) {
            sharp.size = rect.size
            rep = sharp
        }
        view.cacheDisplay(in: rect, to: rep)
        rep.draw(in: place)
    }
}
#endif
