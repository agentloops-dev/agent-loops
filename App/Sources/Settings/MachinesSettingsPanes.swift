import AgentsKitCore
import SwiftUI

// Settings ▸ Machines (#8752, epic #8750; the #8585 spec,
// section 6): Machines lists your machines, with Add Machine… in the pane head and how Auto
// picks a machine; Warm pools lists every provider's pools. The machine pages stay in each
// project window's Machines section (#8584): here you add and remove machines.

/// Settings ▸ Machines ▸ Machines: your machines, each with its menu (Start, Stop, Remove,
/// Delete…), then Auto machine.
struct YourMachinesPane: View {
    @Environment(AppModel.self) private var model
    @Environment(\.openWindow) private var openWindow

    private var machines: [MachineRef] { (model.hasMacHost ? [MachineRef.mac] : []) + model.hosts.servers }

    var body: some View {
        let machines = machines
        // Counted once for the whole list, not once for each row (finding 23 of #8750).
        let folderCounts = YourMachinesWords.folderCounts(model.work.folders)
        PaperPaneColumn {
            PaperSettingsSection(YourMachinesWords.listTitle(machines.count), note: YourMachinesWords.listNote) {
                if machines.isEmpty {
                    PaperSettingsWords(label: YourMachinesWords.noneTitle, help: YourMachinesWords.noneDetail, state: .ready)
                        .padding(.horizontal, Paper.Space.m)
                        .padding(.vertical, Paper.Space.s)
                        .frame(maxWidth: .infinity, minHeight: Paper.SettingsRow.height, alignment: .leading)
                }
                ForEach(machines, id: \.self) { host in
                    HStack(alignment: .firstTextBaseline, spacing: Paper.Space.m) {
                        MachineRow(host: host) {
                            model.machinePage = host
                            model.bringMainWindowForward(opening: openWindow)
                        }
                        .appText(.supporting)
                        if let folders = YourMachinesWords.folders(folderCounts[host] ?? 0) {
                            Text(folders)
                                .appText(.fine)
                                .foregroundStyle(Paper.secondary)
                                .fixedSize()
                        }
                    }
                    .padding(.horizontal, Paper.Space.m)
                    .padding(.vertical, Paper.Space.s)
                    .frame(minHeight: Paper.SettingsRow.height)
                }
            }
            PaperSettingsSection(YourMachinesWords.autoTitle, note: YourMachinesWords.autoNote) {
                PaperSettingsWords(label: YourMachinesWords.autoLabel, help: YourMachinesWords.autoHelp, state: .ready)
                    .padding(.horizontal, Paper.Space.m)
                    .padding(.vertical, Paper.Space.s)
                    .frame(maxWidth: .infinity, minHeight: Paper.SettingsRow.height, alignment: .leading)
            }
        }
    }
}

enum YourMachinesWords {
    static func listTitle(_ count: Int) -> String { "Your machines · \(count)" }
    static let listNote = "The machine pages are in each project window's Machines section. Here you add and remove them: Control-click a machine for its menu."
    static let noneTitle = "No machines yet"
    static let noneDetail = "Add Machine… makes one on a provider, adds a server, or joins another Mac."
    static let autoTitle = "Auto machine"
    static let autoLabel = "New Session's Auto picks a machine for you"
    static let autoHelp = "The machine you used last for the project, else the least busy one that has the project's folder and the runtime."
    static let autoNote = "Choose Auto in New Session's machine menu."

    /// How many of your folders are on the machine, or nothing for none.
    /// How many folders each machine has, from one pass over every folder.
    static func folderCounts(_ folders: [DaemonAPI.FolderSummary]) -> [MachineRef: Int] {
        folders.reduce(into: [:]) { counts, folder in counts[folder.host, default: 0] += 1 }
    }

    static func folders(_ count: Int) -> String? {
        switch count {
        case 0: nil
        case 1: "1 folder"
        default: "\(count) folders"
        }
    }
}

/// Settings ▸ Machines ▸ Warm pools: each provider that makes machines, with its pools (#5366),
/// which were under its card in Providers. Read again every 30 s while the pane is open; this
/// pane runs the only loop (#9172). Until the first read it shows a placeholder; when the
/// control plane cannot be reached, the same banner and Retry as Providers, above what it
/// last listed.
struct WarmPoolsPane: View {
    let control: ControlSettingsModel

    private var makers: [DaemonAPI.ProviderSummary] { control.providers.filter { $0.capabilities.contains("create") } }

    var body: some View {
        VStack(alignment: .leading, spacing: 0) {
            if control.poolsUnreachable {
                ControlUnreachableBanner(control: control) { await control.retryPools() }
                    .frame(maxWidth: SettingsWindow.sharpenedColumn, alignment: .leading)
                    .padding([.horizontal, .top], Paper.Space.xl)
            }
            if !control.poolsHere {
                ContentUnavailableView(WarmPoolsWords.offTitle, icon: "square.stack.3d.up",
                                       description: Text(WarmPoolsWords.offDetail))
                    .frame(maxWidth: .infinity, maxHeight: .infinity)
            } else if control.poolsReadAt == nil {
                // Not read yet: never "no provider" before the control plane said so.
                if !control.poolsUnreachable {
                    ProgressView().controlSize(.small)
                        .frame(maxWidth: .infinity, maxHeight: .infinity)
                }
            } else if makers.isEmpty {
                ContentUnavailableView(WarmPoolsWords.noMakerTitle, icon: "square.stack.3d.up",
                                       description: Text(WarmPoolsWords.noMakerDetail))
                    .frame(maxWidth: .infinity, maxHeight: .infinity)
            } else {
                PaperPaneColumn {
                    ForEach(makers) { provider in
                        WarmPoolsSection(control: control, provider: provider, title: provider.name, indent: 0)
                    }
                }
            }
        }
        .frame(maxWidth: .infinity, maxHeight: .infinity, alignment: .topLeading)
        .task {
            while !Task.isCancelled {
                await control.loadPools()
                try? await Task.sleep(for: .seconds(30))
            }
        }
    }
}

enum WarmPoolsWords {
    static let offTitle = "No warm pools here"
    static let offDetail = "This control plane does not keep warm pools. A newer one does."
    static let noMakerTitle = "No provider makes machines"
    static let noMakerDetail = "A warm pool keeps machines ready on a provider that makes them. Add one in Providers."
}
