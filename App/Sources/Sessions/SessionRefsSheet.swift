import AgentsKitCore
import SwiftUI

/// Edit Work Refs… (#7938, wireframes of #7934, "Session details"): the issues and pull
/// requests a session works on, each by its forge, scope and item; a field that finds more in
/// the issues and pull requests this Mac has read; and the labels the host could not resolve.
/// The edit is one change: Save Refs sends it with the revision the sheet opened on. A refusal
/// shows the last saved refs again, with the reason. Behind the flag `session-refs`.
struct SessionRefsSheet: View {
    @Environment(AppModel.self) private var model
    @Environment(\.dismiss) private var dismiss
    let agent: Agent

    @State private var edit: SessionWorkRefs.Edit?
    @State private var items: [SessionRefKey: DaemonAPI.ForgeItem] = [:]
    @State private var read: Date?
    @State private var query = ""
    @State private var saving = false
    /// A forge search is running, or the words it last searched.
    @State private var searching = false
    @State private var searched: String?
    @State private var searchProblem: String?
    @State private var problem: String?
    @FocusState private var findFocused: Bool

    private var current: SessionWorkRefs.Edit { edit ?? SessionWorkRefs.Edit(agent) }

    /// The cached items the words find, that the session does not have yet; at most 20.
    private var found: [(ref: SessionRefInput, item: DaemonAPI.ForgeItem)] {
        guard !query.trimmingCharacters(in: .whitespaces).isEmpty else { return [] }
        return items
            .filter { !current.has($0.key) && SessionWorkRefs.matches($0.value, words: query) }
            .sorted { $0.value.updatedAt > $1.value.updatedAt }
            .prefix(20)
            .map { (SessionRefInput(key: $0.key), $0.value) }
    }

    private var unresolved: [UnresolvedSessionRef] { agent.unresolvedRefs ?? [] }

    var body: some View {
        PaperSheet(title: SessionWorkRefs.sheetTitle) {
            HStack(alignment: .firstTextBaseline) {
                VStack(alignment: .leading, spacing: 2) {
                    Text(SessionParents.title(agent)).appText(.fine).foregroundStyle(.secondary).lineLimit(1)
                }
                Spacer()
                VStack(alignment: .trailing, spacing: 2) {
                    Text(SessionWorkRefs.count(current.count)).appText(.fine).foregroundStyle(.secondary)
                        .monospacedDigit()
                    if let read { LastUpdateText(read: read) }
                }
            }
            ScrollView {
                VStack(alignment: .leading, spacing: 0) {
                    refRows
                    if !unresolved.isEmpty { unresolvedRows }
                }
            }
            .frame(maxHeight: 320)
            .fixedSize(horizontal: false, vertical: true)
            Divider()
            finder
            SheetNote(tone: saving ? .neutral : .failure, text: saving ? SessionWorkRefs.saving : problem)
        } actions: {
            Button("Cancel", role: .cancel) { dismiss() }
                .keyboardShortcut(.cancelAction)
            Button(SessionWorkRefs.save) { save() }
                .buttonStyle(.paperProminent)
                .keyboardShortcut(.defaultAction)
                .disabled(current.isEmpty || saving)
        }
        .disabled(saving)
        .frame(width: Paper.SheetWidth.regular)
        .task {
            let cached = await model.cachedWorkItems()
            items = cached.items
            read = cached.read
            // The session's own refs by node, for one read by a search or an item page.
            let own = await model.cachedItems(of: (agent.worksOn ?? []).map(\.ref))
            items.merge(own) { kept, new in new.updatedAt >= kept.updatedAt ? new : kept }
        }
        // Another client or the session itself changed the refs: an edit not started yet
        // follows them; one in progress keeps its revision and the host refuses it.
        .onChange(of: agent.refsRevision) { _, _ in
            if edit?.isEmpty ?? true { edit = SessionWorkRefs.Edit(agent) }
        }
    }

    // MARK: Rows

    @ViewBuilder
    private var refRows: some View {
        let rows = current.rows
        if rows.isEmpty {
            VStack(alignment: .leading, spacing: 4) {
                Text(SessionWorkRefs.noneTitle).fontWeight(.semibold)
                Text(SessionWorkRefs.noneNote).appText(.fine).foregroundStyle(.secondary)
            }
            .padding(.vertical, 16)
        } else {
            ForEach(rows) { row in
                refRow(row)
                Divider()
            }
        }
    }

    private func refRow(_ row: SessionWorkRefs.Row) -> some View {
        let item = items[row.ref.key]
        // A release (#9858) is neither: it takes the quieter ink, as no chip names one.
        let tint = switch row.ref.key.itemKind {
        case "pullRequest": Paper.pull
        case "release": Paper.secondary
        default: Paper.issue
        }
        return HStack(alignment: .firstTextBaseline, spacing: 10) {
            VStack(alignment: .leading, spacing: 2) {
                Text(item?.title ?? SessionWorkRefs.item(row.ref))
                    .fontWeight(.medium)
                    .strikethrough(row.change == .removed)
                    .lineLimit(2)
                Text(SessionWorkRefs.coordinate(row.ref))
                    .appText(.fine)
                    .monospaced()
                    .foregroundStyle(tint)
                    .textSelection(.enabled)
                Text(rowNote(row, item: item)).appText(.fine).foregroundStyle(.secondary)
            }
            Spacer(minLength: 8)
            if row.change == .removed {
                Button("Undo") { update { $0.restore(row.ref.key) } }
                    .buttonStyle(.paper)
                    .accessibilityLabel("Keep \(SessionWorkRefs.coordinate(row.ref))")
            } else {
                Button("Remove") { update { $0.remove(row.ref.key) } }
                    .buttonStyle(.paper)
                    .accessibilityLabel("Remove \(SessionWorkRefs.coordinate(row.ref))")
            }
        }
        .padding(.vertical, 6)
        .opacity(row.change == .removed ? 0.6 : 1)
    }

    /// "Closed · Added by a session", "To add", "To remove".
    private func rowNote(_ row: SessionWorkRefs.Row, item: DaemonAPI.ForgeItem?) -> String {
        switch row.change {
        case .added: return "To add when saved"
        case .removed: return "To remove when saved"
        case .none:
            var parts: [String] = []
            if let state = item?.state, state != "open" { parts.append(state.capitalized) }
            parts.append(SessionWorkRefs.addedBy(row.owner))
            return parts.joined(separator: " · ")
        }
    }

    private var unresolvedRows: some View {
        VStack(alignment: .leading, spacing: 6) {
            SelectGroupHeading(title: SessionWorkRefs.unresolvedHeading)
            ForEach(unresolved, id: \.label) { label in
                let kept = current.kept.contains(label.label)
                HStack(alignment: .firstTextBaseline, spacing: 10) {
                    VStack(alignment: .leading, spacing: 2) {
                        Text(label.label).monospaced()
                        Text(kept ? "To keep as a label when saved" : label.reason)
                            .appText(.fine).foregroundStyle(.secondary)
                    }
                    Spacer(minLength: 8)
                    Button("Choose Ref") {
                        query = label.label.trimmingCharacters(in: CharacterSet(charactersIn: "#P"))
                        findFocused = true
                    }
                    .buttonStyle(.paper)
                    Button(SessionWorkRefs.keepAsLabel) { update { $0.keepAsLabel(label.label) } }
                        .buttonStyle(.paper)
                        .disabled(kept)
                }
            }
        }
        .padding(.top, 10)
    }

    // MARK: Find

    private var finder: some View {
        VStack(alignment: .leading, spacing: 6) {
            TextField(SessionWorkRefs.findPrompt, text: $query)
                .textFieldStyle(.roundedBorder)
                .focused($findFocused)
                .accessibilityHint(SessionWorkRefs.findNote)
                .onSubmit { search() }
            if query.trimmingCharacters(in: .whitespaces).isEmpty {
                Text(current.isFull ? SessionWorkRefs.full : SessionWorkRefs.findNote)
                    .appText(.fine).foregroundStyle(.secondary)
            } else if searching {
                Label(SessionWorkRefs.searching, icon: "magnifyingglass").appText(.fine).foregroundStyle(.secondary)
            } else if found.isEmpty {
                Text(searched == query ? (searchProblem ?? SessionWorkRefs.noMatchSearched) : SessionWorkRefs.noMatch)
                    .appText(.fine).foregroundStyle(.secondary)
            } else {
                ScrollView {
                    VStack(alignment: .leading, spacing: 0) {
                        ForEach(found, id: \.ref.key) { hit in
                            HStack(alignment: .firstTextBaseline, spacing: 10) {
                                VStack(alignment: .leading, spacing: 2) {
                                    Text(hit.item.title).lineLimit(1)
                                    Text(SessionWorkRefs.coordinate(hit.ref)).appText(.fine).monospaced()
                                        .foregroundStyle(hit.ref.key.itemKind == "pullRequest" ? Paper.pull : Paper.issue)
                                }
                                Spacer(minLength: 8)
                                Button("Add") { update { $0.add(hit.ref) } }
                                    .buttonStyle(.paper)
                                    .disabled(current.isFull)
                                    .accessibilityLabel("Add \(SessionWorkRefs.coordinate(hit.ref))")
                            }
                            .padding(.vertical, 4)
                        }
                    }
                }
                .frame(maxHeight: 140)
            }
        }
    }

    /// Asks the forge for the words, on Return only.
    private func search() {
        let words = query.trimmingCharacters(in: .whitespacesAndNewlines)
        guard !words.isEmpty, !searching else { return }
        searching = true
        Task {
            let answer = await model.searchWorkItems(words, in: agent.folderPath, on: agent.host)
            items.merge(answer.items) { kept, new in new.updatedAt >= kept.updatedAt ? new : kept }
            searchProblem = answer.problem
            searched = query
            searching = false
        }
    }

    // MARK: Save

    private func update(_ change: (inout SessionWorkRefs.Edit) -> Void) {
        var next = current
        change(&next)
        edit = next
        problem = nil
    }

    private func save() {
        let sending = current
        guard !sending.isEmpty, !saving else { return }
        saving = true
        problem = nil
        Task {
            let refusal = await model.saveRefs(sending, on: agent.id)
            saving = false
            if let refusal {
                problem = refusal
                // The last saved refs, as the host has them now.
                edit = model.work.agent(agent.id).map(SessionWorkRefs.Edit.init)
            } else {
                dismiss()
            }
        }
    }
}

/// The chat header's line of a session's work (#7938): "2 work refs", which opens Edit Work
/// Refs…, and, while it waits, why: "Waiting for a working place."
struct SessionWorkLine: View {
    @Environment(AppModel.self) private var model
    let agent: Agent

    var body: some View {
        HStack(spacing: 8) {
            let n = agent.worksOn?.count ?? 0
            if model.canEditRefs(agent) {
                Button(SessionWorkRefs.summary(n)) { model.editingRefs = agent.id }
                    .paperLink()
                    .appText(.fine)
                    .help(SessionWorkRefs.editTitle)
            } else if n > 0 {
                Text(SessionWorkRefs.summary(n)).appText(.fine).foregroundStyle(.secondary)
            }
            if let wait = agent.capacityWait {
                Text(SessionWorkRefs.waitWords(wait))
                    .appText(.fine)
                    .foregroundStyle(StateTint.warning.style(or: .primary))
                    .lineLimit(1)
            }
        }
    }
}
