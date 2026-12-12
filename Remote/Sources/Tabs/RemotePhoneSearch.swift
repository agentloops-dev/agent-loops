import AgentsKitCore
import SwiftUI

/// The search tab (#9243, gate #9124): it searches only the project in view, in the scope its
/// scope bar picks (Sessions, Work, Workflows), as the Mac's rail searches its sections (#8739).
/// Sessions lists the live matches, then the archived ones with an Archived mark (#9132): there is
/// no Archived page, and an archived session opens read-only with Unarchive. A press opens what it
/// is: a session in the Sessions tab, a workflow in More, an issue or a pull request in Work.
struct RemotePhoneSearch: View {
    @Environment(RemoteModel.self) private var model
    let open: (SidebarItem) -> Void
    @SceneStorage("remote.searchScope") private var scope = SectionRail.Section.sessions
    /// The field's words once typing pauses (#176).
    @State private var searched = ""
    /// The hosts are still answering the words `searched`: the first load.
    @State private var asking = false

    var body: some View {
        let project = model.shownProjectName ?? "this project"
        List(selection: Binding<SidebarItem?>(get: { nil }, set: { if let item = $0 { open(item) } })) {
            if !searched.isEmpty {
                switch scope {
                case .work: PhoneSearchWork(words: searched)
                case .workflows: PhoneSearchWorkflows(words: searched)
                default: PhoneSearchSessions(words: searched, asking: asking)
                }
                if let offline = offlineLine {
                    // A machine that did not answer: what it holds was not searched (#8739).
                    Text(offline)
                        .appText(.fine)
                        .foregroundStyle(Paper.tertiary)
                        .listRowBackground(Color.clear)
                }
            }
        }
        .overlay {
            if searched.isEmpty {
                ContentUnavailableView(SectionSearch.prompt(scope), icon: "magnifyingglass",
                                       description: Text(SectionSearch.phonePrompt(scope, project: project)))
            } else if !asking, nothingFound {
                ContentUnavailableView(SectionSearch.phoneNoMatchTitle(scope, searched), icon: "magnifyingglass",
                                       description: Text(SectionSearch.phoneLookedIn(scope, project: project)))
            }
        }
        .environment(\.sidebarPick, nil)
        .phoneRoot(PhoneTabs.Tab.search.title)
        .searchable(text: Bindable(model).sidebarSearch, prompt: SectionSearch.prompt(scope))
        .searchScopes($scope) {
            ForEach(SectionSearch.phoneScopes, id: \.self) { scope in
                Text(scope.rawValue).tag(scope)
            }
        }
        .task(id: model.sidebarSearch) {
            let words = SectionSearch.words(model.sidebarSearch)
            if !words.isEmpty { try? await Task.sleep(for: .milliseconds(150)) }
            guard !Task.isCancelled else { return }
            searched = words
            asking = !words.isEmpty
            await model.searchSessions(words)
            if !Task.isCancelled { asking = false }
        }
        // Work searches the lists it has read: the first time, read them.
        .task(id: scope == .work ? model.workLists.project : nil) {
            if scope == .work { await model.readSearchedWork() }
        }
        // The project changes: its search is asked again.
        .onChange(of: model.shownProject) {
            Task { await model.searchSessions(searched) }
        }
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
