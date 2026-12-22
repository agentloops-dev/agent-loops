import AgentsKitCore
import SwiftUI

/// The sidebar row uses the same machine type as its destination.
struct SidebarMachineRow: View {
    let host: MachineRef
    let open: () -> Void

    var body: some View {
        MachineRow(host: host, open: open)
            .appText(.supporting).sidebarInk(.machine(host)).tag(SidebarItem.machine(host))
    }
}
