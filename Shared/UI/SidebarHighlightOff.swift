#if os(macOS)
import AppKit
import SwiftUI

/// Turns off a list table's own selection fill, so the row's `PaperRow` selection (or `PaperSelectionRow`)
/// shows: the sidebar's and Work's lists (#8762). The table still keeps the selection, the keyboard and VoiceOver's "selected".
struct SidebarHighlightOff: NSViewRepresentable {
    func makeNSView(context: Context) -> NSView { Finder() }
    func updateNSView(_ view: NSView, context: Context) { (view as? Finder)?.apply() }

    final class Finder: NSView {
        override func viewDidMoveToWindow() {
            super.viewDidMoveToWindow()
            apply()
            // SwiftUI makes the table after this view on a first draw.
            DispatchQueue.main.async { [weak self] in self?.apply() }
        }

        func apply() {
            var node: NSView? = superview
            while let current = node {
                if let table = Self.table(under: current) {
                    if table.selectionHighlightStyle != .none { table.selectionHighlightStyle = .none }
                    return
                }
                node = current.superview
            }
        }

        /// The nearest table under a view, breadth first.
        private static func table(under view: NSView) -> NSTableView? {
            var queue = view.subviews
            while !queue.isEmpty {
                let next = queue.removeFirst()
                if let table = next as? NSTableView { return table }
                queue += next.subviews
            }
            return nil
        }
    }
}
#endif
