import AgentsKitCore
import SwiftUI

/// The project choices read from the control plane for a new machine or a warm pool.
struct MachineProjectList {
    let projects: [DaemonAPI.Project]
    let readAt: Date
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
                    projectRows(list.projects)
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
    private func projectRows(_ projects: [DaemonAPI.Project]) -> some View {
        let term = query.trimmingCharacters(in: .whitespacesAndNewlines)
        let matches = term.isEmpty ? projects : projects.filter { $0.name.localizedStandardContains(term) }
        let lastPage = max(0, (matches.count - 1) / Self.pageSize)
        let currentPage = min(page, lastPage)
        let start = allowsSearch ? currentPage * Self.pageSize : 0
        let end = allowsSearch ? min(start + Self.pageSize, matches.count) : matches.count
        let keyboardProject = keyboardChoice(in: matches, term: term)
        if !projects.contains(where: { $0.repository.flatMap { GitRemote($0.url) } != nil }) {
            Text("Add a project with a Git address in Projects.").foregroundStyle(.secondary)
        } else if allowsSearch {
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
            } else if matches.isEmpty {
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
