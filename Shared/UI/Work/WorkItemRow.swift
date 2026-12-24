import AgentsKitCore
import SwiftUI

/// A Work issue, pull request or release, on Work's one row (#10393): the state's icon, the
/// title with its number in grey, and the info line. No third column, no cost, no age.
struct WorkItemRow: View {
    let row: WorkList.Row
    /// The list shows more than one repo: the row says its own.
    let several: Bool
    var compact = false
    /// The latest release of its repo: its info line says "Latest" (#4421).
    var latest = false
    /// The session that works on the item now (#5453): Open the Session in the row's actions.
    var session: Agent?
    /// Opens a session's chat; nil leaves no action.
    var openSession: ((UUID) -> Void)?

    var body: some View {
        WorkRow(title: row.title, number: number, info: info, state: stateWords, startsWithState: waits) {
            lead
        }
        .accessibilityActions {
            if let session, let openSession {
                Button("Open the session") { openSession(session.id) }
            }
        }
    }

    private var kind: String { row.node.kind }

    private var number: String? {
        ["issue", "pr", "release"].contains(kind) ? WorkList.shortRef(row.node.ref) : nil
    }

    private var repo: String? { several ? WorkList.repoName(row.repo) : nil }

    /// Issue: size and priority or On hold. Pull request: what it does now. Release: Latest.
    /// A session that waits for the person says so first (#8583).
    private var info: String? {
        let line: String?
        switch kind {
        case "issue":
            line = row.state == "closed"
                ? WorkRowWords.closedIssue(stateReason: row.stateReason)
                : WorkRowWords.issue(labels: row.labels, priority: row.priority, name: row.priorityName, onHold: row.onHold)
        case "pr":
            line = WorkRowWords.pullRequest(state: row.state, draft: row.draft, checks: row.checks, review: row.review)
        case "release":
            line = WorkRowWords.release(latest: latest, draft: row.draft, status: row.status, repo: nil)
        default:
            line = row.status
        }
        let parts = [waits ? WorkSessions.rowWords(.waitingOnUser) : nil, line, kind == "issue" || kind == "pr" ? repo : nil]
        let words = parts.compactMap { $0 }.filter { !$0.isEmpty }.joined(separator: " · ")
        return words.isEmpty ? nil : words
    }

    /// A session waits on the person: the row says so first (#8583).
    private var waits: Bool { session?.state == .waitingOnUser }

    /// The forge glyph in its colour; a release's tag (#8584). Never the words "PR" (#10393).
    @ViewBuilder
    private var lead: some View {
        if kind == "release" {
            Image(icon: "tag").foregroundStyle(Paper.secondary).accessibilityHidden(true)
        } else {
            WorkStateIcon(kind: kind, state: row.state, draft: row.draft, stateReason: row.stateReason)
        }
    }

    /// What VoiceOver says after the title: the state, or "Waits for you" first.
    private var stateWords: String? {
        if waits { return WorkSessions.rowWords(.waitingOnUser) }
        return WorkLook.glyph(kind: kind, state: row.state, draft: row.draft, stateReason: row.stateReason)?
            .accessibilityLabel ?? (kind == "release" ? "Release" : nil)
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
