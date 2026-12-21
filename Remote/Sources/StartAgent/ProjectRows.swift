import AgentsKitCore
import SwiftUI

/// The project in view and its budget notice.
struct ProjectRows: View {
    @Environment(RemoteModel.self) private var model
    let folder: FolderKey

    var body: some View {
        if let summary = model.work.folder(folder), let budget = model.costState?.budgetNotice(project: summary.project) {
            Section {
                Label(budget.line, icon: "dollarsign.circle")
                    .appText(.supporting)
                    .tinted(budget.state == "reached" ? .failure : .warning)
                    .accessibilityHint(budget.words)
            }
            .paperListRow()
        }
    }
}

struct RemoteStartProjectPill: View {
    @Environment(RemoteModel.self) private var model
    let folder: FolderKey
    let canMove: Bool

    var body: some View {
        let projects = model.newSessionProjects
        if let current = NewSessionProject.choice(of: folder, in: projects) {
            if canMove, projects.count > 1 {
                Menu {
                    ForEach(projects) { project in
                        Button(project.name) {
                            guard let key = project.folders.first else { return }
                            model.startMachineOS = nil
                            model.startNamedMachine = nil
                            model.sidebarItem = .folder(key)
                        }
                    }
                } label: {
                    StartChip(title: current.name, systemImage: "folder", maxTitleWidth: 100)
                }
                .accessibilityLabel("Project")
                .accessibilityValue(current.name)
            } else {
                StartChip(title: current.name, systemImage: "folder", chevron: false, maxTitleWidth: 100)
            }
        }
    }
}

struct RemoteStartMachinePill: View {
    @Environment(RemoteModel.self) private var model
    let folder: FolderKey

    var body: some View {
        if let project = NewSessionProject.choice(of: folder, in: model.newSessionProjects) {
            machineMenu(project)
        }
    }

    private func machineMenu(_ project: NewSessionProject.Choice) -> some View {
        let pick = model.startAutoMachine
        let onAuto = model.startsOnAutoMachine(folder)
        let os = model.startMachineOS
        let shown = onAuto ? os.map(MachineListChoice.osTitle) ?? "Auto" : model.hostLabel(folder.host)
        let hosts = Array(Set(project.folders.map(\.host))).sorted { model.hostLabel($0) < model.hostLabel($1) }
        return Menu {
            if hosts.count > 1 {
                Section("Auto · OS preference") {
                    ForEach(["", "darwin", "linux", "windows"], id: \.self) { choice in
                        let preferred = choice.isEmpty ? nil : choice
                        let title = preferred.map(MachineListChoice.osTitle) ?? "Any OS"
                        Button {
                            model.startNamedMachine = nil
                            model.startMachineOS = preferred
                        } label: {
                            if onAuto && os == preferred { Label(title, icon: "checkmark") } else { Text(title) }
                        }
                    }
                }
            }
            Section("Choose a machine") {
                ForEach(hosts, id: \.self) { host in
                    let title = model.hostLabel(host)
                    Button {
                        guard let key = project.folders.first(where: { $0 == folder && $0.host == host })
                            ?? project.folders.first(where: { $0.host == host }) else { return }
                        model.startMachineOS = nil
                        model.startNamedMachine = key
                        if key != folder { model.sidebarItem = .folder(key) }
                    } label: {
                        if !onAuto && host == folder.host { Label(title, icon: "checkmark") } else { Text(title) }
                    }
                }
            }
        } label: {
            // Auto with no OS preference is the icon alone (#10093); the menu names it.
            StartChip(title: onAuto && os == nil ? nil : shown,
                      systemImage: onAuto || folder.host != .mac ? "cloud" : "desktopcomputer", maxTitleWidth: 100)
        }
        .accessibilityLabel("Machine")
        .accessibilityValue(shown)
        .accessibilityHint(AutoMachine.offWords(pick) ?? "")
        .task(id: "\(folder.stored)|\(project.id)|\(model.startAutoMachineRuntime ?? "")|\(os ?? "")|"
              + project.folders.map { model.hostIsOffline($0.host) ? "0" : "1" }.joined()) {
            await model.refreshStartAutoMachine(folder)
        }
    }
}
