import AgentsKitCore
import AppKit
import SwiftUI

/// File ▸ Open Project… (⌘O, #8732, epic #8728): a small window of its own (560 × 480, level
/// 2), never a sheet, so it works with no project window open.
enum OpenProjectScene {
    static let id = "open-project"
    static let title = OpenProjectList.Words.title
    static let size = CGSize(width: 560, height: 480)
}

extension AppModel {
    /// The Open Project window's two groups and File ▸ Open Recent (#8732): every project this
    /// Mac knows, and every recent one.
    var openProjectLists: OpenProjectList.Lists {
        OpenProjectList.lists(
            groups: allProjectGroups,
            name: { [self] group in
                projectNames.name(of: group.main.project)
                    ?? SidebarProjects.label(group, projectName: nil) { self.hosts.label($0) }
            },
            machine: { [self] in hosts.label($0) },
            open: Set(projectWindows.keys),
            recents: recentProjects.entries,
            projectIDs: projectNames.ids,
            foldersLoaded: hasLoadedFolders,
            offline: { [self] in hosts.isOffline($0) })
    }

    /// Reads the projects' names again: their failure is the window's banner.
    func loadOpenProjectNames(force: Bool = false) async {
        var ids = Set(liveFolders.compactMap(\.project).filter { !$0.isEmpty })
        for recent in recentProjects.entries {
            if case .project(let id) = recent.key { ids.insert(id) }
        }
        await projectNames.load(ids, from: controlRequests, force: force)
    }
}

/// The projects of this Mac: **Open** (they have a window; the chip Open) and then **Recent**.
/// Return is the primary (Show Window for an open project, which brings its window to the
/// front, else Open); ⌘Return opens and keeps this window; Escape is Cancel; ↑ ↓ move; typing
/// goes to the search field.
struct OpenProjectWindow: View {
    @Environment(AppModel.self) private var model
    /// The main window's, for New Project…: today a project is made by adding a folder.
    @Environment(WindowRequests.self) private var requests
    @Environment(\.openWindow) private var openWindow
    @Environment(\.dismissWindow) private var dismissWindow
    @State private var query = ""
    @State private var picked: ProjectWindowKey?
    @FocusState private var searching: Bool
    /// Quiet rows (#9836, flag `dot-rows`): a dot or a grey icon, and the title.
    @AppStorage(FeatureFlag.dotRows.key, store: WindowDefaults.store) private var dotRowsOn = false

    var body: some View {
        let lists = model.openProjectLists
        let shown = OpenProjectList.filter(lists.all, query)
        let selected = selection(in: shown)
        VStack(spacing: 0) {
            VStack(alignment: .leading, spacing: 10) {
                if model.projectNames.failed, !lists.all.isEmpty {
                    PaneBanner(tone: .failure, OpenProjectList.Words.failedLine,
                               detail: OpenProjectList.Words.failedDetail) {
                        Button(OpenProjectList.Words.tryAgain) { Task { await model.loadOpenProjectNames(force: true) } }
                            .controlSize(.small)
                    }
                }
                searchField(shown: shown, selected: selected)
                content(lists: lists, shown: shown, selected: selected)
                    .paperRowQuiet(dotRowsOn)
                    .frame(maxWidth: .infinity, maxHeight: .infinity, alignment: .top)
            }
            .padding(.horizontal, 16)
            .padding(.vertical, 14)
            Divider()
            footer(selected: selected)
        }
        .frame(width: OpenProjectScene.size.width, height: OpenProjectScene.size.height)
        .paperGround()
        .tint(Paper.accent)
        .navigationTitle(OpenProjectScene.title)
        .task { await model.loadOpenProjectNames() }
        // Each time it opens: no search left from the last time, the first row picked.
        .onAppear {
            query = ""
            picked = nil
            searching = true
        }
        .onExitCommand { close() }
    }

    // MARK: Parts

    private func searchField(shown: [OpenProjectList.Row], selected: OpenProjectList.Row?) -> some View {
        TextField(OpenProjectList.Words.search, text: $query)
            .textFieldStyle(.roundedBorder)
            .focused($searching)
            .onSubmit { if let selected { open(selected, keeping: false) } }
            .onKeyPress(.downArrow) { move(1, in: shown, from: selected); return .handled }
            .onKeyPress(.upArrow) { move(-1, in: shown, from: selected); return .handled }
            .accessibilityLabel(OpenProjectList.Words.search)
    }

    @ViewBuilder
    private func content(lists: OpenProjectList.Lists, shown: [OpenProjectList.Row],
                         selected: OpenProjectList.Row?) -> some View {
        if !model.hasLoadedFolders, lists.all.isEmpty {
            // First load: the shape of the rows.
            VStack(alignment: .leading, spacing: 0) {
                PaperGroupHeader(OpenProjectList.Words.recentGroup, kind: .smart, isExpanded: .constant(true)) { EmptyView() }
                List { WorkPlaceholderRows() }
                    .listStyle(.plain)
                    .scrollContentBackground(.hidden)
                    .disabled(true)
            }
        } else if lists.all.isEmpty {
            ContentUnavailableView {
                Label(OpenProjectList.Words.emptyTitle, icon: "folder.badge.plus")
            } description: {
                Text(OpenProjectList.Words.emptyDetail)
            } actions: {
                Button(OpenProjectList.Words.newProject) { newProject() }
                    .buttonStyle(.paperProminent)
            }
        } else if shown.isEmpty {
            ContentUnavailableView {
                Label(OpenProjectList.Words.noMatch(query), icon: "magnifyingglass")
            } description: {
                Text(OpenProjectList.Words.noMatchDetail)
            }
        } else {
            ScrollViewReader { scroller in
                ScrollView {
                    LazyVStack(alignment: .leading, spacing: 2) {
                        if query.trimmingCharacters(in: .whitespaces).isEmpty {
                            group(OpenProjectList.Words.openGroup, rows: lists.open, selected: selected)
                            if !lists.open.isEmpty, !lists.recent.isEmpty {
                                Spacer().frame(height: PaperGroupHeader<EmptyView>.gap)
                            }
                            group(OpenProjectList.Words.recentGroup, rows: lists.recent, selected: selected)
                        } else {
                            ForEach(shown) { row(for: $0, selected: selected) }
                            Text(OpenProjectList.Words.matches(shown.count, of: lists.all.count))
                                .appText(.fine)
                                .foregroundStyle(Paper.tertiary)
                                .padding(.horizontal, Paper.Space.s)
                                .padding(.vertical, 6)
                        }
                    }
                }
                .onChange(of: picked) { _, picked in
                    if let picked { scroller.scrollTo(picked) }
                }
            }
        }
    }

    @ViewBuilder
    private func group(_ title: String, rows: [OpenProjectList.Row], selected: OpenProjectList.Row?) -> some View {
        if !rows.isEmpty {
            PaperGroupHeader(title, kind: .smart, isExpanded: .constant(true), count: rows.count) { EmptyView() }
            ForEach(rows) { row(for: $0, selected: selected) }
        }
    }

    private func row(for row: OpenProjectList.Row, selected: OpenProjectList.Row?) -> some View {
        PaperRow(row.name, detail: row.detail, trailingWords: row.isOpen ? OpenProjectList.Words.openChip : nil) {
            PaperRowIcon(icon: icon(row), tint: row.availability == .available ? Paper.secondary : nil)
        } trailing: {
            HStack(spacing: 6) {
                if row.isOpen { SharedChip(text: OpenProjectList.Words.openChip) }
                PaperRowTime(text: row.openedAt.map { ActivityWords.short(since: $0) })
            }
        }
        .paperRowSelected(row.id == selected?.id)
        .contentShape(Rectangle())
        .opacity(row.canOpen ? 1 : 0.6)
        .onTapGesture(count: 2) { if row.canOpen { open(row, keeping: false) } }
        .onTapGesture { picked = row.id }
        .help(help(row))
        .accessibilityElement(children: .ignore)
        .accessibilityLabel(OpenProjectList.Words.spoken(row))
        .accessibilityAddTraits(row.id == selected?.id ? [.isButton, .isSelected] : .isButton)
        .accessibilityAction { if row.canOpen { open(row, keeping: false) } }
        .id(row.id)
    }

    private func footer(selected: OpenProjectList.Row?) -> some View {
        HStack(spacing: 8) {
            AskDecline(OpenProjectList.Words.newProject) { newProject() }
            Spacer()
            Button(OpenProjectList.Words.cancel) { close() }
                .keyboardShortcut(.cancelAction)
            // ⌘Return: opens the selected one and keeps the picker, to open several.
            Button("") { if let selected { open(selected, keeping: true) } }
                .keyboardShortcut(.return, modifiers: .command)
                .hidden()
                .frame(width: 0, height: 0)
                .accessibilityHidden(true)
            Button(selected?.isOpen == true ? OpenProjectList.Words.showWindow : OpenProjectList.Words.open) {
                if let selected { open(selected, keeping: false) }
            }
            .keyboardShortcut(.defaultAction)
            .buttonStyle(.paperProminent)
            .disabled(selected?.canOpen != true)
        }
        .buttonStyle(.paper)
        .padding(.horizontal, 16)
        .padding(.vertical, 12)
    }

    // MARK: What it does

    /// The picked row while it is shown, else the first that can be opened.
    private func selection(in shown: [OpenProjectList.Row]) -> OpenProjectList.Row? {
        if let picked, let row = shown.first(where: { $0.id == picked }) { return row }
        return shown.first(where: \.canOpen) ?? shown.first
    }

    private func move(_ step: Int, in shown: [OpenProjectList.Row], from selected: OpenProjectList.Row?) {
        guard !shown.isEmpty else { return }
        let at = selected.flatMap { row in shown.firstIndex { $0.id == row.id } } ?? -step
        picked = shown[min(max(at + step, 0), shown.count - 1)].id
    }

    /// Its window comes to the front, or opens: the scene keeps one window per project.
    private func open(_ row: OpenProjectList.Row, keeping: Bool) {
        guard row.canOpen else { return }
        openWindow(id: ProjectWindowScene.id, value: row.key)
        if !keeping { close() }
    }

    private func newProject() {
        model.bringMainWindowForward(opening: openWindow)
        requests.folderSheet = .chooseFolder()
        close()
    }

    private func close() { dismissWindow(id: OpenProjectScene.id) }

    private func icon(_ row: OpenProjectList.Row) -> String {
        switch row.availability {
        case .available: "folder"
        case .offline: "icloud.slash"
        case .gone: "folder.badge.minus"
        }
    }

    private func help(_ row: OpenProjectList.Row) -> String {
        switch row.availability {
        case .available: row.detail
        case .offline: OpenProjectList.Words.offlineHelp
        case .gone: OpenProjectList.Words.goneHelp
        }
    }
}

/// File ▸ Open Recent (#8732): the last 10 projects by name, then Clear Menu. A project that is
/// gone shows and cannot be chosen; its help tag says why.
struct OpenRecentMenu: View {
    let model: AppModel
    let openWindow: OpenWindowAction

    var body: some View {
        let rows = OpenProjectList.recentMenu(model.openProjectLists)
        Menu(OpenProjectList.Words.openRecent) {
            ForEach(rows) { row in
                Button(row.name) { openWindow(id: ProjectWindowScene.id, value: row.key) }
                    .disabled(!row.canOpen)
                    .help(row.canOpen ? row.detail : OpenProjectList.Words.goneHelp)
            }
            if !rows.isEmpty { Divider() }
            Button(OpenProjectList.Words.clearMenu) { model.recentProjects.clear() }
                .disabled(rows.isEmpty)
        }
    }
}
