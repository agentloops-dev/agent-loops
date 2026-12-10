import AgentsKitCore
import AppKit
import SwiftUI

/// File ▸ New Session in Background (⇧⌘N, #5798): a small window of its own that starts a
/// session, closes, and leaves the main window where it was. The new session shows in the
/// sidebar, as every new one does; nothing goes to it.
///
/// The form is New Session's own: the Project and On menus over the chat's `PromptBar`, with
/// its pills, in the mode it is in for a new chat. As in a folder's own window (#1089) there is
/// one draft, and it follows the window in front: this window takes it while it is in front,
/// and the main window takes it back when it comes to the front.
enum BackgroundStartScene {
    static let id = "background-start"
    static let title = "New session in background"
}

extension EnvironmentValues {
    /// In New Session in Background's window (#5798): the prompt bar is always a new session's.
    @Entry var startsInBackground = false
    /// New Session in Background's window on the approved design (#8757): the window's foot has
    /// Start, so the prompt bar has no Send of its own.
    @Entry var backgroundStartFoot = false
}

extension AppModel {
    /// The folder ⇧⌘N starts in at first: the open session's, else the selected one, else the first.
    var backgroundStartDefaultFolder: FolderKey? {
        let live = foldersInListOrder.map(\.key)
        if let agent = selectedAgent {
            let key = FolderKey(host: agent.host, folder: agent.folderPath)
            if live.contains(key) { return key }
        }
        if let key = selectedFolderKey, live.contains(key) { return key }
        return live.first
    }

    /// The project window in front, else none (#8757): the one last in front, while it is open.
    var frontProjectWindow: ProjectWindowKey? {
        guard let key = lastProjectWindow, projectWindows[key] != nil else { return nil }
        return key
    }

    /// The name of a project's window, as its title has it (#8757); nil with no folder known.
    func projectWindowName(_ project: ProjectWindowKey) -> String? {
        if case .project(let id) = project, let name = projectNames.name(of: id) { return name }
        guard let group = projectGroup(project) else { return nil }
        return projectNames.name(of: group.main.project)
            ?? SidebarProjects.label(group, projectName: nil) { hosts.label($0) }
    }
}

/// Return starts the session. Escape or the close button closes the window and keeps the prompt.
///
/// With `settings-sharpened` on (#8757, the #8589 wireframes, section 9) it is the front
/// project's: the subtitle is the project, there is no project or machine menu, and the folder
/// pill (Start in, #8746) picks among that project's folders and machines. A project with no
/// folder has Add Folder…; a machine with no agent runtime has Check Again. The foot says what
/// Return and Esc do, beside Start.
struct BackgroundStartWindow: View {
    @Environment(AppModel.self) private var model
    @Environment(\.dismissWindow) private var dismissWindow
    @Environment(\.appearsActive) private var appearsActive
    /// Its own, so the prompt takes the keyboard here and the main window's sheets stay there.
    @State private var requests = WindowRequests()
    @AppStorage(FeatureFlag.chatSharpened.key, store: WindowDefaults.store) private var chatSharpened = false

    private var key: FolderKey? { model.backgroundStartKey }
    @State private var addingMachine: ControlSettingsModel?
    @State private var checkingAgain = false

    private var summary: DaemonAPI.FolderSummary? { model.liveFolders.first { $0.key == key } }
    private var sharpened: Bool { model.flags.isOn(.settingsSharpened) }
    private var project: ProjectWindowKey? { sharpened ? model.backgroundStartProject : nil }
    /// The project's folders on every machine, the main one first.
    private var projectFolders: [FolderKey] { project.map { model.folders(of: $0) } ?? [] }
    private var projectName: String {
        project.flatMap { model.projectWindowName($0) } ?? ""
    }

    var body: some View {
        Group {
            if sharpened {
                approved
            } else {
                classic
            }
        }
        .paperGround()
        .navigationTitle(BackgroundStartScene.title)
        .environment(requests)
        .environment(\.windowFolder, key)
        .environment(\.startsInBackground, true)
        .onAppear {
            if sharpened, model.backgroundStartProject == nil || !isOpen(model.backgroundStartProject) {
                model.backgroundStartProject = model.frontProjectWindow
            }
            // ⇧⌘N with no project window is off (#8757): the global shortcut too.
            if sharpened, model.backgroundStartProject == nil {
                close()
                return
            }
            pickFolder()
            adopt()
            requests.focusPrompt()
        }
        .onChange(of: key) { adopt() }
        .onChange(of: model.backgroundStartProject) { pickFolder() }
        .onChange(of: projectFolders) { pickFolder() }
        // One draft for every window: it follows the one in front (#1089).
        .onChange(of: appearsActive) { _, active in
            if active { adopt() }
        }
        .onChange(of: requests.folderSheet) { _, sheet in
            guard case .addMachine? = sheet else { return }
            requests.folderSheet = nil
            addingMachine = ControlConfig.endpoint.flatMap { ControlSettingsModel(endpoint: $0) }
        }
        .sheet(isPresented: Binding(get: { addingMachine != nil }, set: { if !$0 { addingMachine = nil } })) {
            if let control = addingMachine {
                AddMachineSheet(control: control)
                    .task { await control.start() }
                    .onDisappear { control.stop() }
                    .paperSheet()
            }
        }
        .modifier(AddsFolderToBackgroundProject(project: project, requests: requests, name: projectName) {
            model.backgroundStartKey = $0
        })
        .onDisappear { leave() }
        .onExitCommand { close() }
    }

    /// Before the approved design: the Project and On menus over the prompt bar.
    private var classic: some View {
        VStack(spacing: 6) {
            if let summary {
                OfflineStrip(host: summary.host)
                FolderGuardedChanges(folder: summary.key)
                NewSessionHeading(summary: summary) { model.backgroundStartKey = $0 }
                KeptStarts(folder: summary.key)
                PromptBar(folderIsFixed: true)
                    .padding(.top, 10)
            } else {
                EmptyState.noFolder
            }
        }
        .padding(.top, 18)
        .frame(width: 680)
        .fixedSize(horizontal: false, vertical: true)
    }

    // MARK: The approved window (#8757)

    private var approved: some View {
        VStack(spacing: 0) {
            Group {
                if let summary {
                    VStack(spacing: Paper.Space.s) {
                        OfflineStrip(host: summary.host)
                        FolderGuardedChanges(folder: summary.key)
                        if hasNoRuntime(summary.host) {
                            noRuntime(summary.host)
                        }
                        KeptStarts(folder: summary.key)
                        // The pill is in the bar's tools on the approved prompt bar (#8746); over it before.
                        if !chatSharpened, let startIn {
                            StartInPill(place: startIn, current: summary.key)
                        }
                        PromptBar(folderIsFixed: true)
                    }
                    .padding(.top, Paper.Space.l)
                    .environment(\.startIn, startIn)
                    .environment(\.backgroundStartFoot, true)
                } else {
                    noFolder
                }
            }
            .frame(minHeight: 200, alignment: .top)
            Paper.rule.frame(height: 1)
            foot
        }
        .frame(width: 680)
        .fixedSize(horizontal: false, vertical: true)
        .navigationSubtitle(projectName)
    }

    /// Start in (#8746) for this window: the project's folders, and a choice moves the draft.
    private var startIn: StartInPlace? {
        guard project != nil, !projectFolders.isEmpty else { return nil }
        return StartInPlace(requests: requests, folders: projectFolders, isNarrow: false) { [model] in
            model.backgroundStartKey = $0
        }
    }

    /// The project has no folder: the one way forward, Add Folder… into it.
    private var noFolder: some View {
        VStack(spacing: Paper.Space.s) {
            Image(icon: "folder.badge.plus")
                .glyph(size: 24)
                .foregroundStyle(Paper.secondary)
            Text(BackgroundStart.noFolderTitle(project: projectName.isEmpty ? "This project" : projectName))
                .appText(.reading).fontWeight(.semibold)
            Text(BackgroundStart.noFolderNote)
                .appText(.supporting)
                .foregroundStyle(Paper.secondary)
            Button(BackgroundStart.addFolder) { requests.folderSheet = .chooseFolder() }
                .buttonStyle(.paperProminent)
                .disabled(project == nil)
                .padding(.top, Paper.Space.xs)
        }
        .frame(maxWidth: .infinity)
        .padding(.vertical, Paper.Space.xl)
    }

    /// The machine has runtimes listed, and none can start a session.
    private func hasNoRuntime(_ host: MachineRef) -> Bool {
        guard !model.hosts.isOffline(host) else { return false }
        let listed = model.runtimes(on: host)
        return !listed.isEmpty && !listed.contains(where: \.canStart)
    }

    /// No agent runtime on the machine: one fix, Check Again.
    private func noRuntime(_ host: MachineRef) -> some View {
        let title = BackgroundStart.noRuntimeTitle(machine: model.hosts.label(host))
        return PaneBanner(tone: .warning, busy: checkingAgain, announcement: title) {
            Text(title).fontWeight(.semibold)
            Text(BackgroundStart.noRuntimeNote).foregroundStyle(Paper.secondary)
        } actions: {
            Button(BackgroundStart.checkAgain) { Task { await checkAgain(host) } }
                .disabled(checkingAgain)
        }
        .chatColumn()
    }

    private func checkAgain(_ host: MachineRef) async {
        checkingAgain = true
        defer { checkingAgain = false }
        if host == .mac {
            await model.refreshRuntimes()
        } else {
            await model.checkAgain(host)
            await model.refreshServerRuntimes(host)
        }
        await model.loadDraftOptions()
    }

    /// What Return and Esc do, and Start: the prompt bar's send, in this window's foot.
    private var foot: some View {
        HStack(spacing: Paper.Space.s) {
            // Said only when there is a draft to start or keep.
            if summary != nil {
                Text(BackgroundStart.footHint)
                    .appText(.fine)
                    .foregroundStyle(Paper.secondary)
            }
            Spacer(minLength: 0)
            Button(BackgroundStart.start) { requests.wantsStart = true }
                .buttonStyle(.paperProminent)
                .keyboardShortcut(.return, modifiers: .command)
                .disabled(!requests.canStart || summary == nil)
        }
        .padding(.horizontal, Paper.Space.l)
        .padding(.vertical, Paper.Space.m)
    }

    /// The folder it starts in: with the flag on, one of the front project's (#8757); else the
    /// open session's, as before.
    private func pickFolder() {
        if sharpened {
            let front = model.backgroundStartProject.flatMap { model.projectWindows[$0] }.map { model.newSessionFolder(in: $0) }
            let chosen = BackgroundStart.folder(kept: key, front: front, folders: projectFolders)
            if chosen != key { model.backgroundStartKey = chosen }
        } else if key == nil || summary == nil {
            model.backgroundStartKey = model.backgroundStartDefaultFolder
        }
    }

    private func isOpen(_ project: ProjectWindowKey?) -> Bool {
        project.map { model.projectWindows[$0] != nil } ?? false
    }

    /// The draft is this window's while it is in front: its folder, and a start opens nothing.
    private func adopt() {
        guard let key else { return }
        let previous = model.draftFolderKey
        model.composingWindow = key
        model.composingInBackground = true
        model.startedInBackground = { _ in close() }
        guard previous != key else { return }
        if previous?.folder == key.folder { model.reloadDraftFolderChoices() }
        model.draftCwd = key.folder
        Task { await model.loadDraftOptions() }
    }

    private func leave() {
        BackgroundStartShortcut.shared.restoreFocus()
        model.backgroundNamedMachine = nil
        model.backgroundMachineOS = nil
        model.startedInBackground = nil
        if model.composingInBackground {
            model.composingInBackground = false
            model.composingWindow = nil
        }
    }

    private func close() {
        dismissWindow(id: BackgroundStartScene.id)
    }
}
