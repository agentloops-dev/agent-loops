import AgentsKitCore
import SwiftUI

/// The project’s workflows in More on iPhone and a page of the sidebar on iPad.
struct RemoteWorkflowsList: View {
    @Environment(RemoteModel.self) private var model
    @State private var search = ""
    @State private var readID: UUID?
    @State private var readAt: Date?
    @State private var failed = false

    var body: some View {
        let folders = model.shownFolders
        list
        .remoteQuietRows()
        .phoneList()
        .remotePageTitle(PhoneTabs.Section.workflows.rawValue)
        .projectTitleMenu()
        .task(id: ReadScope(folders: folders.map(\.key), connected: model.isConnected,
                            reachable: model.reachableHosts.intersection(folders.map(\.host)))) {
            await refresh()
        }
        .refreshable { await refresh() }
        .shows([.workflows])
    }

    private var list: some View {
        let folders = model.shownFolders
        let projects = model.shownProject.map { key in
            folders.map {
                MainWindowWorkflows.Project(key: key, name: model.shownProjectName ?? $0.name,
                                            folder: $0.key, workflows: model.work.workflows(in: $0.key.folder))
            }
        } ?? []
        let query = search.trimmingCharacters(in: .whitespacesAndNewlines)
        let found = MainWindowWorkflows.rows(projects, filter: nil)
        let rows = found.filter { query.isEmpty || $0.name.localizedStandardContains(query)
            || $0.kind.localizedStandardContains(query) }
        let loading = readAt == nil && !failed
        return List {
            if failed { failure }
            if readID != nil, readAt != nil || !found.isEmpty { PageUpdating() }
            ForEach(rows) { row in
                PlaceLink(place: .page(.workflow(row.workflowID, in: row.folder))) {
                    RemoteItemRow(row.name, icon: "flowchart", detail: row.kind,
                                  state: (row.state, row.state == MainWindowWorkflows.on ? .ok : .quiet))
                }
            }
            if rows.isEmpty {
                if loading {
                    RemoteLoadingRows(count: 3).listRowInsets(EdgeInsets()).listRowBackground(Color.clear)
                } else if !found.isEmpty {
                    Text("No workflows match.").appText(.supporting).foregroundStyle(Paper.tertiary)
                        .listRowBackground(Color.clear)
                } else if !failed {
                    // A workflow is a file in the project's folder on a Mac: it is added there.
                    RemoteEmptyState(icon: "flowchart", title: "No workflows yet",
                                     sentence: "A workflow runs an agent on a schedule or when something happens, such as a pull request.")
                        .frame(minHeight: 320)
                        .listRowBackground(Color.clear)
                        .listRowSeparator(.hidden)
                }
            }
        }
        .searchable(text: $search, prompt: "Find workflows")
    }

    private var failure: some View {
        RemoteErrorBanner(title: "Could not read workflows",
                          sentence: readAt.map { "Last update \($0.formatted(.relative(presentation: .named)))." },
                          retry: retry)
            .listRowInsets(EdgeInsets())
            .listRowBackground(Color.clear)
    }

    private struct ReadScope: Equatable {
        let folders: [FolderKey]
        let connected: Bool
        let reachable: Set<MachineRef>
    }

    private func retry() {
        Task { await refresh() }
    }

    private func refresh() async {
        guard let project = model.shownProject else {
            if model.sessionsSnapshot == .ready { readAt = .now }
            return
        }
        let id = UUID()
        readID = id
        defer { if readID == id { readID = nil } }
        do {
            try await model.refreshWorkflows(in: project)
            guard readID == id else { return }
            readAt = .now
            failed = false
        } catch {
            guard !Task.isCancelled, readID == id else { return }
            failed = true
        }
    }
}
