import AgentsKitCore
import SwiftUI

/// The project in view and its budget notice.
struct ProjectRows: View {
    @Environment(RemoteModel.self) private var model
    let folder: FolderKey

    var body: some View {
        let projects = model.newSessionProjects
        if let summary = model.work.folder(folder), let current = NewSessionProject.choice(of: summary.key, in: projects) {
            Section {
                LabeledContent("Project") {
                    Text(label(current)).foregroundStyle(Paper.secondary)
                }
                .appText(.reading)
                // The chosen project's budget, past its warning (#5523), as the Mac's New Session.
                if let budget = model.costState?.budgetNotice(project: summary.project) {
                    Label(budget.line, icon: "dollarsign.circle")
                        .appText(.supporting)
                        .tinted(budget.state == "reached" ? .failure : .warning)
                        .accessibilityHint(budget.words)
                }
            }
            .paperListRow()
        }
    }

    /// A project with one folder is named as its folder is today: `server:Name` when the
    /// folder is on a server. One with folders on several machines is named alone.
    private func label(_ project: NewSessionProject.Choice) -> String {
        guard project.hidesMachine, let folder = model.work.folder(project.folders.first) else { return project.name }
        return SidebarOrder.label(folder) { model.hostLabel($0) }
    }
}

/// The machine pill in the Remote's New Session prompt.
struct RemoteStartMachinePill: View {
    @Environment(RemoteModel.self) private var model
    let folder: FolderKey

    var body: some View {
        if let summary = model.work.folder(folder),
           let project = NewSessionProject.choice(of: folder, in: model.newSessionProjects),
           !project.hidesMachine {
            machineRow(project, summary: summary)
        }
    }

    private func machineRow(_ project: NewSessionProject.Choice, summary: DaemonAPI.FolderSummary) -> some View {
        let pick = model.startAutoMachine
        let onAuto = model.startsOnAutoMachine(summary.key)
        let shown = onAuto ? "Auto-machine" : model.hostLabel(summary.host)
        let withFolder = Set(project.folders.map(\.host))
        // The one machine picker (#5622, the Mac's #5621): Auto first, chosen at every start (#5375),
        // greyed with the control plane's words when no machine fits; then the machines with a folder
        // of the project.
        return RemoteMachinePickerRow(
            label: "On", value: onAuto ? nil : summary.host, shown: shown, pill: true,
            keep: { withFolder.contains($0.id) },
            any: AutoMachine.offered(pick)
                ? .init(title: AutoMachine.rowWords(pick), disabled: !AutoMachine.usable(pick), help: AutoMachine.offWords(pick))
                : nil
        ) { picked in
            guard let picked else {
                model.startNamedMachine = nil
                return
            }
            // A machine named by hand starts there and is not remembered (#5375); the folder here
            // first when the project has two on that machine.
            guard let key = project.folders.first(where: { $0 == summary.key && $0.host == picked })
                ?? project.folders.first(where: { $0.host == picked }) else { return }
            model.startNamedMachine = key
            model.sidebarItem = .folder(key)
        }
        .accessibilityHint(AutoMachine.offWords(pick) ?? "")
        // Asked again when the project, the machine or the runtime moves (#5375).
        .task(id: "\(summary.key.stored)|\(summary.project ?? "")|\(model.startAutoMachineRuntime ?? "")|"
              + project.folders.map { model.hostIsOffline($0.host) ? "0" : "1" }.joined()) {
            await model.refreshStartAutoMachine(summary.key)
        }
    }
}
