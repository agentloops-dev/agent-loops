import AgentsKitCore
import SwiftUI

/// The project choices read from the control plane for a new machine or a warm pool.
struct MachineProjectList {
    let projects: [DaemonAPI.Project]
    let readAt: Date
    /// The projects the person last started a session in, newest first (#8554); none when unknown.
    var recent: [String] = []

    static let recentCount = 3

    /// The ids of the projects whose folders hold the newest sessions, newest first, at most `recentCount`.
    /// Only projects that can be pulled count. No new record: the sessions the window already holds say it.
    static func recentIDs(projects: [DaemonAPI.Project], sessions: [(folder: URL, createdAt: Date)]) -> [String] {
        var byFolder: [String: String] = [:]
        for project in projects where project.repository.flatMap({ GitRemote($0.url) }) != nil {
            for folder in project.folders { byFolder[Folder.standardize(folder.folder).path] = project.id }
        }
        var newest: [String: Date] = [:]
        for session in sessions {
            guard let id = byFolder[Folder.standardize(session.folder).path] else { continue }
            if newest[id].map({ session.createdAt > $0 }) ?? true { newest[id] = session.createdAt }
        }
        return newest.sorted { $0.value > $1.value }.prefix(recentCount).map(\.key)
    }
}

struct MachineProjectsSection: View {
    let list: Result<MachineProjectList, NewMachineRefusal>?
    @Binding var selection: Set<String>
    var reading = false
    var pool: DaemonAPI.WarmPool?
    var restoredSelection: Set<String> = []
    let note: String
    var allowsSearch = false

    @State private var query = ""
    @State private var page = 0
    private static let pageSize = 8

    var body: some View {
        Section {
            switch list {
            case .success(let list):
                LastUpdateText(read: list.readAt)
                if reading {
                    Text("Reading projects…").appText(.fine).foregroundStyle(.secondary)
                }
                if let pool {
                    let saved = pool.projects ?? []
                    ForEach(saved, id: \.self) { id in
                        Text(list.projects.first { $0.id == id }?.name ?? id)
                    }
                    if !list.projects.contains(where: { saved.contains($0.id) && $0.repository.flatMap { GitRemote($0.url) } != nil }) {
                        Text("Save a project with a Git address on this warm pool.")
                            .appText(.fine).foregroundStyle(.secondary)
                    }
                } else {
                    projectRows(list)
                }
            case .failure(let refusal):
                Text(refusal.message).appText(.fine).tinted(.failure)
            case nil:
                Text("Reading projects…").appText(.fine).foregroundStyle(.secondary)
            }
        } header: {
            Text("Projects to pull")
        } footer: {
            Text(pool == nil ? note : "The machine pulls the projects saved on the warm pool.")
                .appText(.fine).foregroundStyle(.secondary)
        }
    }

    @ViewBuilder
    private func projectRows(_ list: MachineProjectList) -> some View {
        let projects = list.projects
        let term = query.trimmingCharacters(in: .whitespacesAndNewlines)
        let recent = allowsSearch ? list.recent.prefix(MachineProjectList.recentCount).compactMap { id in projects.first { $0.id == id } } : []
        let recentIDs = Set(recent.map(\.id))
        let others = projects.filter { !recentIDs.contains($0.id) }
        // With search, the recent ones are the choice and the rest wait for a term (#8554).
        let matches = term.isEmpty ? (allowsSearch && !recent.isEmpty ? [] : others)
            : others.filter { $0.name.localizedStandardContains(term) }
        let lastPage = max(0, (matches.count - 1) / Self.pageSize)
        let currentPage = min(page, lastPage)
        let start = allowsSearch ? currentPage * Self.pageSize : 0
        let end = allowsSearch ? min(start + Self.pageSize, matches.count) : matches.count
        let keyboardProject = keyboardChoice(in: term.isEmpty ? [] : projects.filter { $0.name.localizedStandardContains(term) }, term: term)
        if !projects.contains(where: { $0.repository.flatMap { GitRemote($0.url) } != nil }) {
            Text("Add a project with a Git address in Projects.").foregroundStyle(.secondary)
        } else if allowsSearch {
            if !recent.isEmpty {
                Text("Recently used").appText(.fine).foregroundStyle(.secondary)
                ForEach(recent) { projectRow($0) }
            }
            TextField("Find projects", text: $query, prompt: Text("Project name"))
                .accessibilityLabel("Find projects")
                .onChange(of: query) { page = 0 }
                .onSubmit {
                    guard let keyboardProject else { return }
                    selection.formSymmetricDifference([keyboardProject])
                }
            Text("\(selection.count) selected").appText(.fine).foregroundStyle(.secondary)
            if keyboardProject != nil {
                Text("Press Return to select or clear this project.").appText(.fine).foregroundStyle(.secondary)
            } else if matches.isEmpty, !term.isEmpty, !projects.contains(where: { $0.name.localizedStandardContains(term) }) {
                Text("No matching projects.").foregroundStyle(.secondary)
            }
        }
        if allowsSearch, lastPage > 0 {
            HStack {
                Button("Previous projects") { page = currentPage - 1 }
                    .buttonStyle(.paper)
                    .disabled(currentPage == 0)
                Text("\(start + 1)–\(end) of \(matches.count)")
                    .appText(.fine).foregroundStyle(.secondary)
                Button("Next projects") { page = currentPage + 1 }
                    .buttonStyle(.paper)
                    .disabled(currentPage == lastPage)
            }
        }
        ForEach(matches[start..<end]) { project in
            projectRow(project)
        }
    }

    private func keyboardChoice(in matches: [DaemonAPI.Project], term: String) -> String? {
        guard allowsSearch, pool == nil, !term.isEmpty, matches.count == 1, let project = matches.first,
              let url = project.repository?.url, GitRemote(url) != nil else { return nil }
        return project.id
    }

    private func projectRow(_ project: DaemonAPI.Project) -> some View {
        let remote = project.repository.flatMap { GitRemote($0.url) }
        let putBack = remote == nil && restoredSelection.contains(project.id)
        return VStack(alignment: .leading, spacing: 2) {
            Toggle(project.name, isOn: Binding(
                get: { selection.contains(project.id) },
                set: { on in
                    if on { selection.insert(project.id) } else { selection.remove(project.id) }
                }
            ))
            #if os(macOS)
            .toggleStyle(.checkbox)
            #endif
            .disabled((remote == nil && !selection.contains(project.id)))
            Text(repositoryLine(project, remote: remote, putBack: putBack))
                .appText(.fine)
                .foregroundStyle((putBack ? StateTint.failure : .none).style(or: .secondary))
                #if os(macOS)
                .padding(.leading, 20)
                #endif
        }
        .accessibilityElement(children: .combine)
    }

    private func repositoryLine(_ project: DaemonAPI.Project, remote: GitRemote?, putBack: Bool) -> String {
        guard let repository = project.repository, let remote else {
            return "\(project.name) has no Git URL." + (putBack ? " The choice was put back." : "")
        }
        let path = remote.path.hasSuffix(".git") ? String(remote.path.dropLast(4)) : remote.path
        return "\(remote.host)/\(path) · \(repository.branch)"
    }
}
