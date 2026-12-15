import AgentsKitCore
import SwiftUI

/// Settings ▸ Machines ▸ Auto machine.
struct AutoMachinePane: View {
    var body: some View {
        PaperPaneColumn {
            PaperSettingsSection("Auto machine", note: "Choose Auto in New Session's machine menu.") {
                PaperSettingsWords(label: "New Session's Auto picks a machine for you",
                                   help: "The machine you used last for the project, else the least busy one that has the project's folder and the runtime.",
                                   state: .ready)
                    .padding(.horizontal, Paper.Space.m)
                    .padding(.vertical, Paper.Space.s)
                    .frame(maxWidth: .infinity, minHeight: Paper.SettingsRow.height, alignment: .leading)
            }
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
