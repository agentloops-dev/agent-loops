import AgentsKitCore
import SwiftUI

enum WorkflowBroadcastWords {
    static func heading(_ workflow: Workflow) -> String {
        let triggers = workflow.triggers.map(\.summary).joined(separator: ", ")
        let labels = workflow.to?.labels.formatted(.list(type: .and)) ?? ""
        let when = triggers.isEmpty ? "Run by hand" : triggers
        return "\(when) · Messages sessions with \(labels)"
    }

    static func active(_ broadcast: WorkflowBroadcastStatus) -> String {
        "Active since \(time(broadcast.startedAt)), read by \(broadcast.read) of \(broadcast.reachable)"
    }

    static func hasStatus(_ summary: WorkflowSummary) -> Bool {
        summary.broadcasts?.isEmpty == false || summary.broadcastsReadAt != nil || summary.broadcastReachable != nil
    }

    static func row(_ summary: WorkflowSummary, ending: Set<UUID>) -> String {
        let broadcasts = summary.broadcasts ?? []
        if let first = broadcasts.first(where: { !ending.contains($0.id) }) {
            let more = broadcasts.filter { !ending.contains($0.id) }.count - 1
            return active(first) + (more > 0 ? " · \(more) more" : "")
        }
        return broadcasts.isEmpty ? "Not active" : "Ending…"
    }

    static func time(_ date: Date) -> String {
        date.formatted(date: .omitted, time: .shortened)
    }

    static func reason(_ ended: WorkflowBroadcastStatus) -> String {
        switch ended.endedBy {
        case "person": "by request"
        case "event": "on its end event"
        case "time": "at its time limit"
        case "off": "when the workflow was turned off"
        case "archived": "when the workflow was archived"
        case "state": "after the machine restarted"
        default: ""
        }
    }
}

struct WorkflowBroadcastStatusRows: View {
    @Environment(AppModel.self) private var model
    let summary: WorkflowSummary
    let host: MachineRef
    @State private var refreshing = false
    @State private var errors: [UUID: String] = [:]

    var body: some View {
        VStack(alignment: .leading, spacing: 8) {
            HStack {
                if let read = summary.broadcastsReadAt { LastUpdateText(read: read) }
                if refreshing { Text("Refreshing…").appText(.fine).foregroundStyle(.secondary) }
            }
            if WorkflowBroadcastWords.hasStatus(summary) {
                VStack(spacing: 0) {
                    if let broadcasts = summary.broadcasts, !broadcasts.isEmpty {
                        ForEach(broadcasts) { broadcast in
                            if broadcast.id != broadcasts.first?.id { Divider().padding(.leading, 42) }
                            activeRow(broadcast)
                        }
                    } else {
                        broadcastRow("Not active", symbol: "circle", details: inactiveDetails()) {
                            EmptyView()
                        }
                    }
                }
                .paperRaised(in: RoundedRectangle(cornerRadius: Paper.Radius.card))
                if summary.broadcasts?.isEmpty == false {
                    Text(summary.workflow.prompt).appText(.reading)
                    if let message = summary.workflow.endMessage {
                        Text("At the end: \(message)").appText(.fine).foregroundStyle(.secondary)
                    }
                }
            } else if !refreshing {
                Text("Broadcast status is unavailable.").appText(.fine).foregroundStyle(.secondary)
            }
        }
        .task(id: host) {
            refreshing = true
            defer { refreshing = false }
            await model.refreshBroadcastStatus(summary, on: host)
        }
        .onChange(of: summary.broadcasts?.map(\.id)) { _, ids in
            errors = errors.filter { ids?.contains($0.key) == true }
        }
    }

    private func inactiveDetails() -> [String] {
        let reach: String? = switch summary.broadcastReachable {
        case nil: nil
        case 0: "No sessions match now. New sessions can receive the message while it is active."
        case 1: "Would reach 1 session now"
        case let reachable?: "Would reach \(reachable) sessions now"
        }
        guard let ended = summary.lastEndedBroadcast, let at = ended.endedAt else {
            return [reach].compactMap { $0 }
        }
        let reason = WorkflowBroadcastWords.reason(ended)
        let end = "Ended at \(WorkflowBroadcastWords.time(at))" + (reason.isEmpty ? "" : " \(reason)")
        let told = ended.endTold.map { "\($0) of \(ended.read) readers received the end message" }
        return [end, told, reach].compactMap { $0 }
    }

    private func activeRow(_ broadcast: WorkflowBroadcastStatus) -> some View {
        let ending = model.endingWorkflowBroadcasts.contains(broadcast.id)
        let error = errors[broadcast.id]
        let triggers = summary.workflow.until?.map(\.name).joined(separator: " or ") ?? ""
        let end = WorkflowBroadcastWords.time(broadcast.endsAt)
        let deadline = triggers.isEmpty ? "Ends at \(end)" : "Ends on \(triggers) or at \(end)"
        let details = [broadcast.matchKey, broadcast.level, deadline].compactMap { $0 }.joined(separator: " · ")
        return broadcastRow(ending ? "Ending…" : WorkflowBroadcastWords.active(broadcast),
                            symbol: "circle.fill", details: [details, error].compactMap { $0 }) {
            Button {
                errors[broadcast.id] = nil
                Task {
                    if let failure = await model.endWorkflowBroadcast(broadcast.id, of: summary, on: host) {
                        errors[broadcast.id] = "Could not end the broadcast. \(failure)"
                    }
                }
            } label: {
                Text(error == nil ? "End Now" : "Try Again")
            }
            .buttonStyle(.paper)
            .disabled(ending)
        }
    }

    private func broadcastRow<Actions: View>(_ title: String, symbol: String, details: [String],
                                             @ViewBuilder actions: () -> Actions) -> some View {
        HStack(alignment: .firstTextBaseline, spacing: 10) {
            Image(icon: symbol)
                .appText(.fine)
                .foregroundStyle(symbol == "circle.fill" ? Paper.accent : Paper.secondary)
                .frame(width: 18)
                .accessibilityHidden(true)
            VStack(alignment: .leading, spacing: 3) {
                Text(title).appText(.reading)
                ForEach(details, id: \.self) { detail in
                    Text(detail).appText(.fine).foregroundStyle(.secondary)
                }
            }
            .fixedSize(horizontal: false, vertical: true)
            Spacer(minLength: 12)
            actions()
        }
        .padding(.horizontal, 14)
        .padding(.vertical, 11)
    }
}

struct WorkflowBroadcastHistory: View {
    @Environment(AppModel.self) private var model
    let summary: WorkflowSummary

    var body: some View {
        VStack(alignment: .leading, spacing: 8) {
            Text("History").appText(.fine).fontWeight(.semibold)
            ForEach(summary.broadcasts ?? []) { broadcast in
                let status = model.endingWorkflowBroadcasts.contains(broadcast.id) ? "Ending…" : "Active now"
                Text("\(broadcast.startedAt.formatted(date: .abbreviated, time: .shortened)) · \(status)")
            }
            if let ended = summary.lastEndedBroadcast, let at = ended.endedAt {
                let duration = Duration.seconds(at.timeIntervalSince(ended.startedAt))
                    .formatted(.units(allowed: [.hours, .minutes, .seconds], width: .abbreviated, maximumUnitCount: 2))
                let reason = WorkflowBroadcastWords.reason(ended)
                Text("\(ended.startedAt.formatted(date: .abbreviated, time: .shortened)) · Active for \(duration) · Read by \(ended.read) · Ended \(reason)")
            } else if summary.broadcastReachable != nil, summary.broadcasts?.isEmpty != false {
                Text(summary.lastFiredAt == nil ? "Nothing has run yet." : "No recent broadcasts.")
            }
        }
        .appText(.fine)
        .foregroundStyle(.secondary)
    }
}
