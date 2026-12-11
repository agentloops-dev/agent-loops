import AgentsKitCore
import AppKit
import SwiftUI

/// The list's state (#3321), kept by the model while the window is open, so a doc's page goes back
/// to the list as it was left.
@MainActor @Observable
final class DocsListState {
    /// The window's project (#8766): only its folders' docs and their connectors', each folder a source of its own
    /// with its machine on the header, and no Project menu. Nil for the app's own Docs, which has every project's.
    var project: WorkList.Project? {
        didSet { if project != oldValue { asked += 1; regroup() } }
    }
    /// The app's list, which a doc's page asks where a doc was listed: a project window's list tells it too.
    @ObservationIgnored weak var app: DocsListState?
    /// When each machine's list was last read, for an offline machine's header (#8766).
    var hostReadAt: [MachineRef: Date] = [:]
    /// The sources folded or opened by hand: an offline machine's start folded, the others open (#8766).
    var flipped: Set<String> = []
    var lists: [DocsList.HostDocs]? { didSet { regroup() } }
    var sort = DocsList.Sort.updated { didSet { if sort != oldValue { regroup() } } }
    /// A source's key, or "" for All.
    var only = "" { didSet { if only != oldValue { regroup() } } }
    /// A project's id, or "" for All projects (#3408).
    var inProject = "" { didSet { if inProject != oldValue { regroup() } } }
    /// The organisation's projects' names, by id; none without a control plane.
    var projectNames: [String: String] = [:] { didSet { if projectNames != oldValue { regroup() } } }
    /// The folders, as the model last said them (#9469): a source's project is its folder's.
    var folders: [DaemonAPI.FolderSummary] = [] { didSet { if folders != oldValue { regroup() } } }

    // `body` draws again on each change: made there, the sources and the groups cost a pass over every doc a redraw.
    // They are made here when the lists, the sort, the filters, the project names or the folders change (#9469).

    /// The sources the list shows, each project's once.
    private(set) var sources: [DocsList.SourceRow] = []
    /// The sources and their docs as the list shows them: sorted, with the one source and project asked for.
    private(set) var groups: [DocsList.Group] = []

    private func regroup() {
        let of = projectOf(folders: folders)
        let read = DocsList.sources(lists ?? [], projectOf: of)
        if read != sources { sources = read }
        let made = lists.map { DocsList.groups($0, sort: sort, only: only, projectOf: of, project: inProject) } ?? []
        if made != groups { groups = made }
    }
    var query = ""
    var results: [DocsList.Result]?
    var searching = false
    var searchProblems: [String] = []
    var searchAttempts = 0
    var asked = 0
    /// A read of the list runs, and when the last one that worked ended (#7095): the footer says Loading… and how old
    /// the list is.
    var reading = false
    var readAt: Date?
    /// The machine each doc was listed on, so its page reads it there first.
    var listedOn: [String: MachineRef] = [:]
    /// The line a doc's window is asked to go to (#5481), until it has.
    var windowLine: [String: Int] = [:]

    init(project: WorkList.Project? = nil, app: DocsListState? = nil) {
        self.project = project
        self.app = app
    }

    var ask: [String] { [String(asked)] }

    /// Where a doc was listed, here and in the app's list.
    func listed(_ ref: String, on host: MachineRef) {
        if listedOn[ref] == nil { listedOn[ref] = host }
        if let app, app.listedOn[ref] == nil { app.listedOn[ref] = host }
    }

    /// Whether a source's docs show: an offline machine's start folded.
    func isOpen(_ key: String, offline: Bool) -> Bool { offline == flipped.contains(key) }

    /// Most pages of docs/listAll one read follows: the control plane asks the machines, at most 500 docs a page.
    static let mostPages = 4

    /// Every machine's docs in one call to the control plane (#5571), the next pages while there are some, up to
    /// mostPages, as the web page reads them.
    func load(model: AppModel) async {
        let asked = asked
        reading = true
        var read: [DocsList.HostDocs] = []
        var failed = false
        if model.docsMachines.isEmpty {
            // No machine reads docs: nothing to ask.
        } else if let control = model.controlRequests {
            do {
                var cursor: String?
                for _ in 0..<Self.mostPages {
                    let request = DaemonAPI.DocsListAllRequest(project: project?.scope, limit: 500, cursor: cursor)
                    // In this Mac's lock, the window asks each machine itself (#5996).
                    let got: DaemonAPI.DocsListAll
                    if let here = try await model.answerAllHere(DaemonAPI.Method.docsListAll, request,
                                                                returning: DaemonAPI.DocsListAll.self) {
                        got = here
                    } else {
                        got = try await control.call(DaemonAPI.Method.docsListAll, request, returning: DaemonAPI.DocsListAll.self)
                    }
                    read = DocsList.hostDocs(got, into: read, thisMac: model.thisMacHostID)
                    for d in got.docs { listed(d.doc.ref, on: d.machine) }
                    cursor = got.cursor
                    if cursor == nil { break }
                }
            } catch {
                failed = true
                read = (read.isEmpty ? lists ?? [] : read).filter { !$0.host.rawValue.isEmpty }
                read.append(.init(host: MachineRef(rawValue: ""), name: "Control plane", problem: model.describe(error)))
            }
        } else {
            failed = true
            read = (lists ?? []).filter { !$0.host.rawValue.isEmpty }
            read.append(.init(host: MachineRef(rawValue: ""), name: "Control plane", problem: "The control plane cannot be reached."))
        }
        if project == nil { await readProjectNames(model: model) }
        // A newer Refresh wins.
        guard asked == self.asked, !Task.isCancelled else { return }
        if let project {
            // Only the window's project; a machine that did not answer keeps its last list, folded (#8766).
            read = DocsList.keepingLast(DocsList.inProject(read, project), last: lists ?? [])
            for list in read where list.problem == nil && !list.host.rawValue.isEmpty { hostReadAt[list.host] = .now }
        }
        lists = read
        reading = false
        // A read that failed is no newer than the one before.
        if !failed { readAt = .now }
    }

    /// The projects' names, from the control plane; a failed read keeps the last.
    func readProjectNames(model: AppModel) async {
        guard let control = model.controlRequests,
              let got = try? await control.call(DaemonAPI.Method.projectsList, DaemonAPI.Empty(),
                                                returning: DaemonAPI.ProjectList.self) else { return }
        projectNames = Dictionary(got.projects.map { ($0.id, $0.name) }, uniquingKeysWith: { a, _ in a })
    }

    /// The project of a machine's folder, by the folder's path, as its summary names it; a project
    /// not on the list is said by the folder's own name.
    func projectOf(model: AppModel) -> DocsList.ProjectOf { projectOf(folders: model.folders) }

    private func projectOf(folders: [DaemonAPI.FolderSummary]) -> DocsList.ProjectOf {
        // A project window's sources are each folder's own (#8766).
        if project != nil { return { _, _ in nil } }
        let names = projectNames
        return { host, folder in
            guard let folder else { return nil }
            let wanted = Folder.standardize(URL(fileURLWithPath: folder))
            guard let summary = folders.first(where: { $0.host == host && Folder.standardize($0.folder.folder) == wanted }),
                  let id = summary.project else { return nil }
            return DocsList.Project(id: id, name: names[id] ?? summary.name)
        }
    }

    func search(model: AppModel) async {
        let words = query.trimmingCharacters(in: .whitespacesAndNewlines)
        searchProblems = []
        guard !words.isEmpty else { results = nil; searching = false; return }
        searching = true
        // The typing rests first; a newer search cancels this one.
        try? await Task.sleep(for: .milliseconds(250))
        guard !Task.isCancelled else { return }
        // One source is asked of each machine that has a folder of it; a connector of every machine.
        let rows = sources
        let row = rows.first { $0.key == only }
        let shown = rows.filter { (only.isEmpty || $0.key == only) && (inProject.isEmpty || $0.project?.id == inProject) }
        var got: [(host: MachineRef, results: [DaemonAPI.DocsSearchResult])] = []
        var problems: [String] = []
        let hosts = project?.hosts
        for machine in model.docsMachines where hosts?.contains(machine.id) ?? true {
            let sources = row.map { DocsList.searchSources($0, on: machine.id) }
            if sources?.isEmpty == true { continue }
            do {
                let found = try await model.docs(DaemonAPI.Method.docsSearch,
                                                 DaemonAPI.DocsSearchRequest(query: words, sources: sources, limit: 50),
                                                 returning: DaemonAPI.DocsSearch.self, on: machine.id)
                got.append((machine.id, found.results))
            } catch {
                guard !Task.isCancelled else { return }
                problems.append("\(machine.name): \(model.describe(error))")
            }
        }
        guard !Task.isCancelled else { return }
        for list in got { for r in list.results { listed(r.doc.ref, on: list.host) } }
        results = DocsList.results(DocsList.merged(got), in: shown)
        searchProblems = problems
        searching = false
    }
}

/// Docs (#3321, spec 3319), as the web page's Docs section: every machine's docs (`docs/listAll`, one call, #5571),
/// grouped by source (each project once, #3408), a folder's by its subfolders, with a Project filter; search (`docs/search`) with each match's line
/// and snippet; and a doc's page (`docs/read`), read only. The window's Back and Forward go along the places (#5784).
struct DocsView: View {
    @Environment(AppModel.self) private var model
    /// A project window's own list (#8766); the app's otherwise.
    var list: DocsListState?

    var body: some View {
        let place = model.docsHistory.current ?? DocsPlace()
        Group {
            if let ref = place.ref {
                DocPage(ref: ref, line: place.line).id(place)
            } else {
                DocsListPane(list: list ?? model.docsList)
            }
        }
        .modifier(WorkWindows())
        // Back and Forward are the window's, along every page (#5784).
        .navigationTitle("Docs")
    }
}

/// Docs' list: in the main window, or in a window of its own (#7255), where a doc picked opens.
struct DocsListPane: View {
    @Environment(AppModel.self) private var model
    @Environment(\.openWorkWindow) private var openWorkWindow
    @Bindable var list: DocsListState
    var window: DocWindowModel?

    private var words: String { list.query.trimmingCharacters(in: .whitespacesAndNewlines) }

    var body: some View {
        VStack(spacing: 0) {
            filters.padding(.horizontal, 16).padding(.vertical, 8)
            Divider()
            content
            // How old the list is (#7095); a search's matches are read as the words are typed, and say nothing.
            if !model.docsMachines.isEmpty, words.isEmpty {
                WorkPageBar(state: WorkLook.pageFooterState(drawn: list.lists != nil, reading: list.reading,
                                                            fromDevice: false, lines: []),
                            count: nil, read: list.readAt) { list.asked += 1 }
            }
        }
        .task(id: list.ask) { await list.load(model: model) }
        .onChange(of: model.folders, initial: true) { _, folders in list.folders = folders }
        .task(id: [list.query, list.only, list.inProject, String(list.searchAttempts)]) { await list.search(model: model) }
        // Refresh (⌘R) in the toolbar, as every Work page has it (#9471).
        .toolbar {
            ToolbarItem(placement: .primaryAction) { WorkRefreshButton(running: list.reading) { list.asked += 1 } }
                .paperToolbarBackground()
        }
    }

    private var filters: some View {
        HStack(spacing: 12) {
            TextField("Search docs", text: $list.query)
                .textFieldStyle(.roundedBorder)
                .accessibilityLabel("Search docs")
            let rows = list.sources
            let projects = list.project == nil ? DocsList.projects(rows) : []
            if !projects.isEmpty {
                Picker("Project", selection: $list.inProject) {
                    Text("All projects").tag("")
                    ForEach(projects) { Text($0.name).tag($0.id) }
                }
                .fixedSize()
                .onChange(of: list.inProject) { _, project in
                    // A source of another project is not in the list any more.
                    if !project.isEmpty, rows.first(where: { $0.key == list.only })?.project?.id != project { list.only = "" }
                }
            }
            Picker("Source", selection: $list.only) {
                Text("All").tag("")
                ForEach(rows.filter { list.inProject.isEmpty || $0.project?.id == list.inProject }) { Text($0.heading).tag($0.key) }
            }
            .fixedSize()
            if words.isEmpty {
                Picker("Sort", selection: $list.sort) {
                    ForEach(DocsList.Sort.allCases, id: \.self) { Text($0.title).tag($0) }
                }
                .fixedSize()
            }
        }
    }

    @ViewBuilder
    private var content: some View {
        if model.docsMachines.isEmpty {
            message(DocsList.noDocsHere)
        } else if !words.isEmpty {
            results
        } else if let lists = list.lists {
            let groups = list.groups
            List {
                // A machine whose last list is kept says so on its sources' headers instead (#8766).
                ForEach(lists.filter { $0.sources.isEmpty }.compactMap { l in l.problem.map { "\(l.name): \($0)" } },
                        id: \.self) { line in
                    PaneBanner(tone: .failure, line) {
                        Button(WorkLook.tryAgain) { list.asked += 1 }
                    }
                }
                if groups.isEmpty, !lists.contains(where: { $0.problem != nil }) {
                    Text(DocsList.noDocs).foregroundStyle(.secondary)
                }
                ForEach(groups) { group in
                    let offline = isOffline(group.row, in: lists)
                    Section {
                        if list.project != nil, !list.isOpen(group.row.key, offline: offline) {
                            // Folded: the header alone (#8766).
                        } else if group.row.source.kind == .folder, let problem = DocsList.problem(group.row.source) {
                            PaneBanner(tone: .failure, problem) {
                                Button(WorkLook.tryAgain) { list.asked += 1 }
                            }
                        } else if group.row.source.state == .read, group.shelves.isEmpty {
                            Text("No docs.").appText(.fine).foregroundStyle(.secondary)
                        }
                        ForEach(group.shelves) { shelf in
                            if !shelf.dir.isEmpty {
                                Text("▸ \(shelf.dir)").appText(.supporting).foregroundStyle(.secondary)
                            }
                            ForEach(shelf.docs) { doc in
                                Button { open(DocsPlace(ref: doc.ref)) } label: {
                                    DocRow(doc: doc, name: DocsList.underShelf(doc, shelf.dir))
                                }
                                .paperRowButton()
                                .padding(.leading, shelf.dir.isEmpty ? 0 : 16)
                                .help(doc.ref)
                                .docWindowMenu(doc.ref)
                            }
                        }
                    } header: {
                        if list.project != nil {
                            projectSourceHeading(group, offline: offline, lists: lists)
                        } else {
                            sourceHeading(group.row)
                        }
                    }
                }
            }
            .listStyle(.inset)
        } else {
            List { WorkPlaceholderRows() }.listStyle(.inset).disabled(true)
        }
    }

    private func open(_ place: DocsPlace) {
        if let window, !OpenWorkWindow.commandHeld { return window.go(place) }
        model.followDoc(place, window: openWorkWindow)
    }

    /// Whether the source's machine did not answer, so its list is the last one read (#8766).
    private func isOffline(_ row: DocsList.SourceRow, in lists: [DocsList.HostDocs]) -> Bool {
        row.source.kind == .folder && lists.contains { $0.host == row.host && $0.problem != nil }
    }

    /// A source's header in a project window (#8766): a fold, its name, its machine ("on This Mac") or
    /// "connector", an offline machine's age, and its count of docs.
    private func projectSourceHeading(_ group: DocsList.Group, offline: Bool, lists: [DocsList.HostDocs]) -> some View {
        let row = group.row
        let open = list.isOpen(row.key, offline: offline)
        let machine = lists.first { $0.host == row.host }?.name ?? row.host.rawValue
        let detail = DocsList.headerDetail(row, machine: machine, offline: offline, readAt: list.hostReadAt[row.host])
        let count = group.shelves.reduce(0) { $0 + $1.docs.count }
        return Button {
            if list.flipped.contains(row.key) { list.flipped.remove(row.key) } else { list.flipped.insert(row.key) }
        } label: {
            HStack(spacing: 6) {
                Image(icon: open ? "chevron.down" : "chevron.right")
                    .appText(.fine)
                    .foregroundStyle(Paper.tertiary)
                    .frame(width: 12)
                Text(row.heading).appText(.supporting).fontWeight(.semibold).foregroundStyle(Paper.ink)
                Text("· " + detail).appText(.fine).foregroundStyle(Paper.tertiary)
                if row.source.kind == .connector, let problem = DocsList.problem(row.source) {
                    Text("— \(problem)").appText(.fine).foregroundStyle(Paper.secondary)
                }
                Spacer(minLength: 0)
                Text("\(count)").appText(.fine).monospacedDigit().foregroundStyle(Paper.tertiary)
            }
            .contentShape(Rectangle())
        }
        .paperRowButton()
        .accessibilityLabel("\(row.heading), \(detail), \(count) docs")
        .accessibilityValue(open ? "Open" : "Folded")
        .accessibilityHint(open ? "Folds the source" : "Opens the source")
    }

    private func sourceHeading(_ row: DocsList.SourceRow) -> some View {
        HStack(spacing: 8) {
            Text(row.heading.uppercased()).appText(.fine).fontWeight(.semibold)
            if row.source.kind == .connector, let problem = DocsList.problem(row.source) {
                Text("— \(problem)").appText(.fine).foregroundStyle(.secondary)
            }
            if row.source.state == .notMapped, let folder = row.source.folder {
                Button("Map it…") {
                    _ = model.offerStart(AppViewStart(prompt: DocsList.mapItPrompt(row.source)),
                                         in: FolderKey(host: row.host, folder: URL(fileURLWithPath: folder)))
                }
                .linkStyle()
                .help("Start an agent that maps this docs server’s search and read tools")
            }
            Spacer(minLength: 0)
        }
    }

    @ViewBuilder
    private var results: some View {
        let matches = list.results ?? []
        if !matches.isEmpty || !list.searchProblems.isEmpty {
            List {
                if !list.searchProblems.isEmpty {
                    PaneBanner(tone: .failure, "Could not search docs.", detail: list.searchProblems.joined(separator: "\n")) {
                        Button("Retry") { list.searchAttempts += 1 }
                    }
                }
                ForEach(matches) { found in
                    // Give each match its own list row so its menu uses the match's line.
                    Group {
                        Button { open(DocsPlace(ref: found.result.doc.ref)) } label: {
                            HStack(alignment: .firstTextBaseline, spacing: 6) {
                                Text(found.result.doc.title).fontWeight(.semibold).lineLimit(1)
                                if let path = found.result.doc.path {
                                    Text(path).appText(.fine).monospaced().foregroundStyle(.secondary).lineLimit(1)
                                }
                                Spacer(minLength: 0)
                            }
                            .contentShape(Rectangle())
                        }
                        .paperRowButton()
                        .help(found.result.doc.ref)
                        .docWindowMenu(found.result.doc.ref)
                        ForEach(Array(found.result.matches.enumerated()), id: \.offset) { _, match in
                            Button { open(DocsPlace(ref: found.result.doc.ref, line: match.line)) } label: {
                                HStack(alignment: .firstTextBaseline, spacing: 8) {
                                    Text(match.line.map(String.init) ?? "")
                                        .monospacedDigit().foregroundStyle(.secondary)
                                        .frame(minWidth: 32, alignment: .trailing)
                                    Text(match.snippet).lineLimit(2).foregroundStyle(.tint)
                                    Spacer(minLength: 0)
                                }
                                .contentShape(Rectangle())
                            }
                            .paperRowButton()
                            .padding(.leading, 16)
                            .docWindowMenu(found.result.doc.ref, line: match.line)
                        }
                    }
                    .listRowInsets(.vertical, 2)
                }
            }
            .listStyle(.inset)
        } else if list.searching || list.results == nil {
            List { WorkPlaceholderRows() }.listStyle(.inset).disabled(true)
        } else {
            message(DocsList.noResults)
        }
    }

    private func message(_ text: String) -> some View {
        Text(text)
            .appText(.supporting)
            .foregroundStyle(.secondary)
            .multilineTextAlignment(.center)
            .padding(24)
            .frame(maxWidth: .infinity, maxHeight: .infinity)
    }
}

/// A row: a folder doc's path and its title beside it, or a connector doc's title; when it changed.
private struct DocRow: View {
    let doc: DaemonAPI.Doc
    let name: String

    var body: some View {
        HStack(alignment: .firstTextBaseline, spacing: 8) {
            if doc.path != nil {
                Text(name).monospaced().lineLimit(1)
            } else {
                Text(name).fontWeight(.semibold).lineLimit(1)
            }
            if let beside = DocsList.titleBeside(doc) {
                Text(beside).foregroundStyle(.secondary).lineLimit(1).truncationMode(.tail)
            }
            Spacer(minLength: 8)
            Text(DocsList.updatedWords(doc)).appText(.fine).monospacedDigit().foregroundStyle(.secondary)
        }
        .padding(.vertical, 2)
        .contentShape(Rectangle())
    }
}

/// A doc's page: its title, ref and when it changed; Open in Files or in its vendor's app, Copy
/// link and Copy ref; and its Markdown, drawn as the Files pane draws a page, read only. A folder
/// doc's page follows the file: it reads it again every few seconds while it is shown. Refresh (⌘R)
/// reads any doc again; a connector doc says how old it is, and a folder doc does when a read fails (#7076).
struct DocPage: View {
    @Environment(AppModel.self) private var model
    @Environment(\.showMainWindow) private var showMainWindow
    @Environment(\.openURL) private var openURL
    @Environment(\.controlActiveState) private var controlActiveState
    let ref: String
    let line: Int?
    /// Set in a window of its own (#5481): a link to another doc opens there.
    var window: DocWindowModel?

    @State private var reading: (host: MachineRef, reading: DaemonAPI.DocsReading)?
    @State private var problem: String?
    @State private var readAt: Date?
    @State private var asked = 0
    /// A read the person sees run: the first one and each Refresh, not the ones that follow the file.
    @State private var fetching = false
    @State private var copied: String?
    @State private var startProblem: String?

    /// How often a folder doc is read again while its page is shown.
    private static let followEvery: Duration = .seconds(5)

    var body: some View {
        VStack(alignment: .leading, spacing: 0) {
            header.padding(.horizontal, 16).padding(.vertical, 10)
            Divider()
            if let problem {
                PaneBanner(tone: .failure, "Could not read this document.", detail: problem) {
                    Button("Retry") { asked += 1 }
                }
                .paneBannerInset()
            }
            if let reading {
                if reading.reading.from > 1 || reading.reading.next != nil {
                    Text("Showing lines \(reading.reading.from)–\(reading.reading.to) of \(reading.reading.lines).")
                        .appText(.fine).foregroundStyle(.secondary).padding(.horizontal, 16).padding(.vertical, 6)
                }
                let match = line.flatMap { line in
                    line >= reading.reading.from && line <= reading.reading.to ? line - reading.reading.from + 1 : nil
                }
                LivePage(text: reading.reading.text, url: pageURL(reading.reading.doc), line: match)
                    .environment(\.pageActions, pageActions(reading.reading.doc, on: reading.host))
            } else if problem == nil {
                ProgressView("Loading…").frame(maxWidth: .infinity, maxHeight: .infinity)
            } else {
                Spacer()
            }
            // A folder doc whose last read worked is seconds old, and says nothing.
            if !follows || problem != nil {
                WorkPageBar(state: WorkLook.pageFooterState(drawn: reading != nil, reading: fetching && reading != nil, fromDevice: false,
                                                            lines: []),
                            count: nil, read: readAt) { asked += 1 }
            }
        }
        .navigationTitle(window == nil ? "Docs" : doc.map { $0.title.isEmpty ? DocsList.shortForm($0) : $0.title } ?? ref)
        .toolbar {
            ToolbarItem(placement: .primaryAction) { WorkRefreshButton(running: fetching) { asked += 1 } }
                .paperToolbarBackground()
        }
        // A window opened again at launch is there before the machines are.
        .task(id: Ask(machinesKnown: machinesKnown, asked: asked)) {
            guard machinesKnown else { return }
            // The names, for the project the page says, while the doc is read.
            if model.docsList.projectNames.isEmpty { Task { await model.docsList.readProjectNames(model: model) } }
            await read()
            await follow()
        }
    }

    private struct Ask: Equatable {
        let machinesKnown: Bool
        let asked: Int
    }

    private var follows: Bool { doc.map(DocsList.isFolderDoc) ?? false }

    private var machinesKnown: Bool { !model.docsMachines.isEmpty || model.controlPlaneListed || model.controlPlaneHosts == nil }

    private var doc: DaemonAPI.Doc? { reading?.reading.doc }

    private var project: DocsList.Project? {
        guard let reading else { return nil }
        return model.docsList.projectOf(model: model)(reading.host, reading.reading.doc.folder)
    }

    private var header: some View {
        VStack(alignment: .leading, spacing: 6) {
            Text(doc.map(DocsList.shortForm) ?? ref).appText(.title).lineLimit(2)
            // The project it is in (#3408), as an issue's or a PR's page says it.
            Text([project?.name ?? "", ref, doc.map { "updated " + DocsList.updatedWords($0) } ?? ""]
                .filter { !$0.isEmpty && $0 != "updated " }
                .joined(separator: " · "))
                .appText(.fine).foregroundStyle(.secondary).textSelection(.enabled).lineLimit(1).truncationMode(.middle)
            HStack(spacing: 8) {
                if let doc, let host = reading?.host { startMenu(doc, on: host) }
                if let doc, !DocsList.isFolderDoc(doc), let url = doc.url.flatMap(URL.init(string:)) {
                    Button("Open in \(DocsList.vendorName(ref))") { openURL(url) }
                } else if let doc, let place = filesPlace(doc) {
                    Button("Open in Files") { _ = openFile(place.path, folder: place.folder, on: place.host) }
                        .help("Open this file as the folder’s page")
                }
                Button(copied == "link" ? "Copied" : "Copy link") { copy("link", DocsList.windowAddress(ref)) }
                    .help(DocsList.windowAddress(ref))
                Button(copied == "ref" ? "Copied" : "Copy ref") { copy("ref", ref) }
                    .help(ref)
                Spacer(minLength: 0)
                Button("All docs") {
                    model.showDocs(DocsPlace())
                    showMainWindow?.run()
                }
                    .linkStyle()
            }
            if let startProblem {
                SheetNote(text: startProblem, reservesSpace: false)
            }
        }
    }

    /// Start Agent ▾ (#3322): a new session from this doc, in its folder; a connector doc's asks
    /// for the folder, as each start's own menu of this machine's folders.
    @ViewBuilder
    private func startMenu(_ doc: DaemonAPI.Doc, on host: MachineRef) -> some View {
        Menu("Start Agent") {
            ForEach(DocsList.Start.allCases, id: \.self) { start in
                if DocsList.isFolderDoc(doc) {
                    Button(start.title) { self.start(start, doc, in: doc.folder ?? "", on: host) }
                        .help(start.help)
                } else {
                    Menu(start.title) {
                        let folders = model.folders.filter { $0.host == host }
                        if folders.isEmpty { Text("No folder on this machine") }
                        ForEach(folders) { folder in
                            Button(folder.name) { self.start(start, doc, in: folder.folder.folder.path, on: host) }
                        }
                    }
                    .help(start.help)
                }
            }
        }
        .fixedSize()
        .help(DocsList.isFolderDoc(doc) ? "A new session in this doc’s folder, working from it"
            : "A new session working from this doc, in a folder you choose")
    }

    private func start(_ start: DocsList.Start, _ doc: DaemonAPI.Doc, in folder: String, on host: MachineRef) {
        startProblem = folder.isEmpty ? "This doc has no folder here." : model.offerStart(
            AppViewStart(prompt: start.prompt(doc.ref), labels: start.labels(doc)),
            in: FolderKey(host: host, folder: URL(fileURLWithPath: folder)))
        if startProblem == nil { showMainWindow?.run() }
    }

    private func openFile(_ path: String, folder: String, on host: MachineRef) -> Bool {
        guard model.showDocFile(path, folder: folder, on: host) else { return false }
        showMainWindow?.run()
        return true
    }

    /// A link in the window's doc: the page of the doc it names, in this window, or else the folder's
    /// page of the file, in the main one.
    private func openLinked(_ ref: String, else file: @escaping @MainActor () -> Bool, on host: MachineRef) {
        Task {
            let asked = DaemonAPI.DocsReadRequest(ref: ref, from: 1, to: 1)
            if let got = try? await model.docs(DaemonAPI.Method.docsRead, asked, returning: DaemonAPI.DocsReading.self, on: host) {
                model.docsList.listedOn[got.doc.ref] = host
                window?.go(DocsPlace(ref: got.doc.ref))
            } else {
                _ = file()
            }
        }
    }

    private func copy(_ what: String, _ text: String) {
        NSPasteboard.general.clearContents()
        NSPasteboard.general.setString(text, forType: .string)
        copied = what
        Task {
            try? await Task.sleep(for: .seconds(1.5))
            if copied == what { copied = nil }
        }
    }

    /// Where Open in Files goes: the folder's own page of the file, as a pinned page opens.
    private func filesPlace(_ doc: DaemonAPI.Doc) -> (path: String, folder: String, host: MachineRef)? {
        guard let host = reading?.host, let folder = doc.folder, let path = doc.path else { return nil }
        return (path, folder, host)
    }

    /// Read only; a page in the doc's folder that a link names opens as the folder's page,
    /// as Open in Files does. Anything else is the host's to open.
    private func pageActions(_ doc: DaemonAPI.Doc, on host: MachineRef) -> PageActions {
        var actions = PageActions()
        guard let folder = doc.folder else { return actions }
        actions.openFile = { file in
            guard let relative = PinRules.relative(file.path(percentEncoded: false), in: URL(filePath: folder)),
                  PinRules.kind(relative) != nil else { return false }
            if window != nil, let next = DocsList.ref(of: doc, at: relative) {
                openLinked(next, else: { openFile(relative, folder: folder, on: host) }, on: host)
                return true
            }
            return openFile(relative, folder: folder, on: host)
        }
        return actions
    }

    /// The document's own place, so a picture beside a folder doc can be found.
    private func pageURL(_ doc: DaemonAPI.Doc) -> URL {
        if let folder = doc.folder, let path = doc.path {
            return URL(fileURLWithPath: folder).appendingPathComponent(path)
        }
        return URL(fileURLWithPath: "/").appendingPathComponent(doc.title.isEmpty ? "doc" : doc.title)
    }

    /// The machine it was read on, else the one that listed it first, then this Mac, then the others.
    private func read() async {
        fetching = true
        // A newer Refresh, which cancelled this one, says it runs.
        defer { if !Task.isCancelled { fetching = false } }
        let machines = model.docsMachines
        let first = reading?.host ?? model.docsList.listedOn[ref]
        let order = machines.filter { $0.id == first } + machines.filter { $0.id != first }
        var failures: [String] = []
        for machine in order {
            do {
                let got = try await readDoc(on: machine.id)
                if Task.isCancelled { return }
                took(got, on: machine.id)
                return
            } catch {
                if Task.isCancelled { return }
                failures.append(model.describe(error))
            }
        }
        if machines.isEmpty {
            problem = DocsList.noDocsHere
        } else {
            // A doc on screen says what its own machine said; the others may never have had it.
            problem = (reading == nil ? failures.last : failures.first) ?? "No machine here has this doc."
        }
    }

    /// The latest read's updated time, so a follow can ask for "unchanged since" (#7077).
    private var updatedSince: Date? { reading?.reading.doc.updated }

    private func readDoc(on host: MachineRef, since: Date? = nil) async throws -> DaemonAPI.DocsReading {
        let first = try await model.docs(DaemonAPI.Method.docsRead,
                                         DaemonAPI.DocsReadRequest(ref: ref, unchangedSince: since),
                                         returning: DaemonAPI.DocsReading.self, on: host)
        // A bounded read can end before a search match that still exists in the doc.
        guard let line, line > first.to, line <= first.lines else { return first }
        return try await model.docs(DaemonAPI.Method.docsRead, DaemonAPI.DocsReadRequest(ref: ref, from: line),
                                    returning: DaemonAPI.DocsReading.self, on: host)
    }

    /// A read that worked. What did not change is not set, so a page that follows its file is not drawn again.
    private func took(_ got: DaemonAPI.DocsReading, on host: MachineRef) {
        if got.unchanged == true {
            // The doc is the same: keep the text and the age, and say nothing new (#7077).
            if problem != nil { problem = nil }
            return
        }
        if reading?.host != host || reading?.reading != got { reading = (host, got) }
        if problem != nil { problem = nil }
        readAt = .now
    }

    /// A folder doc again every few seconds. A read that fails keeps the doc, and the footer says so.
    private func follow() async {
        while !Task.isCancelled, let host = reading?.host, follows {
            try? await Task.sleep(for: Self.followEvery)
            guard !Task.isCancelled else { return }
            // Hidden or minimized: no read until the window is seen again (#7077).
            guard controlActiveState != .inactive else { continue }
            do {
                let got = try await readDoc(on: host, since: updatedSince)
                if Task.isCancelled { return }
                took(got, on: host)
            } catch {
                if Task.isCancelled { return }
                let words = model.describe(error)
                if problem != words { problem = words }
            }
        }
    }
}
