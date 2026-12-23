import AgentsKitCore
import SwiftUI

/// The project’s workflows in More on iPhone and a page of the sidebar on iPad.
struct RemoteWorkflowsList: View {
    @Environment(RemoteModel.self) private var model
    /// Drawn as a page of the iPad's sidebar (#10256): a large title and a search field.
    @Environment(\.inPadPage) private var inPadPage
    @Environment(\.dynamicTypeSize) private var typeSize
    /// Quiet rows (#9838): the name and its dot; the time is in the long press.
    @Environment(\.paperRowDots) private var dotRows
    @State private var search = ""
    @State private var readID: UUID?
    @State private var readAt: Date?
    @State private var failed = false

    private var icon: String { PhoneTabs.icon(of: .workflows) }

    var body: some View {
        let folders = model.shownFolders
        list
        .remoteQuietRows()
        .phoneList()
        .navigationTitle(PhoneTabs.Section.workflows.rawValue)
        .navigationBarTitleDisplayMode(inPadPage ? .large : .inline)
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
        let found = MainWindowWorkflows.rows(projects, filter: nil)
        let byID = Dictionary(found.map { ($0.id, $0) }, uniquingKeysWith: { first, _ in first })
        let rows = found.map { PaperListPageRow(id: $0.id, name: $0.name, kind: $0.kind, state: $0.state, projects: []) }
        let name = model.shownProjectName
        return PaperListPage(
            findPrompt: "Find workflows", addTitle: "New Workflow…",
            emptyMessage: readAt == nil && !failed ? "Reading workflows…"
                : name.map { LocalizedStringKey("No workflows in \($0).") } ?? "No workflows.",
            noMatchesMessage: name.map { LocalizedStringKey("No workflows match in \($0).") } ?? "No workflows match.",
            rows: rows, find: $search,
            link: { id, label in
                if let row = byID[id] {
                    PlaceLink(place: .page(.workflow(row.workflowID, in: row.folder))) { label }
                }
            },
            top: {
                if failed { failure }
                if readID != nil, readAt != nil || !rows.isEmpty { PageUpdating() }
            },
            // A workflow is a file in the project's folder on a Mac: it is added there.
            add: nil)
    }

    private var failure: some View {
        Group {
            if let readAt {
                ChartReadFailureBanner(read: readAt, message: "Could not read workflows", retry: retry)
            } else {
                PaneBanner(tone: .failure, "Could not read workflows.") {
                    Button("Try Again", action: retry)
                }
            }
        }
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
