import AgentsKitCore
import SwiftUI

/// A Work row, the same on the Mac and the Remote. Wide (the Mac, an iPad), the work item row of #8584 (#8762): a
/// `PaperRow` at the reading size, with the forge glyph in its `forge.*` colour (a tag for a release), the title and the
/// repo when the project has several; line 2 the facts and the cost; line 3 at most 3 label chips; on the right who
/// waits ("Waits for you", the only yellow), the checks, the review word, the comments and at most 2 avatars. On a
/// phone the title takes two lines, the chips wrap under it, the second line is shorter and the avatars go.
struct WorkItemRow: View {
    let row: WorkList.Row
    /// The list shows more than one repo: the row says its own.
    let several: Bool
    var compact = false
    #if os(iOS)
    @Environment(\.dynamicTypeSize) private var typeSize
    #endif
    /// The latest release of its repo: a green Latest chip after its name (#4421).
    var latest = false
    /// Sets the list's Label filter to a chip (Mac); nil leaves the chips as words.
    var pick: ((String) -> Void)?
    /// The session that works on the item now (#5453): its dot and words open its chat.
    var session: Agent?
    /// Opens a session's chat; nil leaves the mark as words.
    var openSession: ((UUID) -> Void)?

    /// The most avatars a wide row shows (#8584).
    static let rowAvatars = 2

    var body: some View {
        Group {
            if stackedForge {
                stackedForgeRow
            } else if compact {
                HStack(alignment: .firstTextBaseline, spacing: 8) {
                    WorkStateIcon(kind: row.node.kind, state: row.state, draft: row.draft, stateReason: row.stateReason)
                        .frame(width: 16)
                    stacked
                }
                .padding(.vertical, 4)
                .contentShape(Rectangle())
                .accessibilityElement(children: .ignore)
                .accessibilityLabel(accessibilityWords)
            } else {
                wide
            }
        }
        .accessibilityActions {
            if let session, let openSession {
                Button("Open the session") { openSession(session.id) }
            }
        }
    }

    private var stackedForge: Bool {
        #if os(iOS)
        row.node.kind != "release" && (compact || typeSize.isAccessibilitySize)
        #else
        false
        #endif
    }

    private var stackedForgeRow: some View {
        PaperRow(plainTitle, place: several ? WorkList.repoName(row.repo) : nil,
                 detail: WorkLook.rowLine(row, compact: true), size: .reading,
                 state: stateWords, startsWithState: waits, trailingWords: trailingWords,
                 placeOnDetail: true, titleLines: 2) {
            lead
        } trailing: {
            EmptyView()
        } footer: {
            WrappingHStack(spacing: Paper.Space.xs) {
                WorkOnHoldChip(onHold: row.onHold)
                ForEach(labels.prefix(WorkLook.rowChips), id: \.name) { WorkLabelChip(label: $0) }
                sessionMark
                if let checks = WorkLook.checks(row.checks) { WorkChecksGlyph(checks: checks) }
                if let review = WorkLook.reviewWord(row.review) {
                    Text(review).appText(.fine).foregroundStyle(Paper.secondary)
                }
            }
        }
    }

    /// The pictures the forge gives on a row: the author's, for an assignee who wrote it (#4363).
    private var avatars: [String: String] {
        guard let author = row.author, let avatar = row.avatar else { return [:] }
        return [author: avatar]
    }

    /// The label chips: the `on hold` label is the On hold chip's (#6090); on the Mac the
    /// `priority:<p>` label is the priority chip's (#9473).
    private var labels: [DaemonAPI.ForgeLabel] { WorkWords.labels(row.labels, onHold: row.onHold, priority: chipPriority) }

    /// The priority the row's chip shows: the Mac's only; the Remote has no priority chip (#5690, tier).
    private var chipPriority: String? {
        #if os(macOS)
        row.priority
        #else
        nil
        #endif
    }

    private var title: Text { Text.forgeTitle(row.title).fontWeight(.semibold) }

    /// The title as words: a code span's text without its backticks.
    private var plainTitle: String { ForgeMarkdown.titleParts(row.title).map(\.text).joined() }

    /// A session waits on the person: the row says so first (#8583).
    private var waits: Bool { session?.state == .waitingOnUser }

    private var wide: some View {
        PaperRow(plainTitle, place: several ? WorkList.repoName(row.repo) : nil, detail: WorkLook.rowLine(row, compact: false),
                 size: .reading, state: stateWords, startsWithState: waits, trailingWords: trailingWords) {
            lead
        } trailing: {
            HStack(spacing: Paper.Space.s) {
                sessionMark
                trailing
                WorkAvatarStack(logins: row.assignees, avatars: avatars, limit: Self.rowAvatars)
            }
        } footer: {
            if hasChips {
                HStack(spacing: 6) {
                    if latest { WorkReleaseChip.latest.fixedSize() }
                    #if os(macOS)
                    // The Remote's Work lists have no priority chip (#5690, tier).
                    WorkPriorityChip(priority: row.priority, name: row.priorityName)
                    #endif
                    WorkOnHoldChip(onHold: row.onHold)
                    // As many chips as fit whole, the rest as "+2", so a narrow window never squeezes one.
                    ViewThatFits(in: .horizontal) {
                        ForEach((0 ... WorkLook.rowChips).reversed(), id: \.self) { chips($0) }
                    }
                    Spacer(minLength: 0)
                }
            }
        }
    }

    /// The forge glyph in its colour; a release's tag (#8584).
    @ViewBuilder
    private var lead: some View {
        if row.node.kind == "release" {
            Image(icon: "tag").foregroundStyle(Paper.secondary).accessibilityHidden(true)
        } else {
            WorkStateIcon(kind: row.node.kind, state: row.state, draft: row.draft, stateReason: row.stateReason)
        }
    }

    private var hasChips: Bool {
        var has = latest || row.onHold || !labels.isEmpty
        #if os(macOS)
        has = has || WorkWords.priorityWords(row.priority, name: row.priorityName) != nil
        #endif
        return has
    }

    /// What VoiceOver says after the title: the state, or "Waits for you" first.
    private var stateWords: String? {
        if waits { return WorkSessions.rowWords(.waitingOnUser) }
        return WorkLook.glyph(kind: row.node.kind, state: row.state, draft: row.draft, stateReason: row.stateReason)?
            .accessibilityLabel ?? (row.node.kind == "release" ? "Release" : nil)
    }

    private var priorityWords: String? {
        #if os(macOS)
        WorkWords.priorityWords(chipPriority, name: row.priorityName)
        #else
        nil
        #endif
    }

    /// What VoiceOver says after line 2: the chips, the marks and the people.
    private var trailingWords: String? {
        var parts: [String?] = [latest ? WorkReleaseChip.latest.words : nil,
                                priorityWords.map { "priority " + $0 },
                                row.onHold ? WorkWords.onHoldWords.lowercased() : nil,
                                labels.isEmpty ? nil : "labels " + labels.map(\.name).joined(separator: ", ")]
        if waits {
            parts.append(WorkLook.glyph(kind: row.node.kind, state: row.state, draft: row.draft, stateReason: row.stateReason)?
                .accessibilityLabel)
        } else {
            parts.append(session.map { "session " + WorkSessions.rowWords($0.state).lowercased() })
        }
        parts.append(WorkLook.checks(row.checks)?.accessibilityLabel)
        parts.append(WorkLook.reviewWord(row.review))
        parts.append(row.comments > 0 ? "\(row.comments) comments" : nil)
        parts.append(row.assignees.isEmpty ? nil : "assigned to " + row.assignees.joined(separator: ", "))
        let words = parts.compactMap { $0 }
        return words.isEmpty ? nil : words.joined(separator: ", ")
    }

    private func chips(_ limit: Int) -> some View {
        let chips = WorkLook.shownLabels(labels, limit: limit)
        return HStack(spacing: 6) {
            ForEach(chips.shown, id: \.name) { WorkLabelChip(label: $0, pick: pick).fixedSize() }
            WorkMoreChips(count: chips.more).fixedSize()
        }
    }

    private var stacked: some View {
        VStack(alignment: .leading, spacing: 4) {
            HStack(spacing: 6) {
                title.lineLimit(2)
                if latest { WorkReleaseChip.latest.fixedSize() }
            }
            if !labels.isEmpty || row.onHold || several {
                WrappingHStack(spacing: 4) {
                    WorkOnHoldChip(onHold: row.onHold)
                    ForEach(labels, id: \.name) { WorkLabelChip(label: $0) }
                    if several {
                        Text(WorkList.repoName(row.repo)).appText(.fine).foregroundStyle(.secondary)
                    }
                }
            }
            HStack(spacing: 6) {
                secondLine
                Spacer(minLength: 4)
                sessionMark
                // No checks glyph or review word on a phone: the item's page has them (lists.md section 3).
                comments
            }
        }
    }

    private var secondLine: some View {
        Text(WorkLook.rowLine(row, compact: compact))
            .appText(.fine)
            .foregroundStyle(.secondary)
            .monospacedDigit()
            .lineLimit(1)
    }

    /// The session that works on the item now (#5453): the lead's dot, green while it works, the
    /// forge's yellow when it waits for you (the row's only yellow), and its words. In the row, which is one button, it
    /// takes the tap itself, as a label chip does.
    @ViewBuilder
    private var sessionMark: some View {
        if let session {
            let asks = session.state == .waitingOnUser
            let mark = HStack(spacing: 4) {
                Circle().fill(asks ? Paper.forgeWaiting : WorkLook.Tone.green.color).frame(width: 7, height: 7)
                    .accessibilityHidden(true)
                Text(compact ? WorkSessions.workingWords(session.state) : WorkSessions.rowWords(session.state)).lineLimit(1)
            }
            .appText(.fine)
            .foregroundStyle(asks ? Paper.forgeWaiting : .secondary)
            .fixedSize()
            if let openSession {
                Button { openSession(session.id) } label: { mark }
                    .paperRowButton()
                    .help("\(session.title ?? "The session"): \(WorkSessions.workingWords(session.state).lowercased()). Open its chat")
            } else {
                mark
            }
        }
    }

    /// A pull request's checks glyph and review word, then the comment count.
    @ViewBuilder
    private var trailing: some View {
        if let checks = WorkLook.checks(row.checks) { WorkChecksGlyph(checks: checks) }
        if let review = WorkLook.reviewWord(row.review) {
            Text(review).appText(.fine)
                .foregroundStyle(row.review == "changes_requested" ? StateTint.failure.style(or: .secondary) : AnyShapeStyle(.secondary))
                .lineLimit(1)
        }
        comments
    }

    @ViewBuilder
    private var comments: some View {
        if let n = WorkLook.commentsWords(row.comments) {
            Label(n, icon: "bubble.left")
                .labelStyle(.titleAndIcon)
                .appText(.fine)
                .foregroundStyle(.secondary)
                .monospacedDigit()
        }
    }

    private var accessibilityWords: String {
        var parts = [WorkLook.glyph(kind: row.node.kind, state: row.state, draft: row.draft, stateReason: row.stateReason)?
            .accessibilityLabel, row.title,
                     latest ? WorkReleaseChip.latest.words : nil]
        parts.append(row.onHold ? WorkWords.onHoldWords.lowercased() : nil)
        parts.append(labels.isEmpty ? nil : "labels " + labels.map(\.name).joined(separator: ", "))
        parts.append(WorkLook.rowLine(row, compact: false))
        parts.append(session.map { "session " + WorkSessions.workingWords($0.state).lowercased() })
        parts.append(WorkLook.checks(row.checks)?.accessibilityLabel)
        parts.append(WorkLook.reviewWord(row.review))
        parts.append(row.comments > 0 ? "\(row.comments) comments" : nil)
        parts.append(row.assignees.isEmpty ? nil : "assigned to " + row.assignees.joined(separator: ", "))
        if several { parts.append(WorkList.repoName(row.repo)) }
        return parts.compactMap { $0 }.joined(separator: ", ")
    }
}

/// A pull request's checks as a glyph: a tick, a cross or a dot, in the state's colour.
struct WorkChecksGlyph: View {
    let checks: WorkLook.Checks

    var body: some View {
        Group {
            switch checks {
            case .passing: Image(icon: "checkmark").foregroundStyle(WorkLook.Tone.green.color)
            case .failing: Image(icon: "xmark").foregroundStyle(WorkLook.Tone.red.color)
            // The working ring (#8584): yellow is only for what waits for you.
            case .running: Image(icon: "circle.dashed").foregroundStyle(Paper.secondary)
            }
        }
        .appText(.fine)
        .fontWeight(.semibold)
        .help(checks.accessibilityLabel)
        .accessibilityElement(children: .ignore)
        .accessibilityLabel(checks.accessibilityLabel)
    }
}
