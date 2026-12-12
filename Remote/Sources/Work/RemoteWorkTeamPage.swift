import AgentsKitCore
import SwiftUI

/// The project lists under Team. Each row keeps its own read state.
struct RemoteWorkTeamPage: View {
    @Environment(RemoteModel.self) private var model
    let row: WorkSectionList.Row

    var body: some View {
        if let project = model.shownWorkProject {
            TeamList(row: row, project: project).id(project.id)
                .navigationTitle(row.workTitle)
                .navigationBarTitleDisplayMode(.inline)
                .phoneList()
        }
    }
}

private struct TeamList: View {
    @Environment(RemoteModel.self) private var model
    let row: WorkSectionList.Row
    let project: WorkList.Project
    @State private var answer: WorkTeamAnswer?
    @State private var readAt: Date?
    @State private var reading = false
    @State private var failed = false
    @State private var refresh = 0

    var body: some View {
        List {
            if failed, model.isConnected {
                WorkUpdateFailedBanner(title: "Could not read \(row.workTitle.lowercased()) in \(project.name)",
                                       lines: [], read: readAt) {
                    Button(WorkLook.tryAgain) { refresh += 1 }
                }
                .listRowBackground(Color.clear)
            }
            if let answer {
                if answer.entries.isEmpty {
                    PageEmpty("No \(row.workTitle.lowercased())", icon: row.workIcon,
                              line: "There are no \(row.workTitle.lowercased()) in \(project.name).")
                        .listRowBackground(Color.clear)
                }
                ForEach(answer.entries) { entry in
                    if let url = entry.url {
                        Link(destination: url) { PhoneRow(title: entry.title, icon: row.workIcon) }
                    } else {
                        PhoneRow(title: entry.title, icon: row.workIcon)
                    }
                }
                if reading {
                    PageUpdating()
                } else if let readAt, !failed || !model.isConnected {
                    LastUpdateText(read: readAt)
                }
            } else if !failed, model.isConnected {
                PageFirstLoad(.rows, reading: "Reading \(row.workTitle.lowercased()) in \(project.name)…")
            }
        }
        .task(id: [refresh, model.isConnected ? 1 : 0]) { await load() }
        .refreshable { await load() }
    }

    private func load() async {
        guard model.isConnected, !reading else { return }
        reading = true
        defer { reading = false }
        let result = try? await model.readWorkTeam(row, project: project)
        guard !Task.isCancelled, model.shownWorkProject == project else { return }
        if let result {
            answer = result
            readAt = .now
        }
        failed = result == nil
    }
}

struct WorkTeamAnswer: Sendable {
    struct Entry: Identifiable, Sendable {
        let id: String
        let title: String
        let url: URL?
    }

    let entries: [Entry]
    let unread: Int
    let more: Bool

    var count: String { "\(entries.count)\(more ? "+" : "")" }
}
