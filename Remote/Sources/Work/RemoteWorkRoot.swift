import AgentsKitCore
import SwiftUI

/// The same Work list opens pages in the phone stack or in the iPad detail column.
struct RemoteWorkRoot: View {
    @Environment(RemoteModel.self) private var model
    @Environment(\.onRail) private var onRail
    let open: (SidebarItem) -> Void

    var body: some View {
        Group {
            if let project = model.shownWorkProject {
                RemoteWorkIndex(project: project, selected: onRail ? model.sidebarItem : nil, open: open)
                    .id(project.id)
            } else {
                PageEmpty("Choose a project", icon: "folder", line: "Work shows one project at a time.")
            }
        }
        .phoneRoot(PhoneTabs.Tab.work.title)
    }
}

private struct RemoteWorkIndex: View {
    @Environment(RemoteModel.self) private var model
    @Environment(\.dynamicTypeSize) private var typeSize
    let project: WorkList.Project
    let selected: SidebarItem?
    let open: (SidebarItem) -> Void
    @State private var values: [WorkSectionList.Row: String] = [:]
    @State private var failed: Set<WorkSectionList.Row> = []
    @State private var readAt: Date?
    @State private var readID: UUID?
    private var reading: Bool { readID != nil }
    @State private var refresh = 0

    var body: some View {
        List {
            if !failed.isEmpty, model.isConnected {
                let pages = PhoneTabs.workRows.filter(failed.contains).map(\.workTitle).formatted(.list(type: .and))
                WorkUpdateFailedBanner(title: "Could not read work in \(project.name)",
                                       lines: [pages], read: readAt) {
                    Button(WorkLook.tryAgain) { refresh += 1 }
                }
                .listRowBackground(Color.clear)
            }
            if reading, readAt == nil {
                PageFirstLoad(.rows, reading: "Reading work in \(project.name)…")
                    .listRowBackground(Color.clear)
            } else {
                ForEach(WorkSectionList.Group.allCases, id: \.self) { group in
                    Section(group.rawValue) {
                        ForEach(WorkSectionList.rows(group), id: \.self) { row in
                            let deploys = row == .list(.deploy) && model.hasWorkProject ? model.workLists.deploys : nil
                            let value = row == .list(.deploy) ? deploys?.indexValue : values[row]
                            let tint = (deploys?.failedCount ?? 0) > 0 ? StateTint.failure.color : nil
                            Button { open(row.item) } label: {
                                PaperRow(row.workTitle, detail: typeSize.isAccessibilitySize ? value : nil,
                                         icon: row.workIcon, tint: tint,
                                         time: typeSize.isAccessibilitySize ? nil : value)
                                    .paperRowSelected(selected == row.item)
                            }
                            .paperRowButton()
                            .listRowInsets(EdgeInsets(top: 0, leading: Paper.Space.s, bottom: 0, trailing: Paper.Space.s))
                            .accessibilityAddTraits(selected == row.item ? .isSelected : [])
                        }
                    }
                }
            }
            if reading, readAt != nil {
                PageUpdating()
            } else if let readAt, failed.isEmpty || !model.isConnected {
                LastUpdateText(read: readAt)
            }
        }
        .task(id: Read(project: project, source: model.workSource, connected: model.isConnected, refresh: refresh)) {
            await load(force: refresh > 0)
        }
        .refreshable { await load(force: true) }
        // A grey icon and the title, no count (#9838).
        .remoteQuietRows()
    }

    private struct Read: Equatable {
        let project: WorkList.Project
        let source: String
        let connected: Bool
        let refresh: Int
    }

    private func load(force: Bool = false) async {
        guard model.isConnected, model.shownWorkProject == project else { return }
        model.syncWorkProject()
        let lists = model.workLists
        lists.source = model.workSource
        let id = UUID()
        readID = id
        defer { if readID == id { readID = nil } }
        var failures: Set<WorkSectionList.Row> = []
        var succeeded = false
        await withTaskGroup(of: (WorkSectionList.Row, String?).self) { group in
            for row in PhoneTabs.workRows where row != .list(.release) {
                group.addTask { [model, project, lists, force, row] in
                    let result = try? await model.workRootValue(row, project: project, lists: lists, force: force)
                    return (row, result)
                }
            }
            for await (row, value) in group {
                guard readID == id, !Task.isCancelled, model.shownWorkProject == project else {
                    group.cancelAll()
                    return
                }
                if let value {
                    values[row] = value
                    succeeded = true
                } else {
                    failures.insert(row)
                }
            }
        }
        guard readID == id, !Task.isCancelled, model.shownWorkProject == project else { return }
        // Releases use the repos found by the two forge reads.
        if let release = try? await model.workRootValue(.list(.release), project: project, lists: lists, force: force) {
            guard readID == id, !Task.isCancelled, model.shownWorkProject == project else { return }
            values[.list(.release)] = release
            succeeded = true
        } else {
            failures.insert(.list(.release))
        }
        guard readID == id, !Task.isCancelled, model.shownWorkProject == project else { return }
        failed = failures
        if succeeded, failures.isEmpty || readAt == nil { readAt = .now }
    }
}

extension WorkSectionList.Row {
    var workTitle: String {
        switch self {
        case .list(.next): "Next"
        case .list(let kind): kind.title
        case .messages: "Messages"
        case .docs: "Docs"
        }
    }

    var workIcon: String {
        switch self {
        case .list(let kind): kind.sidebarIcon
        case .messages: "message-circle"
        case .docs: "book-open"
        }
    }
}
