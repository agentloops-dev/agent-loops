import AgentsKitCore
import SwiftUI

struct MeetingPane: View {
    @Environment(AppModel.self) private var model
    let agent: Agent

    private var meeting: DaemonAPI.Meeting? { model.meetings.meeting(for: agent.id) }

    var body: some View {
        Group {
            if let meeting {
                MeetingDetails(meeting: meeting)
            } else {
                VStack(spacing: 8) {
                    Image(icon: "waveform")
                        .appText(.title)
                        .foregroundStyle(.tertiary)
                    Text(MeetingLines.noMeeting)
                        .appText(.supporting)
                        .foregroundStyle(Paper.secondary)
                        .multilineTextAlignment(.center)
                }
                .frame(maxWidth: .infinity, maxHeight: .infinity)
                .padding(24)
            }
        }
    }
}

private struct MeetingDetails: View {
    @Environment(AppModel.self) private var model
    let meeting: DaemonAPI.Meeting

    @State private var editingField: FieldEdit?
    @State private var editingNotes = false
    @State private var fieldDraft = ""
    @State private var notesDraft = ""

    private var desk: MeetingDesk { model.meetings }
    private var current: DaemonAPI.Meeting { desk.meeting(id: meeting.id) ?? meeting }
    private var items: [DaemonAPI.MeetingActionItem] { desk.actionItems[meeting.id] ?? [] }
    private var notes: DaemonAPI.MeetingNotes? { desk.notes[meeting.id] }
    private var readAt: Date? { desk.readsAt[meeting.id] }
    private var failedNotes: MeetingFailedNotes? { desk.failedNotes[meeting.id] }
    private var failedItem: MeetingFailedItem? { desk.failedItems[meeting.id] }

    var body: some View {
        ScrollView {
            VStack(alignment: .leading, spacing: 12) {
                if let readAt {
                    LastUpdateText(read: readAt)
                }
                MeetingActionItemsSection(items: items, failed: failedItem) { item in
                    await desk.withdrawActionItem(item)
                } edit: { item, field, attempted in
                    edit(item, field, attempted)
                }
                MeetingNotesSection(
                    notes: notes,
                    failure: failedNotes,
                    file: current.notesFile,
                    fileError: current.notesFileError,
                    edit: {
                        notesDraft = notes?.markdown ?? ""
                        editingNotes = true
                    },
                    showEdit: {
                        if let failedNotes {
                            notesDraft = failedNotes.attempted
                            editingNotes = true
                        }
                    }
                )
            }
            .padding(12)
            .frame(maxWidth: .infinity, alignment: .leading)
        }
        .task(id: meeting.id) { await desk.read(meeting) }
        .sheet(item: $editingField) { edit in
            MeetingFieldEditor(edit: edit, text: $fieldDraft) { value in
                guard let item = desk.actionItems[meeting.id]?.first(where: { $0.id == edit.itemID }) else {
                    self.editingField = nil
                    return
                }
                self.editingField = nil
                Task { await desk.setActionItem(current, item: item, field: edit.field, value: value) }
            }
        }
        .sheet(isPresented: $editingNotes) {
            MeetingNotesEditor(text: $notesDraft) { value in
                editingNotes = false
                Task { await desk.setNotes(current, markdown: value) }
            }
        }
    }

    private func edit(_ item: DaemonAPI.MeetingActionItem,
                      _ field: DaemonAPI.MeetingActionItemField,
                      _ attempted: String? = nil) {
        let value = attempted ?? fieldValue(item, field)
        fieldDraft = value
        editingField = FieldEdit(itemID: item.id, field: field, attempted: attempted)
    }

    private func fieldValue(_ item: DaemonAPI.MeetingActionItem,
                            _ field: DaemonAPI.MeetingActionItemField) -> String {
        switch field {
        case .text: item.text
        case .owner: item.owner ?? ""
        case .due: item.due ?? item.dueOn ?? ""
        case .dueOn: item.dueOn ?? ""
        case .state: item.state.rawValue
        case .issue: item.issue.map(MeetingLines.issueReference(_:)) ?? ""
        }
    }
}

private struct FieldEdit: Identifiable {
    let itemID: UUID
    let field: DaemonAPI.MeetingActionItemField
    let attempted: String?

    var id: String { "\(itemID.uuidString)-\(field.rawValue)" }
}

private struct MeetingDisclosure<Content: View>: View {
    let title: String
    @Binding var expanded: Bool
    @ViewBuilder let content: Content

    var body: some View {
        VStack(alignment: .leading, spacing: 8) {
            Button {
                expanded.toggle()
            } label: {
                HStack(spacing: 6) {
                    Image(icon: expanded ? "chevron.up" : "chevron.down")
                        .appText(.fine)
                        .foregroundStyle(Paper.secondary)
                    Text(title)
                        .appText(.reading).fontWeight(.semibold)
                        .foregroundStyle(Paper.ink)
                    Spacer()
                }
                .contentShape(Rectangle())
            }
            .buttonStyle(.plain)
            if expanded { content }
        }
    }
}

private struct MeetingActionItemsSection: View {
    let items: [DaemonAPI.MeetingActionItem]
    let failed: MeetingFailedItem?
    let withdraw: (DaemonAPI.MeetingActionItem) async -> Void
    let edit: (DaemonAPI.MeetingActionItem, DaemonAPI.MeetingActionItemField, String?) -> Void

    @State private var expanded = true

    private var detail: String {
        let open = items.filter { $0.state == .proposed || $0.state == .approved || $0.state == .filing }.count
        let filed = items.filter { $0.state == .filed }.count
        return "\(MeetingLines.filedCount(filed)) · \(MeetingLines.actionCount(open))"
    }

    var body: some View {
        VStack(alignment: .leading, spacing: 8) {
            MeetingDisclosure(title: MeetingLines.actionItemsTitle, expanded: $expanded) {
                VStack(alignment: .leading, spacing: 8) {
                    Text(detail)
                        .appText(.fine)
                        .foregroundStyle(Paper.secondary)
                    if items.isEmpty {
                        VStack(alignment: .leading, spacing: 4) {
                            Text(MeetingLines.noActionItems)
                                .appText(.reading).fontWeight(.semibold)
                            Text(MeetingLines.firstActionItem)
                                .appText(.supporting)
                                .foregroundStyle(Paper.secondary)
                        }
                        .padding(.vertical, 4)
                    } else {
                        ForEach(items) { item in
                            MeetingActionItemRow(item: item, failed: failed?.itemID == item.id ? failed : nil) {
                                await withdraw(item)
                            } edit: { field, attempted in
                                edit(item, field, attempted)
                            }
                        }
                    }
                }
            }
        }
    }
}

private struct MeetingActionItemRow: View {
    let item: DaemonAPI.MeetingActionItem
    let failed: MeetingFailedItem?
    let withdraw: () async -> Void
    let edit: (DaemonAPI.MeetingActionItemField, String?) -> Void

    @State private var sendingWithdrawal = false

    private var withdrawTitle: String? {
        guard item.fileAfter != nil else { return nil }
        switch item.state {
        case .proposed, .filing: return MeetingLines.cancelFiling
        case .filed: return MeetingLines.closeIssue
        case .canceling: return item.filingError == nil ? nil : MeetingLines.checkFiling
        default: return nil
        }
    }

    private var stateSymbol: String {
        switch item.state {
        case .filed, .approved: "checkmark.circle.fill"
        case .dismissed, .closed: "xmark.circle.fill"
        case .proposed, .filing, .canceling: "circle"
        }
    }

    private var stateColor: Color {
        switch item.state {
        case .filed, .approved: Paper.forgeDone
        case .dismissed, .closed: Paper.secondary
        case .proposed, .filing, .canceling: Paper.edge
        }
    }

    private var dueTitle: String { item.due ?? item.dueOn ?? MeetingLines.dueChip }

    private var status: String? {
        switch item.state {
        case .filed: MeetingLines.filedLabel
        case .filing: item.filingError == nil ? MeetingLines.filing : nil
        case .canceling:
            item.filingError == nil ? (item.issue == nil ? MeetingLines.cancelingFiling : MeetingLines.closingIssue) : nil
        case .closed: MeetingLines.closedIssue
        case .dismissed: item.fileAfter == nil ? MeetingLines.dismissedLine : MeetingLines.canceledFiling
        default: nil
        }
    }

    var body: some View {
        VStack(alignment: .leading, spacing: 7) {
            HStack(alignment: .firstTextBaseline, spacing: 7) {
                Image(icon: stateSymbol)
                    .appText(.reading)
                    .foregroundStyle(stateColor)
                Text(item.text)
                    .appText(.reading)
                    .foregroundStyle(item.state == .dismissed ? Paper.secondary : Paper.ink)
                    .fixedSize(horizontal: false, vertical: true)
                Spacer(minLength: 0)
                if let withdrawTitle {
                    Button {
                        sendingWithdrawal = true
                        Task {
                            await withdraw()
                            sendingWithdrawal = false
                        }
                    } label: {
                        Image(icon: "xmark")
                    }
                    .buttonStyle(.borderless)
                    .help(withdrawTitle)
                    .accessibilityLabel(withdrawTitle)
                    .disabled(sendingWithdrawal)
                }
            }
            if item.fileAfter == nil {
                HStack(spacing: 6) {
                    MeetingChip(title: item.owner ?? MeetingLines.ownerChip,
                                isEmpty: item.owner == nil,
                                failed: failed?.field == .owner) { edit(.owner, nil) }
                    MeetingChip(title: dueTitle,
                                isEmpty: item.due == nil && item.dueOn == nil,
                                failed: failed?.field == .due) { edit(.due, nil) }
                }
            }
            if let status {
                Text(status)
                    .appText(.fine)
                    .foregroundStyle(item.state == .filed ? Paper.forgeDone : Paper.secondary)
            }
            if item.state == .proposed, item.filingError == nil, let fileAfter = item.fileAfter {
                TimelineView(.periodic(from: .now, by: 1)) { context in
                    Text(MeetingLines.filesIn(max(0, Int(ceil(fileAfter.timeIntervalSince(context.date))))))
                        .appText(.fine)
                        .foregroundStyle(Paper.secondary)
                }
            }
            if let filingError = item.filingError {
                Text(filingError)
                    .appText(.fine)
                    .foregroundStyle(Paper.lineFailure)
                    .fixedSize(horizontal: false, vertical: true)
            }
            if !item.editedByPerson.isEmpty {
                Text(MeetingLines.editedByYou)
                    .appText(.fine)
                    .foregroundStyle(Paper.secondary)
            }
            Text(MeetingLines.quote(item.quote))
                .appText(.supporting)
                .foregroundStyle(Paper.secondary)
                .fixedSize(horizontal: false, vertical: true)
            if let issue = item.issue {
                Link(MeetingLines.issueReference(issue), destination: issue.url)
                    .appText(.fine)
            }
            if let failed {
                MeetingItemFailureLine(failure: failed) { edit(failed.field, failed.attempted) }
            }
        }
        .padding(10)
        .frame(maxWidth: .infinity, alignment: .leading)
        .background(Paper.raised, in: RoundedRectangle(cornerRadius: Paper.Radius.card))
        .overlay {
            RoundedRectangle(cornerRadius: Paper.Radius.card)
                .stroke(Paper.rule, lineWidth: 1)
        }
    }
}

private struct MeetingChip: View {
    let title: String
    let isEmpty: Bool
    let failed: Bool
    let action: () -> Void

    var body: some View {
        Button(action: action) {
            Text(title)
                .appText(.fine)
                .foregroundStyle(failed ? Paper.lineFailure : (isEmpty ? Paper.secondary : Paper.ink))
                .lineLimit(1)
                .padding(.horizontal, 8)
                .padding(.vertical, 4)
                .background(Paper.well, in: RoundedRectangle(cornerRadius: Paper.Radius.control))
                .overlay {
                    RoundedRectangle(cornerRadius: Paper.Radius.control)
                        .stroke(failed ? Paper.lineFailure : Paper.edge,
                                style: StrokeStyle(lineWidth: 1, dash: isEmpty ? [3, 3] : []))
                }
        }
        .buttonStyle(.plain)
    }
}

private struct MeetingItemFailureLine: View {
    let failure: MeetingFailedItem
    let retry: () -> Void

    var body: some View {
        VStack(alignment: .leading, spacing: 4) {
            HStack(alignment: .firstTextBaseline, spacing: 6) {
                // The tint on the icon, the words in ink (#8618): the pale line colour cannot be read.
                Image(icon: "xmark.circle.fill")
                    .appText(.fine)
                    .foregroundStyle(StateTint.failure.style(or: .secondary))
                Text(failure.message)
                    .appText(.fine)
                    .foregroundStyle(Paper.ink)
                    .fixedSize(horizontal: false, vertical: true)
            }
            Button(MeetingLines.tryAgain, action: retry)
                .buttonStyle(.plain)
                .appText(.fine)
                .foregroundStyle(Paper.accent)
        }
    }
}

private struct MeetingNotesSection: View {
    let notes: DaemonAPI.MeetingNotes?
    let failure: MeetingFailedNotes?
    /// The meeting's Markdown file in its folder, and why its last write failed (#8016).
    let file: String?
    let fileError: String?
    let edit: () -> Void
    let showEdit: () -> Void

    @State private var expanded = true

    var body: some View {
        VStack(alignment: .leading, spacing: 8) {
            Button {
                expanded.toggle()
            } label: {
                HStack(spacing: 6) {
                    Image(icon: expanded ? "chevron.up" : "chevron.down")
                        .appText(.fine)
                        .foregroundStyle(Paper.secondary)
                    Text(MeetingLines.notesTitle)
                        .appText(.reading).fontWeight(.semibold)
                        .foregroundStyle(Paper.ink)
                    Spacer()
                    if let notes {
                        LastUpdateTimeline(read: notes.updatedAt) { now in
                            Text(MeetingLines.notesRevision(notes, now: now))
                                .appText(.fine)
                                .foregroundStyle(Paper.secondary)
                        }
                    }
                }
                .contentShape(Rectangle())
            }
            .buttonStyle(.plain)
            if let failure {
                VStack(alignment: .leading, spacing: 4) {
                    HStack(alignment: .firstTextBaseline, spacing: 6) {
                        Image(icon: "xmark.circle.fill")
                            .appText(.fine)
                            .foregroundStyle(Paper.lineFailure)
                        Text(failure.line)
                            .appText(.fine)
                            .foregroundStyle(Paper.lineFailure)
                            .fixedSize(horizontal: false, vertical: true)
                    }
                    Button(MeetingLines.showMyEdit, action: showEdit)
                        .buttonStyle(.plain)
                        .appText(.fine)
                        .foregroundStyle(Paper.accent)
                }
            }
            if expanded {
                VStack(alignment: .leading, spacing: 8) {
                    if let notes, !notes.markdown.isEmpty {
                        MarkdownText(markdown: notes.markdown)
                    } else {
                        Text(MeetingLines.notesEmpty)
                            .appText(.supporting)
                            .foregroundStyle(Paper.secondary)
                    }
                    if let fileError {
                        HStack(alignment: .firstTextBaseline, spacing: 6) {
                            Image(icon: "xmark.circle.fill")
                                .appText(.fine)
                                .foregroundStyle(Paper.lineFailure)
                            Text(fileError)
                                .appText(.fine)
                                .foregroundStyle(Paper.lineFailure)
                                .fixedSize(horizontal: false, vertical: true)
                        }
                    }
                    HStack {
                        if let file {
                            Text(MeetingLines.notesFileLine(file))
                                .appText(.fine)
                                .foregroundStyle(Paper.secondary)
                                .lineLimit(1)
                                .truncationMode(.middle)
                                .textSelection(.enabled)
                        }
                        Spacer()
                        Button(MeetingLines.edit, action: edit)
                            .buttonStyle(.borderless)
                            .appText(.fine)
                    }
                }
                .padding(10)
                .frame(maxWidth: .infinity, alignment: .leading)
                .background(Paper.raised, in: RoundedRectangle(cornerRadius: Paper.Radius.card))
                .overlay {
                    RoundedRectangle(cornerRadius: Paper.Radius.card)
                        .stroke(Paper.rule, lineWidth: 1)
                }
            }
        }
    }
}

private struct MeetingFieldEditor: View {
    @Environment(\.dismiss) private var dismiss
    let edit: FieldEdit
    @Binding var text: String
    let save: (String) -> Void

    @FocusState private var focused: Bool

    var body: some View {
        VStack(alignment: .leading, spacing: 12) {
            Text(MeetingLines.fieldTitle(edit.field).capitalized)
                .appText(.title).fontWeight(.semibold)
            TextField(MeetingLines.fieldTitle(edit.field).capitalized, text: $text)
                .textFieldStyle(.plain)
                .appText(.reading)
                .focused($focused)
                .onSubmit(commit)
                .padding(8)
                .background(Paper.well, in: RoundedRectangle(cornerRadius: Paper.Radius.control))
            HStack {
                Spacer()
                Button(MeetingLines.cancel) { dismiss() }
                    .buttonStyle(.borderless)
                    .appText(.reading)
                Button(MeetingLines.save, action: commit)
                    .buttonStyle(.borderedProminent)
                    .appText(.reading)
            }
        }
        .padding(18)
        .frame(minWidth: 360)
        .onAppear { focused = true }
    }

    private func commit() {
        save(text)
        dismiss()
    }
}

private struct MeetingNotesEditor: View {
    @Environment(\.dismiss) private var dismiss
    @Binding var text: String
    let save: (String) -> Void

    var body: some View {
        VStack(alignment: .leading, spacing: 12) {
            Text(MeetingLines.notesTitle)
                .appText(.title).fontWeight(.semibold)
            TextEditor(text: $text)
                .appText(.reading)
                .frame(minHeight: 220)
                .padding(6)
                .background(Paper.well, in: RoundedRectangle(cornerRadius: Paper.Radius.control))
            HStack {
                Spacer()
                Button(MeetingLines.cancel) { dismiss() }
                    .buttonStyle(.borderless)
                    .appText(.reading)
                Button(MeetingLines.save) {
                    save(text)
                    dismiss()
                }
                .buttonStyle(.borderedProminent)
                .appText(.reading)
            }
        }
        .padding(18)
        .frame(minWidth: 480, minHeight: 340)
    }
}
