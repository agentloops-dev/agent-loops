import AgentsKitCore
import SwiftUI

/// A compact card for a Work issue, pull request or release.
struct WorkItemRow: View {
    let row: WorkList.Row
    /// The list shows more than one repo: the row says its own.
    let several: Bool
    var compact = false
    /// The latest release of its repo: a green Latest chip after its name (#4421).
    var latest = false
    /// The session that works on the item now (#5453): its dot and words open its chat.
    var session: Agent?
    /// Opens a session's chat; nil leaves the mark as words.
    var openSession: ((UUID) -> Void)?

    var body: some View {
        stackedForgeRow
            .accessibilityActions {
                if let session, let openSession {
                    Button("Open the session") { openSession(session.id) }
                }
            }
    }

    private var stackedForgeRow: some View {
        let issue = row.node.kind == "issue"
        let pullRequest = row.node.kind == "pr"
        let number = issue || pullRequest ? WorkList.shortRef(row.node.ref) : nil
        let repo = several ? WorkList.repoName(row.repo) : nil
        let title = number.flatMap { plainTitle.hasSuffix($0) ? String(plainTitle.dropLast($0.count)).trimmingCharacters(in: .whitespaces) : nil }
            ?? plainTitle
        let detail: String?
        if issue {
            let values = WorkWords.issueValues(labels: row.labels, priority: row.priority, name: row.priorityName)
            detail = values.isEmpty ? nil : values
        } else if pullRequest {
            let review = WorkLook.reviewWord(row.review)
            let checks = WorkLook.checks(row.checks)?.accessibilityLabel
            let status = [review, checks].compactMap { $0 }.joined(separator: " · ")
            detail = [status.isEmpty ? pullRequestState : status, repo].compactMap { $0 }.joined(separator: " · ")
        } else {
            detail = WorkLook.rowLine(row, compact: true)
        }
        return PaperRow(title, place: number ?? (issue ? nil : repo), detail: detail, size: .reading,
                 state: stateWords, startsWithState: waits,
                 placeOnDetail: number == nil, titleLines: 2) {
            lead
        } trailing: {
            HStack(spacing: Paper.Space.s) {
                if row.onHold {
                    Text(WorkWords.onHoldWords).appText(.fine).foregroundStyle(Paper.secondary)
                }
                if latest { WorkReleaseChip.latest }
                sessionMark
            }
        } footer: {
            EmptyView()
        }
    }

    private var plainTitle: String { ForgeMarkdown.titleParts(row.title).map(\.text).joined() }

    /// A session waits on the person: the row says so first (#8583).
    private var waits: Bool { session?.state == .waitingOnUser }

    private var pullRequestState: String? {
        switch row.state {
        case "open": row.draft ? "Draft" : "Open"
        case "merged": "Merged"
        case "closed": "Closed"
        default: nil
        }
    }

    /// The forge glyph in its colour; a release's tag (#8584).
    @ViewBuilder
    private var lead: some View {
        if row.node.kind == "release" {
            Image(icon: "tag").foregroundStyle(Paper.secondary).accessibilityHidden(true)
        } else if row.node.kind == "pr" {
            WorkStateIcon(kind: row.node.kind, state: row.state, draft: row.draft, pullRequestMark: true)
        } else {
            WorkStateIcon(kind: row.node.kind, state: row.state, draft: row.draft, stateReason: row.stateReason)
        }
    }

    /// What VoiceOver says after the title: the state, or "Waits for you" first.
    private var stateWords: String? {
        if waits { return WorkSessions.rowWords(.waitingOnUser) }
        if row.onHold { return WorkWords.onHoldWords }
        return WorkLook.glyph(kind: row.node.kind, state: row.state, draft: row.draft, stateReason: row.stateReason)?
            .accessibilityLabel ?? (row.node.kind == "release" ? "Release" : nil)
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

/// The same commands are available by swipe, menu and VoiceOver.
struct WorkIssueActions: ViewModifier {
    var start: (() -> Void)?
    var lowerTitle: String?
    var lower: (() -> Void)?

    enum Lower {
        case priority(String?)
        case hold

        var title: String {
            switch self {
            case .priority: "Lower priority"
            case .hold: "Put on hold"
            }
        }
    }

    static func lower(_ priority: String?, held: Bool, canSetPriority: Bool, canHold: Bool) -> Lower? {
        guard !held else { return nil }
        switch priority?.lowercased() {
        case "urgent" where canSetPriority: return .priority("high")
        case "high" where canSetPriority: return .priority("medium")
        case "medium" where canSetPriority: return .priority(nil)
        case nil, "":
            return canSetPriority ? .priority("low") : nil
        case "low", "lowest": return canHold ? .hold : nil
        default: return nil
        }
    }

    func body(content: Content) -> some View {
        content
            .swipeActions(edge: .leading) {
                if let start { swipe("Start Agent", start) }
            }
            .swipeActions(edge: .trailing) {
                if let lowerTitle, let lower { swipe(lowerTitle, lower) }
            }
            .accessibilityActions { menu }
    }

    private func swipe(_ title: String, _ action: @escaping () -> Void) -> some View {
        Button(title) {
            #if os(macOS)
            // A change can move the row. Wait for AppKit to close the swipe first.
            Task {
                try? await Task.sleep(for: .milliseconds(450))
                action()
            }
            #else
            action()
            #endif
        }
    }

    @ViewBuilder var menu: some View {
        if let start { Button("Start Agent", action: start) }
        if let lowerTitle, let lower { Button(lowerTitle, action: lower) }
    }
}
