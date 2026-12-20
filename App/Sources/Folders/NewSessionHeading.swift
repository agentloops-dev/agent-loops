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

/// Placement and persona tools in the shared Mac New Session prompt.
struct NewSessionControls: View {
    @Environment(AppModel.self) private var model
    @Environment(\.startsInBackground) private var startsInBackground
    @Environment(\.startIn) private var startIn

    let summary: DaemonAPI.FolderSummary
    let move: ((FolderKey) -> Void)?

    var body: some View {
        let folders = move == nil ? startIn?.folders ?? []
            : NewSessionProject.choice(of: summary.key, in: model.newSessionProjects)?.folders ?? []
        let hasMachineChoice = Set(folders.map(\.host)).count > 1
        let personas = model.draftPersonas.filter { $0.problem == nil }
        if move != nil || hasMachineChoice || !personas.isEmpty {
            ScrollView(.horizontal) {
                HStack(spacing: Paper.Space.s) {
                    if let move { projectPill(move: move) }
                    if hasMachineChoice {
                        machineMenu(folders: folders) { key in
                            if let move { move(key) } else { startIn?.choose(key) }
                        }
                    }
                    if !personas.isEmpty {
                        PersonaPicker(personas, picked: model.draftPersona) { model.choosePersona($0) }
                            .disabled(model.isStarting)
                    }
                }
                .padding(.vertical, 1)
            }
            .scrollIndicators(.never)
            .scrollBounceBehavior(.basedOnSize)
        }
    }

    /// The project's name, as a menu of every project (#495, #3279): New Session at the top
    /// of the sidebar starts in the last one used, and this is where another is chosen. A
    /// project with one folder is that folder, with its name, as before.
    private func projectPill(move: @escaping (FolderKey) -> Void) -> some View {
        let projects = model.newSessionProjects
        let current = NewSessionProject.choice(of: summary.key, in: projects)
        let shown = current?.name ?? summary.name
        return SelectCapsule(name: BackgroundStart.projectField, title: shown, fitsWidth: true) { dismiss in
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

    /// On: Auto, then the machines that have a folder of this project.
    @ViewBuilder private func machineMenu(folders: [FolderKey], move: @escaping (FolderKey) -> Void) -> some View {
        let withFolder = Set(folders.map(\.host))
        if withFolder.count > 1 {
            let pick = model.draftAutoMachinePick(for: summary.project)
            let named = startsInBackground ? model.backgroundNamedMachine : model.draftNamedMachine
            let os = machineOS.wrappedValue
            let onAuto = named != summary.key && (os != nil || AutoMachine.usable(pick))
            let ownsDraft = model.draftFolderKey == summary.key
                && model.composingInBackground == startsInBackground
            let shown = onAuto ? "Auto-machine" : model.hosts.label(summary.host)
            MachinePicker(
                label: "On",
                value: onAuto ? nil : summary.host,
                title: shown,
                pill: true,
                keep: { withFolder.contains($0.id) },
                // Auto first, chosen at every start (#5375); greyed, with the control plane's
                // words, when no machine fits.
                any: (onAuto || AutoMachine.offered(pick))
                    ? .init(title: AutoMachine.rowWords(pick), disabled: !onAuto && !AutoMachine.usable(pick), help: AutoMachine.offWords(pick))
                    : nil
            ) { picked in
                guard let picked else {
                    nameMachine(nil)
                    return
                }
                // A machine named by hand starts there and is not remembered (#5375).
                if let key = folders.first(where: { $0 == summary.key && $0.host == picked })
                    ?? folders.first(where: { $0.host == picked }) {
                    machineOS.wrappedValue = nil
                    nameMachine(key)
                    move(key)
                }
            }
            .paperRowButton()
            .help(AutoMachine.offWords(pick) ?? "Start the session on another machine")
            // Asked again when the project, the machine or the runtime moves (#5375).
            .task(id: "\(ownsDraft)|\(summary.key.stored)|\(model.draftProjectID ?? "")|\(model.draftAutoMachineRuntime ?? "")|\(os ?? "")|"
                  + folders.map { model.hostUnreachable($0.host) ? "0" : "1" }.joined()) {
                if ownsDraft { await model.refreshDraftAutoMachine() }
            }
            if onAuto, ownsDraft { operatingSystemPicker }
        }
    }

    private var machineOS: Binding<String?> {
        @Bindable var model = model
        return startsInBackground ? $model.backgroundMachineOS : $model.draftMachineOS
    }

    @ViewBuilder
    private var operatingSystemPicker: some View {
        let reported = model.controlPlaneMachineOS
        let selected = machineOS.wrappedValue
        let options = ["darwin", "linux", "windows"].filter { reported.contains($0) || $0 == selected }
        if !options.isEmpty {
            let shown = selected.map(MachineListChoice.osTitle) ?? "Any OS"
            SelectCapsule(name: "Operating system", title: shown, fitsWidth: true) { dismiss in
                SelectChoice(title: "Any OS", description: nil, isChosen: selected == nil) {
                    dismiss()
                    machineOS.wrappedValue = nil
                }
                ForEach(options, id: \.self) { os in
                    SelectChoice(title: MachineListChoice.osTitle(os), description: nil, isChosen: os == selected) {
                        dismiss()
                        machineOS.wrappedValue = os
                    }
                }
            }
            .accessibilityLabel("Operating system")
            .accessibilityValue(shown)
        }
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
