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

    var body: some View {
        Section {
            switch list {
            case .success(let list):
                LastUpdateText(read: list.readAt)
                if reading {
                    Text("Reading projects…").appText(.fine).foregroundStyle(.secondary)
                }
                if list.projects.isEmpty {
                    Text("No projects.").foregroundStyle(.secondary)
                }
                ForEach(list.projects) { project in
                    let remote = project.repository.flatMap { GitRemote($0.url) }
                    let putBack = remote == nil && restoredSelection.contains(project.id)
                    VStack(alignment: .leading, spacing: 2) {
                        Toggle(project.name, isOn: Binding(
                            get: { pool.map { $0.projects?.contains(project.id) == true } ?? selection.contains(project.id) },
                            set: { on in
                                if on { selection.insert(project.id) } else { selection.remove(project.id) }
                            }
                        ))
                        #if os(macOS)
                        .toggleStyle(.checkbox)
                        #endif
                        .disabled((remote == nil && !selection.contains(project.id)) || pool != nil)
                        Text(repositoryLine(project, remote: remote, putBack: putBack))
                            .appText(.fine)
                            .foregroundStyle((putBack ? StateTint.failure : .none).style(or: .secondary))
                            #if os(macOS)
                            .padding(.leading, 20)
                            #endif
                    }
                    .accessibilityElement(children: .combine)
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

    private func repositoryLine(_ project: DaemonAPI.Project, remote: GitRemote?, putBack: Bool) -> String {
        guard let repository = project.repository, let remote else {
            return "\(project.name) has no Git URL." + (putBack ? " The choice was put back." : "")
        }
        let path = remote.path.hasSuffix(".git") ? String(remote.path.dropLast(4)) : remote.path
        return "\(remote.host)/\(path) · \(repository.branch)"
    }
}
