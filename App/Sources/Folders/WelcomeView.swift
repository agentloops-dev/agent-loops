import AgentsKitCore
import AppKit
import SwiftUI

/// Welcome to Dragon Rider, the no-project window (#8733, epic #8728; the #8589 wireframe), the
/// main window's content with `project-windows` on: recent projects on the left; on the right
/// the app, Open Project… / New Project… / Clone from Git URL…, and only the machine and
/// account cards. No rail and no sessions: a project's are in its own window. It is 860 × 560,
/// fixed, and closes itself when a project window opens. The control plane's banner, when it
/// cannot be reached, is the main window's, above it: the last list stays under it.
struct WelcomeView: View {
    @Environment(AppModel.self) private var model
    @Environment(\.openWindow) private var openWindow
    @Environment(\.openSettings) private var openSettings
    @Environment(\.dismiss) private var dismiss
    let requests: WindowRequests
    @State private var query = ""
    @State private var selection: ProjectWindowKey?
    @State private var isCloning = false
    @State private var isChoosingServerFolder = false
    @State private var targetHost: MachineRef = .mac
    @State private var addingMachine: ControlSettingsModel?
    @FocusState private var searching: Bool

    private var allRows: [WelcomeWindow.Row] {
        let groups = SidebarProjects.groups(SidebarOrder.folders(model.liveFolders, servers: model.hosts.servers))
        return WelcomeWindow.rows(groups, projectName: { model.projectNames.name(of: $0) },
                                  hostLabel: { model.hosts.label($0) },
                                  isOffline: { model.hosts.isOffline($0) })
    }

    var body: some View {
        let rows = allRows
        let state = WelcomeWindow.state(foldersLoaded: model.hasLoadedFolders, rows: rows.count)
        HStack(spacing: 0) {
            list(rows, state: state)
                .frame(width: 300)
                .background(Paper.sidebar)
            Divider()
            main(state: state)
                .frame(maxWidth: .infinity, maxHeight: .infinity)
                .modifier(WindowToasts())
        }
        .frame(width: WelcomeWindow.width, height: WelcomeWindow.height)
        .background(FixedWindowSize())
        .paperGround()
        .navigationTitle(WelcomeWindow.title)
        .onAppear { model.keepWindowOpeners(openWindow) }
        // It closes itself when a project window opens: from here, a notification or the Dock.
        .onChange(of: model.projectWindows.count) { before, after in
            if WelcomeWindow.closes(projectWindowsBefore: before, after: after) { dismiss() }
        }
        // File ▸ Add Folder…, Clone Folder from Git URL… and Add a Machine… while it is in front.
        .onChange(of: requests.folderSheet) { _, sheet in
            guard let sheet else { return }
            requests.folderSheet = nil
            switch sheet {
            case .chooseFolder(let host):
                targetHost = host
                if model.isOnThisMac(host) { newProject() } else { isChoosingServerFolder = true }
            case .clone(let host):
                targetHost = host
                isCloning = true
            case .addMachine:
                addingMachine = ControlConfig.endpoint.flatMap { ControlSettingsModel(endpoint: $0) }
            }
        }
        .sheet(isPresented: $isCloning) { CloneSheet(host: targetHost).paperSheet() }
        .sheet(isPresented: $isChoosingServerFolder) { RemoteFolderSheet(host: targetHost).paperSheet() }
        .sheet(isPresented: Binding(get: { addingMachine != nil }, set: { if !$0 { addingMachine = nil } })) {
            if let control = addingMachine {
                AddMachineSheet(control: control)
                    .task { await control.start() }
                    .onDisappear { control.stop() }
                    .paperSheet()
            }
        }
    }

    // MARK: Recent projects

    @ViewBuilder
    private func list(_ rows: [WelcomeWindow.Row], state: WelcomeWindow.State) -> some View {
        if state == .firstRun {
            ContentUnavailableView(WelcomeWindow.noProjects, icon: "folder.badge.questionmark",
                                   description: Text(WelcomeWindow.noProjectsDetail))
                .frame(maxWidth: .infinity, maxHeight: .infinity)
        } else {
            let shown = WelcomeWindow.filter(rows, query: query)
            VStack(spacing: 0) {
                TextField(WelcomeWindow.search, text: $query)
                    .textFieldStyle(.roundedBorder)
                    .focused($searching)
                    .onSubmit { open(selection ?? shown.first?.key) }
                    .padding(.horizontal, Paper.Space.m)
                    .padding(.top, Paper.Space.m)
                    .padding(.bottom, Paper.Space.s)
                List(selection: $selection) {
                    Section {
                        if state == .loading {
                            WorkPlaceholderRows()
                        } else if shown.isEmpty {
                            Text(WelcomeWindow.noMatch(query))
                                .appText(.supporting)
                                .foregroundStyle(Paper.secondary)
                                .selectionDisabled()
                        } else {
                            ForEach(shown) { row in
                                PaperRow(row.title, detail: row.detail,
                                         availability: row.offline.map { .offline(machine: $0) } ?? .available,
                                         icon: "folder", time: row.offline == nil ? WorkLook.ageWords(Date().timeIntervalSince(row.lastActive)) : nil)
                                    .paperRowSelected(selection == row.key)
                                    .tag(row.key)
                                    .listRowInsets(EdgeInsets())
                            }
                        }
                    } header: {
                        PaperGroupHeader(WelcomeWindow.recent, kind: .smart, isExpanded: .constant(true),
                                         count: state == .loading ? nil : rows.count) {}
                    }
                }
                .listStyle(.sidebar)
                .scrollContentBackground(.hidden)
                .disabled(state == .loading)
                // A double-click or Return opens the project's window.
                .contextMenu(forSelectionType: ProjectWindowKey.self) { _ in } primaryAction: { keys in
                    open(keys.first)
                }
            }
        }
    }

    // MARK: The app, the ways to start, Needs you

    private func main(state: WelcomeWindow.State) -> some View {
        VStack(alignment: .leading, spacing: Paper.Space.l) {
            HStack(spacing: Paper.Space.m) {
                Image(nsImage: NSApp.applicationIconImage)
                    .resizable()
                    .frame(width: 56, height: 56)
                    .accessibilityHidden(true)
                VStack(alignment: .leading, spacing: 2) {
                    Text(WelcomeWindow.title).appText(.title)
                    Text(WelcomeWindow.subtitle(hasProjects: state != .firstRun))
                        .appText(.supporting)
                        .foregroundStyle(Paper.secondary)
                }
            }
            if state == .firstRun {
                HStack(spacing: Paper.Space.s) {
                    Button(WelcomeWindow.newProject) { newProject() }
                        .buttonStyle(.paperProminent)
                    Button(WelcomeWindow.cloneProject) { isCloning = true }
                        .buttonStyle(.paper)
                }
            } else {
                VStack(spacing: 2) {
                    action(WelcomeWindow.openProject, icon: "folder") { openProject() }
                    action(WelcomeWindow.newProject, icon: "folder.badge.plus") { newProject() }
                    action(WelcomeWindow.cloneProject, icon: "arrow.triangle.branch") {
                        targetHost = .mac
                        isCloning = true
                    }
                }
                needsYou
            }
            Spacer(minLength: 0)
            footer
        }
        .padding(Paper.Space.xl)
    }

    private func action(_ title: String, icon: String, _ perform: @escaping () -> Void) -> some View {
        Button(action: perform) {
            PaperRow(title, icon: icon, tint: Paper.accent, time: nil)
                .contentShape(Rectangle())
        }
        .buttonStyle(.plain)
    }

    /// Only the machine and account cards (#8585 option 1): never a session's, which is the
    /// project's. With none, the group keeps its place.
    private var needsYou: some View {
        let count = model.accountCards(showsOffer: { _ in true }).count
        return VStack(alignment: .leading, spacing: Paper.Space.xs) {
            PaperGroupHeader(WelcomeWindow.needsYou, kind: .needsYou, isExpanded: .constant(true),
                             count: count == 0 ? nil : count) {}
            if count == 0 {
                Text(WelcomeWindow.nothingWaits)
                    .appText(.supporting)
                    .foregroundStyle(Paper.secondary)
                    .padding(.horizontal, Paper.Space.s)
            } else {
                List { AccountCards() }
                    .listStyle(.plain)
                    .scrollContentBackground(.hidden)
                    .frame(maxHeight: .infinity)
            }
        }
    }

    /// The control plane this Mac is in, and Settings….
    private var footer: some View {
        HStack(spacing: Paper.Space.xs) {
            if case .remote(let membership)? = ControlConfig.endpoint {
                Image(icon: "person.crop.circle")
                    .foregroundStyle(Paper.tertiary)
                Text(membership.name)
                    .appText(.fine)
                    .foregroundStyle(Paper.secondary)
                    .lineLimit(1)
            }
            Spacer()
            Button(WelcomeWindow.settings) { openSettings() }
                .paperLink()
        }
    }

    // MARK: Acts

    /// Opens a project's window, or brings it forward; this window then closes.
    private func open(_ key: ProjectWindowKey?) {
        guard let key else { return }
        model.lastProjectWindow = key
        openWindow(id: ProjectWindowScene.id, value: key)
        dismiss()
    }

    /// Open Project…: the search over the recent projects, which this window lists. #8732's
    /// Open Project… window takes its place when it lands.
    private func openProject() {
        searching = true
    }

    /// New Project…: a folder makes a project. The system's folder panel, with the Add Folder
    /// sheet's Project under it (#2671); the new folder's project window then opens.
    private func newProject() {
        Task {
            guard let chosen = await AddFolderPanel.choose(control: model.controlRequests) else { return }
            await model.addFolder(chosen.folder, project: chosen.project)
            let folder = Folder.standardize(chosen.folder)
            guard let summary = model.liveFolders.first(where: {
                model.isOnThisMac($0.key.host) && Folder.standardize($0.key.folder) == folder
            }) else { return }
            open(ProjectWindowKey(summary))
        }
    }
}

/// Holds the window at the content's size (the no-project window is fixed, #8589), and gives
/// the window back its resize when the content goes, as the flag turned off.
private struct FixedWindowSize: NSViewRepresentable {
    func makeNSView(context: Context) -> NSView { Holder() }
    func updateNSView(_ nsView: NSView, context: Context) {}

    static func dismantleNSView(_ nsView: NSView, coordinator: ()) {
        nsView.window?.styleMask.insert(.resizable)
    }

    private final class Holder: NSView {
        override func viewDidMoveToWindow() {
            super.viewDidMoveToWindow()
            guard let window else { return }
            window.styleMask.remove(.resizable)
            // Its content's own size: 860 × 560, with the control plane's banner over it when shown.
            DispatchQueue.main.async { [weak window] in
                guard let window, let fit = window.contentView?.fittingSize, fit.height > 0 else { return }
                window.setContentSize(NSSize(width: WelcomeWindow.width, height: max(fit.height, WelcomeWindow.height)))
            }
        }
    }
}
