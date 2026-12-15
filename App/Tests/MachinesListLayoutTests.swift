import AgentsKitCore
import AppKit
import SwiftUI
import Testing
@testable import Agents

@MainActor
struct MachinesListLayoutTests {
    // 343 is a 640-point project window minus the rail, minimum sidebar and divider.
    // 503 is Welcome's Machines pane. Check two widths which show all columns too.
    @Test(arguments: [343.0, 503.0, 728.0, 1_000.0])
    func filteredSelectionFitsThePane(width: Double) throws {
        let group = "scratch-group"
        let longName = "Scratch Machine Group for the Northern Development and Integration Fleet"
        let rows = ["scratch1", "scratch2"].map { id in
            var machine = DaemonAPI.ControlMachine(id: MachineRef(rawValue: id), name: id,
                                                   platform: "linux arm64", version: "0.90.0",
                                                   state: "offline", reach: "dialOut", machineID: nil)
            machine.group = group
            machine.environment = .development
            return machine
        }
        let page = MachinesListPage(choice: .init(group: group, environment: .development),
                                    rows: rows, picked: Set(rows.map(\.id)), groupNames: [group: longName]) { _ in }
            .environment(AppModel(controlLink: nil, windowCopy: nil))
        let host = NSHostingController(rootView: page)
        let paneWidth = CGFloat(width)
        let minimum = host.sizeThatFits(in: CGSize(width: 0, height: 500))
        #expect(minimum.width <= paneWidth)
        let fitted = host.sizeThatFits(in: CGSize(width: paneWidth, height: 500))
        #expect(fitted.width == paneWidth)

        host.view.frame.size = CGSize(width: paneWidth, height: 500)
        host.view.layoutSubtreeIfNeeded()
        let table = try #require(findTable(in: host.view))
        let viewport = try #require(table.enclosingScrollView?.contentView)
        #expect(table.numberOfColumns == (paneWidth < 728 ? 3 : 7))
        #expect(table.rect(ofColumn: table.numberOfColumns - 1).maxX <= viewport.bounds.width)
    }

    private func findTable(in view: NSView) -> NSTableView? {
        if let table = view as? NSTableView { return table }
        return view.subviews.lazy.compactMap { findTable(in: $0) }.first
    }
}
