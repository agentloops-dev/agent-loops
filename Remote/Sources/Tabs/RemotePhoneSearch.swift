import AgentsKitCore
import SwiftUI

/// Search within the selected project. The iPhone shows it in Sessions. A compact iPad
/// uses its Search tab. Both show live and archived sessions, Work items, and workflows.
struct RemotePhoneSearch<Rows: View>: View {
    @Environment(RemoteModel.self) private var model
    let inSessions: Bool
    let selection: Binding<SidebarItem?>
    @ViewBuilder let rows: () -> Rows
    @SceneStorage("remote.searchScope") private var scope = SectionRail.Section.sessions
    @State private var searching = false
    /// The field's words once typing pauses (#176).
    @State private var searched = ""
    @State private var asking = false

    private struct Query: Equatable {
        let words: String
        let project: ProjectWindowKey?
    }

    private var showsResults: Bool { !inSessions || searching }

    var body: some View {
        Group {
            if inSessions {
                resultsList
                    .searchable(text: Bindable(model).sidebarSearch, isPresented: $searching,
                                placement: .navigationBarDrawer(displayMode: .always),
                                prompt: SectionSearch.prompt(scope))
                    .onChange(of: model.sidebarSearch, initial: true) { _, words in
                        // A label chip sets the query from the chat or a row.
                        if !words.isEmpty { searching = true }
                    }
            } else {
                resultsList
                    .phoneRoot(PhoneTabs.Tab.search.title)
                    .searchable(text: Bindable(model).sidebarSearch, prompt: SectionSearch.prompt(scope))
            }
        }
        .searchScopes($scope) {
            ForEach(SectionSearch.phoneScopes, id: \.self) { scope in
                Text(scope.rawValue).tag(scope)
            }
        }
    }

    private var resultsList: some View {
        let project = model.shownProjectName ?? "this project"
        let query = Query(words: SectionSearch.words(model.sidebarSearch), project: model.shownProject)
        return List(selection: showsResults ? resultSelection : selection) {
            if !showsResults {
                rows()
            } else if searched.isEmpty {
                // An empty field lists the latest items of the scope (#9816).
                PhoneSearchRecent(scope: scope, didOpen: finishSearch)
            } else {
                switch scope {
                case .work: PhoneSearchWork(words: searched, didOpen: finishSearch)
                case .workflows: PhoneSearchWorkflows(words: searched)
                default: PhoneSearchSessions(words: searched, asking: asking)
                }
                if let offline = offlineLine {
                    Text(offline)
                        .appText(.fine)
                        .foregroundStyle(Paper.tertiary)
                        .listRowBackground(Color.clear)
                }
            }
        }
        .overlay {
            if showsResults {
                if searched.isEmpty {
                    if !PhoneSearchRecent.hasRows(model, scope) {
                        ContentUnavailableView(SectionSearch.prompt(scope), icon: "magnifyingglass",
                                           description: Text(SectionSearch.phonePrompt(scope, project: project)))
                    }
                } else if !asking, nothingFound {
                    ContentUnavailableView(SectionSearch.phoneNoMatchTitle(scope, searched), icon: "magnifyingglass",
                                           description: Text(SectionSearch.phoneLookedIn(scope, project: project)))
                }
            }
        }
        .task(id: query) {
            if !query.words.isEmpty { try? await Task.sleep(for: .milliseconds(150)) }
            guard !Task.isCancelled else { return }
            searched = query.words
            asking = !query.words.isEmpty
            await model.searchSessions(query.words)
            if !Task.isCancelled { asking = false }
        }
        // Work searches the lists it has read. Read them when the scope opens.
        .task(id: showsResults && scope == .work ? model.workLists.project : nil) {
            if showsResults, scope == .work { await model.readSearchedWork() }
        }
    }

    private var resultSelection: Binding<SidebarItem?> {
        Binding(get: { nil }, set: { item in
            guard let item else { return }
            selection.wrappedValue = item
            finishSearch()
        })
    }

    private func finishSearch() {
        guard inSessions else { return }
        model.sidebarSearch = ""
        searching = false
    }

    /// Whether the scope found nothing for `searched`.
    private var nothingFound: Bool {
        switch scope {
        case .work: PhoneSearchWork.finds(model, searched).allSatisfy(\.rows.isEmpty) && !model.readsSearchedWork
        case .workflows: PhoneSearchWorkflows.finds(model, searched).isEmpty
        default: PhoneSearchSessions.finds(model, searched).isEmpty
        }
    }

    /// The project's machines that are offline, so were not searched.
    private var offlineLine: String? {
        var seen = Set<MachineRef>()
        let hosts = model.shownFolders.map(\.host).filter { model.hostIsOffline($0) && seen.insert($0).inserted }
        return SectionSearch.offline(hosts.map { model.machineName($0) })
    }
}

// MARK: Recent

/// What an empty field lists under "Recent" (#9816): the scope's latest five. Sessions: live
/// first, newest started, then archived. Work: the first rows of each list. Workflows: the first
/// of the project's. A press opens as a result does.
private struct PhoneSearchRecent: View {
    @Environment(RemoteModel.self) private var model
    let scope: SectionRail.Section
    let didOpen: () -> Void

    static let limit = 5

    static func hasRows(_ model: RemoteModel, _ scope: SectionRail.Section) -> Bool {
        switch scope {
        case .work: !work(model).isEmpty
        case .workflows: !PhoneSearchWorkflows.finds(model, "").isEmpty
        default: !PhoneSearchSessions.finds(model, "").isEmpty
        }
    }

    private static func work(_ model: RemoteModel) -> [(kind: WorkList.Kind, row: WorkList.Row)] {
        PhoneSearchWork.finds(model, "").flatMap { found in found.rows.map { (found.kind, $0) } }.prefix(limit).map { $0 }
    }

    var body: some View {
        switch scope {
        case .work:
            let items = Self.work(model)
            if !items.isEmpty {
                Section {
                    ForEach(items, id: \.row.id) { item in
                        Button {
                            model.showWork(WorkPlace(kind: item.kind, ref: item.row.node.ref))
                            didOpen()
                        } label: {
                            WorkItemRow(row: item.row, several: model.workLists[item.kind].repos.count > 1, compact: true)
                        }
                        .paperRowButton()
                    }
                } header: { Text("Recent") }
            }
        case .workflows:
            if let group = PhoneSearchWorkflows.finds(model, "").first {
                Section("Recent") {
                    ForEach(group.rows.prefix(Self.limit)) { flow in
                        SidebarWorkflowRow(summary: flow, folder: group.folder)
                    }
                }
            }
        default:
            let finds = PhoneSearchSessions.finds(model, "")
            let recent = Array((finds.live + finds.archived).prefix(Self.limit))
            if !recent.isEmpty {
                Section("Recent") {
                    ForEach(recent) { agent in
                        SidebarSessionRow(agent: agent, place: agent.state == .archived ? ArchivedPage.Sessions.mark : nil)
                    }
                }
            }
        }
    }
}

// MARK: Sessions

/// The Sessions scope: the live matches, then the archived ones, each with its folder when the
/// project has more than one, and an Archived mark (#9132). "More matches…" asks the hosts for
/// their next page.
private struct PhoneSearchSessions: View {
    @Environment(RemoteModel.self) private var model
    let words: String
    let asking: Bool

    static func finds(_ model: RemoteModel, _ words: String) -> SectionSearch.SessionFinds {
        let folds = model.shownFolders.map { summary in
            SidebarFolderFold(summary.key, label: summary.name, in: model.work, query: words, isOpen: true)
        }
        return SectionSearch.sessionFinds(folds)
    }

    var body: some View {
        let finds = Self.finds(model, words)
        let several = Set(model.shownFolders.map(\.key)).count > 1
        if finds.isEmpty, asking {
            // The first load: the hosts have not answered yet.
            Section {
                HStack(spacing: Paper.Space.s) {
                    ProgressView()
                    Text(ArchivedPage.loading).foregroundStyle(Paper.secondary)
                }
                .appText(.supporting)
            }
        } else if !finds.isEmpty {
            Section {
                ForEach(finds.live) { agent in
                    SidebarSessionRow(agent: agent, place: several ? folder(of: agent) : nil)
                }
                ForEach(finds.archived) { agent in
                    SidebarSessionRow(agent: agent, place: archivedPlace(agent, several: several))
                }
                if model.searchHasMore {
                    Button("More matches…") { Task { await model.searchMore() } }
                        .appText(.fine)
                        .foregroundStyle(Paper.secondary)
                }
            } header: {
                Text(finds.heading)
            }
        }
    }

    private func folder(of agent: Agent) -> String? {
        let path = Folder.standardize(agent.folderPath).path
        return model.shownFolders.first { $0.host == agent.host && $0.key.folder.path == path }?.name
    }

    /// "harbor-ios · Archived", or "Archived" in a project of one folder, as the Mac's row (#9132).
    private func archivedPlace(_ agent: Agent, several: Bool) -> String {
        [several ? folder(of: agent) : nil, ArchivedPage.Sessions.mark].compactMap { $0 }.joined(separator: " · ")
    }
}

// MARK: Work

/// The Work scope: the issues, pull requests and releases Work has read for the project that
/// match by title or number, a group for each, as the Mac's rail searches Work (#8739). A press
/// opens the item's page in the Work tab.
private struct PhoneSearchWork: View {
    @Environment(RemoteModel.self) private var model
    let words: String
    let didOpen: () -> Void

    struct Found {
        let kind: WorkList.Kind
        let rows: [WorkList.Row]
    }

    static let kinds: [WorkList.Kind] = [.issue, .pr, .release]

    static func finds(_ model: RemoteModel, _ words: String) -> [Found] {
        guard model.hasWorkProject else { return [] }
        return kinds.map { kind in
            Found(kind: kind, rows: model.workLists[kind].projectRows.filter {
                SectionSearch.matchesWorkItem(title: $0.title, ref: $0.node.ref, words)
            })
        }
    }

    var body: some View {
        let finds = Self.finds(model, words)
        if model.readsSearchedWork, finds.allSatisfy(\.rows.isEmpty) {
            // The first load: no list read yet.
            Section {
                WorkPlaceholderRows(count: 3)
            } footer: {
                Text(SectionSearch.workNotRead)
            }
        }
        ForEach(finds.filter { !$0.rows.isEmpty }, id: \.kind) { found in
            let list = model.workLists[found.kind]
            Section {
                ForEach(found.rows) { row in
                    Button {
                        model.showWork(WorkPlace(kind: found.kind, ref: row.node.ref))
                        didOpen()
                    } label: {
                        WorkItemRow(row: row, several: list.repos.count > 1, compact: true)
                    }
                    .paperRowButton()
                }
            } header: {
                Text(SectionSearch.count(found.rows.count, of: list.projectRows.count) + " · " + found.kind.title)
            }
        }
        // A list that could not be read says so, in words, with what it shows.
        ForEach(Self.kinds.filter { model.workLists[$0].problem != nil }, id: \.self) { kind in
            if let problem = model.workLists[kind].problem {
                Text("\(kind.title): \(problem)")
                    .appText(.fine)
                    .foregroundStyle(Paper.secondary)
                    .listRowBackground(Color.clear)
            }
        }
    }
}

// MARK: Workflows

/// The Workflows scope: the project's live workflows whose name matches, a group for each folder
/// (`WorkflowsSectionList`, as More ▸ Workflows). A press opens the workflow's page in More.
private struct PhoneSearchWorkflows: View {
    @Environment(RemoteModel.self) private var model
    let words: String

    static func finds(_ model: RemoteModel, _ words: String) -> [(folder: FolderKey, title: String, rows: [WorkflowSummary])] {
        WorkflowsSectionList.groups(model.shownFolders.map { (key: $0.key, label: $0.name) }) {
            model.work.workflows(in: $0.folder)
        }
        .map { group in
            (folder: group.folder, title: group.title,
             rows: group.rows.filter { SectionSearch.matches($0.workflow.name, words) })
        }
        .filter { !$0.rows.isEmpty }
    }

    var body: some View {
        ForEach(Self.finds(model, words), id: \.folder) { group in
            Section(group.title) {
                ForEach(group.rows) { flow in
                    SidebarWorkflowRow(summary: flow, folder: group.folder)
                }
            }
        }
    }
}

// MARK: Model

extension RemoteModel {
    /// Whether Work's lists for the search are being read for the first time.
    var readsSearchedWork: Bool {
        PhoneSearchWork.kinds.contains { workLists[$0].readingAsk && workLists[$0].projectRows.isEmpty }
    }

    /// Work's issues, pull requests and releases, each read once, for the search's Work scope
    /// (#9243): a list read already, or failing, is left as it is.
    func readSearchedWork() async {
        guard hasWorkProject else { return }
        workLists.source = workSource
        let lists = workLists
        for kind in PhoneSearchWork.kinds {
            guard workLists === lists, hasWorkProject, !Task.isCancelled else { return }
            let list = lists[kind]
            guard list.all.isEmpty, list.problem == nil, !list.readingAsk,
                  !kind.fromForge || !forgeMachines.isEmpty else { continue }
            await list.load(model: self)
        }
    }
}
