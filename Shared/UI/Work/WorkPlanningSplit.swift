import AgentsKitCore
import SwiftUI

/// One goal or lane on Work ▸ Goals and Work ▸ Lanes (#8027): what its row says, and what its
/// detail shows. The description is the goal's intended outcome or the lane's rationale; the
/// document is the rest of the file, so no prose shows twice.
struct WorkPlanningRecord: Identifiable {
    let id: String
    let title: String
    /// The row's second line: "2 of 5 done · In progress", "3 open issues".
    let line: String
    let description: String?
    let document: String?
    let issues: [DaemonAPI.WorkLaneIssue]
    /// The document as Docs names it, which a relative link in it is read against (#8175).
    let docRef: String?
    /// A line over the issues, as "Results incomplete".
    var note: String?

    init(goal: DaemonAPI.WorkGoalSummary) {
        id = goal.ref
        title = goal.title
        line = "\(goal.done) of \(goal.total) done · \(Self.statusWords(goal.status))"
        description = goal.description
        document = goal.document
        docRef = goal.docRef
        issues = goal.issues ?? []
        note = switch goal.unresolved {
        case 0: nil
        case 1: "1 issue not yet read"
        default: "\(goal.unresolved) issues not yet read"
        }
    }

    init(lane: DaemonAPI.WorkLaneColumn) {
        id = lane.ref
        title = lane.title
        line = lane.issues.count == 1 ? "1 open issue" : "\(lane.issues.count) open issues"
        description = lane.description
        document = lane.document
        docRef = lane.docRef
        issues = lane.issues
        note = lane.incomplete ? "Results incomplete" : nil
    }

    static func statusWords(_ status: DaemonAPI.WorkGoalStatus) -> String {
        switch status {
        case .noIssues: "No issues"
        case .unknown: "Unknown"
        case .blocked: "Blocked"
        case .inProgress: "In progress"
        case .done: "Done"
        }
    }
}

/// The list of goals or lanes and the selected one's detail (#8027). The detail's issues are in the order of
/// forge/next, each with its priority, on hold and blocked. Wide (a Mac window, an
/// iPad), the list is a column at the leading side and the detail fills the rest. Narrow (a
/// phone, a Mac window under 700 points), the list fills the page, and a selection opens the
/// detail at full width with Back to the list.
struct WorkPlanningSplit: View {
    let kind: WorkList.Kind
    let records: [WorkPlanningRecord]
    let open: (String) -> Void
    /// Opens a document in Docs by its ref; false where the app has no Docs (#8175).
    var openDoc: (String) -> Bool = { _ in false }
    var refresh: () -> Void = {}
    /// An issue row's right-click menu (#8239): nil where no machine writes to the forge.
    var edit: WorkPlanningEdit?
    #if os(iOS)
    @Environment(\.horizontalSizeClass) private var sizeClass
    #endif
    @State private var selection: String?
    @State private var width: CGFloat = 0

    static var listWidth: CGFloat { 280 }

    private var narrow: Bool {
        #if os(iOS)
        if sizeClass == .compact { return true }
        #endif
        return width > 0 && width < WorkSidePanel<EmptyView>.narrowUnder
    }

    private var selected: WorkPlanningRecord? {
        if let selection, let record = records.first(where: { $0.id == selection }) { return record }
        return narrow ? nil : records.first
    }

    var body: some View {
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
                            Text(record.line)
                                .appText(.supporting)
                                .foregroundStyle(Paper.secondary)
                        }
                        .frame(maxWidth: .infinity, alignment: .leading)
                        .padding(.horizontal, 20).padding(.vertical, 8)
                        .background { if record.id == selectedID { PaperSelectionRow() } }
                        .contentShape(Rectangle())
                    }
                    .buttonStyle(.plain)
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
                        WorkPlanningIssueRow(position: index + 1, issue: issue, edit: edit, open: { open(issue.ref) })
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
                        // Its state as Work ▸ Next shows it (#8027): the priority, on hold, then blocked.
                        WorkPriorityChip(priority: shownPriority)
                        WorkOnHoldChip(onHold: shownHold)
                        if issue.blocked == true { tag("Blocked") }
                        ForEach(issue.blockers) { blocker in
                            if blocker.unresolved {
                                tag("Blocker pending · \(WorkList.shortRef(blocker.ref))")
                            }
                            ForEach(blocker.lanes) { lane in
                                tag("Blocked by \(lane.title)")
                            }
                        }
                    }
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
        .buttonStyle(.plain)
        .paperRow()
        .contextMenu { menu }
        .alert("Could not change the priority", isPresented: Binding(get: { problem != nil }, set: { if !$0 { problem = nil } })) {
            Button("OK") { problem = nil }
        } message: { Text(problem ?? "") }
        .accessibilityHint("Opens the issue")
    }

    private func tag(_ title: String) -> some View {
        Text(title)
            .appText(.fine)
            .foregroundStyle(StateTint.warning.style(or: Paper.secondary))
            .padding(.horizontal, 6)
            .padding(.vertical, 2)
            .overlay(RoundedRectangle(cornerRadius: Paper.Radius.card).strokeBorder(Paper.rule))
    }
}
