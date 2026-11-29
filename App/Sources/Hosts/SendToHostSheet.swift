import AgentsKitCore
import SwiftUI

extension AppModel {
    /// The reachable servers from which this Mac can bring a folder back.
    var bringBackSources: [MachineRef] {
        hosts.servers.filter { $0 != .mac && !isOnThisMac($0) && !hostUnreachable($0) && !hosts.settingUp($0) }
    }

    /// What the host has at `destination`.
    func receiveState(at destination: String, on host: MachineRef) async throws -> DaemonAPI.ReceiveState {
        try await client(for: host).call(DaemonAPI.Method.foldersReceiveState,
                                         DaemonAPI.ReceiveStateRequest(folder: destination),
                                         returning: DaemonAPI.ReceiveState.self)
    }

    /// What Bring Back shows of the repository at `folder`.
    func sendFacts(_ folder: URL, on from: MachineRef) async throws -> DaemonAPI.SendFacts {
        try await client(for: from).call(DaemonAPI.Method.foldersSendFacts, DaemonAPI.SendFactsRequest(folder: folder),
                                         returning: DaemonAPI.SendFacts.self)
    }

    /// The sends to `host`, for its page.
    func sends(to host: MachineRef) -> [FolderSend] {
        sends.filter { $0.state.send.machine == host.rawValue }
    }

    /// Takes a send that stopped off its machine's page.
    func putAwaySend(_ send: FolderSend) {
        sends.removeAll { $0.id == send.id }
    }

    /// A `send/changed`: the row goes a part further, shows why it stopped, or, once the
    /// folder is there, gives way to that folder.
    func sendChanged(_ change: DaemonAPI.SendNotification) {
        let i = sends.firstIndex { $0.id == change.send.id }
        if change.finished, change.problem == nil {
            if let i { sends.remove(at: i) }
            if var summary = change.received {
                summary.host = MachineRef(rawValue: change.send.machine)
                upsert(summary)
            }
            return
        }
        if let i {
            sends[i].state = change
        } else {
            sends.append(FolderSend(state: change))
        }
    }

    /// The sends this Mac's host is making, for a window that connects mid-send. Those
    /// that stopped stay, until they are sent again or put away.
    func refreshSends() async {
        guard let running = try? await client(for: .mac).call(DaemonAPI.Method.foldersSends,
                                                   returning: [DaemonAPI.SendNotification].self) else { return }
        let runningIDs = Set(running.map { $0.send.id })
        sends = sends.filter { $0.state.problem != nil && !runningIDs.contains($0.id) }
            + running.map { FolderSend(state: $0) }
    }
}

/// A send started from the command line, shown on its machine’s page.
struct FolderSend: Identifiable, Hashable {
    var state: DaemonAPI.SendNotification
    var id: UUID { state.send.id }
}

/// A machine page's Sending section: the projects on their way to the machine, and those that
/// stopped. No section when there are none. It shows nowhere else.
struct MachineSendsSection: View {
    @Environment(AppModel.self) private var model
    let host: MachineRef

    var body: some View {
        let sends = model.sends(to: host)
        if !sends.isEmpty {
            Section("Sending") {
                ForEach(sends) { SendingRow(send: $0) }
            }
        }
    }
}

/// A send under way (#4613), as a clone's row is (027): the folder, and how far it is on its
/// way to the machine. A send that stopped says why, with Retry, and × to put it away.
struct SendingRow: View {
    @Environment(AppModel.self) private var model
    let send: FolderSend

    private var name: String { send.state.send.folder.lastPathComponent }
    private var machine: String { send.state.send.machineName }

    private var line: String {
        let s = send.state
        guard s.total >= 1_000_000 else { return "Sending…" }
        return "Sending: \(s.sent.formatted(.byteCount(style: .file))) of \(s.total.formatted(.byteCount(style: .file)))…"
    }

    var body: some View {
        if let problem = send.state.problem {
            HStack(alignment: .top, spacing: 8) {
                VStack(alignment: .leading, spacing: 1) {
                    Text(name)
                        .lineLimit(1)
                        .foregroundStyle(.secondary)
                    SheetNote(text: problem, reservesSpace: false)
                        .help(problem)
                }
                Spacer(minLength: 4)
                Button { model.putAwaySend(send) } label: { Image(icon: "xmark") }
                    .buttonStyle(.plain)
                    .foregroundStyle(.secondary)
                    .help("Put away")
                    .accessibilityLabel("Put away")
            }
        } else {
            HStack(spacing: 8) {
                VStack(alignment: .leading, spacing: 1) {
                    Text(name)
                        .lineLimit(1)
                        .foregroundStyle(.secondary)
                    Text(line)
                        .appText(.fine)
                        .foregroundStyle(.secondary)
                }
                Spacer(minLength: 4)
                ProgressView().controlSize(.small)
            }
            .help("\(send.state.send.destination) on \(machine)")
            .accessibilityElement(children: .combine)
            .accessibilityLabel("Sending \(name) to \(send.state.send.destination) on \(machine)")
        }
    }
}
