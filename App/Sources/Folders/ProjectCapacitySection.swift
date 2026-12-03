import AgentsKitCore
import SwiftUI

/// Project Settings ▸ Work at Once ▸ Session capacity (#7938, wireframes of #7934, "Project
/// settings"): the project's working and total limits with what uses them, the limits to
/// change, and the queue: pending starts (no session yet) apart from pending turns (sessions
/// that hold a total place already). The host decides each admission; this pane shows its
/// last answer, with when it was read. Behind the flag `session-refs`; the limits apply on
/// every host whatever the flag says.
struct ProjectCapacitySection: View {
    @Environment(AppModel.self) private var model
    let summary: DaemonAPI.FolderSummary

    @State private var admission: DaemonAPI.ProjectAdmissionSummary?
    @State private var starts: [DaemonAPI.ProjectPendingStart] = []
    @State private var moreStarts = false
    @State private var read: Date?
    @State private var unsupported = false
    @State private var working = 3
    @State private var total = 5
    @State private var saving = false
    @State private var problem: String?
    @State private var cancelling: Set<UUID> = []

    private var key: FolderKey { summary.key }
    private var offline: Bool { model.hosts.isOffline(summary.host) }
    private var turns: [Agent] { model.pendingTurns(of: summary) }

    var body: some View {
        VStack(alignment: .leading, spacing: 12) {
            HStack(alignment: .firstTextBaseline) {
                Text(ProjectCapacityWords.title).appText(.reading).fontWeight(.semibold)
                Spacer()
                if let read { LastUpdateText(read: read) }
            }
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

    // MARK: Limits

    @ViewBuilder
    private var limits: some View {
        if let admission {
            if !admission.available {
                VStack(alignment: .leading, spacing: 4) {
                    Label(ProjectCapacityWords.unavailable, icon: "exclamationmark.triangle")
                        .foregroundStyle(StateTint.warning.style(or: .primary))
                    if admission.limits.total > 0 {
                        settingsNote(ProjectCapacityWords.lastConfirmed(admission))
                    }
                }
            } else if !admission.active {
                settingsNote(admission.preparing ? ProjectCapacityWords.preparing : ProjectCapacityWords.notActive)
                if !admission.preparing {
                    Button(ProjectCapacityWords.turnOn) { Task { await save(activating: true) } }
                        .buttonStyle(.paper)
                        .disabled(saving || offline)
                }
            }
            if admission.active {
                activeLimits(admission)
            }
            SheetNote(tone: saving ? .neutral : .failure,
                      text: saving ? "Saving…" : problem ?? ProjectCapacityWords.refusal(working: working, total: total),
                      reservesSpace: false)
        } else if let problem {
            SheetNote(text: problem, reservesSpace: false)
        } else {
            ProgressView().controlSize(.small)
        }
    }

    @ViewBuilder
    private func activeLimits(_ admission: DaemonAPI.ProjectAdmissionSummary) -> some View {
            Grid(alignment: .leadingFirstTextBaseline, horizontalSpacing: 14, verticalSpacing: 12) {
                limitRow(ProjectCapacityWords.working, used: admission.working, limit: admission.limits.working,
                         note: ProjectCapacityWords.workingNote, value: $working)
                limitRow(ProjectCapacityWords.total, used: admission.total, limit: admission.limits.total,
                         note: ProjectCapacityWords.totalNote, value: $total)
            }
            if let over = ProjectCapacityWords.over(admission) { settingsNote(over) }
            HStack(spacing: 8) {
                Button(ProjectCapacityWords.saveLimits) { Task { await save() } }
                    .buttonStyle(.paper)
                    .disabled(saving || offline || !changed(admission)
                              || ProjectCapacityWords.refusal(working: working, total: total) != nil)
                if changed(admission) {
                    Button("Cancel") { reset(admission) }.buttonStyle(.paper)
                }
            }
    }

    private func limitRow(_ title: String, used: Int, limit: Int, note: String, value: Binding<Int>) -> some View {
        settingsRow(title) {
            VStack(alignment: .leading, spacing: 4) {
                HStack(spacing: 10) {
                    Text(ProjectCapacityWords.use(used, of: limit))
                        .fontWeight(.semibold)
                        .monospacedDigit()
                        .foregroundStyle(used >= limit ? StateTint.warning.style(or: .primary) : AnyShapeStyle(Paper.ink))
                    Stepper(value: value, in: 1...1000) {
                        Text("Limit \(value.wrappedValue)").monospacedDigit()
                    }
                    .controlSize(.small)
                    .disabled(saving || offline)
                    .accessibilityLabel("\(title), \(value.wrappedValue)")
                }
                settingsNote(note)
            }
        }
    }

    private func changed(_ a: DaemonAPI.ProjectAdmissionSummary) -> Bool {
        a.active && (a.limits.working != working || a.limits.total != total)
    }

    private func reset(_ a: DaemonAPI.ProjectAdmissionSummary) {
        if a.limits.working > 0 { working = a.limits.working }
        if a.limits.total > 0 { total = a.limits.total }
        problem = nil
    }

    // MARK: Queue

    @ViewBuilder
    private var queue: some View {
        if starts.isEmpty && turns.isEmpty {
            Text(ProjectCapacityWords.noQueue).foregroundStyle(.secondary)
        }
        if !starts.isEmpty {
            VStack(alignment: .leading, spacing: 4) {
                SelectGroupHeading(title: admission.map { ProjectCapacityWords.startsHeading(starts.count, of: $0.limits.pending) }
                                   ?? ProjectCapacityWords.pendingStarts)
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
            let page = try await model.projectPendingStarts(key)
            if admission == nil || !changed(admission!) { reset(answer) }
            admission = answer
            starts = page.starts
            moreStarts = page.after != nil
            read = answer.readAt
            problem = nil
        } catch {
            problem = model.describe(error)
        }
    }

    /// Saves the limits; `activating` asks the project to start its migration instead, which
    /// seeds the limits from the folders' policies once every machine has reported.
    private func save(activating: Bool = false) async {
        guard activating || ProjectCapacityWords.refusal(working: working, total: total) == nil,
              let admission else { return }
        saving = true
        problem = nil
        let limits = activating ? nil : DaemonAPI.ProjectAdmissionLimits(
            working: working, total: total,
            pending: admission.limits.pending > 0 ? admission.limits.pending : ProjectCapacityWords.defaultPending)
        do {
            let answer = try await model.configureProjectAdmission(key, limits: limits)
            self.admission = answer
            read = answer.readAt
            reset(answer)
            AccessibilityNotification.Announcement("Limits saved.").post()
        } catch {
            problem = "Could not save the limits. The saved limits are \(admission.limits.working) working and "
                + "\(admission.limits.total) total. \(model.describe(error))"
            reset(admission)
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
