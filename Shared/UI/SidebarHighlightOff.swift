#if os(macOS)
import AppKit
import SwiftUI

/// Turns off a list table's own selection fill, so the row's `PaperRow` selection (or `PaperSelectionRow`)
/// shows: the sidebar's and Work's lists (#8762). The table still keeps the selection, the keyboard and VoiceOver's "selected".
struct SidebarHighlightOff: NSViewRepresentable {
    var inRow = false

    func makeNSView(context: Context) -> NSView {
        let finder = Finder()
        finder.inRow = inRow
        return finder
    }
    func updateNSView(_ view: NSView, context: Context) { (view as? Finder)?.apply() }
    static func dismantleNSView(_ view: NSView, coordinator: ()) {
        (view as? Finder)?.restoreRowHighlight()
    }

    final class Finder: NSView {
        var inRow = false
        private weak var row: NSTableRowView?

        override func viewDidMoveToWindow() {
            super.viewDidMoveToWindow()
            apply()
            // SwiftUI makes the table after this view on a first draw.
            DispatchQueue.main.async { [weak self] in self?.apply() }
        }

        func apply() {
            var node: NSView? = superview
            while let current = node {
                if inRow {
                    // The selected Paper row can find its own AppKit row even when there
                    // are several lists in the window.
                    if let tableRow = current as? NSTableRowView {
                        row = tableRow
                        if tableRow.selectionHighlightStyle != .none { tableRow.selectionHighlightStyle = .none }
                        return
                    }
                } else if let table = Self.table(under: current) {
                    if table.selectionHighlightStyle != .none { table.selectionHighlightStyle = .none }
                    return
                }
                node = current.superview
            }
        }

        func restoreRowHighlight() {
            guard let row, let table = row.enclosingScrollView?.documentView as? NSTableView else { return }
            row.selectionHighlightStyle = table.selectionHighlightStyle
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
