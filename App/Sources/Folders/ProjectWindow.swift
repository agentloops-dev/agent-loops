import AgentsKitCore
import AppKit
import SwiftUI

extension EnvironmentValues {
    /// How often a window's session rows take their sessions' changes (#8946). None: live.
    @Entry var sessionPace: SessionPace? = nil
}

/// The scene of a project's main window (#8729, epic #8728): one per project.
enum ProjectWindowScene {
    /// The scene id (`AgentsApp`). Renaming it renames the saved windows.
    static let id = "project"
}

/// One project in its main window (#8729): the sidebar lists every folder of the project,
/// on every machine, and what it picks shows beside it, as a folder's own window does
/// (#1089). The title is the project; the subtitle is "section · page". Opening a project
/// that has a window brings that window to the front: the scene keeps one window per key.
/// Each window keeps its own pick, inspector, shell and sheets in its `FolderWindowState`.
struct ProjectWindow: View {
    @Environment(AppModel.self) private var model
    @Environment(\.openWindow) private var openWindow
    @Environment(\.appearsActive) private var appearsActive
    /// Closes this window: a removed project's (#8730).
    @Environment(\.dismiss) private var dismiss
    /// The project, as the window was opened with it and is restored with it.
    let key: ProjectWindowKey?
    @State private var window: FolderWindowState?
    /// The picked session's own page of its transcript, as a folder's window has.
    @State private var chat: PoppedChat?
    /// Its pick, kept with the window, so it opens again at its section and page (#8730).
    @SceneStorage("projectWindow.pick") private var storedPick = ""
    /// Its title, folders and last rows, kept with the window (#8730): what it shows while
    /// every machine of the project is offline, and what the toast names when it is gone.
    @SceneStorage("projectWindow.snapshot") private var storedSnapshot = ""
    /// The rail's section on show (#8564), kept with the window (#8557).
    @SceneStorage("projectWindow.section") private var storedSection = ""
    /// How often its rows take their sessions' changes (#8946): live while it is in front,
    /// at most once every 3 s behind, so 12 busy windows do not each draw every line.
    @State private var pace: SessionPace?

    /// The project's folders, the one on this Mac first, in the sidebar's order: its own
    /// observed group, so a change in another project does not draw this window again (#8883),
    /// and only its shape, so a line or a start in this project does not either (#9062): each
    /// changes its folders' summaries, and the whole window and its list were drawn again.
    /// Behind, taken at most once every 3 s (#8946).
    private var group: SidebarProjects.Group? {
        guard let key else { return nil }
        if let pace, !pace.isLive { return pace.value(key) { [model] in model.projectShape(key) } }
        return model.projectShape(key)
    }

    var body: some View {
        let group = group
        let snapshot = ProjectWindowSnapshot(stored: storedSnapshot)
        let state = state(group: group, snapshot: snapshot)
        restoring(opening(framed(group: group, snapshot: snapshot, state: state), group: group),
                  group: group, snapshot: snapshot, state: state)
    }

    /// What it shows, with its title.
    private func framed(group: SidebarProjects.Group?, snapshot: ProjectWindowSnapshot?,
                        state: ProjectWindowRestore.State) -> some View {
        Group {
            if state == .open, let window, let group {
                FolderWindowColumns(window: window, summary: group.main, others: group.others, chat: chat)
                    .environment(\.windowTitleIsFixed, true)
                    .environment(\.sessionPace, pace)
            } else if state == .offline, let snapshot {
                ProjectWindowOffline(snapshot: snapshot)
            } else if state == .loading || state == .removed || state == .open {
                ProjectWindowLoading()
            } else {
                ContentUnavailableView("This project is not open", icon: "folder.badge.questionmark",
                                       description: Text("Its folders have been archived or removed. Close this window."))
            }
        }
        .paperGround()
        // Its content cannot make it taller than the screen (#5739).
        // High enough for the rail's eight items (#8909).
        .windowFloor(width: 640, height: SectionRailView.leastWindowHeight)
        .navigationTitle(AppCheckout.windowTitle(group.map(title) ?? snapshot?.title))
        .navigationSubtitle(group == nil && snapshot == nil ? "" : subtitle)
        .focusedSceneValue(\.folderWindow, window)
        // Window ▸ "project — section · page" (#8734).
        .projectWindowsMenuItem()
        .tint(Paper.accent)
        .hostLooking(HostScenes.recoveryModel)
    }

    /// Its state once its folders are known, and its project's name.
    private func opening(_ content: some View, group: SidebarProjects.Group?) -> some View {
        content
            // The project's name, from the control plane, when the sidebar has not read it.
            .task(id: group?.main.project) {
                guard let id = group?.main.project, model.projectNames.name(of: id) == nil else { return }
                await model.projectNames.load([id], from: model.controlRequests)
            }
            // Its state once its folders are known: a restored window draws before they load.
            .task(id: TaskKey(project: key, main: group?.main.key)) {
                guard let key, let main = group?.main.key, window?.project != key else { return }
                if let window { model.closeFolderWindowState(window) }
                // The "project-window-open" signpost (#8960): from its state until its folders
                // are drawn, with the control plane's `projects/list` reads so far (#8886).
                let interval = Perf.begin("project-window-open")
                let opened = model.openProjectWindowState(key, main: main,
                                                          section: SectionRail.section(stored: storedSection, in: SectionRail.macSections))
                // Restored at start-up: at the section and page it was left at (#8730).
                if opened.pick == nil, let pick = ProjectWindowPick.item(stored: storedPick) { opened.pick = pick }
                window = opened
                Perf.endWhenDrawn(interval, "\(key.stored) projects/list reads \(model.projectNames.reads)"
                                    + " watching \(model.watchedProjects?.count ?? 0)")
                model.keepWindowOpeners(openWindow)
                // File ▸ Open Recent and Open Project's Recent (#8732).
                if let group { model.recentProjects.note(key, name: title(group)) }
            }
            .followsPick(window: $window, chat: $chat)
            // Where a machine's or an account's notification opens (#8735): the window last
            // opened or brought to the front.
            .onAppear {
                if pace == nil { pace = SessionPace(work: model.work, isLive: appearsActive) }
                if let key { model.lastProjectWindow = key }
                // Restored with no main window, it is what connects (#8733).
                model.keepConnected()
            }
            // A renamed project keeps its place in Open Recent (#8732).
            .onChange(of: group.map(title)) { _, name in
                if let key, let name { model.recentProjects.rename(key, to: name) }
            }
            .onChange(of: appearsActive) {
                pace?.isLive = appearsActive
                if appearsActive, let key { model.lastProjectWindow = key }
            }
            // A budget's Ask for More, when its notification opened this window (#8735).
            .modifier(BudgetAskPresentation(window: key?.stored ?? "") { [model] ask in
                try await PolicyLayersWords.askForMore(on: model.controlRequests, ask)
            })
    }

    /// What it keeps for the next start-up, and what it does when its project is gone (#8730).
    private func restoring(_ content: some View, group: SidebarProjects.Group?, snapshot: ProjectWindowSnapshot?,
                           state: ProjectWindowRestore.State) -> some View {
        // Not the rows: reading them in the body drew the window again for each session's
        // change (#8883). They are kept when the pick changes or the window goes.
        let shape = group.map { SnapshotShape(title: title($0), folders: $0.folders.map(\.key)) }
        return content
            .onChange(of: window?.pick) { _, pick in
                if let kept = ProjectWindowPick.stored(pick) { storedPick = kept }
                keepSnapshot()
            }
            .onChange(of: window?.section) { _, section in
                if let section { storedSection = section.rawValue }
            }
            // Kept while its folders are here: when they change, and when it opens.
            .onChange(of: shape, initial: true) { keepSnapshot() }
            .onChange(of: appearsActive) { if !appearsActive { keepSnapshot() } }
            .onDisappear { keepSnapshot() }
            .onReceive(NotificationCenter.default.publisher(for: NSApplication.willTerminateNotification)) { _ in
                keepSnapshot()
            }
            // Whether its project is still there, when none of its folders is.
            .task(id: RemovedCheck(key: key, live: group != nil, foldersLoaded: model.hasLoadedFolders)) {
                guard case .project(let id) = key, group == nil, model.hasLoadedFolders else { return }
                await model.projectNames.load([id], from: model.controlRequests)
            }
            // A removed project does not open again: a failure toast in the main window says so.
            .onChange(of: state, initial: true) { _, state in
                guard state == .removed else { return }
                model.problem = ProjectWindowRestore.removedLine(title: snapshot?.title)
                storedSnapshot = ""
                // And it leaves Open Recent (the design system, Restore at start-up).
                if let key { model.recentProjects.forget(key) }
                model.bringMainWindowForward(opening: openWindow)
                dismiss()
            }
    }

    /// What, when it changes, makes the window keep its snapshot again.
    private struct SnapshotShape: Equatable {
        let title: String
        let folders: [FolderKey]
    }

    /// Keeps the snapshot for the next start-up, while its folders are here.
    private func keepSnapshot() {
        guard let group else { return }
        let stored = snapshot(group).stored
        if stored != storedSnapshot { storedSnapshot = stored }
    }

    private struct RemovedCheck: Equatable {
        let key: ProjectWindowKey?
        let live: Bool
        let foldersLoaded: Bool
    }

    /// What the window shows: its folders, the shape of its rows, its last rows behind the
    /// offline banner, or nothing (#8730).
    private func state(group: SidebarProjects.Group?, snapshot: ProjectWindowSnapshot?) -> ProjectWindowRestore.State {
        #if DEBUG
        // A walk's screenshots of each state (#8730): `--window-env AGENTS_TEST_PROJECT_WINDOW=offline`.
        if let forced = ProjectWindowRestore.State(test: ProcessInfo.processInfo.environment["AGENTS_TEST_PROJECT_WINDOW"]),
           group != nil {
            return forced
        }
        #endif
        return ProjectWindowRestore.state(
            key: key, isLive: group != nil, projects: model.projectNames.ids,
            macFoldersLoaded: model.hasLoadedFolders, hosts: snapshot?.hosts ?? [],
            offline: { OfflineStrip.isShown($0, model: model) },
            pending: { $0 == .mac ? !model.hasLoadedFolders : model.hosts.isOffline($0) })
    }

    /// The window as the next start-up shows it before its data loads: the project's newest
    /// rows, of every folder (#8883).
    private func snapshot(_ group: SidebarProjects.Group) -> ProjectWindowSnapshot {
        let folders = group.folders
        let rows = ProjectWindowSnapshot.rows(folders.map { folder in
            (key: folder.key, agents: AgentGroup.allCases.flatMap { model.work.agents(in: folder.key, group: $0) })
        })
        return ProjectWindowSnapshot(title: title(group),
                                     folders: folders.map { .init(key: $0.key, name: $0.name) },
                                     rows: rows)
    }

    private struct TaskKey: Equatable {
        let project: ProjectWindowKey?
        let main: FolderKey?
    }

    /// The project's name; with none known, the group's label, as the sidebar says it.
    private func title(_ group: SidebarProjects.Group) -> String {
        model.projectNames.name(of: group.main.project)
            ?? SidebarProjects.label(group, projectName: nil) { model.hosts.label($0) }
    }

    /// "section · page": where the window is, from what it has picked.
    private var subtitle: String {
        let pick = window?.pick ?? ProjectWindowPick.item(stored: storedPick)
        return ProjectWindowTitle.subtitle(section: ProjectWindowTitle.section(of: pick),
                                           page: ProjectWindowTitle.fixedPage(of: pick) ?? page(of: pick))
    }

    /// The name of a page that the model names: a session's title, a workflow's name, a
    /// pinned page's title.
    private func page(of pick: SidebarItem?) -> String? {
        switch pick {
        case .session(let id):
            return model.work.agent(id)?.title
                ?? ProjectWindowSnapshot(stored: storedSnapshot)?.rows.first { $0.id == id }?.title
        case .workflow(let id, let key):
            return model.work.workflows(in: key.folder).first { $0.workflow.id == id }?.workflow.name
        case .pin(let path, let key):
            return model.work.pinOrView(path, in: key.folder)?.title
        case .machine(let host):
            return model.hosts.label(host)
        default:
            return nil
        }
    }
}

/// A restored project window before its folders are here (#8730): the shape of its rows,
/// as a list's first load is (`docs/reference/design-system.md`, Loading and failed reads).
private struct ProjectWindowLoading: View {
    var body: some View {
        NavigationSplitView {
            List { WorkPlaceholderRows() }
                .listStyle(.sidebar)
                .disabled(true)
                .scrollContentBackground(.hidden)
                .background(Paper.sidebar)
                .navigationSplitViewColumnWidth(min: 220, ideal: 260, max: 380)
        } detail: {
            ProgressView("Loading…")
                .controlSize(.small)
                .frame(maxWidth: .infinity, maxHeight: .infinity)
                .paperGround()
        }
    }
}

/// A restored project window whose machines are all offline (#8730): the offline banner over
/// its pane, and its folders and session rows as they were when it was last open. They are
/// the window's last copy, so nothing in them opens until a machine is back.
private struct ProjectWindowOffline: View {
    let snapshot: ProjectWindowSnapshot

    var body: some View {
        NavigationSplitView {
            List {
                ForEach(snapshot.folders, id: \.key) { folder in
                    Section(folder.name) {
                        ForEach(snapshot.rows(in: folder.key)) { row in
                            Text(row.title)
                                .lineLimit(1)
                                .foregroundStyle(.secondary)
                        }
                    }
                }
            }
            .listStyle(.sidebar)
            .environment(\.sidebarRowSize, .small)
            .scrollContentBackground(.hidden)
            .background(Paper.sidebar)
            .navigationSplitViewColumnWidth(min: 220, ideal: 260, max: 380)
        } detail: {
            // In the pane's size, as the folder window's detail: the banner's words do not
            // make the window taller than the screen.
            GeometryReader { _ in
                VStack(spacing: 0) {
                    // A banner is at most two (the design system's Banner).
                    ForEach(snapshot.hosts.prefix(2), id: \.self) { host in
                        OfflineStrip(host: host)
                    }
                    ContentUnavailableView("Offline", icon: MessageTone.offlineSymbol,
                                           description: Text("These are the project's sessions as they were when it was last open. They open again when a machine is back."))
                        .frame(maxWidth: .infinity, maxHeight: .infinity)
                }
            }
            .paperGround()
        }
    }
}

#if DEBUG
extension ProjectWindowRestore.State {
    /// A state a walk asks for by name (#8730).
    init?(test name: String?) {
        switch name {
        case "loading": self = .loading
        case "offline": self = .offline
        case "removed": self = .removed
        case "empty": self = .empty
        default: return nil
        }
    }
}
#endif
