import AgentsKitCore
import SwiftUI

/// Work (#3119, spec 3100), as the web page's Work section: Issues and Pull requests from every
/// machine's forges (`forge/issues`, `forge/pulls`), one row per ref, with what lineage knows
/// (`reports/nodes`) under each title; Releases from lineage alone. A row opens the
/// item's page; Back and Forward go along the places, as a browser's (on the Mac, the window's, #5784). One view for the Mac's
/// window and the Remote (#3256): on a phone the filters scroll sideways and a row wraps.
struct WorkView: View {
    let model: any WorkModel
    /// The new main window's Work (#10012) is one page with tabs: its title is the page's, not the list's.
    @Environment(\.workPageTitle) private var pageTitle

    var body: some View {
        let place = model.workPlace
        Group {
            if place.files {
                WorkFilesPage(model: model, place: place).id(place)
            } else if place.ref != nil, place.kind == .release {
                WorkReleasePage(model: model, place: place).id(place)
            } else if place.ref != nil {
                WorkItemPage(model: model, place: place).id(place)
            } else if place.kind == .deploy {
                WorkDeploysPane(model: model, state: model.workLists.deploys)
            } else if place.kind == .next {
                // Not a forge list: the subscript would read `reports/nodes` of kind `next` (#8211).
                WorkNextPage(model: model)
            } else {
                WorkListPane(model: model, kind: place.kind, list: model.workLists[place.kind]).id(place.kind)
            }
        }
        .modifier(WorkWindows())
        // The list's own title: its row in the sidebar chose it (#4004). On the Remote an item's
        // page says its number, *#4331*, as the bar's title (#4401).
        .navigationTitle(pageTitle ?? Self.title(place))
        #if os(iOS)
        .navigationBarTitleDisplayMode(.inline)
        #endif
        .toolbar {
            // The Remote's item page has its own bar: ‹ Issues, ↑ ↓ and Open on GitHub (#4401).
            if Self.history(place), !model.isOwnWindow {
                ToolbarItemGroup(placement: Self.historyPlacement) {
                    Button { model.workHistory.back() } label: { Image(toolbarIcon: "chevron.left") }
                        .disabled(!model.workHistory.canGoBack)
                        .help("Back")
                        .accessibilityLabel("Back")
                        .paperToolbarButton()
                    Button { model.workHistory.forward() } label: { Image(toolbarIcon: "chevron.right") }
                        .disabled(!model.workHistory.canGoForward)
                        .help("Forward")
                        .accessibilityLabel("Forward")
                        .paperToolbarButton()
                }
                .paperToolbarBackground()
            }
        }
    }

    private static func title(_ place: WorkPlace) -> String {
        #if os(iOS)
        if let ref = place.ref { return WorkList.shortRef(ref) }
        if place.kind == .next { return "Next" }
        #endif
        return place.kind.title
    }

    /// The Remote's list has Back and Forward along Work's places; the Mac window's are its own,
    /// along every page (#5784), and so are a list's in a window of its own (#7255).
    private static func history(_ place: WorkPlace) -> Bool {
        #if os(iOS)
        place.ref == nil
        #else
        false
        #endif
    }

    /// Back and Forward at the bar's end on the Remote, whose start is its own way back to the sidebar.
    private static var historyPlacement: ToolbarItemPlacement {
        #if os(iOS)
        .topBarTrailing
        #else
        .automatic
        #endif
    }
}

extension WorkList.Kind {
    /// The list's row in the sidebar's Work group (#4004), in the accent as the other rows.
    var sidebarIcon: String {
        switch self {
        case .issue: "smallcircle.filled.circle"
        case .pr: "arrow.triangle.pull"
        case .release: "shippingbox"
        case .deploy: "server.rack"
        case .next: "list.number"
        }
    }

    var sidebarHelp: String { sidebarHelp(project: false) }

    /// The row's hint; in a project's window, "this project's repos" (#9472).
    func sidebarHelp(project: Bool) -> String {
        let repos = project ? "this project’s repos" : "your folders’ repos"
        return switch self {
        case .issue: "Every issue in \(repos), and what agents spent on each"
        case .pr: "Every pull request in \(repos), and what agents spent on each"
        case .release: "The releases lineage knows, and what went into each"
        case .deploy: "Every component in every environment: what is live, since when, and what goes next"
        case .next: "The ready issues Autopilot works on, in the order it starts them, and why each one waits"
        }
    }
}

/// One Work list: its filters, and a row per item (lists.md, #4393).
private struct WorkListPane: View {
    let model: any WorkModel
    let kind: WorkList.Kind
    #if os(iOS)
    @Environment(\.horizontalSizeClass) private var sizeClass
    private var compact: Bool { sizeClass == .compact }
    #else
    private let compact = false
    @Environment(\.openSettings) private var openSettings
    #endif
    @Environment(\.workFindInToolbar) private var findInToolbar
    /// The list's state lives in the model (#3257), so an item's page can go through it and Back finds it as it was.
    @Bindable var list: WorkListState

    private var errors: [String] {
        let machines = model.forgeMachines
        return (list.lists ?? []).flatMap { entry in
            (entry.list.errors ?? []).map { e in
                WorkList.errorWords(e, machine: machines.count > 1 ? machines.first { $0.id == entry.host }?.name : nil)
            }
        }
    }

    var body: some View {
        VStack(spacing: 0) {
            if compact {
                filters.padding(.horizontal, 16).padding(.vertical, 6)
            } else {
                filters.padding(.horizontal, 16).padding(.vertical, 8)
                Divider()
            }
            content
        }
        #if os(iOS)
        // On a phone the search is the navigation bar's; the menus scroll under it.
        .modifier(PhoneSearch(on: compact, text: $list.filter.text, prompt: WorkLook.searchPrompt(kind)))
        #endif
        // Refresh in the toolbar; a phone has pull to refresh in its place (lists.md section 3).
        .toolbar {
            #if os(macOS)
            // The new main window's Work (#10012): Find in the toolbar, as on its other list pages.
            if findInToolbar {
                ToolbarItem {
                    TextField(MainWindowWork.findPrompt(kind), text: $list.filter.text)
                        .textFieldStyle(.roundedBorder)
                        .frame(width: 160)
                }
                .paperToolbarBackground()
            }
            #endif
            if !compact {
                ToolbarItem(placement: .primaryAction) {
                    WorkRefreshButton(running: list.reading || list.loadingMore) { list.asked += 1 }
                }
                .paperToolbarBackground()
            }
        }
        // The machines that read the forges are part of what the list asks (#6152, #6635): one that comes online, as at
        // the start, asks again, also when the sidebar has not read ahead.
        .onChange(of: model.workSource, initial: true) { _, source in model.workLists.source = source }
        .workTask(id: list.ask) { await list.load(model: model) }
        // A project's Releases have the repos its Issues read (#8762): read them when nothing has yet.
        .task(id: kind) {
            guard kind == .release, list.project != nil else { return }
            let issues = model.workLists[.issue]
            if issues.lists == nil, !issues.readingAsk { await issues.load(model: model) }
        }
        // A change to a kept item (#6354), from this list, another or an item's page: the kept answer again.
        .onChange(of: model.workSaves?.revision) { Task { await list.redrawCached(model: model) } }
        // A row menu's write that failed (epic #6086): the row has its old value back, and this says why.
        #if os(macOS)
        .heldProblem(WorkLook.couldNotSetPriority, problem: { list.writeProblem }, dismiss: { list.writeProblem = nil })
        #else
        .onChange(of: list.writeProblem) { _, problem in
            guard let problem else { return }
            (model as? RemoteModel)?.report("\(WorkLook.couldNotSetPriority). \(problem)")
            list.writeProblem = nil
        }
        #endif
        // A project's window has its own lists, fixed to its project (#8762); the app's own lists match every project.
        .onChange(of: model.workProjects, initial: true) { _, projects in
            if list.project == nil { list.projects = projects }
        }
    }

    /// The filter bar (lists.md section 1): the search field, State, Repo (this project's), Label,
    /// Assignee, Board, Clear, and Sort at the trailing edge. No Project filter: a window shows its own project (#8762).
    private var filters: some View {
        WorkFilterBar(kind: kind, text: $list.filter.text, compact: compact, showCompactMore: showCompactMore) { folded in
            choices(.bar(folded: folded))
        } more: {
            choices(.more)
        } trailing: {
            WorkFilterMenu(name: "Sort", selection: $list.sort, options: kind.sorts, words: \.title, compact: compact, named: true)
        }
    }

    private var remoteForgePage: Bool {
        #if os(iOS)
        kind.fromForge
        #else
        false
        #endif
    }

    private var phoneForgeFilters: Bool { compact && kind.fromForge }

    private var showCompactMore: Bool {
        phoneForgeFilters && (!list.choices.labels.isEmpty || !list.choices.assignees.isEmpty ||
                              !list.filter.label.isEmpty || !list.filter.assignee.isEmpty)
    }

    /// Where a filter menu is drawn: in the bar (with `folded`, only the ones set), or in More.
    private enum Place: Equatable {
        case bar(folded: Bool)
        case more

        func shows(set: Bool) -> Bool {
            switch self {
            case let .bar(folded): set || !folded
            case .more: !set
            }
        }
    }

    @ViewBuilder
    private func choices(_ place: Place) -> some View {
        let offered = list.choices
        if kind.fromForge, place != .more {
            WorkFilterMenu(name: "State", selection: $list.filter.state, options: kind.states, words: \.title, compact: compact)
        }
        if !phoneForgeFilters || place != .more {
            choice("Repo", any: "All", selection: $list.filter.repo, options: offered.repos, words: WorkList.repoName, place: place)
        }
        if !phoneForgeFilters || place == .more {
            choice("Label", any: "Any", selection: $list.filter.label, options: offered.labels, place: place, alwaysInMore: phoneForgeFilters)
            if kind.fromForge {
                choice("Assignee", any: "Any", selection: $list.filter.assignee, options: offered.assignees,
                       place: place, alwaysInMore: phoneForgeFilters)
            }
        }
        #if os(macOS)
        // Boards are the Mac's and the web page's (#3282, tier Mac + web): the machines narrow to one as they read.
        if kind == .issue, !list.boards.isEmpty || !list.filter.board.isEmpty, place.shows(set: !list.filter.board.isEmpty) {
            WorkFilterMenu(name: "Board", selection: $list.filter.board, options: boardOptions, words: { WorkList.boardName($0, in: list.boards) },
                           any: "", anyWords: "All boards", inMore: place == .more)
        }
        #endif
        // On a phone the empty list's Clear filters does it (lists.md section 3).
        if !compact, place != .more, WorkLook.narrows(list.filter) {
            WorkClearButton { list.filter = WorkLook.cleared(list.filter) }
        }
    }

    #if os(macOS)
    /// The boards read, and the one picked when the machines no longer list it.
    private var boardOptions: [String] {
        let urls = list.boards.map(\.url)
        let picked = list.filter.board
        return picked.isEmpty || urls.contains(picked) ? urls : urls + [picked]
    }
    #endif

    @ViewBuilder
    private func choice(_ label: String, any: String, selection: Binding<String>, options: [String],
                        words: @escaping (String) -> String = { $0 }, place: Place, alwaysInMore: Bool = false) -> some View {
        let shown = alwaysInMore || place.shows(set: !selection.wrappedValue.isEmpty)
        if !options.isEmpty || !selection.wrappedValue.isEmpty, shown {
            WorkFilterMenu(name: label, selection: selection, options: options, words: words, any: "", anyWords: any,
                           compact: compact, inMore: place == .more)
        }
    }

    /// The list and its read failure. The footer shows progress, counts and the last update.
    private var content: some View {
        let noMachine = kind.fromForge && model.forgeMachines.isEmpty
        // With no machine online, the kept rows stay (#6635), and the footer says why they are not new.
        let lines = [list.problem].compactMap { $0 } + errors + (noMachine && !list.all.isEmpty ? [WorkList.noForgeOnline] : [])
        return VStack(spacing: 0) {
            if !lines.isEmpty {
                // A failed update keeps the rows, with their age in the banner (#8767).
                let kept = !list.all.isEmpty
                WorkUpdateFailedBanner(title: kept ? WorkLook.couldNotUpdate(kind) : WorkLook.couldNotRead(kind),
                                       lines: remoteForgePage ? [] : lines, read: kept ? list.shownRead : nil) {
                    Button(WorkLook.tryAgain) { list.asked += 1 }
                    if !kept, let action = connectors(lines) {
                        Button(action.title, action: action.run)
                    }
                }
            }
            if noMachine, list.all.isEmpty, lines.isEmpty {
                WorkEmptyState(symbol: kind.sidebarIcon, title: WorkLook.emptyTitle(kind, state: list.filter.state, filtered: false),
                               line: WorkList.noForgeHere)
            } else {
                switch WorkLook.listBody(drawn: list.lists != nil || !lines.isEmpty, read: list.all.count, shown: list.rows.count,
                                         reading: list.reading, failed: !lines.isEmpty) {
                case .placeholders:
                    // A read runs and there is nothing to draw: placeholder rows, never an empty state (#5925, #5968).
                    List { WorkPlaceholderRows() }.listStyle(.inset).disabled(true)
                case .failed:
                    ScrollView { Color.clear.frame(height: 0) }
                        .frame(maxHeight: .infinity)
                        .modifier(PullToRefresh(list: list))
                case .empty:
                    empty.modifier(PullToRefresh(list: list))
                case .rows:
                    WorkRowsList(model: model, list: list, kind: kind, compact: compact)
                }
            }
            WorkListBar(model: model, list: list, kind: kind)
        }
    }

    /// Settings ▸ Connectors, beside Try again, when what a forge said is about its credential.
    private func connectors(_ lines: [String]) -> (title: String, run: () -> Void)? {
        #if os(macOS)
        guard lines.contains(where: WorkLook.credentialProblem) else { return nil }
        return (WorkLook.connectors, { if model.askWorkConnectors() { openSettings() } })
        #else
        nil
        #endif
    }

    /// The empty list: "No open issues" with a line under it, or "No issues match", the filters
    /// that are set, and Clear filters.
    private var empty: some View {
        let filtered = WorkLook.narrows(list.filter)
        let set = WorkLook.setFilters(list.filter,
                                      board: list.filter.board.isEmpty ? nil : WorkList.boardName(list.filter.board, in: list.boards))
        return WorkEmptyState(symbol: kind.sidebarIcon, title: WorkLook.emptyTitle(kind, state: list.filter.state, filtered: filtered),
                              line: filtered ? set : kind.fromForge ? WorkLook.emptyLine(kind, repos: Array(list.repos), project: model.isProjectWindow)
                                  : WorkList.lineageOnlyNote,
                              action: filtered ? (WorkLook.clearFilters, { list.filter = WorkLook.cleared(list.filter) }) : nil)
    }
}

/// The rows of a Work list (#6633), apart from the pane: SwiftUI's list diffs every row it holds each time its builder
/// runs, so the builder reads only the rows and what they show, not the reads, the footer or the toolbar.
private struct WorkRowsList: View {
    let model: any WorkModel
    @Bindable var list: WorkListState
    let kind: WorkList.Kind
    let compact: Bool
    /// Back from an item's page gives the list the keys, so ↑ and ↓ go on from the row left.
    @FocusState private var focused: Bool
    @Environment(\.openWorkWindow) private var openWorkWindow

    @State private var starting: Set<String> = []

    /// A row's menu: Open in New Window (#5475), then Priority and On hold.
    @ViewBuilder
    private func rowMenu(_ ref: String) -> some View {
        if openWorkWindow != nil {
            Section { WorkWindowButton(WorkPlace(kind: kind, ref: ref)) }
        }
        if let row = list.all.first(where: { $0.id == ref }) {
            // The row has no third column for its session (#10393): its menu opens it.
            if kind != .release, let session = list.working[WorkSessions.itemLabel(row.node)] {
                Button("Open the Session") { model.openWorkSession(session.id) }
            }
            let actions = issueActions(row)
            actions.menu
        }
        priorityMenu(ref)
    }

    /// A row's Priority and On hold (epic #6086), where its forge sets them; nothing for a row with neither.
    @ViewBuilder
    private func priorityMenu(_ ref: String) -> some View {
        if let row = list.all.first(where: { $0.id == ref }) {
            WorkRowPriorityMenu(priority: row.priority, onHold: row.onHold, sets: list.setsPriority(row, model: model),
                                setPriority: { list.set(priority: $0, on: row, model: model) },
                                setHold: { list.set(hold: $0, on: row, model: model) })
        }
    }

    private func issueActions(_ row: WorkList.Row) -> WorkIssueActions {
        guard kind == .issue, row.state == "open", !list.fromDevice, let host = row.host,
              model.forgeWrites(on: host) else { return .init() }
        let sets = list.setsPriority(row, model: model)
        let next = WorkIssueActions.lower(row.priority, held: row.onHold, canSetPriority: sets.priority, canHold: sets.hold)
        let canStart = !row.onHold
        return WorkIssueActions(start: canStart ? { start(row, on: host) } : nil,
                                lowerTitle: next?.title, lower: next.map { step in
            {
                guard let current = list.all.first(where: { $0.id == row.id }),
                      current.priority == row.priority, current.onHold == row.onHold else { return }
                switch step {
                case .hold: list.set(hold: true, on: current, model: model)
                case let .priority(value): list.set(priority: value, on: current, model: model)
                }
            }
        })
    }

    private func start(_ row: WorkList.Row, on host: MachineRef) {
        guard starting.insert(row.id).inserted else { return }
        Task {
            defer { starting.remove(row.id) }
            do { list.writeProblem = try await model.offerIssueStart(row.node, on: host) }
            catch { list.writeProblem = WorkList.failureWords(error) }
        }
    }

    private func open(_ ref: String) {
        list.opened = ref
        list.selected = ref
        model.follow(WorkPlace(kind: kind, ref: ref, fromList: true), window: openWorkWindow)
    }

    var body: some View {
        // The list's state keeps each repo's latest release and the session that works on each item (#9469): the
        // body reads them, and makes neither.
        rows(several: list.repos.count > 1, latest: list.latest, working: list.working)
            // The sessions this app knows, of every machine (#5453), read apart, so a session's change does not draw
            // the rows again unless one of them shows it.
            .background(WorkAgentsFeed(model: model) { list.agents = $0 })
    }

    private func rows(several: Bool, latest: Set<String>, working: [String: Agent]) -> some View {
        ScrollViewReader { reader in
            selectable {
                // The first `drawn` rows (#6633); the footer draws 100 more as it shows.
                ForEach(list.drawnRows) { row in
                    // One view a row, with no modifier outside it: SwiftUI's list walks each element's modifiers for
                    // every row it diffs (#6633). The ForEach gives the row its id, which `scrollTo` finds; the row tags
                    // itself for the selection.
                    WorkListRow(model: model, row: row, several: several, compact: compact, latest: latest.contains(row.id),
                                session: kind == .release ? nil : working[WorkSessions.itemLabel(row.node)],
                                selected: list.selected == row.id, open: open, actions: issueActions(row), menu: { rowMenu(row.id) })
                }
                WorkListFooter(model: model, list: list, kind: kind)
                if !kind.fromForge {
                    Text(WorkList.lineageOnlyNote).appText(.fine).foregroundStyle(.tertiary).selectionDisabled()
                }
            }
            .listStyle(.inset)
            #if os(iOS)
            .refreshable { list.asked += 1 }
            #endif
            // Back from an item's page: the list where it was left, at the row last opened, selected.
            .onAppear {
                guard let opened = list.opened else { return }
                list.selected = opened
                reader.scrollTo(opened, anchor: .center)
                focused = !compact
            }
        }
    }

    /// The Mac's list keeps a selection that ↑ and ↓ move and Return opens; so does an iPad's with
    /// a keyboard (lists.md section 3). On a phone a tap opens the row, with no selection.
    @ViewBuilder
    private func selectable(@ViewBuilder _ rows: () -> some View) -> some View {
        #if os(macOS)
        List(selection: $list.selected) { rows() }
            // The row draws its own selection, the accent bar of `PaperRow` (#8762).
            .background(SidebarHighlightOff())
            .focused($focused)
            .contextMenu(forSelectionType: String.self) { refs in
                if refs.count == 1, let ref = refs.first { rowMenu(ref) }
            } primaryAction: { refs in
                if let ref = refs.first { open(ref) }
            }
        #else
        if compact {
            List { rows() }
        } else {
            // A tap goes to the row's button; Return opens the row the keys selected.
            List(selection: $list.selected) { rows() }
                .focused($focused)
                .onKeyPress(.return) {
                    guard let ref = list.selected else { return .ignored }
                    open(ref)
                    return .handled
                }
        }
        #endif
    }


}

/// The end of a Work list (lists.md sections 2 and 5), apart from the rows (#6633): a page read or a save changes it
/// alone.
private struct WorkListFooter: View {
    let model: any WorkModel
    @Bindable var list: WorkListState
    let kind: WorkList.Kind

    /// The end of the list (lists.md sections 2 and 5): the next page loads when this row shows. The bar under the
    /// list says "Loading more…", a page that failed, and the count (#6639, #5968).
    var body: some View {
        Color.clear.frame(height: 1)
            .frame(maxWidth: .infinity)
            .listRowSeparator(.hidden)
            .selectionDisabled()
            // Shown, and again each time it adds rows while it still shows: 100 more of the rows read (#6633), and once
        // all are drawn, the next page.
            .workTask(id: FooterShown(rows: list.all.count, drawn: list.drawn)) {
                if list.drawMore() { return }
                guard list.hasMore, !list.loadingMore, list.pageProblem == nil else { return }
                await list.loadMore(model: model)
            }
    }

    /// What the footer's read waits on: a page read, or 100 more rows drawn.
    private struct FooterShown: Equatable {
        var rows: Int
        var drawn: Int
    }
}

/// The footer bar of a Work list (#6639, #5968; gate 2 of epic #6348), under the list, so it stays in sight. On the
/// left, a change's "Saving #6311…" or why the forge refused it, with Try again (#6354); else the read: Loading…,
/// Updating…, From this device, or what failed with Try again; else "Loading more…" or a page that failed. On the right,
/// "100 of 304 issues · Last update 2 min ago" (#5139, #5967).
private struct WorkListBar: View {
    let model: any WorkModel
    let list: WorkListState
    let kind: WorkList.Kind
    /// What the forges or the machines said, one line each.

    var body: some View {
        let shown = list.rows.count
        let total = Self.total(list)
        let state = WorkLook.footerState(drawn: list.lists != nil, read: list.all.count, reading: list.reading,
                                         fromDevice: list.fromDevice, lines: [])
        HStack(spacing: 6) {
            if let saves = model.workSaves, let line = saves.line {
                WorkSaveLine(line: line) {
                    if let cache = model.workCache { saves.retry(model: model, cache: cache) }
                }
            } else if state != .none {
                // A read that runs or failed says so before a next page does: a Refresh says Updating… (#5968).
                WorkReadLine(state: state) { list.asked += 1 }
            } else if list.loadingMore {
                ProgressView().controlSize(.mini)
                Text(WorkLook.loadingMore(shown: shown, total: total))
            } else if let failed = list.pageProblem {
                WorkPageFailed(why: failed) { Task { await list.loadMore(model: model) } }
            }
            Spacer(minLength: 12)
            if list.lists != nil, state != .couldNotRead, state != .loading {
                Text(WorkLook.shownOf(kind, shown: shown, more: list.hasMore, total: total))
                if let read = list.shownRead {
                    Text(verbatim: "·")
                    LastUpdateText(read: read)
                }
            }
        }
        .workFooterBar()
    }

    /// The forge's count of the list (#4396), where it gives one and the list shows all it counts.
    static func total(_ list: WorkListState) -> Int? {
        let totals = list.lists?.map(\.list.total) ?? []
        return list.cacheOn ? WorkLook.cachedListTotal(totals, filter: list.filter) : WorkLook.listTotal(totals, filter: list.filter)
    }
}

/// "Could not load more" with Try again, and why on hover.
private struct WorkPageFailed: View {
    let why: String
    let retry: () -> Void

    var body: some View {
        HStack(spacing: 8) {
            Text(WorkLook.couldNotLoadMore).help(why)
            Button(WorkLook.tryAgain, action: retry).buttonStyle(.paper)
        }
    }
}

/// The look of a Work page's footer bar (#5968, #5969): the caption step in grey on the bar's material, with a rule
/// above it.
private struct WorkFooterBarLook: ViewModifier {
    func body(content: Content) -> some View {
        content
            .appText(.fine)
            .foregroundStyle(.secondary)
            .monospacedDigit()
            .padding(.horizontal, 16)
            .padding(.vertical, 6)
            .frame(maxWidth: .infinity)
            .background(.bar)
            .overlay(alignment: .top) { Divider() }
    }
}

extension View {
    func workFooterBar() -> some View { modifier(WorkFooterBarLook()) }
}

/// The footer bar of a Work page that is not a list (Deploys; #5969): on the left, the read (Loading…,
/// Updating…, Reading 2 of 3 machines…, From this device, or what failed with Try again); on the right, the count,
/// then "Last update 72 min ago" (#5139) once a read has ended.
struct WorkPageBar: View {
    let state: WorkLook.FooterState
    /// "4 targets", once something is drawn.
    let count: String?
    let read: Date?
    let retry: () -> Void

    var body: some View {
        VStack(spacing: 0) {
            // A failed update with the values kept (#8767): a banner with what failed, their age and Try Again, over
            // the foot, so every page that has this foot has it; the foot keeps the count and the age.
            if case .couldNotUpdate(_, let help) = state {
                WorkUpdateFailedBanner(title: WorkLook.couldNotUpdatePage, lines: help.split(separator: "\n").map(String.init),
                                       read: read) {
                    Button(WorkLook.tryAgain, action: retry)
                }
                .padding(.bottom, Paper.Space.s)
            }
            HStack(spacing: 6) {
                if case .couldNotUpdate = state {} else { WorkReadLine(state: state, retry: retry) }
                Spacer(minLength: 12)
                if state != .couldNotRead, state != .loading {
                    if let count { Text(count) }
                    if let read {
                        if count != nil { Text(verbatim: "·") }
                        LastUpdateText(read: read)
                    }
                }
            }
            .workFooterBar()
        }
    }
}

/// The footer's read (#5968): a spinner and Loading…, Updating… or From this device; or a warning glyph and what
/// failed, every line on hover, with Try again where rows are shown.
struct WorkReadLine: View {
    let state: WorkLook.FooterState
    let retry: () -> Void

    var body: some View {
        if state.busy {
            ProgressView().controlSize(.mini)
        } else if state.failure {
            Image(icon: "exclamationmark.triangle").foregroundStyle(StateTint.failure.style(or: .secondary)).accessibilityHidden(true)
        }
        if state != .none {
            Text(state.words).lineLimit(1).truncationMode(.tail).help(Self.help(state))
        }
        if case .couldNotUpdate = state {
            Button(WorkLook.tryAgain, action: retry).paperLink()
        }
    }

    private static func help(_ state: WorkLook.FooterState) -> String {
        if case .couldNotUpdate(_, let help) = state { return help }
        return state.words
    }
}

/// Pull to refresh on the Remote's empty and failed lists (lists.md section 3); nothing on the Mac.
private struct PullToRefresh: ViewModifier {
    let list: WorkListState

    func body(content: Content) -> some View {
        #if os(iOS)
        content.refreshable { list.asked += 1 }
        #else
        content
        #endif
    }
}

/// One row of a Work list (#6633): the item's button with its look, its pictures, its dimming and its wash.
private struct WorkListRow<Menu: View>: View {
    let model: any WorkModel
    let row: WorkList.Row
    let several: Bool
    let compact: Bool
    let latest: Bool
    let session: Agent?
    let selected: Bool
    let open: (String) -> Void
    let actions: WorkIssueActions
    @ViewBuilder let menu: () -> Menu

    var body: some View {
        Button { open(row.id) } label: {
            WorkItemRow(row: row, several: several, compact: compact, latest: latest, session: session,
                        openSession: { model.openWorkSession($0) })
        }
        .paperRowButton(pressed: true)
        .modifier(actions)
        #if os(macOS)
        .paperRowSelected(selected)
        .listRowInsets(EdgeInsets(top: 1, leading: 6, bottom: 1, trailing: 6))
        .listRowSeparator(.hidden)
        #endif
        #if os(iOS)
        .contextMenu { menu() }
        .workWindowDrag(WorkPlace(kind: WorkList.kind(of: row.node) ?? .issue, ref: row.id), title: row.title)
        #endif
        .environment(\.workPictures, row.host.map { WorkPictures(model: model, host: $0) })
        // A change the forge refused went back (#6354): a short red wash on the row.
        .workWashed(model.workSaves?.isWashed(row.node) == true)
        .tag(row.id)
    }
}

#if os(iOS)
/// The phone's search field in the navigation bar; on an iPad the bar's own field stays.
private struct PhoneSearch: ViewModifier {
    let on: Bool
    @Binding var text: String
    let prompt: String

    func body(content: Content) -> some View {
        if on { content.searchable(text: $text, prompt: prompt) } else { content }
    }
}
#endif

/// The state as a word in a pill: open, closed, merged or draft; or the tracker's own status (a
/// Jira status, #3260), in the colour of the state it is in.
struct WorkStatePill: View {
    let state: String
    var draft = false
    var status: String?

    var body: some View {
        if !state.isEmpty {
            let word = draft && state == "open" ? "draft" : state
            Text(status ?? word)
                .appText(.fine)
                .foregroundStyle(.white)
                .padding(.horizontal, 6)
                .padding(.vertical, 1)
                .background(Capsule().fill(color(word)))
        }
    }

    /// The forge's own state colours, as the web page draws them: these say the item's state on
    /// its forge, not the app's (`StateTint`).
    private func color(_ word: String) -> Color {
        switch word {
        case "open": Paper.forgeFillOpen
        case "merged": Paper.forgeFillDone
        case "closed": Paper.forgeFillClosed
        default: Paper.forgeFillDraft
        }
    }
}
