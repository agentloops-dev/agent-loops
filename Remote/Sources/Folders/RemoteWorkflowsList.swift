import AgentsKitCore
import SwiftUI

/// The project’s workflows in More on iPhone and beside the rail on iPad.
struct RemoteWorkflowsList: View {
    @Environment(RemoteModel.self) private var model
    @Environment(\.onRail) private var onRail
    @Environment(\.dynamicTypeSize) private var typeSize
    /// Quiet rows (#9838, flag `dot-rows`): the name and its dot; the time is in the long press.
    @Environment(\.paperRowDots) private var dotRows
    @State private var search = ""
    @State private var readID: UUID?
    @State private var readAt: Date?
    @State private var failed = false

    private var icon: String { PhoneTabs.icon(of: .workflows) }

    var body: some View {
        let folders = model.shownFolders
        Group {
            if onRail {
                list.searchable(text: $search, prompt: "Search in Workflows")
            } else {
                list
            }
        }
        .remoteQuietRows()
        .phoneList()
        .navigationTitle(PhoneTabs.Section.workflows.rawValue)
        .navigationBarTitleDisplayMode(onRail ? .large : .inline)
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
        let query = search.trimmingCharacters(in: .whitespacesAndNewlines)
        let groups = WorkflowsSectionList.groups(folders.map { ($0.key, $0.name) }) {
            let rows = model.work.workflows(in: $0.folder)
            return query.isEmpty ? rows : rows.filter { $0.workflow.name.localizedStandardContains(query) }
        }

        return List {
            if failed { failure }
            if groups.isEmpty {
                if readAt == nil, !failed {
                    PageFirstLoad(.rows, reading: "Reading workflows…")
                        .listRowBackground(Color.clear)
                } else if readAt != nil {
                    if query.isEmpty {
                        PageEmpty("No workflows", icon: icon, line: "This project has no active workflows.")
                            .listRowBackground(Color.clear)
                    } else {
                        PageEmpty("No matches", icon: "magnifyingglass",
                                  line: "Try a different workflow name.")
                            .listRowBackground(Color.clear)
                    }
                }
            }
            ForEach(groups, id: \.folder) { group in
                Section(group.title) {
                    ForEach(group.rows) { workflow in
                        PlaceLink(place: .page(.workflow(workflow.id, in: group.folder))) {
                            row(workflow, in: group.folder)
                        }
                    }
                }
            }
            if readID != nil, readAt != nil || !groups.isEmpty {
                PageUpdating().listRowBackground(Color.clear)
            }
        }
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

    private func row(_ summary: WorkflowSummary, in folder: FolderKey) -> some View {
        let workflow = summary.workflow
        let trigger = workflow.problem?.message ?? workflow.triggers.first?.summary ?? Workflow.byHandSummary
        let last = model.work.workflowRuns(workflow.workflowID, in: folder.folder).first
        let outcome = last?.report?.outcome.heading ?? last?.endedReason?.summary ?? summary.lastOutcome?.summary
        let dot = RowDot.workflow(summary)
        let state = summary.isArchived ? "Archived" : dot.words
        let detail = (summary.isEnabled || dotRows) ? [trigger, outcome].compactMap { $0 }.joined(separator: " · ") : "Off"
        let time = (summary.nextFireAt ?? summary.lastFiredAt)?.formatted(date: .omitted, time: .shortened) ?? "–"
        let marks = workflow.isMuted ? [PaperRowMark(icon: MuteWords.symbol, name: MuteWords.muted)] : []
        return PaperRow(workflow.name, detail: detail, marks: marks, size: typeSize.isAccessibilitySize ? .reading : .list,
                        state: dotRows ? state : nil, trailingWords: time, titleLines: typeSize.isAccessibilitySize ? 3 : 1,
                        dot: dot) {
            WorkflowMark(summary: summary)
        } trailing: {
            if !dotRows { PaperRowTime(text: time) }
        } footer: {
            EmptyView()
        }
        .help(dotRows ? "\(state)\n\(summary.rowHelp)" : summary.rowHelp)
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
