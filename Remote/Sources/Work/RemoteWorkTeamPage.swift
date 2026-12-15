import AgentsKitCore
import SwiftUI

struct RemoteWorkTeamPage: View {
    @Environment(RemoteModel.self) private var model
    let row: WorkSectionList.Row

    var body: some View {
        if let project = model.shownWorkProject {
            TeamList(row: row, project: project).id(project)
                .navigationTitle(row.workTitle)
                .navigationBarTitleDisplayMode(.inline)
                .phoneList()
        }
    }
}

private struct TeamList: View {
    @Environment(RemoteModel.self) private var model
    @Environment(\.dynamicTypeSize) private var typeSize
    let row: WorkSectionList.Row
    let project: WorkList.Project
    @State private var readID: UUID?
    @State private var failed = false
    @State private var refresh = 0

    private var answer: WorkTeamAnswer? {
        model.workLists.project == project ? model.workTeamAnswers[row] : nil
    }

    var body: some View {
        List {
            if failed || answer?.problems.isEmpty == false {
                WorkUpdateFailedBanner(title: "Could not update \(row.workTitle.lowercased()) in \(project.name)",
                                       lines: answer?.problems ?? [], read: answer?.started) {
                    Button(WorkLook.tryAgain) { refresh += 1 }
                }
                .listRowBackground(Color.clear)
            }
            if let answer {
                if answer.entries.isEmpty, answer.problems.isEmpty, !failed {
                    PageEmpty("No \(row.workTitle.lowercased())", icon: row.workIcon,
                              line: "There are no \(row.workTitle.lowercased()) in \(project.name).")
                        .listRowBackground(Color.clear)
                }
                ForEach(answer.sections) { section in
                    Section(section.id) {
                        ForEach(section.entries) { entry in
                            entryRow(entry)
                        }
                    }
                }
                if readID != nil {
                    PageUpdating()
                } else if !failed, answer.problems.isEmpty {
                    LastUpdateText(read: answer.started)
                }
            } else if !failed, model.isConnected {
                PageFirstLoad(.rows, reading: "Reading \(row.workTitle.lowercased()) in \(project.name)…")
                    .listRowBackground(Color.clear)
            }
        }
        .task(id: Read(source: model.workSource, connected: model.isConnected, refresh: refresh)) { await load() }
        .refreshable { await load() }
    }

    @ViewBuilder
    private func entryRow(_ entry: WorkTeamEntry) -> some View {
        let wrapsDetail = typeSize.isAccessibilitySize || answer?.offline.contains(entry.machine) == true
        let label = PaperRow(entry.title, detail: wrapsDetail ? nil : entry.detail,
                             isUnread: entry.unread > 0, state: wrapsDetail ? entry.detail : nil,
                             titleLines: typeSize.isAccessibilitySize ? 3 : 1) {
            PaperRowIcon(icon: entry.icon, tint: nil)
        } trailing: {
            EmptyView()
        } footer: {
            if wrapsDetail {
                Text(entry.detail).appText(.fine).foregroundStyle(Paper.secondary)
                    .fixedSize(horizontal: false, vertical: true)
            }
        }
        if let url = entry.url {
            Link(destination: url) { label }
                .paperRowButton()
        } else if let ref = entry.doc {
            NavigationLink {
                RemoteWorkDoc(entry: entry, ref: ref, project: project.scope)
            } label: { label }
        } else {
            label
        }
    }

    private struct Read: Equatable {
        let source: String
        let connected: Bool
        let refresh: Int
    }

    private func load() async {
        guard model.isConnected else { return }
        let id = UUID()
        readID = id
        defer { if readID == id { readID = nil } }
        let result = try? await model.readWorkTeam(row, project: project)
        guard readID == id, !Task.isCancelled, model.shownWorkProject == project else { return }
        failed = result == nil
    }
}

private struct RemoteWorkDoc: View {
    @Environment(RemoteModel.self) private var model
    let entry: WorkTeamEntry
    let ref: String
    let project: String?
    @State private var pages: [DaemonAPI.DocsReading] = []
    @State private var requestLine = 1
    @State private var retry = 0
    @State private var failed = false

    var body: some View {
        ScrollView {
            VStack(alignment: .leading, spacing: Paper.Space.m) {
                if pages.isEmpty, !failed {
                    PageFirstLoad(.rows, reading: "Reading \(entry.title)…")
                }
                ForEach(pages, id: \.from) { page in
                    MarkdownText(markdown: page.text)
                }
                if failed {
                    WorkUpdateFailedBanner(title: "Could not read \(entry.title)", lines: [], read: nil) {
                        Button(WorkLook.tryAgain) { retry += 1 }
                    }
                } else if let next = pages.last?.next {
                    Button("Read More") { requestLine = next }
                        .buttonStyle(.paper)
                        .disabled(requestLine == next)
                }
            }
            .padding(Paper.Space.l)
            .frame(maxWidth: .infinity, alignment: .leading)
            .readableWidth()
        }
        .navigationTitle(entry.title)
        .navigationBarTitleDisplayMode(.inline)
        .paperGround()
        .task(id: [requestLine, retry]) {
            let host = entry.machine == model.controlHome ? .mac : entry.machine
            let page = try? await model.statusRead(DaemonAPI.Method.docsRead,
                                                   DaemonAPI.DocsReadRequest(ref: ref, from: requestLine),
                                                   project: project.map(ProjectWindowKey.project), on: host,
                                                   returning: DaemonAPI.DocsReading.self)
            guard !Task.isCancelled else { return }
            failed = page == nil
            if let page { pages.append(page) }
        }
    }
}
