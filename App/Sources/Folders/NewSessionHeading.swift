import AgentsKitCore
import SwiftUI

/// The project and machine for a new session, and the folder where its prompt is set up.
struct NewSessionHeading: View {
    @Environment(AppModel.self) private var model
    @Environment(WindowRequests.self) private var requests
    @Environment(\.startsInBackground) private var startsInBackground

    let summary: DaemonAPI.FolderSummary

    var body: some View {
        VStack(spacing: 6) {
            Text(summary.name)
                .appText(.title).fontWeight(.semibold)
                .lineLimit(1)
            ForEach(model.draftPersonas.filter { $0.problem != nil }) { persona in
                Text("\(persona.id).md: \(persona.problem ?? "")")
                    .appText(.fine).foregroundStyle(.secondary)
            }
            if model.draftFolderKey == summary.key,
               model.composingInBackground == startsInBackground,
               let pick = model.draftAutoMachinePick(for: summary.project),
               pick.none != nil, model.draftAutoMachineOS != nil,
               let text = pick.text {
                PaneBanner(tone: .attention, text) {
                    Button(AddMachine.Words.menuItem) { requests.folderSheet = .addMachine }
                    Button("Choose Any") {
                        if startsInBackground {
                            model.backgroundMachineOS = nil
                        } else {
                            model.draftMachineOS = nil
                        }
                    }
                }
            }
            Text(place)
                .appText(.supporting)
                .foregroundStyle(.secondary)
                .lineLimit(1)
                .truncationMode(.middle)
                .help(summary.folder.folder.path)
            if !summary.exists {
                Label("Folder is missing", icon: "exclamationmark.triangle")
                    .appText(.supporting)
                    .tinted(.failure)
                    .lineLimit(1)
            }
            // The chosen project's budget, past its warning (#5523).
            if let budget = model.costState?.budgetNotice(project: summary.project) {
                Label(budget.line, icon: "dollarsign.circle")
                    .appText(.supporting)
                    .tinted(budget.state == "reached" ? .failure : .warning)
                    .lineLimit(2)
                    .help(budget.words)
            }
        }
        .multilineTextAlignment(.center)
        .chatColumn()
    }

    private var place: String {
        let machine = summary.host == .mac ? "this Mac" : model.hosts.label(summary.host)
        return "\(FolderPlace.path(summary.folder.folder, on: summary.host)) · \(machine)"
    }
}

/// Placement tools in the shared Mac New Session prompt.
struct NewSessionControls: View {
    @Environment(AppModel.self) private var model
    @Environment(\.startsInBackground) private var startsInBackground
    @Environment(\.startIn) private var startIn

    let summary: DaemonAPI.FolderSummary
    let move: ((FolderKey) -> Void)?

    var body: some View {
        let folders = move == nil ? startIn?.folders ?? []
            : NewSessionProject.choice(of: summary.key, in: model.newSessionProjects)?.folders ?? []
        if let move {
            projectPill(move: move)
        } else if let startIn {
            StartInPill(place: startIn, current: summary.key, showsProject: true)
        } else {
            Label(summary.name, icon: "folder")
                .appText(.fine)
                .padding(.horizontal, Paper.Space.s)
                .padding(.vertical, TouchTarget.capsuleVertical)
                .paperPill()
        }
        machineMenu(folders: folders.isEmpty ? [summary.key] : folders) { key in
            if let move { move(key) } else { startIn?.choose(key) }
        }
    }

    /// The project's name, as a menu of every project (#495, #3279): New Session at the top
    /// of the sidebar starts in the last one used, and this is where another is chosen. A
    /// project with one folder is that folder, with its name, as before.
    private func projectPill(move: @escaping (FolderKey) -> Void) -> some View {
        let projects = model.newSessionProjects
        let current = NewSessionProject.choice(of: summary.key, in: projects)
        let shown = current?.name ?? summary.name
        return SelectCapsule(name: BackgroundStart.projectField, title: shown, icon: "folder") { dismiss in
            ForEach(projects) { project in
                SelectChoice(title: projectLabel(project), description: nil, isChosen: project.id == current?.id) {
                    dismiss()
                    if let key = model.folderForNewSession(in: project) {
                        machineOS.wrappedValue = nil
                        move(key)
                    }
                }
            }
        }
        .accessibilityLabel(BackgroundStart.projectField)
        .accessibilityValue(shown)
    }

    /// A project with one folder is named as its folder is today: `server:Name` when the
    /// folder is on a server. One with folders on several machines is named alone.
    private func projectLabel(_ project: NewSessionProject.Choice) -> String {
        guard project.hidesMachine, let key = project.folders.first,
              let folder = model.liveFolders.first(where: { $0.key == key }) else { return project.name }
        return label(folder)
    }

    private func machineMenu(folders: [FolderKey], move: @escaping (FolderKey) -> Void) -> some View {
        let hosts = Array(Set(folders.map(\.host))).sorted { model.hosts.label($0) < model.hosts.label($1) }
        let offersAuto = hosts.count > 1
        let ownsDraft = model.draftFolderKey == summary.key && model.composingInBackground == startsInBackground
        let named = startsInBackground ? model.backgroundNamedMachine : model.draftNamedMachine
        let pick = model.draftAutoMachinePick(for: summary.project)
        let os = machineOS.wrappedValue
        let onAuto = offersAuto && named != summary.key && (os != nil || AutoMachine.usable(pick))
        let shown = onAuto ? os.map(MachineListChoice.osTitle) ?? "Auto" : model.hosts.label(summary.host)
        // Auto with no OS preference is the machine icon alone (#10093); a named machine
        // and an OS preference keep their words.
        return SelectCapsule(name: "Machine", title: shown,
                             icon: !onAuto && summary.host == .mac ? "desktopcomputer" : "cloud",
                             iconOnly: onAuto && os == nil) { dismiss in
            ScrollingChoices {
                if offersAuto {
                    SelectGroupHeading(title: "Auto · OS preference")
                    ForEach(["", "darwin", "linux", "windows"].filter {
                        $0.isEmpty || $0 == os || model.controlPlaneMachineOS.contains($0)
                    }, id: \.self) { choice in
                        let preferred = choice.isEmpty ? nil : choice
                        SelectChoice(title: preferred.map(MachineListChoice.osTitle) ?? "Any OS",
                                     description: nil, isChosen: onAuto && os == preferred) {
                            nameMachine(nil)
                            machineOS.wrappedValue = preferred
                            dismiss()
                        }
                    }
                }
                SelectGroupHeading(title: "Choose a machine")
                ForEach(hosts, id: \.self) { host in
                    SelectChoice(title: model.hosts.label(host), description: nil,
                                 isChosen: !onAuto && host == summary.host) {
                        guard let key = folders.first(where: { $0 == summary.key && $0.host == host })
                            ?? folders.first(where: { $0.host == host }) else { return }
                        machineOS.wrappedValue = nil
                        nameMachine(key)
                        move(key)
                        dismiss()
                    }
                }
            }
        }
        .task(id: "\(ownsDraft)|\(summary.key.stored)|\(model.draftProjectID ?? "")|\(model.draftAutoMachineRuntime ?? "")|\(os ?? "")|"
              + folders.map { model.hostUnreachable($0.host) ? "0" : "1" }.joined()) {
            if ownsDraft { await model.refreshDraftAutoMachine() }
        }
    }

    private var machineOS: Binding<String?> {
        @Bindable var model = model
        return startsInBackground ? $model.backgroundMachineOS : $model.draftMachineOS
    }

    private func label(_ folder: DaemonAPI.FolderSummary) -> String {
        SidebarOrder.label(folder) { model.hosts.label($0) }
    }

    private func nameMachine(_ key: FolderKey?) {
        if startsInBackground {
            model.backgroundNamedMachine = key
        } else {
            model.draftNamedMachine = key
        }
    }
}

/// Starts waiting for this folder's workspace to start.
struct KeptStarts: View {
    @Environment(AppModel.self) private var model
    let folder: FolderKey

    var body: some View {
        let starts = model.keptStarts(on: folder.host, in: folder.folder)
        if !starts.isEmpty {
            VStack(spacing: 10) {
                ForEach(starts) { KeptPromptRow(kept: $0) }
            }
            .chatColumn()
            .padding(.bottom, 12)
            .environment(\.chatActions, ChatActions(
                dropKept: { [model] in await model.dropKept($0) },
                retryKept: { [model] in await model.retryKept($0) },
                hostName: { [model] in model.hosts.label($0) }))
        }
    }
}

/// Questions about changes to the folder's own files.
struct FolderGuardedChanges: View {
    @Environment(AppModel.self) private var model
    let folder: FolderKey

    var body: some View {
        ForEach(model.work.guardedChanges(ofFolder: folder)) { change in
            GuardedChangeQuestion(change: change, key: folder)
                .frame(maxWidth: 720)
                .padding([.horizontal, .top], 16)
        }
    }
}
