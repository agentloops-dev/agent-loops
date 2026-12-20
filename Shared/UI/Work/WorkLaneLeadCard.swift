import AgentsKitCore
import SwiftUI

/// What the lane lead card needs to start and read a lane's lead (#9991): the model, the window's project, and a read
/// again after a start. Only the Mac makes one; the Remote draws no card (tier Core trimmed by #2796: Mac + web).
struct WorkLaneLeadControl {
    let model: any WorkModel
    let refresh: () -> Void
}

/// The words of the lane lead card, as the web card's (`leadTargets.ts`, #8106; approved UX of #7948).
enum WorkLaneLeadWords {
    static let title = "Lane lead"
    static let none = "No lane lead"
    static let start = "Start lane lead"
    static let open = "Open lane lead"
    static let openQueued = "Open queued session"
    static let starting = "Starting…"
    static let requesting = "Requesting a session"
    static let tryAgain = "Try again"
    static let emptyLane = "No open member issues. The lane can still have a lead."
    static let unavailable = "The project’s leads cannot be read now."

    static func failed(_ problem: String) -> String { "Could not start the lead. \(problem)" }

    /// Whether the lead waits for a place: reserved, or its start in the queue.
    static func waits(_ lead: DaemonAPI.WorkLead) -> Bool { lead.state == "pending" || lead.state == "queued" }

    /// The lead the card shows: none when it ended.
    static func live(_ lead: DaemonAPI.WorkLead?) -> DaemonAPI.WorkLead? {
        lead.flatMap { $0.state == "ended" ? nil : $0 }
    }

    /// "Queued · Waiting for a place", else "Session on Mac Studio" with the chat's state where this app has the chat.
    static func line(_ lead: DaemonAPI.WorkLead, machine: String?, chat: AgentState?) -> String {
        if waits(lead) { return "Queued · Waiting for a place" }
        let where_ = machine.map { "Session on \($0)" } ?? "Session on another machine"
        guard let chat else { return where_ }
        return "\(where_) · \(WorkPlan.leadWords(chat))"
    }

    /// The card after work/start-lead answers: its lead (made now, or the one there already, from any start path),
    /// or the reason.
    static func answered(_ answer: DaemonAPI.WorkStartLead) -> (lead: DaemonAPI.WorkLead?, problem: String?) {
        if let lead = live(answer.lead) { return (lead, nil) }
        return (nil, answer.refusal?.message ?? "No session was made.")
    }
}

/// The lane lead card on a selected lane in Work ▸ Lanes (#9991, #7946): Start lane lead, or Open lane lead (Open queued
/// session while it waits for a place), with Starting…, a failed start with Try again, and an empty lane. It starts the
/// lead through `work/start-lead`, the same target and reservation as the web page, so a start from either client gets
/// one lead.
struct WorkLaneLeadCard: View {
    let record: WorkPlanningRecord
    let control: WorkLaneLeadControl
    @State private var starting = false
    @State private var started: DaemonAPI.WorkLead?
    @State private var problem: String?
    /// One request ID until a lead comes back: Try again after a link failure gets the session the first try made.
    @State private var requestID = UUID()

    private var lead: DaemonAPI.WorkLead? { WorkLaneLeadWords.live(record.lead) ?? started }

    private var sessionID: UUID? { lead.flatMap { UUID(uuidString: $0.session) } }

    /// Whether this app has the lead's chat, so Open can show it.
    private var opens: Bool {
        guard let sessionID else { return false }
        return control.model.workAgents.contains { $0.id == sessionID }
    }

    var body: some View {
        VStack(alignment: .leading, spacing: 8) {
            HStack(alignment: .firstTextBaseline, spacing: 12) {
                VStack(alignment: .leading, spacing: 2) {
                    Text(WorkLaneLeadWords.title).appText(.reading).fontWeight(.semibold)
                        .accessibilityAddTraits(.isHeader)
                    Text(status).appText(.supporting).foregroundStyle(Paper.secondary)
                }
                Spacer(minLength: 8)
                action
            }
            if record.leadsUnavailable {
                Text(WorkLaneLeadWords.unavailable).appText(.fine).tinted(.failure)
            }
            if let problem {
                Text(WorkLaneLeadWords.failed(problem)).appText(.fine).tinted(.failure)
            }
            if record.issues.isEmpty, lead == nil {
                Text(WorkLaneLeadWords.emptyLane).appText(.fine).foregroundStyle(Paper.secondary)
            }
        }
        .padding(12)
        .frame(maxWidth: .infinity, alignment: .leading)
        .background(Paper.well, in: RoundedRectangle(cornerRadius: Paper.Radius.card))
        .accessibilityElement(children: .contain)
        .accessibilityLabel(WorkLaneLeadWords.title)
    }

    private var status: String {
        if starting { return WorkLaneLeadWords.requesting }
        guard let lead else { return WorkLaneLeadWords.none }
        let machine = control.model.forgeMachines.first { $0.id.rawValue == lead.machine }?.name
        let chat = sessionID.flatMap { control.model.workSessionState($0) }
        return WorkLaneLeadWords.line(lead, machine: machine, chat: chat)
    }

    @ViewBuilder
    private var action: some View {
        if starting {
            Button(WorkLaneLeadWords.starting) {}.buttonStyle(.paper).disabled(true)
        } else if let lead {
            let waits = WorkLaneLeadWords.waits(lead)
            Button(waits ? WorkLaneLeadWords.openQueued : WorkLaneLeadWords.open) {
                if let sessionID { control.model.openWorkSession(sessionID) }
            }
            .buttonStyle(.paper)
            .disabled(!opens)
            .help(opens ? "The lead’s chat" : "The session is on a machine this app cannot open")
        } else if record.host != nil, record.folder != nil {
            if problem == nil {
                Button(WorkLaneLeadWords.start) { start() }.buttonStyle(.paperProminent)
            } else {
                Button(WorkLaneLeadWords.tryAgain) { start() }.buttonStyle(.paper)
            }
        }
    }

    private func start() {
        guard let host = record.host, let folder = record.folder else { return }
        starting = true
        problem = nil
        let request = DaemonAPI.WorkStartLeadRequest(target: .init(kind: "lane", ref: record.id), folder: folder,
                                                     requestId: requestID.uuidString)
        Task { @MainActor in
            defer { starting = false }
            do {
                let answer = try await control.model.forge(DaemonAPI.Method.workStartLead, request,
                                                           returning: DaemonAPI.WorkStartLead.self, on: MachineRef(rawValue: host))
                let next = WorkLaneLeadWords.answered(answer)
                started = next.lead
                problem = next.problem
                if next.lead != nil { requestID = UUID() }
                control.refresh()
            } catch {
                problem = error.localizedDescription
            }
        }
    }
}
