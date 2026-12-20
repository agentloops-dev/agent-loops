import AgentsKitCore
import SwiftUI

/// One goal or lane on Work ▸ Goals and Work ▸ Lanes (#8027): what its row says, and what its
/// detail shows. The description is the goal's intended outcome or the lane's rationale; the
/// document is the rest of the file, so no prose shows twice.
struct WorkPlanningRecord: Identifiable {
    let id: String
    let title: String
    /// The ready count, when the issue rows are available.
    let line: String?
    let description: String?
    let document: String?
    let issues: [DaemonAPI.WorkLaneIssue]
    /// The document as Docs names it, which a relative link in it is read against (#8175).
    let docRef: String?
    /// A line over the issues, as "Results incomplete".
    var note: String?
    /// A lane's live lead, the machine that read it and the folder its lead starts in (#9991); nil for a goal, or a
    /// machine with no lead targets.
    var lead: DaemonAPI.WorkLead?
    var host: String?
    var folder: URL?
    var leadsUnavailable = false

    init(goal: DaemonAPI.WorkGoalSummary) {
        id = goal.ref
        title = goal.title
        description = goal.description
        document = goal.document
        docRef = goal.docRef
        issues = goal.issues ?? []
        line = goal.readyCount.map(Self.readyLine)
        note = switch goal.unresolved {
        case 0: nil
        case 1: "1 issue not yet read"
        default: "\(goal.unresolved) issues not yet read"
        }
    }

    init(lane: DaemonAPI.WorkLaneColumn) {
        id = lane.ref
        title = lane.title
        line = lane.readyCount.map(Self.readyLine)
        description = lane.description
        document = lane.document
        docRef = lane.docRef
        issues = lane.issues
        note = lane.incomplete ? "Results incomplete" : nil
        lead = lane.lead
        host = lane.leadsUnavailable == nil ? nil : lane.host
        folder = lane.folder
        leadsUnavailable = lane.leadsUnavailable == true
    }

    private static func readyLine(_ count: Int) -> String {
        return count == 1 ? "1 issue ready" : "\(count) issues ready"
    }
}

/// The list of goals or lanes and the selected one's detail (#8027). The detail's issues are in the order of
/// forge/next, each with its priority and on-hold status. The Remote pushes the detail.
/// A Mac window shows a column beside the detail when wide enough, or shows each at full width.
struct WorkPlanningSplit: View {
    let kind: WorkList.Kind
    let records: [WorkPlanningRecord]
    let open: (String) -> Void
    /// Opens a document in Docs by its ref; false where the app has no Docs (#8175).
    var openDoc: (String) -> Bool = { _ in false }
    var refresh: () -> Void = {}
    /// An issue row's right-click menu (#8239): nil where no machine writes to the forge.
    var edit: WorkPlanningEdit?
    /// The window's project (#9433), which the lane lead link opens on the web page; nil where Work has none.
    var project: String?
    /// The lane lead card (#9991): the Mac's own controls, so the Remote, which sets none, has no card.
    var leads: WorkLaneLeadControl?
    @State private var selection: String?
    @State private var width: CGFloat = 0
    /// The web page's lane lead controls (#7949): a Web + Mac link (#4937), so the Remote, which sets
    /// no `openWebPlace`, has none; behind the person's "Lane and issue leads" flag.
    @Environment(\.openWebPlace) private var openWebPlace
    @AppStorage(FeatureFlag.laneLeads.key, store: WindowDefaults.store) private var leadsOn = false
    @State private var leadProblem: String?

    static var listWidth: CGFloat { 280 }

    private var narrow: Bool {
        return width > 0 && width < WorkSidePanel<EmptyView>.narrowUnder
    }

    private var selected: WorkPlanningRecord? {
        if let selection, let record = records.first(where: { $0.id == selection }) { return record }
        return narrow ? nil : records.first
    }

    var body: some View {
        #if os(iOS)
        ScrollView {
            LazyVStack(spacing: Paper.Space.xs) {
                ForEach(records) { record in
                    Button { selection = record.id } label: {
                        PaperRow(record.title, detail: record.line, size: .reading, icon: kind.sidebarIcon, time: nil)
                    }
                    .paperRowButton()
                }
            }
            .paperPageEdge()
            .padding(.vertical, Paper.Space.s)
        }
        .refreshable { refresh() }
        .accessibilityLabel(kind.title)
        .navigationDestination(item: $selection) { id in
            if let record = records.first(where: { $0.id == id }) {
                detail(record, back: false)
                    .navigationTitle(kind.title)
                    .navigationBarTitleDisplayMode(.inline)
                    .toolbar(.hidden, for: .tabBar)
            }
        }
        #else
        Group {
            if narrow {
                if let selected {
                    detail(selected, back: true)
                } else {
                    list(selectedID: nil).frame(maxWidth: .infinity)
                }
            } else {
                HStack(spacing: 0) {
                    list(selectedID: selected?.id).frame(width: Self.listWidth)
                    Divider()
                    if let selected {
                        detail(selected, back: false)
                    } else {
                        Spacer(minLength: 0)
                    }
                }
            }
        }
        .frame(maxWidth: .infinity, maxHeight: .infinity, alignment: .topLeading)
        .onGeometryChange(for: CGFloat.self, of: \.size.width) { width = $0 }
        #endif
    }

    private func list(selectedID: String?) -> some View {
        ScrollView {
            LazyVStack(alignment: .leading, spacing: 2) {
                ForEach(records) { record in
                    Button { selection = record.id } label: {
                        VStack(alignment: .leading, spacing: 2) {
                            Text(record.title)
                                .appText(.reading).fontWeight(.semibold)
                                .multilineTextAlignment(.leading)
                            if let line = record.line {
                                Text(line)
                                    .appText(.supporting)
                                    .foregroundStyle(Paper.secondary)
                            }
                        }
                        .frame(maxWidth: .infinity, alignment: .leading)
                        .padding(.horizontal, 20).padding(.vertical, 8)
                        .background { if record.id == selectedID { PaperSelectionRow() } }
                        .contentShape(Rectangle())
                    }
                    .paperRowButton()
                    .accessibilityAddTraits(record.id == selectedID ? .isSelected : [])
                }
            }
            .padding(.vertical, 8)
        }
        .refreshable { refresh() }
        .accessibilityLabel(kind.title)
    }

    private func detail(_ record: WorkPlanningRecord, back: Bool) -> some View {
        ScrollView {
            VStack(alignment: .leading, spacing: 16) {
                if back {
                    Button { selection = nil } label: {
                        Label(kind.title, icon: "chevron.left")
                    }
                    .buttonStyle(.paper)
                    .help("Back to \(kind.title)")
                }
                Text(record.title)
                    .appText(.title)
                    .accessibilityAddTraits(.isHeader)
                    .textSelection(.enabled)
                laneLead(record)
                Group {
                    if let description = record.description {
                        MarkdownText(markdown: description)
                    }
                    if let document = record.document {
                        MarkdownText(markdown: document)
                    }
                }
                .environment(\.openURL, OpenURLAction { follow($0, from: record) })
                issues(record)
            }
            .frame(maxWidth: 760, alignment: .leading)
            .padding(.horizontal, 24).padding(.vertical, 20)
            .frame(maxWidth: .infinity, alignment: .leading)
        }
        .refreshable { refresh() }
        .id(record.id)
    }

    /// The lane lead card (#9991) with the person's flag on and a machine that keeps lead targets; else the web link
    /// below (#7949), which stays for a machine this app cannot start a lead on.
    @ViewBuilder
    private func laneLead(_ record: WorkPlanningRecord) -> some View {
        if kind == .lanes, leadsOn, let leads, record.host != nil {
            WorkLaneLeadCard(record: record, control: leads).id(record.id)
        } else {
            laneLeadLink(record)
        }
    }

    /// **Manage lane lead in Browser ↗** (#7949): the selected lane on the web page, in this window's project.
    @ViewBuilder
    private func laneLeadLink(_ record: WorkPlanningRecord) -> some View {
        if kind == .lanes, leadsOn, let openWebPlace,
           let place = LeadControlsLink.place(.lane, ref: record.id, project: project) {
            Button("\(LeadControlsLink.title(.lane)) ↗") {
                Task { leadProblem = await openWebPlace.run(place) }
            }
            .linkStyle()
            .appText(.supporting)
            .help(LeadControlsLink.help(.lane))
            .fixedSize()
            .heldProblem(LeadControlsLink.cannotOpen, problem: { leadProblem }, dismiss: { leadProblem = nil })
        }
    }

    /// A link in the document (#8175): a relative one opens the document it names in Docs; one with a scheme is the
    /// system's. A relative link is never handed to the system, which refuses it with error -50.
    private func follow(_ link: URL, from record: WorkPlanningRecord) -> OpenURLAction.Result {
        if link.scheme != nil, !link.isFileURL { return .systemAction }
        if let docRef = record.docRef, let ref = MarkdownLink.docRef(of: link, onDoc: docRef) {
            _ = openDoc(ref)
        }
        return .handled
    }

    private func issues(_ record: WorkPlanningRecord) -> some View {
        VStack(alignment: .leading, spacing: 6) {
            Text("Open issues")
                .appText(.reading).fontWeight(.semibold)
                .accessibilityAddTraits(.isHeader)
            if let note = record.note {
                Text(note).appText(.supporting).foregroundStyle(Paper.secondary)
            }
            if record.issues.isEmpty {
                Text("No open issues")
                    .appText(.supporting)
                    .foregroundStyle(Paper.secondary)
                    .frame(maxWidth: .infinity, alignment: .leading)
                    .padding(12)
                    .background(Paper.well, in: RoundedRectangle(cornerRadius: Paper.Radius.card))
            } else {
                VStack(alignment: .leading, spacing: 0) {
                    ForEach(Array(record.issues.enumerated()), id: \.element.id) { index, issue in
                        WorkPlanningIssueRow(position: index + 1, issue: issue, edit: edit, open: {
                            #if os(iOS)
                            selection = nil
                            #endif
                            open(issue.ref)
                        })
                    }
                }
            }
        }
        .padding(.top, 4)
    }
}

/// What an issue row's menu writes with (#8239): the machine that writes, and a read again after a write.
struct WorkPlanningEdit {
    let model: any WorkModel
    let host: MachineRef
    let refresh: () -> Void
}

private struct WorkPlanningIssueRow: View {
    let position: Int
    let issue: DaemonAPI.WorkLaneIssue
    let edit: WorkPlanningEdit?
    let open: () -> Void
    /// The value a menu choice sets, shown until the read after it; a failed write puts the old one back.
    @State private var priority: String??
    @State private var hold: Bool?
    @State private var problem: String?

    private var shownPriority: String? { priority ?? issue.priority }
    private var shownHold: Bool { hold ?? (issue.onHold == true) }

    private func write(_ method: String, _ params: some Encodable & Sendable) {
        guard let edit else { return }
        problem = nil
        Task {
            do {
                _ = try await edit.model.forge(method, params, returning: DaemonAPI.ForgeDone.self, on: edit.host)
                edit.refresh()
            } catch {
                problem = WorkList.failureWords(error)
            }
            priority = nil
            hold = nil
        }
    }

    @ViewBuilder
    private var menu: some View {
        if edit != nil {
            let node = DaemonAPI.LineageNode(kind: "issue", ref: issue.ref)
            WorkRowPriorityMenu(priority: shownPriority, onHold: shownHold, sets: (true, true), setPriority: { choice in
                guard choice != shownPriority?.lowercased() else { return }
                priority = .some(choice)
                write(DaemonAPI.Method.forgePriority, DaemonAPI.ForgePriorityRequest(node: node, priority: choice))
            }, setHold: { on in
                guard on != shownHold else { return }
                hold = on
                write(DaemonAPI.Method.forgeHold, DaemonAPI.ForgeHoldRequest(node: node, on: on))
            })
        }
    }

    var body: some View {
        Button(action: open) {
            HStack(alignment: .firstTextBaseline, spacing: 10) {
                Text("\(position)")
                    .appText(.fine).monospacedDigit()
                    .foregroundStyle(Paper.secondary)
                    .frame(minWidth: 18, alignment: .trailing)
                VStack(alignment: .leading, spacing: 4) {
                    Text(issue.title.isEmpty ? issue.ref : issue.title)
                        .appText(.reading)
                        .multilineTextAlignment(.leading)
                    HStack(spacing: 6) {
                        Text(WorkList.shortRef(issue.ref))
                            .appText(.fine).foregroundStyle(Paper.secondary)
                        WorkPriorityChip(priority: shownPriority)
                        WorkOnHoldChip(onHold: shownHold)
                    }
                    if let problem { Text(problem).appText(.fine).tinted(.failure) }
                    // Its open sessions (#8027): the title and the state, as the Plan's lead line says them.
                    ForEach(issue.sessions ?? []) { session in
                        HStack(spacing: 6) {
                            Text("“\(session.title)”").lineLimit(1)
                            WorkLeadState(state: session.state)
                        }
                        .appText(.fine)
                    }
                }
                .frame(maxWidth: .infinity, alignment: .leading)
            }
            .padding(.horizontal, 8).padding(.vertical, 8)
            .contentShape(Rectangle())
        }
        .paperRowButton()
        .paperRow()
        .contextMenu { menu }
        .accessibilityHint("Opens the issue")
    }
}
