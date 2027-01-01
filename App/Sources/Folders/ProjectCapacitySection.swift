import AgentsKitCore
import SwiftUI

/// Project Settings ▸ Policy ▸ Session capacity (#7938, wireframes of #7934, "Project
/// settings"; under the policy's Work at once since #8907): the project's counts and the
/// requests waiting for capacity. Nothing limits how many sessions there are (#10769). The policy pane's section header gives its title.
struct ProjectCapacitySection: View {
    @Environment(AppModel.self) private var model
    let summary: DaemonAPI.FolderSummary

    @State private var admission: DaemonAPI.ProjectAdmissionSummary?
    @State private var starts: [DaemonAPI.ProjectPendingStart] = []
    @State private var moreStarts = false
    @State private var read: Date?
    @State private var unsupported = false
    @State private var saving = false
    @State private var problem: String?
    @State private var cancelling: Set<UUID> = []

    private var key: FolderKey { summary.key }
    private var offline: Bool { model.hosts.isOffline(summary.host) }
    private var turns: [Agent] { model.pendingTurns(of: summary) }

    var body: some View {
        VStack(alignment: .leading, spacing: 12) {
            if let read { LastUpdateText(read: read) }
            if unsupported {
                settingsNote("This machine's host is too old to say the project's session limits. Update it.")
            } else {
                limits
                Divider()
                queue
            }
        }
        .task(id: key) { await load() }
        // While the project prepares (every machine reports its sessions, then the limits
        // apply), read again every 5 s, as long as the pane is open and no longer than 2 min.
        .task(id: admission?.preparing == true && admission?.active != true) {
            guard admission?.preparing == true, admission?.active != true else { return }
            for _ in 0..<24 {
                try? await Task.sleep(for: .seconds(5))
                guard !Task.isCancelled else { return }
                await load()
                if admission?.active == true { return }
            }
        }
        // A session that starts, ends a turn, is admitted or archived moves the counts: read
        // again when a project session's state changes, from the list the window holds, with
        // no timer. Two calls a change (the summary and the first page of starts).
        .onChange(of: model.projectStates(of: summary)) { _, _ in Task { await load() } }
    }

    // MARK: Counts

    @ViewBuilder
    private var limits: some View {
        if let admission {
            if !admission.available {
                Label(ProjectCapacityWords.unavailable, icon: "exclamationmark.triangle")
                    .foregroundStyle(StateTint.warning.style(or: .primary))
            } else if !admission.active {
                settingsNote(admission.preparing ? ProjectCapacityWords.preparing : ProjectCapacityWords.notActive)
                if !admission.preparing {
                    Button(ProjectCapacityWords.turnOn) { Task { await turnOn() } }
                        .buttonStyle(.paper)
                        .disabled(saving || offline)
                }
            } else {
                settingsRow(ProjectCapacityWords.sessions) {
                    Text(ProjectCapacityWords.counts(admission)).monospacedDigit()
                }
            }
            settingsNote(ProjectCapacityWords.sessionsNote)
            SheetNote(tone: saving ? .neutral : .failure,
                      text: saving ? "Saving…" : problem,
                      reservesSpace: false)
        } else if let problem {
            SheetNote(text: problem, reservesSpace: false)
        } else {
            ProgressView().controlSize(.small)
        }
    }

    // MARK: Queue

    @ViewBuilder
    private var queue: some View {
        if starts.isEmpty && turns.isEmpty {
            Text(ProjectCapacityWords.noQueue).foregroundStyle(.secondary)
        }
        if !starts.isEmpty {
            VStack(alignment: .leading, spacing: 4) {
                SelectGroupHeading(title: ProjectCapacityWords.startsHeading(starts.count))
                settingsNote(ProjectCapacityWords.pendingStartsNote)
                ForEach(starts) { start in
                    queueRow(title: start.title ?? "New session",
                             line: ProjectCapacityWords.row(machine: machineName(start), wait: start.wait)) {
                        Button(ProjectCapacityWords.cancelStart) { Task { await cancel(start) } }
                            .buttonStyle(.paper)
                            .disabled(cancelling.contains(start.id) || offline)
                    }
                }
                if moreStarts {
                    settingsNote("More pending starts wait after these.")
                }
            }
        }
        if !turns.isEmpty {
            VStack(alignment: .leading, spacing: 4) {
                SelectGroupHeading(title: ProjectCapacityWords.turnsHeading(turns.count))
                settingsNote(ProjectCapacityWords.pendingTurnsNote)
                ForEach(turns) { agent in
                    queueRow(title: SessionParents.title(agent),
                             line: ProjectCapacityWords.row(machine: model.hosts.label(agent.host),
                                                            wait: agent.capacityWait ?? "")) {
                        Button(HelperLimit.startNowLabel) { Task { await model.startNow(agent.id) } }
                            .buttonStyle(.paper)
                            .disabled(!model.canStartNow(agent))
                            .help(HelperLimit.startNowHelp)
                    }
                }
                settingsNote(ProjectCapacityWords.startNowNote)
            }
        }
    }

    private func queueRow(title: String, line: String, @ViewBuilder action: () -> some View) -> some View {
        HStack(alignment: .firstTextBaseline, spacing: 10) {
            VStack(alignment: .leading, spacing: 2) {
                Text(title).fontWeight(.medium).lineLimit(1)
                Text(line).appText(.fine).foregroundStyle(.secondary)
            }
            Spacer(minLength: 8)
            action()
        }
        .padding(.vertical, 4)
    }

    /// The machine a start waits on: the folder's own machine names its starts with their
    /// titles (the project record keeps only a pseudonymous host id, #7937).
    private func machineName(_ start: DaemonAPI.ProjectPendingStart) -> String {
        start.title != nil ? model.hosts.label(summary.host) : "Another machine"
    }

    // MARK: Reads and writes

    private func load() async {
        do {
            guard let answer = try await model.projectAdmission(key) else {
                unsupported = true
                return
            }
            admission = answer
            read = answer.readAt
            problem = nil
            guard answer.available else { return }
            let page = try await model.projectPendingStarts(key)
            starts = page.starts
            moreStarts = page.after != nil
        } catch {
            problem = model.describe(error)
        }
    }

    /// Asks the project to count its sessions across its machines: it starts once every
    /// machine has reported.
    private func turnOn() async {
        saving = true
        problem = nil
        do {
            let answer = try await model.configureProjectAdmission(key, limits: nil)
            admission = answer
            read = answer.readAt
        } catch {
            problem = "Could not turn it on. \(model.describe(error))"
        }
        saving = false
    }

    private func cancel(_ start: DaemonAPI.ProjectPendingStart) async {
        cancelling.insert(start.id)
        defer { cancelling.remove(start.id) }
        // At once on screen; back with the reason when the host refuses.
        let before = starts
        starts.removeAll { $0.id == start.id }
        do {
            try await model.cancelProjectPendingStart(key, id: start.id)
        } catch {
            starts = before
            problem = "Could not cancel the start. \(model.describe(error))"
        }
    }
}
